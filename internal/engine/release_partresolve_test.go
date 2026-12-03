package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mint/internal/engine"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// partRepo is a repo root holding a .mint.toml at each folder files names, written with
// its contents.
func partRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for dir, contents := range files {
		folder := filepath.Join(root, filepath.FromSlash(dir))
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		writeConfig(t, folder, contents)
	}
	return root
}

// seedPartReads scripts part resolution's two reads for a run started at prefix, a
// folder below root with its trailing slash as git prints it ("" for the root): the
// root and prefix, then the repo's tracked .mint.toml files.
func seedPartReads(f *runner.FakeRunner, root, prefix string, tracked ...string) {
	var listed strings.Builder
	for _, file := range tracked {
		listed.WriteString(file + "\x00")
	}
	f.SeedCall("git", partsRead(root), ScriptedOut(listed.String()))
	f.SeedSequence("git", ScriptedOut(root+"\n"+prefix+"\n")) // rev-parse --show-toplevel --show-prefix
}

// A part that can't release is refused on the preflight node in the resolver's words,
// before the config, the branch or any other git read.
func TestRelease_ARefusedPart_FailsPreflightAfterTheTwoReads(t *testing.T) {
	t.Parallel()

	const appPrefix = "[release]\ntag_prefix = \"app-v\"\n"
	for _, tc := range []struct {
		name    string
		files   map[string]string
		prefix  string
		tracked []string
		want    string
	}{
		{
			name:    "the root of a repo with parts",
			files:   map[string]string{"apps/v1": "", "pipeline": ""},
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			want:    "this repo releases in parts (apps/v1, pipeline): run mint in one of them, or pass --part",
		},
		{
			name:    "a part inside another",
			files:   map[string]string{"apps/v1": "", "apps/v1/inner": ""},
			prefix:  "apps/v1/inner/",
			tracked: []string{"apps/v1/.mint.toml", "apps/v1/inner/.mint.toml"},
			want:    "part apps/v1/inner sits inside part apps/v1: a part can't hold another part",
		},
		{
			name:    "a tag prefix another part shares",
			files:   map[string]string{"apps/v1": appPrefix, "apps/v2": appPrefix},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "apps/v2/.mint.toml"},
			want:    `parts apps/v1 and apps/v2 share the tag prefix "app-v": give one its own [release].tag_prefix`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := partRepo(t, tc.files)
			f := runner.NewFakeRunner()
			seedPartReads(f, root, tc.prefix, tc.tracked...)
			rec := &presentertest.RecordingPresenter{}

			err := engine.Release(t.Context(), newDeps(rec, f), patchOptions())
			assertAbortNonZero(t, err)

			want := []presenter.StageFailure{{Name: "preflight", Key: "preflight", Message: tc.want}}
			if got := failedStages(rec); !slices.EqualFunc(got, want, sameFailureLine) {
				t.Errorf("failed stages = %+v, want %+v", got, want)
			}
			if got := commandLines(f.Invocations()); !slices.Equal(got, rootReadLines(root)) {
				t.Errorf("commands ran = %q, want only the root reads %q", got, rootReadLines(root))
			}
			if countKind(rec, presentertest.KindRunStarted) != 0 {
				t.Error("a refused part drew the run's header")
			}
		})
	}
}

func sameFailureLine(a, b presenter.StageFailure) bool {
	return a.Name == b.Name && a.Key == b.Key && a.Message == b.Message
}

// A run inside a part reads the part's own .mint.toml: its default tag prefix, the
// folder plus /v, picks the part's tags out of the repo's listing.
func TestRelease_InsideAPart_ItsDefaultTagPrefixPicksItsTags(t *testing.T) {
	t.Parallel()

	root := partRepo(t, map[string]string{"apps/v1": "", "apps/v2": ""})
	f := runner.NewFakeRunner()
	seedPartReads(f, root, "apps/v1/", "apps/v1/.mint.toml", "apps/v2/.mint.toml")
	f.SeedSequence("git",
		ScriptedOut("origin/main"),                              // symbolic-ref --short origin/HEAD
		ScriptedOut("v9.9.9\napps/v1/v0.3.4\napps/v2/v5.0.0\n"), // tag --list
		ScriptedHead(), // rev-parse HEAD --abbrev-ref HEAD (the start station)
	)
	rec := &presentertest.RecordingPresenter{}
	opts := patchOptions()
	opts.DryRun = true

	// The fetch is left unseeded: the run has shown its version by then.
	if err := engine.Release(t.Context(), newDeps(rec, f), opts); err == nil {
		t.Fatal("Release returned nil, want the unseeded fetch to fail it")
	}

	var started []string
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindRunStarted {
			started = append(started, ev.RunStarted.Version)
		}
	}
	if !slices.Equal(started, []string{"0.3.5"}) {
		t.Errorf("run started at versions %q, want [0.3.5], the part's next", started)
	}
	if got, want := succeededDetail(rec, "version"), "apps/v1/v0.3.5 (patch bump)"; got != want {
		t.Errorf("version detail = %q, want %q", got, want)
	}
}

// succeededDetail is the detail of the first StageSucceeded named name, "" with none.
func succeededDetail(rec *presentertest.RecordingPresenter, name string) string {
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindStageSucceeded && ev.StageSucceeded.Name == name {
			return ev.StageSucceeded.Detail
		}
	}
	return ""
}

// partCommitConfig is a part's .mint.toml with a [commit] table, which only the root's
// file may hold.
const partCommitConfig = "[commit]\nai_command = \"claude -p\"\n"

// A [commit] table in a part's .mint.toml fails the run as config, naming the part's
// file, before any read past part resolution.
func TestRelease_InsideAPart_ACommitTableFailsAsConfig(t *testing.T) {
	t.Parallel()

	root := partRepo(t, map[string]string{"apps/v1": partCommitConfig})
	f := runner.NewFakeRunner()
	seedPartReads(f, root, "apps/v1/", "apps/v1/.mint.toml")
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), patchOptions())
	assertAbortNonZero(t, err)

	want := []presenter.StageFailure{{
		Name:    "config",
		Key:     "config",
		Message: "invalid apps/v1/.mint.toml: [commit] is not valid in a part — commits cover the whole repo and read only the root's .mint.toml",
	}}
	if got := failedStages(rec); !slices.EqualFunc(got, want, sameFailureLine) {
		t.Errorf("failed stages = %+v, want %+v", got, want)
	}
	if got := commandLines(f.Invocations()); !slices.Equal(got, rootReadLines(root)) {
		t.Errorf("commands ran = %q, want only the root reads %q", got, rootReadLines(root))
	}
}

// A dry run inside a part clears the part's last preview once the part resolves, so
// one that fails right after leaves none; a part refused leaves it standing, as no
// release can run from that part either.
func TestRelease_DryRunInsideAPart_ClearsThePreviewOnceThePartResolves(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		files   map[string]string
		prefix  string
		tracked []string
		kept    bool
	}{
		{
			name:    "a part that resolves, then fails as config",
			files:   map[string]string{"apps/v1": partCommitConfig},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml"},
		},
		{
			name:    "a part refused",
			files:   map[string]string{"apps/v1": "", "apps/v1/inner": ""},
			prefix:  "apps/v1/inner/",
			tracked: []string{"apps/v1/.mint.toml", "apps/v1/inner/.mint.toml"},
			kept:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := partRepo(t, tc.files)
			// The preview is the part's own, kept by its folder.
			folder := filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(tc.prefix, "/")))
			store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
			last := notescache.Preview{Body: "## the last preview\n", Kind: notes.KindNoAI, Version: "0.3.5"}
			if err := store.WritePreview(folder, last, "", ""); err != nil {
				t.Fatalf("writing the last preview: %v", err)
			}
			f := runner.NewFakeRunner()
			seedPartReads(f, root, tc.prefix, tc.tracked...)
			rec := &presentertest.RecordingPresenter{}
			deps := newDeps(rec, f)
			deps.NoteCache = store
			opts := patchOptions()
			opts.DryRun = true

			if err := engine.Release(t.Context(), deps, opts); err == nil {
				t.Fatal("the dry run returned nil, want it to fail")
			}

			_, found, err := store.ReadPreview(folder)
			if err != nil {
				t.Fatalf("reading the preview: %v", err)
			}
			if found != tc.kept {
				t.Errorf("the last preview kept = %v, want %v", found, tc.kept)
			}
		})
	}
}

package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mint/internal/engine"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// releasableRepo is a repo root holding a .mint.toml at each folder files names, written
// with its contents.
func releasableRepo(t *testing.T, files map[string]string) string {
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

// seedReleasableReads scripts releasable resolution's two reads for a run started at
// prefix, a folder below root with its trailing slash as git prints it ("" for the root):
// the root and prefix, then the repo's tracked .mint.toml files.
func seedReleasableReads(f *runner.FakeRunner, root, prefix string, tracked ...string) {
	var listed strings.Builder
	for _, file := range tracked {
		listed.WriteString(file + "\x00")
	}
	f.SeedCall("git", releasablesRead(root), ScriptedOut(listed.String()))
	f.SeedSequence("git", ScriptedOut(root+"\n"+prefix+"\n")) // rev-parse --show-toplevel --show-prefix
}

// A releasable that can't release is refused on the preflight node in the resolver's words,
// before the config, the branch or any other git read.
func TestRelease_ARefusedReleasable_FailsPreflightAfterTheTwoReads(t *testing.T) {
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
			name:    "the root of a repo with releasables",
			files:   map[string]string{"apps/v1": "", "pipeline": ""},
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			want:    "the repo root doesn't release on its own here: its releasables are apps/v1, pipeline; run mint in one of them, or pass --releasable",
		},
		{
			name:    "a releasable inside another",
			files:   map[string]string{"apps/v1": "", "apps/v1/inner": ""},
			prefix:  "apps/v1/inner/",
			tracked: []string{"apps/v1/.mint.toml", "apps/v1/inner/.mint.toml"},
			want:    "releasable apps/v1/inner sits inside releasable apps/v1: a releasable can't hold another",
		},
		{
			name:    "a tag prefix another releasable shares",
			files:   map[string]string{"apps/v1": appPrefix, "apps/v2": appPrefix},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "apps/v2/.mint.toml"},
			want:    `releasables apps/v1 and apps/v2 share the tag prefix "app-v": give one its own [release].tag_prefix`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := releasableRepo(t, tc.files)
			f := runner.NewFakeRunner()
			seedReleasableReads(f, root, tc.prefix, tc.tracked...)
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
				t.Error("a refused releasable drew the run's header")
			}
		})
	}
}

func sameFailureLine(a, b presenter.StageFailure) bool {
	return a.Name == b.Name && a.Key == b.Key && a.Message == b.Message
}

// A run inside a releasable reads the releasable's own .mint.toml: its default tag
// prefix, the folder plus /v, picks the releasable's tags out of the repo's listing.
func TestRelease_InsideAReleasable_ItsDefaultTagPrefixPicksItsTags(t *testing.T) {
	t.Parallel()

	root := releasableRepo(t, map[string]string{"apps/v1": "", "apps/v2": ""})
	f := runner.NewFakeRunner()
	seedReleasableReads(f, root, "apps/v1/", "apps/v1/.mint.toml", "apps/v2/.mint.toml")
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
		t.Errorf("run started at versions %q, want [0.3.5], the releasable's next", started)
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

// releasableCommitConfig is a releasable's .mint.toml with a [commit] table, which only
// the root's file may hold.
const releasableCommitConfig = "[commit]\nai_command = \"claude -p\"\n"

// A [commit] table in a releasable's .mint.toml fails the run as config, naming the
// releasable's file, before any read past releasable resolution.
func TestRelease_InsideAReleasable_ACommitTableFailsAsConfig(t *testing.T) {
	t.Parallel()

	root := releasableRepo(t, map[string]string{"apps/v1": releasableCommitConfig})
	f := runner.NewFakeRunner()
	seedReleasableReads(f, root, "apps/v1/", "apps/v1/.mint.toml")
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), patchOptions())
	assertAbortNonZero(t, err)

	want := []presenter.StageFailure{{
		Name:    "config",
		Key:     "config",
		Message: "invalid apps/v1/.mint.toml: [commit] is not valid in a releasable — commits cover the whole repo and read only the root's .mint.toml",
	}}
	if got := failedStages(rec); !slices.EqualFunc(got, want, sameFailureLine) {
		t.Errorf("failed stages = %+v, want %+v", got, want)
	}
	if got := commandLines(f.Invocations()); !slices.Equal(got, rootReadLines(root)) {
		t.Errorf("commands ran = %q, want only the root reads %q", got, rootReadLines(root))
	}
}

// A dry run inside a releasable clears the releasable's last preview once the releasable
// is located, before any later step can fail: one that fails as config leaves none, and
// so does a releasable its checks refuse.
func TestRelease_DryRunInsideAReleasable_ClearsThePreviewOnceTheReleasableIsLocated(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		files   map[string]string
		prefix  string
		tracked []string
	}{
		{
			name:    "a releasable that resolves, then fails as config",
			files:   map[string]string{"apps/v1": releasableCommitConfig},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml"},
		},
		{
			name:    "a releasable refused",
			files:   map[string]string{"apps/v1": "", "apps/v1/inner": ""},
			prefix:  "apps/v1/inner/",
			tracked: []string{"apps/v1/.mint.toml", "apps/v1/inner/.mint.toml"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := releasableRepo(t, tc.files)
			// The preview is the releasable's own.
			releasable := gitrepo.Releasable{Root: root, Dir: strings.TrimSuffix(tc.prefix, "/")}
			store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
			last := notescache.Preview{Body: "## the last preview\n", Kind: notes.KindNoAI, Version: "0.3.5"}
			if err := store.WritePreview(releasable, last, "", "", ""); err != nil {
				t.Fatalf("writing the last preview: %v", err)
			}
			f := runner.NewFakeRunner()
			seedReleasableReads(f, root, tc.prefix, tc.tracked...)
			rec := &presentertest.RecordingPresenter{}
			deps := newDeps(rec, f)
			deps.NoteCache = store
			opts := patchOptions()
			opts.DryRun = true

			if err := engine.Release(t.Context(), deps, opts); err == nil {
				t.Fatal("the dry run returned nil, want it to fail")
			}

			_, found, err := store.ReadPreview(releasable)
			if err != nil {
				t.Fatalf("reading the preview: %v", err)
			}
			if found {
				t.Errorf("the last preview was kept, want it cleared")
			}
		})
	}
}

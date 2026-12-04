package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mint/internal/notescache"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// TestRegenerate_AFailedReleasable_StopsOnStderrAfterTheTwoReads proves regenerate resolves
// the releasable it runs in and loads that releasable's config: a releasable that can't
// release, or whose .mint.toml holds a [commit] table, stops the run on stderr with exit
// 1, after releasable resolution's two reads and nothing else. NOT t.Parallel(): it swaps
// the process-global os.Stdout/os.Stderr.
func TestRegenerate_AFailedReleasable_StopsOnStderrAfterTheTwoReads(t *testing.T) {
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
		{
			name:    "a [commit] table in the releasable's config",
			files:   map[string]string{"apps/v1": "[commit]\nai_command = \"claude -p\"\n"},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml"},
			want:    "invalid apps/v1/.mint.toml: [commit] is not valid in a releasable — commits cover the whole repo and read only the root's .mint.toml",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := releasableRepo(t, tc.files)
			f := runner.NewFakeRunner()
			seedReleasableReads(f, root, tc.prefix, tc.tracked...)
			rec := &presentertest.RecordingPresenter{}
			req := parseRegenArgs(t, "1.4.0", "--source", "fresh", "--target", "release")
			_, stderr := captureStdStreams(t)

			if code := regenerate(t.Context(), rec, f, req, notescache.NewChunkNotes(t.TempDir())); code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}

			if got, want := stderr(), "mint: "+tc.want+"\n"; got != want {
				t.Errorf("stderr = %q, want %q", got, want)
			}
			want := [][]string{{"rev-parse", "--show-toplevel", "--show-prefix"}, releasablesRead(root)}
			if got := f.Invocations(); !slices.EqualFunc(got, want, func(inv runner.Invocation, args []string) bool {
				return inv.Name == "git" && slices.Equal(inv.Args, args)
			}) {
				t.Errorf("commands ran = %+v, want only git's root reads %q", got, want)
			}
			if len(rec.Events) != 0 {
				t.Errorf("events = %v, want none: the run never opened", rec.Kinds())
			}
		})
	}
}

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
		if err := os.WriteFile(filepath.Join(folder, ".mint.toml"), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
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
	f.SeedCall("git", releasablesRead(root), gitOut(listed.String()))
	f.SeedSequence("git", gitOut(root+"\n"+prefix+"\n")) // rev-parse --show-toplevel --show-prefix
}

// regenerate's <version> takes a lone leading v in a releasable below the root: v1.4.0
// regenerates the releasable's apps/v1/v1.4.0. NOT t.Parallel(): regenerate may write
// to the process-global os.Stderr.
func TestRegenerate_InAReleasable_TakesALoneV(t *testing.T) {
	root := releasableRepo(t, map[string]string{"apps/v1": ""})
	f := runner.NewFakeRunner()
	seedReleasableReads(f, root, "apps/v1/", "apps/v1/.mint.toml")
	f.SeedSequence("git",
		gitOut("origin/main\n"),                    // symbolic-ref --short refs/remotes/origin/HEAD
		gitOut("apps/v1/v1.3.0\napps/v1/v1.4.0\n"), // tag --list
		runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("no origin remote")}, // remote get-url origin
	)
	rec := &presentertest.RecordingPresenter{}
	_, stderr := captureStdStreams(t)

	regenerate(t.Context(), rec, f, parseRegenArgs(t, "v1.4.0", "--source", "release", "--target", "release", "-y"), notescache.NewChunkNotes(t.TempDir()))

	at := slices.IndexFunc(rec.Events, func(ev presentertest.Event) bool {
		return ev.Kind == presentertest.KindRunStarted && ev.RunStarted.Tag != ""
	})
	if at < 0 {
		t.Fatalf("kinds = %v, stderr = %q, want the run set out for its tag", rec.Kinds(), stderr())
	}
	if got := rec.Events[at].RunStarted.Tag; got != "apps/v1/v1.4.0" {
		t.Errorf("RunStarted Tag = %q, want apps/v1/v1.4.0", got)
	}
}

// A repo released whole takes no lone v under a prefix that is more than that v:
// regenerate v1.2.3 under tag_prefix release-v is refused, as it always was. NOT
// t.Parallel(): it swaps the process-global os.Stdout/os.Stderr.
func TestRegenerate_AtTheRoot_RefusesALoneVUnderALongerPrefix(t *testing.T) {
	root := releasableRepo(t, map[string]string{".": "[release]\ntag_prefix = \"release-v\"\n"})
	f := runner.NewFakeRunner()
	seedReleasableReads(f, root, "")
	f.SeedSequence("git",
		gitOut("origin/main\n"),    // symbolic-ref --short refs/remotes/origin/HEAD
		gitOut("release-v1.2.3\n"), // tag --list
	)
	_, stderr := captureStdStreams(t)

	if code := regenerate(t.Context(), &presentertest.RecordingPresenter{}, f, parseRegenArgs(t, "v1.2.3", "--target", "release"), notescache.NewChunkNotes(t.TempDir())); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if got, want := stderr(), "mint: invalid version \"v1.2.3\""; !strings.HasPrefix(got, want) {
		t.Errorf("stderr = %q, want it to start %q", got, want)
	}
}

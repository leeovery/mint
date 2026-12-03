package engine_test

// This file pins --releasable on a release: the releasable resolves from the folder it
// names, read from the directory mint was run from, while a relative --notes-file still
// reads from that directory, never the releasable's; and a releasable's run names its
// project and folder after the releasable.

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/gitrepo"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// rootNotes and releasableNotes are the two NOTES.md files of a run given --releasable
// apps/v1 and --notes-file NOTES.md from the root: the root's is the one it must ship.
const (
	rootNotes       = "## Notes from where mint ran\n"
	releasableNotes = "## Notes beside the releasable, never read\n"
)

// releasableFlagReads are releasable resolution's reads for a run from root given
// --releasable apps/v1: the root and prefix of the folder it names, the root of the
// directory mint runs in, then the repo's tracked .mint.toml files.
func releasableFlagReads(root string) []string {
	return []string{
		"git -C " + filepath.Join(root, "apps", "v1") + " rev-parse --show-toplevel --show-prefix",
		"git rev-parse --show-toplevel",
		"git " + strings.Join(releasablesRead(root), " "),
	}
}

// releaseWithReleasableFlag releases the releasable apps/v1 from r.root, given
// --releasable apps/v1 and --notes-file NOTES.md, both relative, under a home that holds
// the repo, drawing on p and scripting steps after releasable resolution.
func (r releasableRelease) releaseWithReleasableFlag(t *testing.T, p presenter.Presenter, steps []gitStep) (*runner.FakeRunner, error) {
	t.Helper()
	f := runner.NewFakeRunner()
	f.SeedCall("git", []string{"-C", filepath.Join(r.root, "apps", "v1"), "rev-parse", "--show-toplevel", "--show-prefix"}, ScriptedOut(r.root+"\napps/v1/\n"))
	f.SeedCall("git", []string{"rev-parse", "--show-toplevel"}, ScriptedOut(r.root+"\n"))
	f.SeedCall("git", releasablesRead(r.root), ScriptedOut("apps/v1/.mint.toml\x00pipeline/.mint.toml\x00"))
	f.SeedFallback("gh", runner.Result{}, nil)
	f.SeedSequence("git", scripted(steps)...)
	f.Seed("sh", runner.Result{}, nil)
	opts := inRepoNotesFileOptions(r.root, "NOTES.md")
	opts.NotesFileSet = true
	opts.Releasable = "apps/v1"
	opts.AutoStash = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deps := newDeps(&presentertest.RecordingPresenter{}, f)
	deps.Presenter = p
	deps.Runner = cancelAwareRunner{f}
	deps.Hooks = &hookRunner{FakeRunner: f, root: r.root, hook: r.hook, cancel: cancel}
	deps.Home = filepath.Dir(r.root)
	return f, engine.Release(ctx, deps, opts)
}

// A release from the root given --releasable apps/v1 releases that releasable, its tag
// and files the releasable's own; the relative --notes-file NOTES.md reads the root's
// NOTES.md, where mint ran, never the releasable's.
func TestRelease_ReleasableFlag_ReleasesTheReleasableItNamesWithNotesFromWhereMintRan(t *testing.T) {
	t.Parallel()

	r := newReleasableRelease(t, releasableHooksConfig, "NOTES.md")
	writeFile(t, r.root, "NOTES.md", rootNotes)
	writeFile(t, r.root, "apps/v1/NOTES.md", releasableNotes)
	steps := r.releasedSteps(otherReleasablesWork, otherReleasablesWork)

	var out bytes.Buffer
	f, err := r.releaseWithReleasableFlag(t, presenter.NewPlainPresenterWithInput(&out, &bytes.Buffer{}, strings.NewReader("y\ny\n")), steps)
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v\n%s", err, out.String())
	}

	got := pathspecStepLines(f)
	want := slices.Concat(releasableFlagReads(r.root), commandLinesOf(steps))
	if !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if tagged := stdinOf(t, f, "git", "tag", "-a", "--cleanup=verbatim", releasableTag, "-F", "-"); !strings.HasSuffix(tagged, "\n\n"+rootNotes) {
		t.Errorf("tag message = %q, want it to carry the root's NOTES.md %q", tagged, rootNotes)
	}
	assertPlainNamesTheReleasable(t, out.String(), filepath.Base(r.root)+"/apps/v1")
}

// assertPlainNamesTheReleasable fails unless plain's opening and closing lines name
// project.
func assertPlainNamesTheReleasable(t *testing.T, out, project string) {
	t.Helper()
	for _, line := range []string{
		"mint: releasing " + project + " v0.0.1\n",
		"done: " + project + " v0.0.1",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("plain printed\n%s\nwant a line %q", out, line)
		}
	}
}

// A releasable's run names its project after the repo and the releasable's folder, in its
// opening and its close, and its header the releasable's folder under home.
func TestRelease_ReleasableFlag_NamesTheReleasableInTheHeaderAndProject(t *testing.T) {
	t.Parallel()

	r := newReleasableRelease(t, releasableHooksConfig, "NOTES.md")
	writeFile(t, r.root, "NOTES.md", rootNotes)
	rec := &presentertest.RecordingPresenter{}
	if _, err := r.releaseWithReleasableFlag(t, rec, r.releasedSteps(otherReleasablesWork, otherReleasablesWork)); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	base := filepath.Base(r.root)
	for _, ev := range rec.Events {
		switch ev.Kind {
		case presentertest.KindRunStarted:
			if got, want := ev.RunStarted.Project, base+"/apps/v1"; got != want {
				t.Errorf("RunStarted Project = %q, want %q", got, want)
			}
			if got, want := ev.RunStarted.Header.Where, "~/"+base+"/apps/v1"; got != want {
				t.Errorf("RunStarted Where = %q, want %q", got, want)
			}
			if got := ev.RunStarted.Tag; got != releasableTag {
				t.Errorf("RunStarted Tag = %q, want %q, the station the rail's end waits at", got, releasableTag)
			}
		case presentertest.KindRunFinished:
			if got, want := ev.RunFinished.Project, base+"/apps/v1"; got != want {
				t.Errorf("RunFinished Project = %q, want %q", got, want)
			}
		}
	}
}

// ProjectName is the repo's base name for a repo released whole, as it has always
// been, and the repo's base name then the releasable's folder for a releasable.
func TestProjectName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		releasable gitrepo.Releasable
		want       string
	}{
		{gitrepo.Releasable{Root: "/Users/dev/Code/ferry"}, "ferry"},
		{gitrepo.Releasable{Root: "/Users/dev/Code/ferry", Dir: "apps/v1"}, "ferry/apps/v1"},
	} {
		if got := engine.ProjectName(tc.releasable); got != tc.want {
			t.Errorf("ProjectName(%+v) = %q, want %q", tc.releasable, got, tc.want)
		}
	}
}

// A --releasable folder git refuses to read for a reason of its own, such as dubious
// ownership, fails naming the folder, with git's stderr verbatim in the failure's
// output, never claiming the folder lies in no repository.
func TestRelease_ReleasableFlagGitRefuses_CarriesGitsStderrInTheOutput(t *testing.T) {
	t.Parallel()

	start := t.TempDir()
	stderr := "fatal: detected dubious ownership in repository at '" + start + "'\n"
	f := runner.NewFakeRunner()
	f.SeedCall("git", []string{"-C", start, "rev-parse", "--show-toplevel", "--show-prefix"}, runner.ScriptedCall{
		Result: runner.Result{ExitCode: 128, Stderr: stderr},
		Err:    errors.New("exit status 128"),
	})
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), engine.ReleaseOptions{Releasable: start}); err == nil {
		t.Fatal("Release returned nil error, want the refusal")
	}

	at := slices.IndexFunc(rec.Events, func(ev presentertest.Event) bool { return ev.Kind == presentertest.KindStageFailed })
	if at < 0 {
		t.Fatalf("kinds = %v, want the stage failed", rec.Kinds())
	}
	failed := rec.Events[at].StageFailed
	if want := "git refused to read --releasable " + start; failed.Message != want {
		t.Errorf("Message = %q, want %q", failed.Message, want)
	}
	if failed.Output != stderr {
		t.Errorf("Output = %q, want git's stderr %q verbatim", failed.Output, stderr)
	}
}

package engine_test

// This file pins --part on a release: the part resolves from the folder it names, read
// from the directory mint was run from, while a relative --notes-file still reads from
// that directory, never the part's; and a part's run names its project and folder
// after the part.

import (
	"bytes"
	"context"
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

// rootNotes and partNotes are the two NOTES.md files of a run given --part apps/v1 and
// --notes-file NOTES.md from the root: the root's is the one it must ship.
const (
	rootNotes = "## Notes from where mint ran\n"
	partNotes = "## Notes beside the part, never read\n"
)

// partFlagReads are part resolution's reads for a run from root given --part apps/v1:
// the root and prefix of the folder it names, the root of the directory mint runs in,
// then the repo's tracked .mint.toml files.
func partFlagReads(root string) []string {
	return []string{
		"git -C " + filepath.Join(root, "apps", "v1") + " rev-parse --show-toplevel --show-prefix",
		"git rev-parse --show-toplevel",
		"git " + strings.Join(partsRead(root), " "),
	}
}

// releaseWithPartFlag releases the part apps/v1 from r.root, given --part apps/v1 and
// --notes-file NOTES.md, both relative, under a home that holds the repo, drawing on p
// and scripting steps after part resolution.
func (r partRelease) releaseWithPartFlag(t *testing.T, p presenter.Presenter, steps []gitStep) (*runner.FakeRunner, error) {
	t.Helper()
	f := runner.NewFakeRunner()
	f.SeedCall("git", []string{"-C", filepath.Join(r.root, "apps", "v1"), "rev-parse", "--show-toplevel", "--show-prefix"}, ScriptedOut(r.root+"\napps/v1/\n"))
	f.SeedCall("git", []string{"rev-parse", "--show-toplevel"}, ScriptedOut(r.root+"\n"))
	f.SeedCall("git", partsRead(r.root), ScriptedOut("apps/v1/.mint.toml\x00pipeline/.mint.toml\x00"))
	f.SeedFallback("gh", runner.Result{}, nil)
	f.SeedSequence("git", scripted(steps)...)
	f.Seed("sh", runner.Result{}, nil)
	opts := inRepoNotesFileOptions(r.root, "NOTES.md")
	opts.NotesFileSet = true
	opts.Part = "apps/v1"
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

// A release from the root given --part apps/v1 releases that part, its tag and files
// the part's own; the relative --notes-file NOTES.md reads the root's NOTES.md, where
// mint ran, never the part's.
func TestRelease_PartFlag_ReleasesThePartItNamesWithNotesFromWhereMintRan(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "NOTES.md")
	writeFile(t, r.root, "NOTES.md", rootNotes)
	writeFile(t, r.root, "apps/v1/NOTES.md", partNotes)
	steps := r.releasedSteps(otherPartsWork, otherPartsWork)

	var out bytes.Buffer
	f, err := r.releaseWithPartFlag(t, presenter.NewPlainPresenterWithInput(&out, &bytes.Buffer{}, strings.NewReader("y\ny\n")), steps)
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v\n%s", err, out.String())
	}

	got := pathspecStepLines(f)
	want := slices.Concat(partFlagReads(r.root), commandLinesOf(steps))
	if !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if tagged := stdinOf(t, f, "git", "tag", "-a", "--cleanup=verbatim", partTag, "-F", "-"); !strings.HasSuffix(tagged, "\n\n"+rootNotes) {
		t.Errorf("tag message = %q, want it to carry the root's NOTES.md %q", tagged, rootNotes)
	}
	assertPlainNamesThePart(t, out.String(), filepath.Base(r.root)+"/apps/v1")
}

// assertPlainNamesThePart fails unless plain's opening and closing lines name project.
func assertPlainNamesThePart(t *testing.T, out, project string) {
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

// A part's run names its project after the repo and the part's folder, in its opening
// and its close, and its header the part's folder under home.
func TestRelease_PartFlag_NamesThePartInTheHeaderAndProject(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "NOTES.md")
	writeFile(t, r.root, "NOTES.md", rootNotes)
	rec := &presentertest.RecordingPresenter{}
	if _, err := r.releaseWithPartFlag(t, rec, r.releasedSteps(otherPartsWork, otherPartsWork)); err != nil {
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
			if got := ev.RunStarted.Tag; got != partTag {
				t.Errorf("RunStarted Tag = %q, want %q, the station the rail's end waits at", got, partTag)
			}
		case presentertest.KindRunFinished:
			if got, want := ev.RunFinished.Project, base+"/apps/v1"; got != want {
				t.Errorf("RunFinished Project = %q, want %q", got, want)
			}
		}
	}
}

// ProjectName is the repo's base name for a repo released whole, as it has always
// been, and the repo's base name then the part's folder for a part.
func TestProjectName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		part gitrepo.Part
		want string
	}{
		{gitrepo.Part{Root: "/Users/dev/Code/ferry"}, "ferry"},
		{gitrepo.Part{Root: "/Users/dev/Code/ferry", Dir: "apps/v1"}, "ferry/apps/v1"},
	} {
		if got := engine.ProjectName(tc.part); got != tc.want {
			t.Errorf("ProjectName(%+v) = %q, want %q", tc.part, got, tc.want)
		}
	}
}

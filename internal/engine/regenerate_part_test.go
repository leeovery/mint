package engine_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"mint/internal/engine"
	"mint/internal/gitrepo"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

// A fresh regenerate of a part reads the part's folder over the version's range, so
// a version whose tag holds no such folder, one cut before the part moved into it, is
// refused rather than given the empty-diff floor: a single version on its notes stage
// as its other source failures are, and --all up front, naming every such version,
// before any is written. A first release reads no range, and is never refused.

const partRegenRoot = "/repo"

var partRegen = gitrepo.Part{Root: partRegenRoot, Dir: "apps/v1"}

// catFileArgs is the read that tells whether the part's folder is a folder at tag.
func catFileArgs(tag string) []string {
	return []string{"cat-file", "-t", tag + ":apps/v1"}
}

// missingAt scripts f's read of the part's folder at each of tags as git answers a
// path the tag's tree lacks.
func missingAt(f *runner.FakeRunner, tags ...string) {
	for _, tag := range tags {
		f.SeedCall("git", catFileArgs(tag), runner.ScriptedCall{
			Result: runner.Result{ExitCode: 128, Stderr: "fatal: path 'apps/v1' does not exist in '" + tag + "'\n"},
			Err:    errors.New("exit status 128"),
		})
	}
}

// presentAt scripts f's read of the part's folder at each of tags as a folder.
func presentAt(f *runner.FakeRunner, tags ...string) {
	for _, tag := range tags {
		f.SeedCall("git", catFileArgs(tag), ScriptedOut("tree\n"))
	}
}

func TestRegenerateFreshBodyForPart_RefusesAVersionWhoseTagHoldsNoPartFolder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		seed func(f *runner.FakeRunner, tag string)
	}{
		{name: "no path at the tag", seed: func(f *runner.FakeRunner, tag string) { missingAt(f, tag) }},
		{name: "a file at the folder's path", seed: func(f *runner.FakeRunner, tag string) {
			f.SeedCall("git", catFileArgs(tag), ScriptedOut("blob\n"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := runner.NewFakeRunner()
			tt.seed(f, "apps/v1/v0.3.1")
			tr := &freshTransport{body: "## notes\n"}
			res := version.Resolution{Tag: "apps/v1/v0.3.1", PreviousTag: "apps/v1/v0.3.0"}

			body, err := engine.RegenerateFreshBodyForPart(t.Context(), f, tr, partRegen, freshCfg(), res, engine.NotesSinks{})

			want := "apps/v1 didn't exist at apps/v1/v0.3.1, so a fresh diff can't read that release: use the tag or release source"
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if body != "" {
				t.Errorf("body = %q, want none: never the empty-diff floor", body)
			}
			if tr.calls() != 0 {
				t.Errorf("notes calls = %d, want none", tr.calls())
			}
			invs := f.Invocations()
			if len(invs) != 1 || !slices.Equal(invs[0].Args, catFileArgs(res.Tag)) || invs[0].Dir != partRegenRoot {
				t.Errorf("git calls = %v, want only the folder read at the repo root: no range is read", invs)
			}
		})
	}
}

func TestRegenerateFreshBodyForPart_ReadsAVersionWhoseTagHoldsThePartFolder(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	presentAt(f, "apps/v1/v0.3.4")
	f.SeedSequence("git",
		ScriptedOut(""),
		ScriptedOut("diff --git a/apps/v1/a.go b/apps/v1/a.go\n@@ -0,0 +1 @@\n+package a\n"),
		ScriptedOut(""),
		ScriptedOut("A\tapps/v1/a.go\n"),
		ScriptedOut("1\t0\tapps/v1/a.go\n"),
	)
	tr := &freshTransport{body: "## notes\n"}
	res := version.Resolution{Tag: "apps/v1/v0.3.4", PreviousTag: "v0.3.3"}

	body, err := engine.RegenerateFreshBodyForPart(t.Context(), f, tr, partRegen, freshCfg(), res, engine.NotesSinks{})
	if err != nil {
		t.Fatalf("RegenerateFreshBodyForPart returned unexpected error: %v", err)
	}
	if body != "## notes\n" {
		t.Errorf("body = %q, want the AI's notes", body)
	}
	if got := f.Invocations()[0].Args; !slices.Equal(got, catFileArgs(res.Tag)) {
		t.Errorf("first git call = %q, want the folder read ahead of the range", got)
	}
}

func TestRegenerateFreshBodyForPart_AFirstReleaseReadsNoFolder(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	body, err := engine.RegenerateFreshBodyForPart(t.Context(), f, &freshTransport{}, partRegen, freshCfg(), version.Resolution{Tag: "apps/v1/v0.1.0", FirstRelease: true}, engine.NotesSinks{})
	if err != nil {
		t.Fatalf("RegenerateFreshBodyForPart returned unexpected error: %v", err)
	}
	if body != "Initial release." {
		t.Errorf("body = %q, want the first-release body", body)
	}
	if len(f.Invocations()) != 0 {
		t.Errorf("git calls = %v, want none", f.Invocations())
	}
}

func TestRegenerateFreshBodyForPart_ACancelledFolderReadIsTheCancel(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	f.SeedCall("git", catFileArgs("apps/v1/v0.3.1"), runner.ScriptedCall{Err: context.Canceled})
	res := version.Resolution{Tag: "apps/v1/v0.3.1", PreviousTag: "apps/v1/v0.3.0"}

	_, err := engine.RegenerateFreshBodyForPart(t.Context(), f, &freshTransport{}, partRegen, freshCfg(), res, engine.NotesSinks{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the cancel, not a refusal", err)
	}
}

func TestRegenerateRun_FreshInAPart_RefusesAMissingFolderOnTheNotesStageWritingNothing(t *testing.T) {
	t.Parallel()

	// Attended, so a notes failure would be offered the floor: the refusal is not one.
	run := newRegenChunkNotes(t)
	run.deps.StdinInteractive = true
	missingAt(run.deps.Runner.(*runner.FakeRunner), "apps/v1/v0.3.1")
	tr := &freshTransport{body: "## notes\n"}
	res := version.Resolution{Tag: "apps/v1/v0.3.1", PreviousTag: "apps/v1/v0.3.0"}
	req := runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))
	req.Tag = res.Tag
	req.DiffRange = res.DiffRange()
	req.Part = partRegen
	req.ProduceBody = func(ctx context.Context, _ engine.RegenerateSource, sinks engine.NotesSinks) (string, error) {
		return engine.RegenerateFreshBodyForPart(ctx, run.deps.Runner, tr, partRegen, freshCfg(), res, sinks)
	}

	err := engine.RegenerateRun(t.Context(), run.deps, run.pub, run.root, req)

	assertExitsOne(t, err)
	sf := onlyStageFailureEvent(t, run.rec)
	want := "apps/v1 didn't exist at apps/v1/v0.3.1, so a fresh diff can't read that release: use the tag or release source"
	if sf.Name != "notes" || sf.Message != want {
		t.Errorf("StageFailure = %q %q, want notes %q", sf.Name, sf.Message, want)
	}
	if gates := floorGates(run.rec); len(gates) != 0 {
		t.Errorf("floor gates = %d, want none: the commit subjects would read the same range", len(gates))
	}
	if tr.calls() != 0 {
		t.Errorf("notes calls = %d, want none", tr.calls())
	}
	assertNothingWritten(t, run)
}

func TestRegenerateRun_NotesFloorInAPart_ListsThePartsCommitSubjects(t *testing.T) {
	t.Parallel()

	run := newAttendedRegenFloor(t, &fakeEditor{})
	run.seedSubjects()
	run.rec.PromptResult = answerFloor(presenter.ChoiceCommitSubjects)
	req := runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))
	req.Tag = regenFloorTag
	req.DiffRange = regenFloorRange
	req.Part = partRegen
	req.ProduceBody = func(ctx context.Context, _ engine.RegenerateSource, sinks engine.NotesSinks) (string, error) {
		return singlePassFailsUnder("")(ctx, version.Resolution{Tag: regenFloorTag, PreviousTag: "v1.1.0"}, sinks)
	}

	if err := engine.RegenerateRun(t.Context(), run.deps, run.pub, run.root, req); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	f := run.deps.Runner.(*runner.FakeRunner)
	read := slices.ContainsFunc(f.Invocations(), func(inv runner.Invocation) bool {
		return slices.Equal(inv.Args, []string{"log", "--format=%s", regenFloorRange, "--", ":(top,literal)apps/v1"}) && inv.Dir == partRegenRoot
	})
	if !read {
		t.Errorf("no subjects read of the part's commits at the repo root; got %v", commandLines(f.Invocations()))
	}
	assertOnlyBodyWritten(t, run, regenFloorSubjects)
}

func TestRegenerateAll_FreshInAPart_RefusesTheRunNamingEveryVersionTheFolderMissed(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	missingAt(f, "apps/v1/v0.2.0", "apps/v1/v0.3.0")
	presentAt(f, "apps/v1/v0.3.4")
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil)
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{}
	req := batchReq(engine.RegenerateSourceFresh, []version.Resolution{
		{Tag: "apps/v1/v0.1.0", FirstRelease: true},
		{Tag: "apps/v1/v0.2.0", PreviousTag: "apps/v1/v0.1.0"},
		{Tag: "apps/v1/v0.3.0", PreviousTag: "apps/v1/v0.2.0"},
		{Tag: "apps/v1/v0.3.4", PreviousTag: "apps/v1/v0.3.0"},
	}, true)
	req.Part = partRegen
	req.Target = engine.RegenerateTargetBoth
	produced := 0
	req.ProduceBody = func(context.Context, engine.RegenerateSource, version.Resolution, string, engine.NotesSinks) (string, error) {
		produced++
		return "## notes\n", nil
	}

	err := engine.RegenerateAllValidated(t.Context(), batchDeps(rec, f), pub, partRegenRoot, req, true)

	assertExitsOne(t, err)
	sf := onlyStageFailureEvent(t, rec)
	want := "apps/v1 didn't exist at apps/v1/v0.2.0, apps/v1/v0.3.0, so a fresh diff can't read those releases: use the tag or release source"
	if sf.Name != "notes" || sf.Message != want {
		t.Errorf("StageFailure = %q %q, want notes %q", sf.Name, sf.Message, want)
	}
	if produced != 0 || len(pub.dispatched) != 0 {
		t.Errorf("bodies produced, releases written = %d, %d, want none of either", produced, len(pub.dispatched))
	}
	var reads [][]string
	for _, inv := range f.Invocations() {
		reads = append(reads, inv.Args)
	}
	wantReads := [][]string{catFileArgs("apps/v1/v0.2.0"), catFileArgs("apps/v1/v0.3.0"), catFileArgs("apps/v1/v0.3.4")}
	if !slices.EqualFunc(reads, wantReads, slices.Equal) {
		t.Errorf("calls = %q, want only each version's folder read, the first release's skipped, ahead of any preflight", reads)
	}
}

func TestRegenerateAll_TagSourceInAPart_ReadsNoFolder(t *testing.T) {
	t.Parallel()

	// The tag and release sources read no range, so no folder is checked.
	f := runner.NewFakeRunner()
	seedReuseGit(f)
	f.Seed("gh", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists("apps/v1/v0.2.0", true, nil)
	req := reuseBatchReq([]version.Resolution{{Tag: "apps/v1/v0.2.0", PreviousTag: "apps/v1/v0.1.0"}}, true)
	req.Part = partRegen
	req.Target = engine.RegenerateTargetRelease

	if err := engine.RegenerateAllValidated(t.Context(), batchDeps(&presentertest.RecordingPresenter{}, f), pub, partRegenRoot, req, true); err != nil {
		t.Fatalf("RegenerateAllValidated returned unexpected error: %v", err)
	}
	if slices.ContainsFunc(f.Invocations(), func(inv runner.Invocation) bool { return slices.Contains(inv.Args, "cat-file") }) {
		t.Errorf("a folder read among %v, want none for the tag source", f.Invocations())
	}
}

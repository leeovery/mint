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

// A fresh regenerate of a releasable reads the releasable's folder over the version's
// range, so a version whose tag holds no such folder, one cut before the releasable moved
// into it, is refused rather than given the empty-diff floor: a single version on its
// notes stage as its other source failures are, and --all up front, naming every such
// version, before any is written. The run checks each version once, before producing its
// body; a first release reads no range and is never checked. Only a path the tag's tree
// lacks reads as missing: a folder read git fails is an error, and a cancelled one the
// cancel.

const releasableRegenRoot = "/repo"

var releasableRegen = gitrepo.Releasable{Root: releasableRegenRoot, Dir: "apps/v1"}

// lsTreeArgs is the read of whether the releasable's folder is a folder at tag.
func lsTreeArgs(tag string) []string {
	return []string{"ls-tree", "-z", tag, "--", "apps/v1"}
}

// The entries ls-tree lists for the releasable's folder at a tag: none where the tag's tree
// lacks the path.
const (
	folderEntry = "040000 tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\tapps/v1\x00"
	fileEntry   = "100644 blob e69de29bb2d1d6434b8b29ae775ad8c2e48c5391\tapps/v1\x00"
)

// folderAt scripts f's read of the releasable's folder at each of tags as listing entry.
func folderAt(f *runner.FakeRunner, entry string, tags ...string) {
	for _, tag := range tags {
		f.SeedCall("git", lsTreeArgs(tag), ScriptedOut(entry))
	}
}

// folderReads is every read of the releasable's folder f ran, each at the repo root.
func folderReads(t *testing.T, f *runner.FakeRunner) [][]string {
	t.Helper()
	var reads [][]string
	for _, inv := range f.Invocations() {
		if len(inv.Args) > 0 && inv.Args[0] == "ls-tree" {
			if inv.Dir != releasableRegenRoot {
				t.Errorf("folder read %q ran in %q, want the repo root", inv.Args, inv.Dir)
			}
			reads = append(reads, inv.Args)
		}
	}
	return reads
}

// releasableRun is a single fresh regenerate of tag in the releasable, over its range from
// previous ("" for a first release), producing its body by counting the calls.
type releasableRun struct {
	*regenChunkNotes
	req      engine.RegenerateRunRequest
	produced int
}

func newReleasableRun(t *testing.T, tag, previous string) *releasableRun {
	t.Helper()
	run := &releasableRun{regenChunkNotes: newRegenChunkNotes(t)}
	run.req = runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))
	run.req.Tag = tag
	run.req.DiffRange = version.Resolution{Tag: tag, PreviousTag: previous, FirstRelease: previous == ""}.DiffRange()
	run.req.Releasable = releasableRegen
	run.req.ProduceBody = func(context.Context, engine.RegenerateSource, engine.NotesSinks) (string, error) {
		run.produced++
		return regenRunFreshBody, nil
	}
	return run
}

func (run *releasableRun) git() *runner.FakeRunner { return run.deps.Runner.(*runner.FakeRunner) }

func (run *releasableRun) regenerate(t *testing.T) error {
	t.Helper()
	return engine.RegenerateRun(t.Context(), run.deps, run.pub, run.req)
}

func TestRegenerateRun_FreshInAReleasable_RefusesAVersionWhoseTagHoldsNoReleasableFolder(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		entry string
	}{
		{name: "no path at the tag", entry: ""},
		{name: "a file at the folder's path", entry: fileEntry},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attended, so a notes failure would be offered the floor: the refusal is not
			// one, as the commit subjects would read the same range.
			run := newReleasableRun(t, "apps/v1/v0.3.1", "apps/v1/v0.3.0")
			run.deps.StdinInteractive = true
			folderAt(run.git(), tt.entry, "apps/v1/v0.3.1")

			assertExitsOne(t, run.regenerate(t))

			sf := onlyStageFailureEvent(t, run.rec)
			want := "apps/v1 didn't exist at apps/v1/v0.3.1, so a fresh diff can't read that release: use the tag or release source"
			if sf.Name != "notes" || sf.Message != want {
				t.Errorf("StageFailure = %q %q, want notes %q", sf.Name, sf.Message, want)
			}
			if gates := floorGates(run.rec); len(gates) != 0 {
				t.Errorf("floor gates = %d, want none", len(gates))
			}
			if run.produced != 0 {
				t.Errorf("bodies produced = %d, want none", run.produced)
			}
			if got, want := folderReads(t, run.git()), [][]string{lsTreeArgs("apps/v1/v0.3.1")}; !slices.EqualFunc(got, want, slices.Equal) {
				t.Errorf("folder reads = %q, want %q", got, want)
			}
			assertNothingWritten(t, run.regenChunkNotes)
		})
	}
}

func TestRegenerateRun_FreshInAReleasable_ProducesAVersionWhoseTagHoldsTheReleasableFolder(t *testing.T) {
	t.Parallel()

	run := newReleasableRun(t, "apps/v1/v0.3.4", "v0.3.3")
	folderAt(run.git(), folderEntry, "apps/v1/v0.3.4")

	if err := run.regenerate(t); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}
	if run.produced != 1 {
		t.Errorf("bodies produced = %d, want 1", run.produced)
	}
	if got := len(folderReads(t, run.git())); got != 1 {
		t.Errorf("folder reads = %d, want 1", got)
	}
	assertOnlyBodyWritten(t, run.regenChunkNotes, regenRunFreshBody)
}

func TestRegenerateRun_FreshInAReleasable_AFolderReadGitFailsIsAnErrorNotARefusal(t *testing.T) {
	t.Parallel()

	const stderr = "fatal: Not a valid object name apps/v1/v0.3.1\n"
	run := newReleasableRun(t, "apps/v1/v0.3.1", "apps/v1/v0.3.0")
	run.git().SeedCall("git", lsTreeArgs("apps/v1/v0.3.1"), runner.ScriptedCall{
		Result: runner.Result{ExitCode: 128, Stderr: stderr},
		Err:    errors.New("exit status 128"),
	})

	assertExitsOne(t, run.regenerate(t))

	sf := onlyStageFailureEvent(t, run.rec)
	if want := "reading apps/v1 at apps/v1/v0.3.1: exit status 128"; sf.Name != "notes" || sf.Message != want || sf.Output != stderr {
		t.Errorf("StageFailure = %q %q with output %q, want notes %q with git's stderr", sf.Name, sf.Message, sf.Output, want)
	}
	if run.produced != 0 {
		t.Errorf("bodies produced = %d, want none", run.produced)
	}
	assertNothingWritten(t, run.regenChunkNotes)
}

func TestRegenerateRun_FreshInAReleasable_ACancelledFolderReadIsTheCancel(t *testing.T) {
	t.Parallel()

	// Attended, so a notes failure would be offered the floor: a cancel never is.
	run := newReleasableRun(t, "apps/v1/v0.3.1", "apps/v1/v0.3.0")
	run.deps.StdinInteractive = true
	run.git().SeedCall("git", lsTreeArgs("apps/v1/v0.3.1"), runner.ScriptedCall{Err: context.Canceled})

	err := run.regenerate(t)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the cancel", err)
	}
	if sf := onlyStageFailureEvent(t, run.rec); sf.Name != "notes" || !sf.Interrupted {
		t.Errorf("StageFailure = %q, Interrupted %v, want notes interrupted", sf.Name, sf.Interrupted)
	}
	if gates := floorGates(run.rec); len(gates) != 0 {
		t.Errorf("floor gates = %d, want none", len(gates))
	}
	if run.produced != 0 {
		t.Errorf("bodies produced = %d, want none", run.produced)
	}
	assertNothingWritten(t, run.regenChunkNotes)
}

func TestRegenerateRun_FreshInAReleasable_AFirstReleaseReadsNoFolder(t *testing.T) {
	t.Parallel()

	run := newReleasableRun(t, "apps/v1/v0.1.0", "")

	if err := run.regenerate(t); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}
	if reads := folderReads(t, run.git()); len(reads) != 0 {
		t.Errorf("folder reads = %q, want none", reads)
	}
	if run.produced != 1 {
		t.Errorf("bodies produced = %d, want 1", run.produced)
	}
}

func TestRegenerateFreshBody_InAReleasable_ReadsTheRangeWithoutCheckingTheFolder(t *testing.T) {
	t.Parallel()

	// The run checks the folder before producing the body; the producer, which --all
	// calls once per version after its one check up front, never checks again.
	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut(""), // the rename pass
		ScriptedOut("diff --git a/apps/v1/a.go b/apps/v1/a.go\n@@ -0,0 +1 @@\n+package a\n"),
		ScriptedOut(""), // the commit messages
		ScriptedOut("A\tapps/v1/a.go\n"),
		ScriptedOut("1\t0\tapps/v1/a.go\n"),
	)
	tr := &freshTransport{body: "## notes\n"}
	res := version.Resolution{Tag: "apps/v1/v0.3.4", PreviousTag: "v0.3.3"}

	body, err := engine.RegenerateFreshBody(t.Context(), f, tr, releasableRegen, freshCfg(), res, engine.NotesSinks{})
	if err != nil {
		t.Fatalf("RegenerateFreshBody returned unexpected error: %v", err)
	}
	if body != "## notes\n" {
		t.Errorf("body = %q, want the AI's notes", body)
	}
	if reads := folderReads(t, f); len(reads) != 0 {
		t.Errorf("folder reads = %q, want none", reads)
	}
	if got, want := f.Invocations()[0].Args, []string{"diff", "-M", "--name-status", "-z", res.DiffRange()}; !slices.Equal(got, want) {
		t.Errorf("first git call = %q, want the rename pass %q", got, want)
	}
}

func TestRegenerateRun_NotesFloorInAReleasable_ListsTheCommitsTheReleasablesNotesRead(t *testing.T) {
	t.Parallel()

	run := newAttendedRegenFloor(t, &fakeEditor{})
	f := run.deps.Runner.(*runner.FakeRunner)
	folderAt(f, folderEntry, regenFloorTag)
	f.SeedCall("git", []string{"diff", "-M", "--name-status", "-z", regenFloorRange}, ScriptedOut("R100\x00Ferry/a.go\x00apps/v1/a.go\x00"))
	run.seedSubjects()
	run.rec.PromptResult = answerFloor(presenter.ChoiceCommitSubjects)
	req := runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))
	req.Tag = regenFloorTag
	req.DiffRange = regenFloorRange
	req.Releasable = releasableRegen
	req.ProduceBody = func(ctx context.Context, _ engine.RegenerateSource, sinks engine.NotesSinks) (string, error) {
		return singlePassFailsUnder("")(ctx, version.Resolution{Tag: regenFloorTag, PreviousTag: "v1.1.0"}, sinks)
	}

	if err := engine.RegenerateRun(t.Context(), run.deps, run.pub, req); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	read := slices.ContainsFunc(f.Invocations(), func(inv runner.Invocation) bool {
		return slices.Equal(inv.Args, []string{"log", "--format=%s", regenFloorRange, "--", ":(top,literal)apps/v1", ":(top,literal)Ferry/a.go"}) && inv.Dir == releasableRegenRoot
	})
	if !read {
		t.Errorf("no subjects read of the releasable's commits, its followed rename's included, at the repo root; got %v", commandLines(f.Invocations()))
	}
	assertOnlyBodyWritten(t, run, regenFloorSubjects)
}

// releasableBatch is a fresh --all of the releasable's versions producing each body by
// counting the calls.
func releasableBatch(versions []version.Resolution, produced *int) engine.BatchRegenerateRequest {
	req := batchReq(engine.RegenerateSourceFresh, versions, true)
	req.Releasable = releasableRegen
	req.Target = engine.RegenerateTargetRelease
	req.ProduceBody = func(_ context.Context, _ engine.RegenerateSource, res version.Resolution, _ string, _ engine.NotesSinks) (string, error) {
		*produced++
		return "## " + res.Tag + "\n", nil
	}
	return req
}

var releasableVersions = []version.Resolution{
	{Tag: "apps/v1/v0.1.0", FirstRelease: true},
	{Tag: "apps/v1/v0.2.0", PreviousTag: "apps/v1/v0.1.0"},
	{Tag: "apps/v1/v0.3.0", PreviousTag: "apps/v1/v0.2.0"},
	{Tag: "apps/v1/v0.3.4", PreviousTag: "apps/v1/v0.3.0"},
}

func TestRegenerateAll_FreshInAReleasable_RefusesTheRunNamingEveryVersionTheFolderMissed(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	folderAt(f, "", "apps/v1/v0.2.0", "apps/v1/v0.3.0")
	folderAt(f, folderEntry, "apps/v1/v0.3.4")
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil)
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{}
	produced := 0

	err := engine.RegenerateAllValidated(t.Context(), batchDeps(rec, f), pub, releasableBatch(releasableVersions, &produced), true)

	assertExitsOne(t, err)
	sf := onlyStageFailureEvent(t, rec)
	want := "apps/v1 didn't exist at apps/v1/v0.2.0, apps/v1/v0.3.0, so a fresh diff can't read those releases: use the tag or release source"
	if sf.Name != "notes" || sf.Message != want {
		t.Errorf("StageFailure = %q %q, want notes %q", sf.Name, sf.Message, want)
	}
	if produced != 0 || len(pub.dispatched) != 0 {
		t.Errorf("bodies produced, releases written = %d, %d, want none of either", produced, len(pub.dispatched))
	}
	var calls [][]string
	for _, inv := range f.Invocations() {
		calls = append(calls, inv.Args)
	}
	wantCalls := [][]string{lsTreeArgs("apps/v1/v0.2.0"), lsTreeArgs("apps/v1/v0.3.0"), lsTreeArgs("apps/v1/v0.3.4")}
	if !slices.EqualFunc(calls, wantCalls, slices.Equal) {
		t.Errorf("calls = %q, want only each ranged version's folder read, ahead of any preflight", calls)
	}
}

func TestRegenerateAll_FreshInAReleasable_ACancelledFolderReadIsTheCancel(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	folderAt(f, folderEntry, "apps/v1/v0.2.0")
	f.SeedCall("git", lsTreeArgs("apps/v1/v0.3.0"), runner.ScriptedCall{Err: context.Canceled})
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil)
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{}
	produced := 0

	err := engine.RegenerateAllValidated(t.Context(), batchDeps(rec, f), pub, releasableBatch(releasableVersions, &produced), true)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the cancel", err)
	}
	if sf := onlyStageFailureEvent(t, rec); sf.Name != "notes" || !sf.Interrupted {
		t.Errorf("StageFailure = %q, Interrupted %v, want notes interrupted", sf.Name, sf.Interrupted)
	}
	if gates := floorGates(rec); len(gates) != 0 {
		t.Errorf("floor gates = %d, want none", len(gates))
	}
	if produced != 0 || len(pub.dispatched) != 0 {
		t.Errorf("bodies produced, releases written = %d, %d, want none of either", produced, len(pub.dispatched))
	}
}

func TestRegenerateAll_FreshInAReleasable_ChecksEachVersionOnceUpFront(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	folderAt(f, folderEntry, "apps/v1/v0.2.0", "apps/v1/v0.3.0", "apps/v1/v0.3.4")
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil)
	pub := newFakePublisher()
	for _, res := range releasableVersions {
		pub.seedExists(res.Tag, true, nil)
	}
	produced := 0

	if err := engine.RegenerateAllValidated(t.Context(), batchDeps(&presentertest.RecordingPresenter{}, f), pub, releasableBatch(releasableVersions, &produced), true); err != nil {
		t.Fatalf("RegenerateAllValidated returned unexpected error: %v", err)
	}
	want := [][]string{lsTreeArgs("apps/v1/v0.2.0"), lsTreeArgs("apps/v1/v0.3.0"), lsTreeArgs("apps/v1/v0.3.4")}
	if got := folderReads(t, f); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("folder reads = %q, want each ranged version's once", got)
	}
	if produced != len(releasableVersions) {
		t.Errorf("bodies produced = %d, want %d", produced, len(releasableVersions))
	}
}

func TestRegenerateAll_TagSourceInAReleasable_ReadsNoFolder(t *testing.T) {
	t.Parallel()

	// The tag and release sources read no range, so no folder is checked.
	f := runner.NewFakeRunner()
	seedReuseGit(f)
	f.Seed("gh", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists("apps/v1/v0.2.0", true, nil)
	req := reuseBatchReq([]version.Resolution{{Tag: "apps/v1/v0.2.0", PreviousTag: "apps/v1/v0.1.0"}}, true)
	req.Releasable = releasableRegen
	req.Target = engine.RegenerateTargetRelease

	if err := engine.RegenerateAllValidated(t.Context(), batchDeps(&presentertest.RecordingPresenter{}, f), pub, req, true); err != nil {
		t.Fatalf("RegenerateAllValidated returned unexpected error: %v", err)
	}
	if reads := folderReads(t, f); len(reads) != 0 {
		t.Errorf("folder reads = %q, want none for the tag source", reads)
	}
}

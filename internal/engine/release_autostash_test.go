package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

// This file pins task 4-4: the --autostash escape hatch. When set, mint stashes
// (`git stash push --include-untracked`) BEFORE the clean-tree gate so a dirty tree
// passes, then restores the WIP (`git stash pop`) after — on success AND on
// abort/failure. The load-bearing ordering: on abort mint FIRST runs the surgical
// unwind (back to the clean starting state), THEN pops the stash on top. A pop
// conflict leaves the stash intact and warns; the WIP is never discarded. With no
// WIP to stash the flag is a no-op. Without the flag a dirty tree still aborts at
// the gate. All stash/pop ops flow through the FakeRunner (via the 4-1 wrapper).

// stashSaved is a successful `git stash push` that ACTUALLY stashed WIP: exit 0 with
// git's "Saved working directory" stdout, so the spine records that a pop is owed.
func stashSaved() runner.ScriptedCall {
	return runner.ScriptedCall{
		Result: runner.Result{Stdout: "Saved working directory and index state WIP on main: abc1234 prior\n"},
	}
}

// stashNothing models `git stash push` with nothing to stash: exit 0 with git's
// "No local changes to save" stdout — the no-WIP no-op signal (nothing to pop later).
func stashNothing() runner.ScriptedCall {
	return runner.ScriptedCall{
		Result: runner.Result{Stdout: "No local changes to save\n"},
	}
}

// stashPopped is a clean `git stash pop`: exit 0; git drops the stash entry itself.
func stashPopped() runner.ScriptedCall {
	return runner.ScriptedCall{
		Result: runner.Result{Stdout: "Dropped refs/stash@{0}\n"},
	}
}

// stashPopConflict models a conflicting `git stash pop`: a non-zero exit with a
// conflict message — git leaves the stash entry intact, so mint must NOT drop it.
func stashPopConflict() runner.ScriptedCall {
	return runner.ScriptedCall{
		Result: runner.Result{ExitCode: 1, Stderr: "CONFLICT (content): Merge conflict in file.go\n"},
		Err:    errors.New("exit status 1"),
	}
}

// autostashOptions is patchOptions with --autostash set.
func autostashOptions() engine.ReleaseOptions {
	return engine.ReleaseOptions{Bump: version.BumpPatch, Now: fixedClock, AutoStash: true}
}

// dryRunAutostashOptions is patchOptions with BOTH --dry-run and --autostash set: the
// combo this task makes provably mutation-free (no real stash; clean-tree gate bypassed).
func dryRunAutostashOptions() engine.ReleaseOptions {
	return engine.ReleaseOptions{Bump: version.BumpPatch, Now: fixedClock, AutoStash: true, DryRun: true}
}

// dirtyStatus is git's porcelain output for a dirty tree — what the clean-tree gate
// observes when autostash has NOT (yet) cleaned the tree.
const dirtyStatus = " M file.go\n"

// TestRelease_Autostash_StashesBeforeGate_DirtyTreePasses proves --autostash runs
// `git stash push --include-untracked` BEFORE the clean-tree gate, so the gate (which
// reads a now-clean porcelain) passes and the run proceeds through to a successful
// release — and the stash is popped afterward to restore the WIP.
func TestRelease_Autostash_StashesBeforeGate_DirtyTreePasses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list (no tags)
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		stashSaved(),               // stash push --include-untracked (BEFORE the gate)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(""),            // status --porcelain (clean — WIP was stashed)
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1 (absent)
		ScriptedOut("0\t1"),        // rev-list left-right count (ahead only)
		ScriptedOut(""),            // ls-remote --tags (tag free remote)
		ScriptedOut(startingSHA),   // rev-parse HEAD (capture the clean start)
		unchangedFiles,             // the read of whether the user changed the files mint writes
		ScriptedOut(""),            // -C root add CHANGELOG.md
		headBeforeCommit,           // HEAD before the commit
		ScriptedOut(""),            // -C root commit -m
		headAfterCommit,            // HEAD after it
		committedPaths,             // the paths the commit changed
		ScriptedOut(""),            // tag -a v0.0.1 -F -
		ScriptedOut(""),            // push --atomic origin HEAD v0.0.1
		stashPopped(),              // stash pop (restore WIP after success)
	)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), autostashOptions())
	if err != nil {
		t.Fatalf("Release returned %v, want nil (dirty tree passes under --autostash)", err)
	}

	// The stash push ran with --include-untracked, BEFORE the clean-tree gate.
	if !invokedWith(f, "git", "stash", "push", "--include-untracked") {
		t.Errorf("--autostash did not run `git stash push --include-untracked`; got %v", commandLines(f.Invocations()))
	}
	pushAt := indexOfCmd(f, "git", "stash", "push", "--include-untracked")
	gateAt := indexOfCmd(f, "git", "status", "--porcelain")
	if pushAt == -1 || gateAt == -1 || pushAt > gateAt {
		t.Errorf("stash push (at %d) must precede the clean-tree gate (at %d)", pushAt, gateAt)
	}
	// The run finished successfully — the dirty tree passed the gate.
	fin, _ := rec.At(len(rec.Events) - 1)
	if fin.Kind != presentertest.KindRunFinished {
		t.Errorf("run did not finish; last event = %v", fin.Kind)
	}
}

// TestRelease_Autostash_PopsAfterSuccessfulRelease proves the stash is popped after a
// successful release, restoring the WIP — and the pop runs through the FakeRunner.
func TestRelease_Autostash_PopsAfterSuccessfulRelease(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedAutostashHappyGit(f, root, "main", "v0.0.1")
	f.SeedSequence("git", stashPopped()) // stash pop after success
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), autostashOptions())
	if err != nil {
		t.Fatalf("Release returned %v, want nil", err)
	}

	if !invokedWith(f, "git", "stash", "pop") {
		t.Errorf("--autostash did not pop the stash after a successful release; got %v", commandLines(f.Invocations()))
	}
	// The pop ran AFTER the push crossed the PONR.
	pushAt := indexOfCmd(f, "git", "push", "--atomic", "origin", "HEAD", "v0.0.1")
	popAt := indexOfCmd(f, "git", "stash", "pop")
	if pushAt == -1 || popAt == -1 || popAt < pushAt {
		t.Errorf("stash pop (at %d) must follow the successful push (at %d)", popAt, pushAt)
	}
}

// TestRelease_Autostash_AbortUnwindsBeforePop proves the load-bearing ordering: on a
// pre-PONR abort mint FIRST runs the surgical unwind (reset/tag-delete back to the
// clean start), THEN pops the stash on top. The reset must precede the pop — popping
// before the unwind would apply WIP against mint's release commits.
func TestRelease_Autostash_AbortUnwindsBeforePop(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedAutostashThroughTag(f, root, "main", "v0.0.1")
	f.SeedSequence("git",
		pushRejected(),  // push --atomic origin HEAD v0.0.1 (rejected → pre-PONR abort)
		ScriptedOut(""), // unwind: tag -d v0.0.1
		ScriptedOut(""), // unwind: status (nothing staged)
		ScriptedOut(""), // unwind: reset --keep startingSHA
		stashPopped(),   // stash pop on TOP of the clean state
	)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), autostashOptions())
	assertAbortNonZero(t, err)

	// The surgical unwind ran AND the stash was popped.
	resetAt := indexOfCmd(f, "git", "reset", "--keep", startingSHA)
	popAt := indexOfCmd(f, "git", "stash", "pop")
	if resetAt == -1 {
		t.Fatalf("abort did not run the surgical unwind reset; got %v", commandLines(f.Invocations()))
	}
	if popAt == -1 {
		t.Fatalf("abort did not pop the stash; got %v", commandLines(f.Invocations()))
	}
	// LOAD-BEARING: the unwind reset must precede the stash pop.
	if resetAt > popAt {
		t.Errorf("stash pop (at %d) ran BEFORE the unwind reset (at %d); the unwind MUST come first", popAt, resetAt)
	}
	// The tag-delete (also part of the unwind) likewise precedes the pop.
	if tagDelAt := indexOfCmd(f, "git", "tag", "-d", "v0.0.1"); tagDelAt == -1 || tagDelAt > popAt {
		t.Errorf("unwind tag-delete (at %d) must precede the stash pop (at %d)", tagDelAt, popAt)
	}
}

// TestRelease_Autostash_PopConflict_KeepsStashAndWarns proves a pop CONFLICT leaves
// the stash intact (NO `git stash drop`) and warns via the presenter — the WIP is
// never discarded.
func TestRelease_Autostash_PopConflict_KeepsStashAndWarns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedAutostashHappyGit(f, root, "main", "v0.0.1")
	f.SeedSequence("git", stashPopConflict()) // stash pop conflicts after success
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	// A clean release; only the restoring pop conflicts. The run still succeeds (the
	// tag is public) but warns that the WIP could not be restored cleanly.
	err := engine.Release(t.Context(), newDeps(rec, f), autostashOptions())
	if err != nil {
		t.Fatalf("Release returned %v, want nil (pop conflict is warn-only after a successful release)", err)
	}

	// NEVER drop the stash on a conflict — the WIP must be preserved.
	if invokedWith(f, "git", "stash", "drop") {
		t.Errorf("pop conflict ran `git stash drop`; the WIP must be preserved, never discarded")
	}
	// A warn was surfaced pointing the user at the preserved stash.
	if !popConflictWarnRecorded(rec) {
		t.Errorf("pop conflict did not warn that the WIP is preserved in git stash; warns = %v", warnMessages(rec))
	}
}

// TestRelease_Autostash_NoWIP_IsNoOp proves --autostash with nothing to stash is a
// no-op: the push reports "No local changes to save", so nothing was stashed and
// NOTHING is popped afterward.
func TestRelease_Autostash_NoWIP_IsNoOp(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		stashNothing(),             // stash push --include-untracked (NOTHING to stash)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(""),            // status --porcelain (already clean)
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1
		ScriptedOut("0\t1"),        // rev-list left-right count
		ScriptedOut(""),            // ls-remote --tags
		ScriptedOut(startingSHA),   // rev-parse HEAD (capture clean start)
		unchangedFiles,             // the read of whether the user changed the files mint writes
		ScriptedOut(""),            // -C root add CHANGELOG.md
		headBeforeCommit,           // HEAD before the commit
		ScriptedOut(""),            // -C root commit -m
		headAfterCommit,            // HEAD after it
		committedPaths,             // the paths the commit changed
		ScriptedOut(""),            // tag -a v0.0.1 -F -
		ScriptedOut(""),            // push --atomic origin HEAD v0.0.1
	)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), autostashOptions())
	if err != nil {
		t.Fatalf("Release returned %v, want nil", err)
	}

	// The push ran, but because nothing was stashed, NO pop is issued.
	if !invokedWith(f, "git", "stash", "push", "--include-untracked") {
		t.Errorf("--autostash did not run the stash push probe; got %v", commandLines(f.Invocations()))
	}
	if invokedWith(f, "git", "stash", "pop") {
		t.Errorf("--autostash popped though nothing was stashed (no-WIP no-op violated); got %v", commandLines(f.Invocations()))
	}
}

// TestRelease_NoAutostash_DirtyTreeStillAborts proves the Phase 1 behaviour is
// preserved: WITHOUT --autostash a dirty tree aborts at the clean-tree gate and NO
// stash is taken.
func TestRelease_NoAutostash_DirtyTreeStillAborts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(dirtyStatus),   // status --porcelain (DIRTY — gate fails)
	)
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), patchOptions())
	assertAbortNonZero(t, err)

	if !recorded(rec, presentertest.KindStageFailed) {
		t.Errorf("dirty tree without --autostash did not surface a StageFailed")
	}
	// No stash was taken — autostash is opt-in.
	if invokedWith(f, "git", "stash", "push", "--include-untracked") {
		t.Errorf("a stash was taken without --autostash; the escape hatch must be opt-in")
	}
	assertNoMutation(t, f)
}

// TestRelease_DryRunAutostash_DirtyTree_NoStashMutation_CompletesPreview proves the
// quick-fix: `--dry-run --autostash` against a DIRTY tree issues ZERO `git stash push`
// / `git stash pop` mutations (the real stash is skipped in dry-run) AND still completes
// the full preview — the clean-tree gate is bypassed for the DryRun && AutoStash combo,
// so the dirty tree does NOT abort. NO mutation tail (commit/tag/push/gh) is seeded and
// NO `status --porcelain` probe is seeded, so any attempt to stash or mutate would error
// the run; a clean RunFinished proves the dry run reached nothing mutating.
func TestRelease_DryRunAutostash_DirtyTree_NoStashMutation_CompletesPreview(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	// First-release dry-run read timeline with the clean-tree probe ABSENT (the gate is
	// bypassed for DryRun && AutoStash) and NO stash push: the tree is dirty, but neither
	// the stash nor the clean-tree gate runs. skipCleanTree=true omits the `status
	// --porcelain` slot from the shared helper; no mutation tail is seeded.
	seedDryRunFirstRelease(f, root, "main", "v0.0.1", true)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), dryRunAutostashOptions()); err != nil {
		t.Fatalf("dry-run --autostash Release returned %v, want nil (dirty tree previews mutation-free)", err)
	}

	// ZERO stash mutations: neither the push nor the pop ran.
	if invokedWith(f, "git", "stash", "push", "--include-untracked") {
		t.Errorf("dry-run --autostash ran `git stash push`; the real stash must be skipped in dry-run")
	}
	if invokedWith(f, "git", "stash", "pop") {
		t.Errorf("dry-run --autostash ran `git stash pop`; no stash was taken, so none must be popped")
	}
	// The clean-tree gate was bypassed — no `git status --porcelain` probe was issued.
	if invokedWith(f, "git", "status", "--porcelain") {
		t.Errorf("dry-run --autostash ran the clean-tree probe; the gate must be bypassed for the combo")
	}
	// No mutation reached the wrapper, and no gh command ran.
	assertNoMutation(t, f)
	for _, inv := range f.Invocations() {
		if inv.Name == "gh" {
			t.Errorf("dry-run --autostash issued a gh command: %q", commandLine(inv))
		}
	}
	// The preview completed: the run finished successfully (no clean-tree abort).
	fin, _ := rec.At(len(rec.Events) - 1)
	if fin.Kind != presentertest.KindRunFinished {
		t.Errorf("dry-run --autostash did not finish; last event = %v", fin.Kind)
	}
	// No StageFailed was surfaced (the dirty tree did not abort the preview).
	if recorded(rec, presentertest.KindStageFailed) {
		t.Errorf("dry-run --autostash surfaced a StageFailed; the dirty tree must not abort the preview")
	}
}

// TestRelease_Autostash_PopConflictAfterAbort_KeepsStashAndWarns proves the conflict
// rule holds on the ABORT path too: after the unwind, a conflicting pop leaves the
// stash intact (no drop) and warns — the WIP is never discarded even on failure.
func TestRelease_Autostash_PopConflictAfterAbort_KeepsStashAndWarns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedAutostashThroughTag(f, root, "main", "v0.0.1")
	f.SeedSequence("git",
		pushRejected(),     // push rejected → pre-PONR abort
		ScriptedOut(""),    // unwind: tag -d v0.0.1
		ScriptedOut(""),    // unwind: status (nothing staged)
		ScriptedOut(""),    // unwind: reset --keep startingSHA
		stashPopConflict(), // restoring pop conflicts on top of the clean state
	)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), autostashOptions())
	assertAbortNonZero(t, err)

	if invokedWith(f, "git", "stash", "drop") {
		t.Errorf("abort-path pop conflict ran `git stash drop`; the WIP must be preserved")
	}
	if !popConflictWarnRecorded(rec) {
		t.Errorf("abort-path pop conflict did not warn that the WIP is preserved; warns = %v", warnMessages(rec))
	}
	// The unwind still ran (reset + tag-delete) before the conflicting pop.
	if !invokedWith(f, "git", "reset", "--keep", startingSHA) {
		t.Errorf("abort path did not run the surgical unwind before the pop")
	}
}

// popConflictWarnRecorded reports whether any recorded Warn tells the user their WIP
// is preserved in git stash — the pop-conflict guidance.
func popConflictWarnRecorded(rec *presentertest.RecordingPresenter) bool {
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindWarn && strings.Contains(ev.Warn.Message, "git stash") {
			return true
		}
	}
	return false
}

// panickingHookRunner is the FakeRunner with a hook seam that panics: every `sh` run
// in a directory — how hooks run — panics instead of returning.
type panickingHookRunner struct {
	*runner.FakeRunner
}

func (r panickingHookRunner) RunInDir(ctx context.Context, dir string, env []string, name string, args ...string) (runner.Result, error) {
	if name == "sh" {
		panic("hook seam panicked")
	}
	return r.FakeRunner.RunInDir(ctx, dir, env, name, args...)
}

// TestRelease_Autostash_APanicMidRunStillPopsTheStash proves the stash a run saved is
// popped even when the run panics, and that the panic closes no run: the WIP is
// restored on the way out, and nothing claims the run ended.
func TestRelease_Autostash_APanicMidRunStillPopsTheStash(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, preTagHookConfig)
	f := runner.NewFakeRunner()
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list (no tags)
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		stashSaved(),               // stash push --include-untracked (WIP saved)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(""),            // status --porcelain (clean — WIP stashed)
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1 (absent)
		ScriptedOut("0\t1"),        // rev-list left-right count
		ScriptedOut(""),            // ls-remote --tags
		ScriptedOut(startingSHA),   // rev-parse HEAD (capture clean start)
		stashPopped(),              // stash pop, on the way out of the panic
	)
	rec := &presentertest.RecordingPresenter{}
	deps := newDeps(rec, f)
	deps.Runner = panickingHookRunner{f}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("Release did not panic through the hook seam")
			}
		}()
		_ = engine.Release(t.Context(), deps, autostashOptions())
	}()

	if !invokedWith(f, "git", "stash", "pop") {
		t.Errorf("a panic mid-run did not pop the stash; got %v", commandLines(f.Invocations()))
	}
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindRunFinished {
			t.Errorf("a panic closed the run: %+v", ev.RunFinished)
		}
	}
}

// seedAutostashHappyGit scripts the full happy git timeline for an --autostash run:
// the read stages, the stash push (WIP saved), then the rest of the clean spine
// through the atomic push. The caller seeds the trailing stash pop and gh calls.
func seedAutostashHappyGit(f *runner.FakeRunner, root, releaseBranch, tag string) {
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),                    // rev-parse --show-toplevel
		ScriptedOut("origin/"+releaseBranch), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),                      // tag --list (no tags)
		ScriptedHead(),                       // rev-parse HEAD --abbrev-ref HEAD (the start station)
		stashSaved(),                         // stash push --include-untracked (WIP saved)
		ScriptedOut(""),                      // fetch --tags
		ScriptedOut(""),                      // status --porcelain (clean — WIP stashed)
		ScriptedOut(releaseBranch),           // rev-parse --abbrev-ref HEAD
		ScriptedNonZero(),                    // rev-parse -q --verify refs/tags/{tag}
		ScriptedOut("0\t1"),                  // rev-list left-right count
		ScriptedOut(""),                      // ls-remote --tags
		ScriptedOut(startingSHA),             // rev-parse HEAD (capture clean start)
		unchangedFiles,                       // the read of whether the user changed the files mint writes
		ScriptedOut(""),                      // -C root add CHANGELOG.md
		headBeforeCommit,                     // HEAD before the commit
		ScriptedOut(""),                      // -C root commit -m
		headAfterCommit,                      // HEAD after it
		committedPaths,                       // the paths the commit changed
		ScriptedOut(""),                      // tag -a {tag} -F -
		ScriptedOut(""),                      // push --atomic origin HEAD {tag}
	)
}

// seedAutostashThroughTag scripts an --autostash run through the annotated tag,
// leaving the spine positioned at the atomic push. The caller seeds the push outcome
// and whatever the unwind + pop need next.
func seedAutostashThroughTag(f *runner.FakeRunner, root, releaseBranch, tag string) {
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),                    // rev-parse --show-toplevel
		ScriptedOut("origin/"+releaseBranch), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),                      // tag --list (no tags)
		ScriptedHead(),                       // rev-parse HEAD --abbrev-ref HEAD (the start station)
		stashSaved(),                         // stash push --include-untracked (WIP saved)
		ScriptedOut(""),                      // fetch --tags
		ScriptedOut(""),                      // status --porcelain (clean — WIP stashed)
		ScriptedOut(releaseBranch),           // rev-parse --abbrev-ref HEAD
		ScriptedNonZero(),                    // rev-parse -q --verify refs/tags/{tag}
		ScriptedOut("0\t1"),                  // rev-list left-right count
		ScriptedOut(""),                      // ls-remote --tags
		ScriptedOut(startingSHA),             // rev-parse HEAD (capture clean start)
		unchangedFiles,                       // the read of whether the user changed the files mint writes
		ScriptedOut(""),                      // -C root add CHANGELOG.md
		headBeforeCommit,                     // HEAD before the commit
		ScriptedOut(""),                      // -C root commit -m
		headAfterCommit,                      // HEAD after it
		committedPaths,                       // the paths the commit changed
		ScriptedOut(""),                      // tag -a {tag} -F -
	)
}

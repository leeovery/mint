package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/git"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// This file pins task 5-9: the single-version regenerate WRITE / PUSH / RECOVERY
// orchestration. It wires the 5-3..5-8 pieces into one sequence:
//
//	gate/confirm → (fresh: write changelog commit) → push (PONR) → provider write
//
// The load-bearing facts under test:
//   - the push is PLAIN `git push origin HEAD` (no tag, NOT the forward
//     `--atomic origin HEAD {tag}`);
//   - a gate abort (fresh) or any pre-push failure RESETS the local CHANGELOG commit
//     (a lighter unwind than the forward surgical unwind — just the commit reset, no
//     tag);
//   - a provider failure AFTER the changelog push is WARN ONLY (never a reset);
//   - --target both is NON-ATOMIC across surfaces: changelog (commit + push) FIRST,
//     then the provider release;
//   - fresh runs the notes-review gate, reuse is a simple confirm (no review gate),
//     -y skips the confirm/gate (modelled by the recorder returning the gate default);
//   - the changelog write uses the version's ORIGINAL HISTORICAL date read from the
//     tag (`git for-each-ref --format=%(creatordate:short)`), NOT today.

const (
	regenWriteTag        = "v1.4.0"
	regenWriteVersionKey = "1.4.0"
	regenWriteBody       = "## What's Changed\n\n- Healed the notes\n"
	regenWriteHistorical = "2024-02-15" // the tag's original creatordate (NOT today)
)

// forEachRefDateArgs is the exact git argv the historical-date read must issue: a
// single for-each-ref with the creatordate:short selector against refs/tags/<tag>.
func forEachRefDateArgs(tag string) []string {
	return []string{"for-each-ref", "--format=%(creatordate:short)", "refs/tags/" + tag}
}

// freshWriteReq builds a fresh-source single-version write request for the given
// target with the canned tag/version/body.
func freshWriteReq(target engine.RegenerateTarget) engine.RegenerateWriteRequest {
	return engine.RegenerateWriteRequest{
		Source:     engine.RegenerateSourceFresh,
		Target:     target,
		Tag:        regenWriteTag,
		VersionKey: regenWriteVersionKey,
		Body:       regenWriteBody,
	}
}

// reuseWriteReq builds a reuse-source single-version write request for the given
// target.
func reuseWriteReq(target engine.RegenerateTarget) engine.RegenerateWriteRequest {
	return engine.RegenerateWriteRequest{
		Source:     engine.RegenerateSourceTag,
		Target:     target,
		Tag:        regenWriteTag,
		VersionKey: regenWriteVersionKey,
		Body:       regenWriteBody,
	}
}

// resetIssued reports whether the FakeRunner recorded any step of the regenerate
// commit-reset recovery: a `git reset`, or the `git restore` that follows a soft
// reset when a notes file is kept.
func resetIssued(f *runner.FakeRunner) bool {
	for _, inv := range f.Invocations() {
		if inv.Name == "git" && len(inv.Args) >= 1 && (inv.Args[0] == "reset" || inv.Args[0] == "restore") {
			return true
		}
	}
	return false
}

// TestRegenerateWrite_Changelog_PushIsPlainNoTag proves a fresh --target changelog
// run pushes with the PLAIN `git push origin HEAD` form — no tag, NOT the forward
// `--atomic origin HEAD {tag}`.
func TestRegenerateWrite_Changelog_PushIsPlainNoTag(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n")

	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut("startHEAD"),          // rev-parse HEAD (capture clean start)
		ScriptedOut(regenWriteHistorical), // for-each-ref creatordate:short (historical date)
		unchangedFiles,                    // the read of whether the user changed the files mint writes
		ScriptedOut(""),                   // -C dir add CHANGELOG.md
		headBeforeCommit,                  // HEAD before the commit
		ScriptedOut(""),                   // -C dir commit -m docs(changelog): ...
		headAfterCommit,                   // HEAD after it
		committedPaths,                    // the paths the commit changed
		ScriptedOut(""),                   // push origin HEAD
	)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), nil, writeAt(dir, freshWriteReq(engine.RegenerateTargetChangelog)))
	if err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	if !invokedWith(f, "git", "push", "origin", "HEAD") {
		t.Errorf("no plain `git push origin HEAD`; got %v", commandLines(f.Invocations()))
	}
	// It must NOT use the forward atomic-with-tag push form.
	for _, inv := range f.Invocations() {
		if inv.Name == "git" && slices.Contains(inv.Args, "--atomic") {
			t.Errorf("push used the forward --atomic form %v; regenerate pushes plain (no tag)", inv.Args)
		}
		if inv.Name == "git" && inv.Args[0] == "push" && slices.Contains(inv.Args, regenWriteTag) {
			t.Errorf("push carried the tag %v; regenerate never pushes a tag", inv.Args)
		}
	}
}

// TestRegenerateWrite_Changelog_UsesHistoricalDateNotToday proves the changelog
// write recovers the version's ORIGINAL historical date from the tag via
// `git for-each-ref --format=%(creatordate:short)` and writes the section header
// with THAT date — never today — preserving changelog data integrity.
func TestRegenerateWrite_Changelog_UsesHistoricalDateNotToday(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n")

	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut("startHEAD"),          // rev-parse HEAD
		ScriptedOut(regenWriteHistorical), // for-each-ref creatordate:short
		unchangedFiles,                    // the read of whether the user changed the files mint writes
		ScriptedOut(""),                   // add
		headBeforeCommit,                  // HEAD before the commit
		ScriptedOut(""),                   // commit
		headAfterCommit,                   // HEAD after it
		committedPaths,                    // the paths the commit changed
		ScriptedOut(""),                   // push origin HEAD
	)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), nil, writeAt(dir, freshWriteReq(engine.RegenerateTargetChangelog))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	// The for-each-ref creatordate read must have happened.
	if !invokedWith(f, "git", forEachRefDateArgs(regenWriteTag)...) {
		t.Errorf("no `git for-each-ref --format=%%(creatordate:short)` historical-date read; got %v", commandLines(f.Invocations()))
	}

	got := readChangelogFile(t, dir)
	// renderSection appends a trailing newline after the body, so the canned body
	// (which already ends in \n) yields a blank line before EOF.
	want := kacPreamble + "\n## [1.4.0] - 2024-02-15\n\n" + regenWriteBody + "\n"
	if got != want {
		t.Errorf("CHANGELOG.md =\n%q\nwant the healed body under the HISTORICAL header date\n%q", got, want)
	}
	if !strings.Contains(got, "## [1.4.0] - 2024-02-15") {
		t.Errorf("header date drifted from the historical 2024-02-15:\n%q", got)
	}
}

// TestRegenerateWrite_Fresh_GateAbort_ResetsCommit proves a fresh run whose review
// gate is declined routes to the commit-reset recovery and never pushes. With the
// gate sitting BEFORE the changelog commit, no commit exists to reset — but the run
// still aborts non-zero and issues no push.
func TestRegenerateWrite_Fresh_GateAbort_ResetsCommit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n")

	f := runner.NewFakeRunner()
	// Nothing is seeded for git: the gate aborts before any git mutation.
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceNo}}

	err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), nil, writeAt(dir, freshWriteReq(engine.RegenerateTargetChangelog)))

	assertAbortNonZero(t, err)
	if invokedWith(f, "git", "push", "origin", "HEAD") {
		t.Errorf("a gate abort pushed; the gate sits before the PONR")
	}
	// The changelog must be untouched (no write happened).
	if got := readChangelogFile(t, dir); got != kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n" {
		t.Errorf("CHANGELOG.md changed on a gate abort:\n%q", got)
	}
}

// TestRegenerateWrite_Fresh_GateAbortAfterCommit_ResetsCommit proves that when a
// commit DID land before an abort-routing failure, the recovery resets the local
// CHANGELOG commit to the captured starting HEAD (a plain commit reset, no tag).
// This exercises the reset path via a push rejection (any pre-push failure resets).
func TestRegenerateWrite_PrePushFailure_ResetsCommit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n")

	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut("startHEAD"),          // rev-parse HEAD (captured start)
		ScriptedOut(regenWriteHistorical), // for-each-ref creatordate:short
		unchangedFiles,                    // the read of whether the user changed the files mint writes
		ScriptedOut(""),                   // add
		headBeforeCommit,                  // HEAD before the commit
		ScriptedOut(""),                   // commit (the changelog commit lands)
		headAfterCommit,                   // HEAD after it
		committedPaths,                    // the paths the commit changed
		runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("remote rejected")}, // push fails
		ScriptedOut(""), // unwind: status (nothing staged)
		ScriptedOut(""), // reset --keep startHEAD (recovery)
	)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), nil, writeAt(dir, freshWriteReq(engine.RegenerateTargetChangelog)))

	assertAbortNonZero(t, err)
	if !invokedWith(f, "git", "reset", "--keep", "startHEAD") {
		t.Errorf("pre-push failure did not reset the CHANGELOG commit to the captured start; got %v", commandLines(f.Invocations()))
	}
	// No tag is ever involved in the regenerate recovery.
	for _, inv := range f.Invocations() {
		if inv.Name == "git" && inv.Args[0] == "tag" {
			t.Errorf("recovery touched a tag %v; regenerate recovery is commit-reset only", inv.Args)
		}
	}
}

// TestRegenerateWrite_RecoveryResetFails_WarnsManualCleanup proves that when the
// pre-push recovery `git reset --keep` ITSELF fails after a push rejection, the run no
// longer silently swallows the reset error: it emits a Warn naming the manual cleanup
// (the reset back to the captured starting HEAD) so the user knows the leftover
// CHANGELOG commit must be undone by hand. The run still aborts non-zero (the original
// push failure is the cause).
func TestRegenerateWrite_RecoveryResetFails_WarnsManualCleanup(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n")

	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut("startHEAD"),          // rev-parse HEAD (captured start)
		ScriptedOut(regenWriteHistorical), // for-each-ref creatordate:short
		unchangedFiles,                    // the read of whether the user changed the files mint writes
		ScriptedOut(""),                   // add
		headBeforeCommit,                  // HEAD before the commit
		ScriptedOut(""),                   // commit (the changelog commit lands)
		headAfterCommit,                   // HEAD after it
		committedPaths,                    // the paths the commit changed
		runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("remote rejected")}, // push fails
		nothingStaged, // the reset's read of what the index holds
		runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("reset --keep exploded")}, // reset recovery FAILS
	)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), nil, writeAt(dir, freshWriteReq(engine.RegenerateTargetChangelog)))

	assertAbortNonZero(t, err)
	if !invokedWith(f, "git", "reset", "--keep", "startHEAD") {
		t.Fatalf("recovery did not attempt the reset; got %v", commandLines(f.Invocations()))
	}

	warn := recoveryWarn(t, rec)
	if !strings.Contains(warn.Warn.Message, "startHEAD") {
		t.Errorf("recovery Warn does not name the manual reset target; got Message %q", warn.Warn.Message)
	}
}

// TestRegenerateWrite_ProviderFailureAfterPush_WarnOnly proves that for --target
// both, a provider create/update failure AFTER the changelog push is WARN ONLY: the
// changelog is already public, so the run does not reset and exits successfully.
func TestRegenerateWrite_ProviderFailureAfterPush_WarnOnly(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n")

	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut("startHEAD"),          // rev-parse HEAD
		ScriptedOut(regenWriteHistorical), // for-each-ref creatordate:short
		unchangedFiles,                    // the read of whether the user changed the files mint writes
		ScriptedOut(""),                   // add
		headBeforeCommit,                  // HEAD before the commit
		ScriptedOut(""),                   // commit
		headAfterCommit,                   // HEAD after it
		committedPaths,                    // the paths the commit changed
		ScriptedOut(""),                   // push origin HEAD (PONR crossed)
	)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, true, errors.New("HTTP 500 from provider"))
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, freshWriteReq(engine.RegenerateTargetBoth)))
	if err != nil {
		t.Fatalf("RegenerateWrite returned error %v, want nil (provider failure post-push is warn-only)", err)
	}

	// A warn must have been emitted, and NO reset followed the push.
	if !hasWarn(rec) {
		t.Errorf("no Warn emitted for the post-push provider failure; kinds = %v", rec.Kinds())
	}
	if resetIssued(f) {
		t.Errorf("a `git reset` followed a post-push provider failure; post-PONR must never unwind")
	}
}

// TestRegenerateWrite_Both_ChangelogPushBeforeProvider proves --target both is
// non-atomic across surfaces and ordered: the changelog commit + push happen FIRST,
// then the provider release. The fake Publisher captures the git invocation count at
// dispatch time, which must be AFTER the push.
func TestRegenerateWrite_Both_ChangelogPushBeforeProvider(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## [1.4.0] - 2024-02-15\n\nStale body.\n")

	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut("startHEAD"),          // rev-parse HEAD
		ScriptedOut(regenWriteHistorical), // for-each-ref creatordate:short
		unchangedFiles,                    // the read of whether the user changed the files mint writes
		ScriptedOut(""),                   // add
		headBeforeCommit,                  // HEAD before the commit
		ScriptedOut(""),                   // commit
		headAfterCommit,                   // HEAD after it
		committedPaths,                    // the paths the commit changed
		ScriptedOut(""),                   // push origin HEAD
	)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, true, nil)
	pushedBeforeDispatch := false
	pub.beforeDispatch = func() {
		pushedBeforeDispatch = invokedWith(f, "git", "push", "origin", "HEAD")
	}
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, freshWriteReq(engine.RegenerateTargetBoth))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	if !pushedBeforeDispatch {
		t.Errorf("the provider release was dispatched before the changelog push; --target both must write changelog (commit + push) FIRST")
	}
	if len(pub.dispatched) != 1 {
		t.Fatalf("provider dispatched %d times, want exactly 1", len(pub.dispatched))
	}
	if got := pub.dispatched[0]; got.method != "update" || got.tag != regenWriteTag || got.body != regenWriteBody {
		t.Errorf("provider dispatch = %+v, want update for %s with the healed body", got, regenWriteTag)
	}
}

// TestRegenerateWrite_Reuse_SimpleConfirmNoReviewGate proves a reuse run uses the
// simple two-choice confirm gate (ReuseConfirmGate, y/n) — NOT the four-choice
// notes-review gate — because reuse generates no new notes to edit/regenerate.
func TestRegenerateWrite_Reuse_SimpleConfirmNoReviewGate(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, false, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	// reuse with a release target: the simple confirm, no changelog write.
	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, reuseWriteReq(engine.RegenerateTargetRelease))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	gate := singlePromptGate(t, rec)
	wantKeys := []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceNo}
	if !slices.Equal(gate.Keys(), wantKeys) {
		t.Errorf("reuse gate keys = %v, want the simple confirm %v (no e/r review gate)", gate.Keys(), wantKeys)
	}
}

// TestRegenerateWrite_Fresh_RunsNotesReviewGate proves a fresh run uses the
// four-choice notes-review gate (y/n/e/r) — the freshly-generated notes are
// reviewable before they overwrite the live release.
func TestRegenerateWrite_Fresh_RunsNotesReviewGate(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, true, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, freshWriteReq(engine.RegenerateTargetRelease))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	gate := singlePromptGate(t, rec)
	wantKeys := []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceNo, presenter.ChoiceEdit, presenter.ChoiceRegen}
	if !slices.Equal(gate.Keys(), wantKeys) {
		t.Errorf("fresh gate keys = %v, want the four-choice review gate %v", gate.Keys(), wantKeys)
	}
}

// TestRegenerateWrite_Release_NoChangelogCommitOrPush proves --target release does
// the provider write only: no changelog write, no commit, no push.
func TestRegenerateWrite_Release_NoChangelogCommitOrPush(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, false, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, reuseWriteReq(engine.RegenerateTargetRelease))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	for _, inv := range f.Invocations() {
		if inv.Name == "git" && (slices.Contains(inv.Args, "commit") || slices.Contains(inv.Args, "push") || slices.Contains(inv.Args, "add")) {
			t.Errorf("--target release issued a changelog mutation %v; it must do provider write only", inv.Args)
		}
	}
	if len(pub.dispatched) != 1 || pub.dispatched[0].method != "create" {
		t.Errorf("provider dispatch = %+v, want exactly one create (absent release)", pub.dispatched)
	}
}

// TestRegenerateWrite_Reuse_GateDecline_Aborts proves a declined reuse confirm
// aborts non-zero with no provider write and no git mutation.
func TestRegenerateWrite_Reuse_GateDecline_Aborts(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceNo}}

	err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, reuseWriteReq(engine.RegenerateTargetRelease)))

	assertAbortNonZero(t, err)
	if len(pub.dispatched) != 0 {
		t.Errorf("a declined reuse confirm dispatched a provider write %+v", pub.dispatched)
	}
	if len(f.Invocations()) != 0 {
		t.Errorf("a declined reuse confirm issued git %v", commandLines(f.Invocations()))
	}
}

// TestRegenerateWrite_Fresh_RegenChoice_InvokesPerRunRegenerator proves the fresh
// notes-review gate's `r` choice consults the PER-RUN regenerator carried on the write
// request — re-running the fresh AI path with the one-time context appended and
// returning to the gate with the regenerated body. It must NOT abort with
// errRegeneratorUnavailable: `r` and `e` are peers on this gate.
func TestRegenerateWrite_Fresh_RegenChoice_InvokesPerRunRegenerator(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, true, nil)
	regen := &fakeRegenerator{bodies: []string{regen1Body}}
	const contextLine = "Lead with the new auth package."
	// Script: r (regenerate) then y (accept the regenerated body).
	rec := &presentertest.RecordingPresenter{
		NextChoices: []presenter.Choice{presenter.ChoiceRegen, presenter.ChoiceYes},
		NextLines:   []string{contextLine},
	}

	req := freshWriteReq(engine.RegenerateTargetRelease)
	req.Regenerator = regen
	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, req)); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	// The per-run regenerator was consulted exactly once with the scripted context.
	if len(regen.gotContexts) != 1 {
		t.Fatalf("Regenerate calls = %d, want 1", len(regen.gotContexts))
	}
	if regen.gotContexts[0] != contextLine {
		t.Errorf("Regenerator received context = %q, want the scripted line %q", regen.gotContexts[0], contextLine)
	}
	// The REGENERATED body, not the original, reached the provider write.
	if len(pub.dispatched) != 1 || pub.dispatched[0].body != regen1Body {
		t.Errorf("provider dispatch = %+v, want the regenerated body %q", pub.dispatched, regen1Body)
	}
}

// TestRegenerateWrite_Fresh_EditChoice_ConsultsEditor proves the fresh notes-review
// gate's `e` choice continues to consult the wired Editor seam and threads the edited
// body downstream — `e` and `r` are peers on this gate (wiring `r` must not regress `e`).
func TestRegenerateWrite_Fresh_EditChoice_ConsultsEditor(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, true, nil)
	const editedBody = "Hand-edited release notes.\n"
	ed := &fakeEditor{edited: editedBody}
	// Script: e (edit) then y (accept the edited body).
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceEdit, presenter.ChoiceYes}}

	deps := regenWriteDeps(rec, f)
	deps.Editor = ed
	if err := engine.RegenerateWrite(t.Context(), deps, pub, writeAt(dir, freshWriteReq(engine.RegenerateTargetRelease))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	if ed.calls != 1 {
		t.Fatalf("Editor consulted %d times, want 1 (the `e` choice)", ed.calls)
	}
	if ed.gotCurrent != regenWriteBody {
		t.Errorf("Editor received %q, want the original body %q", ed.gotCurrent, regenWriteBody)
	}
	if len(pub.dispatched) != 1 || pub.dispatched[0].body != editedBody {
		t.Errorf("provider dispatch = %+v, want the edited body %q", pub.dispatched, editedBody)
	}
}

// TestRegenerateWrite_Fresh_ShowsNotesBeforeGate proves the fresh notes-review gate
// is preceded by a ShowNotes render of the produced body — the user must SEE the
// notes they are accepting/editing/regenerating. The initial render is the caller's:
// reviewGate re-shows only AFTER an edit/regenerate choice, so without this render the
// gate would prompt over an empty preview (the reported "Use these notes?" over blank).
func TestRegenerateWrite_Fresh_ShowsNotesBeforeGate(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, true, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, freshWriteReq(engine.RegenerateTargetRelease))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	notesAt := indexOfKind(rec, presentertest.KindShowNotes)
	if notesAt == -1 {
		t.Fatalf("no ShowNotes recorded before the review gate; kinds = %v", rec.Kinds())
	}
	gateAt := indexOfKind(rec, presentertest.KindPrompt)
	if gateAt == -1 {
		t.Fatalf("no review-gate Prompt recorded; kinds = %v", rec.Kinds())
	}
	if notesAt >= gateAt {
		t.Errorf("ShowNotes at %d must precede the review gate at %d (the user reviews the body before deciding); kinds = %v", notesAt, gateAt, rec.Kinds())
	}
	if body := rec.Events[notesAt].ShowNotes.Body; body != regenWriteBody {
		t.Errorf("ShowNotes.Body = %q, want the produced body %q", body, regenWriteBody)
	}
	if v := rec.Events[notesAt].ShowNotes.Version; v != regenWriteVersionKey {
		t.Errorf("ShowNotes.Version = %q, want %q", v, regenWriteVersionKey)
	}
}

// TestRegenerateWrite_Reuse_ShowsNotesBeforeConfirm proves the reuse path likewise
// renders the body before its simple confirm — reuse writes the tag-annotation body to
// live surfaces, so the user must see what will be reused, mirroring the forward path's
// unconditional ShowNotes-before-gate.
func TestRegenerateWrite_Reuse_ShowsNotesBeforeConfirm(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	pub := newFakePublisher()
	pub.seedExists(regenWriteTag, true, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	if err := engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), pub, writeAt(dir, reuseWriteReq(engine.RegenerateTargetRelease))); err != nil {
		t.Fatalf("RegenerateWrite returned unexpected error: %v", err)
	}

	notesAt := indexOfKind(rec, presentertest.KindShowNotes)
	gateAt := indexOfKind(rec, presentertest.KindPrompt)
	if notesAt == -1 || gateAt == -1 || notesAt >= gateAt {
		t.Errorf("ShowNotes (%d) must precede the reuse confirm (%d); kinds = %v", notesAt, gateAt, rec.Kinds())
	}
}

// regenWriteDeps builds the ReleaseDeps for the write-path tests: a recording
// presenter, the single FakeRunner, and a Mutator over it (shared with no Releaser —
// regenerate cuts no tag and uses a plain push, so the Releaser is unused here).
func regenWriteDeps(rec *presentertest.RecordingPresenter, f *runner.FakeRunner) engine.ReleaseDeps {
	mut := git.NewMutator(f)
	return engine.ReleaseDeps{
		Presenter: rec,
		Runner:    f,
		Mutator:   mut,
	}
}

// singlePromptGate returns the single Prompt gate the recorder captured, failing if
// none (or more than one) fired — the write path issues exactly one gate/confirm.
func singlePromptGate(t *testing.T, rec *presentertest.RecordingPresenter) presenter.Gate {
	t.Helper()
	var gates []presenter.Gate
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindPrompt {
			gates = append(gates, ev.Prompt)
		}
	}
	if len(gates) != 1 {
		t.Fatalf("recorded %d Prompt gates, want exactly 1; kinds = %v", len(gates), rec.Kinds())
	}
	return gates[0]
}

// hasWarn reports whether the recorder captured any Warn event.
func hasWarn(rec *presentertest.RecordingPresenter) bool {
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindWarn {
			return true
		}
	}
	return false
}

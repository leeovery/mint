package engine_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/publish"
	"mint/internal/runner"
)

// This file pins task 5-10: the regenerate INTERACTIVE DEFAULT FLOW — resolving the
// source and target axes (asking via SourceGate/TargetGate when the flag is unset),
// showing the plan summary, then delegating to the 5-9 write path (which owns the
// confirm / notes-review gate + the write). The load-bearing facts under test:
//
//   - no flags → ask source THEN target THEN show plan THEN confirm (the gate order);
//   - a supplied source SKIPS the source question; a supplied target SKIPS the target;
//   - flags WITHOUT -y still confirm (the write path's confirm/review gate still runs);
//   - -y → the engine still calls Prompt at every gate (the recorder models the
//     presenter-internal skip by returning the gate default); no extra branching;
//   - fresh → the four-choice notes-review gate runs before writing; the deterministic
//     sources (reuse, release) → the two-choice simple confirm only (assert the keys);
//   - the axes are orthogonal — a reuse/release source with an unset target still asks
//     the target question (no source forces a target).

const (
	regenRunTag        = "v1.4.0"
	regenRunVersionKey = "1.4.0"
	regenRunProject    = "acme"
	regenRunFreshBody  = "## What's Changed\n\n- Fresh notes\n"
	regenRunReuseBody  = "## What's Changed\n\n- Reused annotation\n"
)

// staticBody returns a ProduceBody closure that yields the source-appropriate canned
// body — fresh vs reuse — so a test can assert which body flowed downstream without a
// real AI/transport or tag read.
func staticBody() func(context.Context, engine.RegenerateSource, engine.NotesSinks) (string, error) {
	return func(_ context.Context, src engine.RegenerateSource, _ engine.NotesSinks) (string, error) {
		if src == engine.RegenerateSourceTag {
			return regenRunReuseBody, nil
		}
		return regenRunFreshBody, nil
	}
}

func runReq(source engine.OptionalRegenerateSource, target engine.OptionalRegenerateTarget) engine.RegenerateRunRequest {
	return engine.RegenerateRunRequest{
		Source:           source,
		Target:           target,
		Tag:              regenRunTag,
		VersionKey:       regenRunVersionKey,
		Project:          regenRunProject,
		ChangelogEnabled: true,
		ProduceBody:      staticBody(),
	}
}

// promptGates returns, in recorded order, every gate the recorder captured — the
// ergonomic way to assert the prompt SEQUENCE across source/target/confirm.
func promptGates(rec *presentertest.RecordingPresenter) []presenter.Gate {
	var gates []presenter.Gate
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindPrompt {
			gates = append(gates, ev.Prompt)
		}
	}
	return gates
}

// gateSubjects returns the Subject of each recorded gate in order ("source",
// "target", "notes") — the load-bearing way to assert the prompt sequence.
func gateSubjects(rec *presentertest.RecordingPresenter) []string {
	gates := promptGates(rec)
	subjects := make([]string, len(gates))
	for i, g := range gates {
		subjects[i] = g.Subject
	}
	return subjects
}

// freshRunDeps builds the ReleaseDeps the run path consumes, reusing the 5-9 write
// deps (recording presenter + FakeRunner + Mutator). A release-only fresh run issues
// no git mutation, so the runner stays unseeded unless the test seeds it.
func freshRunDeps(rec *presentertest.RecordingPresenter, f *runner.FakeRunner) engine.ReleaseDeps {
	return regenWriteDeps(rec, f)
}

// TestRegenerateRun_NoFlags_AsksSourceThenTargetThenPlanThenConfirm proves the fully
// interactive path with no flags: it asks source, THEN target, THEN shows the plan,
// THEN confirms — in that exact order.
func TestRegenerateRun_NoFlags_AsksSourceThenTargetThenPlanThenConfirm(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	// Script: source=fresh, target=release, confirm=yes.
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("fresh"), nil
			case "target":
				return presenter.Choice("release"), nil
			default:
				return presenter.ChoiceYes, nil
			}
		},
	}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceUnset(), engine.TargetUnset())))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	// The gate SEQUENCE must be source → target → notes(confirm), and the plan must
	// be shown BEFORE the confirm gate.
	if got, want := gateSubjects(rec), []string{"source", "target", "notes"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v", got, want)
	}
	assertPlanBeforeConfirm(t, rec)
}

// TestRegenerateRun_SourceFlag_SkipsSourceQuestion proves a supplied source flag
// skips the source question: only target then confirm are asked.
func TestRegenerateRun_SourceFlag_SkipsSourceQuestion(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			if g.Subject == "target" {
				return presenter.Choice("release"), nil
			}
			return presenter.ChoiceYes, nil
		},
	}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetUnset())))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	if got, want := gateSubjects(rec), []string{"target", "notes"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (source flag must skip the source question)", got, want)
	}
}

// TestRegenerateRun_TargetFlag_SkipsTargetQuestion proves a supplied --target skips
// the target question: only source then confirm are asked.
func TestRegenerateRun_TargetFlag_SkipsTargetQuestion(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			if g.Subject == "source" {
				return presenter.Choice("fresh"), nil
			}
			return presenter.ChoiceYes, nil
		},
	}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceUnset(), engine.TargetOf(engine.RegenerateTargetRelease))))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	if got, want := gateSubjects(rec), []string{"source", "notes"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (target flag must skip the target question)", got, want)
	}
}

// TestRegenerateRun_BothFlags_NoYes_StillConfirms proves flags WITHOUT -y skip both
// questions but the run STILL confirms (one gate fires: the confirm/review gate).
func TestRegenerateRun_BothFlags_NoYes_StillConfirms(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	if got, want := gateSubjects(rec), []string{"notes"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (flags skip questions but still confirm)", got, want)
	}
}

// TestRegenerateRun_Yes_AlwaysCallsPrompt proves that under -y the engine STILL calls
// Prompt at every gate point (the presenter-internal skip is modelled by the recorder
// returning the gate default); the run proceeds without any extra branching. With no
// flags this is source → target → confirm — three Prompt calls — all auto-answered.
func TestRegenerateRun_Yes_AlwaysCallsPrompt(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	// No PromptResult / NextChoices: each Prompt falls back to the gate default, which
	// is exactly how the recorder models the presenter-internal -y skip+echo.
	rec := &presentertest.RecordingPresenter{}

	deps := freshRunDeps(rec, f)
	deps.Yes = true
	deps.StdinInteractive = true

	err := engine.RegenerateRun(t.Context(), deps, pub, runAt(dir, runReq(engine.SourceUnset(), engine.TargetUnset())))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	if got, want := gateSubjects(rec), []string{"source", "target", "notes"}; !slices.Equal(got, want) {
		t.Errorf("under -y the engine must still call Prompt at every gate; subjects = %v, want %v", got, want)
	}
	// The source/target gates carry the chosen value in AcceptEcho — the -y echo
	// payload — so a captured log shows which axis was used. The defaults are
	// reuse-vs-fresh's first option (fresh) and release for target.
	gates := promptGates(rec)
	if gates[0].AcceptEcho != string(gates[0].Default) {
		t.Errorf("source gate AcceptEcho = %q, want the chosen value %q", gates[0].AcceptEcho, gates[0].Default)
	}
}

// TestRegenerateRun_Fresh_RunsNotesReviewGate proves the fresh path runs the
// four-choice notes-review gate (y/n/e/r) as its confirm — backfilled notes are
// reviewable before they overwrite the live surface.
func TestRegenerateRun_Fresh_RunsNotesReviewGate(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	confirm := confirmGate(t, rec)
	wantKeys := []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceNo, presenter.ChoiceEdit, presenter.ChoiceRegen}
	if !slices.Equal(confirm.Keys(), wantKeys) {
		t.Errorf("fresh confirm gate keys = %v, want the four-choice review gate %v", confirm.Keys(), wantKeys)
	}
}

// TestRegenerateRun_Reuse_SimpleConfirmOnly proves a reuse source runs the two-choice
// simple confirm (y/n) only — no e/r review gate. With the source and target both
// supplied (reuse + release), neither axis question is asked, leaving only the confirm.
func TestRegenerateRun_Reuse_SimpleConfirmOnly(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, false, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	// Reuse source + release target both supplied: neither axis question is asked.
	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceOf(engine.RegenerateSourceTag), engine.TargetOf(engine.RegenerateTargetRelease))))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	// Only the confirm gate fires (both axes supplied, so no source/target question).
	if got, want := gateSubjects(rec), []string{"notes"}; !slices.Equal(got, want) {
		t.Errorf("reuse gate subjects = %v, want %v (both axes supplied, only the confirm)", got, want)
	}
	confirm := confirmGate(t, rec)
	wantKeys := []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceNo}
	if !slices.Equal(confirm.Keys(), wantKeys) {
		t.Errorf("reuse confirm gate keys = %v, want the simple confirm %v (no e/r)", confirm.Keys(), wantKeys)
	}
	// The reuse body flowed to the provider create (target=release).
	if len(pub.dispatched) != 1 || pub.dispatched[0].body != regenRunReuseBody {
		t.Errorf("provider dispatch = %+v, want one create with the reuse body", pub.dispatched)
	}
}

// TestRegenerateRun_TagChosenInteractively_AsksTarget proves the axes are orthogonal
// even when the tag source is chosen at the SOURCE PROMPT (no source flag): once the
// source resolves to tag, the target question is STILL asked (the source no longer
// forces release), and a deterministic source runs the simple confirm.
func TestRegenerateRun_TagChosenInteractively_AsksTarget(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // resolved target is the provider release → gh-auth preflight gate
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("tag"), nil
			case "target":
				return presenter.Choice("release"), nil
			default:
				return presenter.ChoiceYes, nil
			}
		},
	}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceUnset(), engine.TargetUnset())))
	if err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	// Source asked (answered tag), THEN target asked (answered release), then the
	// simple confirm — orthogonal axes, no forced target.
	if got, want := gateSubjects(rec), []string{"source", "target", "notes"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (source then target then confirm — orthogonal axes)", got, want)
	}
	confirm := confirmGate(t, rec)
	if !slices.Equal(confirm.Keys(), []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceNo}) {
		t.Errorf("a tag-chosen run used %v, want the simple confirm", confirm.Keys())
	}
}

// TestRegenerateRun_ConfirmDecline_Aborts proves a declined confirm aborts non-zero
// (the write path owns the abort; the run surfaces it).
func TestRegenerateRun_ConfirmDecline_Aborts(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("gh", runner.Result{}, nil) // resolved target is release → gh-auth preflight gate passes; the confirm is what declines
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("fresh"), nil
			case "target":
				return presenter.Choice("release"), nil
			default:
				return presenter.ChoiceNo, nil
			}
		},
	}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, runReq(engine.SourceUnset(), engine.TargetUnset())))

	assertAbortNonZero(t, err)
	if len(pub.dispatched) != 0 {
		t.Errorf("a declined confirm dispatched a provider write %+v", pub.dispatched)
	}
}

// TestRegenerateRun_BodyProducerError_Surfaces proves a body-production failure
// surfaces as an abort BEFORE the plan/confirm (no notes gate fires).
func TestRegenerateRun_BodyProducerError_Surfaces(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("gh", runner.Result{}, nil) // resolved target is release → gh-auth preflight passes; body production is what fails
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("fresh"), nil
			case "target":
				return presenter.Choice("release"), nil
			default:
				return presenter.ChoiceYes, nil
			}
		},
	}

	req := runReq(engine.SourceUnset(), engine.TargetUnset())
	req.ProduceBody = func(context.Context, engine.RegenerateSource, engine.NotesSinks) (string, error) {
		return "", errors.New("notes generation failed")
	}

	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, req))

	if err == nil {
		t.Fatalf("RegenerateRun returned nil, want a surfaced body-production error")
	}
	for _, s := range gateSubjects(rec) {
		if s == "notes" {
			t.Errorf("the confirm gate fired despite a body-production failure; subjects = %v", gateSubjects(rec))
		}
	}
}

// TestRegenerateRun_InteractiveChangelog_RunsCommitPushGates proves that a bare
// interactive run whose TARGET resolves to changelog at the prompt runs the
// commits+pushes preflight bucket — clean-tree, on-branch, remote-sync — BEFORE any
// CHANGELOG commit or push. The target is unset (no --target), so the gate set is
// resolved from the INTERACTIVE choice, not the empty pre-resolution target.
func TestRegenerateRun_InteractiveChangelog_RunsCommitPushGates(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedChangelog(t, dir, kacPreamble+"\n## ["+regenRunVersionKey+"] - 2024-02-15\n\nStale body.\n")
	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		// Preflight commits+pushes bucket (resolved from the interactive changelog choice).
		ScriptedOut(""),                    // status --porcelain (clean)
		ScriptedOut(regenRunReleaseBranch), // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedOut(""),                    // fetch --tags
		ScriptedOut("0\t1"),                // rev-list left-right count (ahead only)
		// Write path.
		ScriptedOut("startHEAD"),  // rev-parse HEAD (capture clean start)
		ScriptedOut("2024-02-15"), // for-each-ref creatordate:short (historical date)
		unchangedFiles,            // the read of whether the user changed the files mint writes
		ScriptedOut(""),           // add CHANGELOG.md
		headBeforeCommit,          // HEAD before the commit
		ScriptedOut(""),           // commit
		headAfterCommit,           // HEAD after it
		committedPaths,            // the paths the commit changed
		ScriptedOut(""),           // push origin HEAD
	)
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("fresh"), nil
			case "target":
				return presenter.Choice("changelog"), nil
			default:
				return presenter.ChoiceYes, nil
			}
		},
	}

	req := runReq(engine.SourceUnset(), engine.TargetUnset())
	req.ReleaseBranch = regenRunReleaseBranch
	if err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, req)); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	if !cleanTreeRan(f) {
		t.Errorf("interactive changelog choice did not run the clean-tree gate")
	}
	if !onBranchRan(f) {
		t.Errorf("interactive changelog choice did not run the on-branch gate")
	}
	if !remoteSyncRan(f) {
		t.Errorf("interactive changelog choice did not run the remote-sync gate")
	}
	// The gates must precede the changelog commit/push (the gate set short-circuits a
	// dirty tree before any mutation; here all gates pass and the write proceeds).
	assertCommitPushGatesBeforeCommit(t, f)
}

// TestRegenerateRun_InteractiveRelease_RunsGhAuthBeforeProviderWrite proves a bare
// interactive run whose TARGET resolves to release at the prompt runs the gh-auth
// gate BEFORE the provider write. The target is unset, so the gate set is resolved
// from the interactive choice.
func TestRegenerateRun_InteractiveRelease_RunsGhAuthBeforeProviderWrite(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil) // gh auth status --active (authenticated)
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	// Snapshot whether gh-auth had run at the moment the provider write dispatches.
	ghAuthBeforeDispatch := false
	pub.beforeDispatch = func() { ghAuthBeforeDispatch = ghAuthRan(f) }
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("fresh"), nil
			case "target":
				return presenter.Choice("release"), nil
			default:
				return presenter.ChoiceYes, nil
			}
		},
	}

	req := runReq(engine.SourceUnset(), engine.TargetUnset())
	req.ReleaseBranch = regenRunReleaseBranch
	if err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, req)); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	if !ghAuthRan(f) {
		t.Errorf("interactive release choice did not run the gh-auth gate")
	}
	if len(pub.dispatched) != 1 {
		t.Fatalf("provider dispatched %d times, want exactly 1", len(pub.dispatched))
	}
	if !ghAuthBeforeDispatch {
		t.Errorf("the provider write dispatched BEFORE gh-auth ran; the gate must precede the write")
	}
}

// TestRegenerateRun_FailingGate_AbortsBeforeMutation proves a failing APPLICABLE gate
// (a dirty tree on an interactive changelog choice) aborts non-zero BEFORE any
// changelog commit/push — the gate set short-circuits before mutation.
func TestRegenerateRun_FailingGate_AbortsBeforeMutation(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.SeedSequence("git",
		ScriptedOut(" M CHANGELOG.md"), // status --porcelain (DIRTY → clean-tree fails)
	)
	pub := newFakePublisher()
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("fresh"), nil
			case "target":
				return presenter.Choice("changelog"), nil
			default:
				return presenter.ChoiceYes, nil
			}
		},
	}

	req := runReq(engine.SourceUnset(), engine.TargetUnset())
	req.ReleaseBranch = regenRunReleaseBranch
	err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, req))

	assertAbortNonZero(t, err)
	if invokedWith(f, "git", "push", "origin", "HEAD") {
		t.Errorf("a failing gate pushed; the gate must abort before any mutation")
	}
	if len(pub.dispatched) != 0 {
		t.Errorf("a failing gate dispatched a provider write %+v; it must abort before any work", pub.dispatched)
	}
}

// TestRegenerateRun_DowngradedReuse_SkipsGhAuthGate proves a downgraded
// `regenerate --source tag` / `--target release` run (the provider could not be resolved
// on a non-github / no-remote origin, so a NIL publisher is threaded) does NOT run
// the gh-auth preflight gate: the gate is selected from the resolved publisher, not
// the bare provider-writing target. A FAILING gh-auth recorder is seeded — if the
// gate were still selected it would abort — so the run completing proves the gate was
// skipped, mirroring the forward path's `if publisher != nil` guard. The provider
// write itself is nil-guarded downstream (warn + skip), so the whole run is a clean
// downgrade.
func TestRegenerateRun_DowngradedReuse_SkipsGhAuthGate(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	// gh ran would report NOT authenticated — but on a downgrade the gate must NEVER be
	// reached, so this failing seed must not abort the run.
	f.Seed("gh", runner.Result{ExitCode: 1}, errors.New("exit status 1"))
	// A genuinely-nil publish.Publisher interface — the downgrade value the cmd layer
	// threads (NOT a typed-nil concrete pointer).
	var pub publish.Publisher
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	req := runReq(engine.SourceOf(engine.RegenerateSourceTag), engine.TargetOf(engine.RegenerateTargetRelease))
	req.ReleaseBranch = regenRunReleaseBranch
	if err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, req)); err != nil {
		t.Fatalf("downgraded --source tag run aborted: %v; the gh-auth gate must be skipped on a nil publisher", err)
	}

	if ghAuthRan(f) {
		t.Errorf("a downgraded run ran the gh-auth gate; a nil publisher must skip it (CallsProvider == false)")
	}
}

// TestRegenerateRun_ResolvedRelease_RunsGhAuthGate proves a NON-downgraded
// `regenerate --target release` run (a resolved, non-nil publisher) STILL runs the
// gh-auth preflight gate exactly as before — the publisher-presence guard only
// suppresses the gate on a downgrade, never on a healthy run.
func TestRegenerateRun_ResolvedRelease_RunsGhAuthGate(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := runner.NewFakeRunner()
	f.Seed("gh", runner.Result{}, nil) // gh auth status --active (authenticated)
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}

	req := runReq(engine.SourceOf(engine.RegenerateSourceTag), engine.TargetOf(engine.RegenerateTargetRelease))
	req.ReleaseBranch = regenRunReleaseBranch
	if err := engine.RegenerateRun(t.Context(), freshRunDeps(rec, f), pub, runAt(dir, req)); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	if !ghAuthRan(f) {
		t.Errorf("a resolved-publisher release run did not run the gh-auth gate; it must (CallsProvider == true)")
	}
}

// regenRunReleaseBranch is the release branch the interactive-run preflight gates
// resolve on/against.
const regenRunReleaseBranch = "main"

// assertCommitPushGatesBeforeCommit fails unless the clean-tree gate ran before the
// first CHANGELOG `git add` — the preflight commits+pushes bucket must precede any
// changelog mutation.
func assertCommitPushGatesBeforeCommit(t *testing.T, f *runner.FakeRunner) {
	t.Helper()
	cleanTreeAt, addAt := -1, -1
	for i, inv := range f.Invocations() {
		if cleanTreeAt == -1 && inv.Name == "git" && slices.Equal(inv.Args, []string{"status", "--porcelain"}) {
			cleanTreeAt = i
		}
		if addAt == -1 && inv.Name == "git" && slices.Contains(inv.Args, "add") && slices.Contains(inv.Args, "CHANGELOG.md") {
			addAt = i
		}
	}
	if cleanTreeAt == -1 {
		t.Fatalf("clean-tree gate never ran")
	}
	if addAt != -1 && cleanTreeAt > addAt {
		t.Errorf("clean-tree gate (at %d) ran AFTER the changelog add (at %d); the gate must precede the mutation", cleanTreeAt, addAt)
	}
}

// assertPlanBeforeConfirm fails unless a ShowPlan event was recorded before the
// confirm (notes) gate — the plan summary is shown before the confirm.
func assertPlanBeforeConfirm(t *testing.T, rec *presentertest.RecordingPresenter) {
	t.Helper()
	planAt, confirmAt := -1, -1
	for i, ev := range rec.Events {
		if ev.Kind == presentertest.KindShowPlan && planAt == -1 {
			planAt = i
		}
		if ev.Kind == presentertest.KindPrompt && ev.Prompt.Subject == "notes" && confirmAt == -1 {
			confirmAt = i
		}
	}
	if planAt == -1 {
		t.Fatalf("no ShowPlan event recorded; kinds = %v", rec.Kinds())
	}
	if confirmAt == -1 {
		t.Fatalf("no confirm (notes) gate recorded; kinds = %v", rec.Kinds())
	}
	if planAt > confirmAt {
		t.Errorf("ShowPlan (at %d) fired AFTER the confirm gate (at %d); the plan must precede the confirm", planAt, confirmAt)
	}
}

// confirmGate returns the LAST recorded gate — the confirm / notes-review gate the
// write path fires after the source/target questions — failing if none fired.
func confirmGate(t *testing.T, rec *presentertest.RecordingPresenter) presenter.Gate {
	t.Helper()
	gates := promptGates(rec)
	if len(gates) == 0 {
		t.Fatalf("no Prompt gate recorded; kinds = %v", rec.Kinds())
	}
	return gates[len(gates)-1]
}

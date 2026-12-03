package engine_test

import (
	"context"
	"testing"
	"time"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/publish"
	"mint/internal/runner"
	"mint/internal/version"
)

// regenWork is how long a regenerate's notes take to write, the one piece of its work
// that takes time on its clock.
const regenWork = 2 * time.Second

// waitingRegenerate is a regenerate's deps, on clock, whose review is answered e then
// y, a minute after each is asked, with five minutes in the editor between.
func waitingRegenerate(rec *presentertest.RecordingPresenter, clock *manualClock) engine.ReleaseDeps {
	answers := []presenter.Choice{presenter.ChoiceEdit, presenter.ChoiceYes}
	rec.PromptResult = func(presenter.Gate) (presenter.Choice, error) {
		clock.advance(time.Minute)
		c := answers[0]
		answers = answers[1:]
		return c, nil
	}
	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil)
	deps := regenWriteDeps(rec, f)
	deps.Clock = clock.Now
	deps.Editor = slowEditor{clock: clock, spent: 5 * time.Minute}
	return deps
}

// runTime is the Elapsed of the run's close, its last event: a --all backfill's plain
// close for its versions comes ahead of it.
func runTime(t *testing.T, rec *presentertest.RecordingPresenter) time.Duration {
	t.Helper()
	last, _ := rec.At(len(rec.Events) - 1)
	if last.Kind != presentertest.KindRunFinished {
		t.Fatalf("the run never closed; kinds = %v", rec.Kinds())
	}
	return last.RunFinished.Elapsed
}

// TestRegenerateRun_TheRunsTimeLeavesOutEveryWaitOnAnAnswer pins a regenerate's time
// as its work: its notes' two seconds, none of the minutes at its review or in the
// editor.
func TestRegenerateRun_TheRunsTimeLeavesOutEveryWaitOnAnAnswer(t *testing.T) {
	t.Parallel()

	clock := &manualClock{now: railEpoch}
	rec := &presentertest.RecordingPresenter{}
	deps := waitingRegenerate(rec, clock)
	pub := newFakePublisher()
	pub.seedExists(regenRunTag, true, nil)
	req := runReq(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))
	req.ProduceBody = func(context.Context, engine.RegenerateSource, engine.NotesSinks) (string, error) {
		clock.advance(regenWork)
		return regenRunFreshBody, nil
	}

	if err := engine.RegenerateRun(t.Context(), deps, pub, runAt(t.TempDir(), req)); err != nil {
		t.Fatalf("RegenerateRun: %v", err)
	}

	if got := runTime(t, rec); got != regenWork {
		t.Errorf("run closed at %v, want its work alone, %v", got, regenWork)
	}
}

// TestRegenerateAllRun_TheRunsTimeLeavesOutEveryWaitOnAnAnswer pins a --all backfill's
// time as its work: a version's notes' two seconds, none of the minutes at its review
// or in the editor.
func TestRegenerateAllRun_TheRunsTimeLeavesOutEveryWaitOnAnAnswer(t *testing.T) {
	t.Parallel()

	clock := &manualClock{now: railEpoch}
	rec := &presentertest.RecordingPresenter{}
	deps := waitingRegenerate(rec, clock)
	pub := newFakePublisher()
	pub.seedExists(batchV2Tag, true, nil)

	err := engine.RegenerateAllRun(t.Context(), deps, allRunAt(t.TempDir(), engine.RegenerateAllRunRequest{
		Source:  engine.SourceOf(engine.RegenerateSourceFresh),
		Target:  engine.TargetOf(engine.RegenerateTargetRelease),
		Project: batchProject,
		Prepare: func(_ context.Context, source engine.RegenerateSource, target engine.RegenerateTarget) (engine.BatchRegenerateRequest, publish.Publisher, error) {
			req := batchReq(source, []version.Resolution{{Tag: batchV2Tag, PreviousTag: batchV1Tag}}, false)
			req.Target = target
			req.ProduceBody = func(context.Context, engine.RegenerateSource, version.Resolution, string, engine.NotesSinks) (string, error) {
				clock.advance(regenWork)
				return "## fresh\n", nil
			}
			return req, pub, nil
		},
	}))
	if err != nil {
		t.Fatalf("RegenerateAllRun: %v", err)
	}

	if got := runTime(t, rec); got != regenWork {
		t.Errorf("run closed at %v, want its work alone, %v", got, regenWork)
	}
}

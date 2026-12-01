package runclose_test

import (
	"testing"
	"time"

	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runclose"
)

// handClock is a clock that moves only when the test moves it.
type handClock struct{ now time.Time }

func (c *handClock) Now() time.Time { return c.now }

func (c *handClock) advance(d time.Duration) { c.now = c.now.Add(d) }

// TestClose_TimesTheRunsWorkLeavingOutEveryWaitOnAnAnswer pins the run's time as its
// work: a question asked and a line read through Asking, and an editor session timed
// through the run's Waits, are none of it.
func TestClose_TimesTheRunsWorkLeavingOutEveryWaitOnAnAnswer(t *testing.T) {
	t.Parallel()

	clock := &handClock{now: time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)}
	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			clock.advance(time.Minute)
			return g.Default, nil
		},
		AskLineResult: func(string) (string, error) {
			clock.advance(2 * time.Minute)
			return "shorter", nil
		},
	}
	run := runclose.Begin(rec, clock.Now)
	p := runclose.Asking(rec, run.Waits())
	run.Start(opened)
	clock.advance(3 * time.Second)
	_, _ = p.Prompt(presenter.Gate{Default: presenter.ChoiceYes})
	_, _ = p.AskLine("context")
	run.Waits().Timed(func() { clock.advance(5 * time.Minute) })
	clock.advance(4 * time.Second)

	if got := run.Close(false); got != 7*time.Second {
		t.Errorf("Close returned %v, want the run's 7s of work", got)
	}
	if got := closing(t, rec).Elapsed; got != 7*time.Second {
		t.Errorf("Elapsed = %v, want the run's 7s of work, its waits left out", got)
	}
}

// TestWaits_EachSumsTheWaitsItTimes pins that a stage's waits and the run's each count
// a wait both time once, and that Reset forgets only its own.
func TestWaits_EachSumsTheWaitsItTimes(t *testing.T) {
	t.Parallel()

	clock := &handClock{}
	rec := &presentertest.RecordingPresenter{PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
		clock.advance(time.Minute)
		return g.Default, nil
	}}
	run, stage := runclose.NewWaits(clock.Now), runclose.NewWaits(clock.Now)
	p := runclose.Asking(runclose.Asking(rec, run), stage)

	_, _ = p.Prompt(presenter.Gate{Default: presenter.ChoiceYes})
	if run.Total() != time.Minute || stage.Total() != time.Minute {
		t.Errorf("waits = run %v, stage %v; want a minute each", run.Total(), stage.Total())
	}
	stage.Reset()
	if run.Total() != time.Minute || stage.Total() != 0 {
		t.Errorf("after the stage's reset, waits = run %v, stage %v; want a minute, none", run.Total(), stage.Total())
	}
}

func TestWaits_NilTimesNothingButStillWaits(t *testing.T) {
	t.Parallel()

	var w *runclose.Waits
	waited := false
	w.Timed(func() { waited = true })
	w.Reset()
	if !waited || w.Total() != 0 {
		t.Errorf("nil waits: waited %v, total %v; want the wait run and nothing timed", waited, w.Total())
	}
}

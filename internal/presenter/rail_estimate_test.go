package presenter_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"mint/internal/presenter"
)

// preTagTypical is the pre_tag hook's typical time in the estimated release, shown
// to the nearest second: ~3m 10s.
const preTagTypical = 189.6

// estimatedPlan is the release's plan with each stage it times carrying its typical
// time, and the rest's, so the run's total can be projected.
func estimatedPlan() presenter.Plan {
	return typicalPlan(map[string]time.Duration{
		"pre_tag": secs(preTagTypical), "check": secs(5), "notes": secs(40), "push": secs(3), "post_release": secs(12),
	}, secs(8), true)
}

// typicalPlan is the release's plan, each stage keyed in typical carrying that typical
// time, the rest's rest, estimated or not.
func typicalPlan(typical map[string]time.Duration, rest time.Duration, estimated bool) presenter.Plan {
	p := releasePlan()
	for i, s := range p.Stages {
		p.Stages[i].Typical = typical[s.Key]
	}
	p.Rest, p.Estimated = rest, estimated
	return p
}

func preTagStarted() presenter.StageStart {
	return presenter.StageStart{Name: "pre_tag", Key: "pre_tag", Blocking: true, Text: "running the pre_tag hook…"}
}

// estimating drives a release laid out by plan to its pre_tag hook running: the
// version answered, then preflight done 2s in.
func estimating(p presenter.Presenter, clock *fakeClock, plan presenter.Plan) {
	p.RunStarted(releaseStarted(false))
	_, _ = p.Prompt(versionGate())
	clock.Advance(secs(2))
	p.StageSucceeded(presenter.StageSuccess{Name: "preflight", Key: "preflight", Detail: preflightDetail})
	p.ShowPlan(plan)
	p.StageStarted(preTagStarted())
}

// timeOn is the time on the right of the lowest row the terminal shows for name, or,
// where the row has none, what ends it.
func timeOn(t *testing.T, r *railTerm, name string) string {
	t.Helper()
	screen := r.screen(t)
	for i := len(screen) - 1; i >= 0; i-- {
		if fields := strings.Fields(screen[i]); len(fields) > 1 && fields[1] == name {
			line := strings.TrimRight(screen[i], " ")
			return strings.TrimSpace(line[strings.LastIndex(line, "  "):])
		}
	}
	t.Fatalf("the terminal shows no row for %s:\n%s", name, strings.Join(screen, "\n"))
	return ""
}

func TestRailEstimate_ARunningStageShowsItsTimeAgainstItsTypicalTime(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		typical float64
		ran     float64
		want    string
	}{
		{name: "the typical time to the nearest second", typical: preTagTypical, ran: 72, want: "1m 12s / ~3m 10s"},
		{name: "running past it, the same", typical: preTagTypical, ran: 250, want: "4m 10s / ~3m 10s"},
		{name: "a typical time of 10s", typical: 10, ran: 4, want: "4s / ~10s"},
		{name: "one that rounds to 10s", typical: 9.5, ran: 4, want: "4s / ~10s"},
		{name: "one under 10s: the clock alone", typical: 9.4, ran: 4, want: "4s"},
		{name: "none: the clock alone", ran: 4, want: "4s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRailTerm(t, 80, 24, answers("y\n"))
			estimating(r, r.clock, typicalPlan(map[string]time.Duration{"pre_tag": secs(tt.typical)}, 0, false))
			r.clock.Advance(secs(tt.ran))
			r.ticks.tick(t)
			if got := timeOn(t, r, "pre_tag"); got != tt.want {
				t.Errorf("the running pre_tag reads %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRailEstimate_AStartsTypicalTimeStandsAheadOfThePlans pins the typical time a
// start carries, as preflight's does, which runs before the plan is shown: it stands
// ahead of the plan's, and a start without one leaves the plan's.
func TestRailEstimate_AStartsTypicalTimeStandsAheadOfThePlans(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		plan    float64
		typical float64
		want    string
	}{
		{name: "no plan's: the start's", typical: 30, want: "12s / ~30s"},
		{name: "the start's over the plan's", plan: 60, typical: 30, want: "12s / ~30s"},
		{name: "none on the start: the plan's", plan: 60, want: "12s / ~1m 00s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRailTerm(t, 80, 24, answers("y\n"))
			r.RunStarted(releaseStarted(false))
			_, _ = r.Prompt(versionGate())
			if tt.plan > 0 {
				r.ShowPlan(typicalPlan(map[string]time.Duration{"preflight": secs(tt.plan)}, 0, false))
			}
			r.StageStarted(presenter.StageStart{Name: "preflight", Key: "preflight", Blocking: true, Text: "running the preflight hook…", Typical: secs(tt.typical)})
			r.clock.Advance(secs(12))
			r.ticks.tick(t)
			if got := timeOn(t, r, "preflight"); got != tt.want {
				t.Errorf("the running preflight reads %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRailEstimate_AStageSettlesToItsTimeAlone(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 80, 24, answers("y\n"))
	estimating(r, r.clock, estimatedPlan())
	r.clock.Advance(secs(250))
	r.StageSucceeded(presenter.StageSuccess{Name: "pre_tag", Key: "pre_tag", Blocking: true, Elapsed: secs(249.8), Detail: "npm ci && npm run build"})
	if got := timeOn(t, r, "pre_tag"); got != "4m 09s" {
		t.Errorf("the settled pre_tag reads %q, want its time alone, 4m 09s", got)
	}
}

func TestRailEstimate_TheEndStationShowsTheRunsWork_AgainstItsProjectionWhereEstimated(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		estimated bool
		want      string
	}{
		// 1m 14s done, pre_tag's 1m 57.6s left, check's, notes', push's and
		// post_release's whole 1m, and the rest's 6s left: 4m 17.6s, in whole seconds.
		{name: "estimated", estimated: true, want: "1m 14s / ~4m 17s"},
		{name: "not estimated: the work alone", want: "1m 14s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := estimatedPlan()
			plan.Estimated = tt.estimated
			r := newRailTerm(t, 80, 24, answers("y\n"))
			estimating(r, r.clock, plan)
			r.clock.Advance(secs(72))
			r.ticks.tick(t)
			if got := timeOn(t, r, "v1.4.0"); got != tt.want {
				t.Errorf("the end station reads %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRailEstimate_ARunWithNothingLeftReadsItsWorkAsItsTotal pins the projection cut
// to whole seconds as the work is: 5m 20.6s in, pre_tag run past its typical time and
// the rest's 2s spent, the total is the work, and reads as it does.
func TestRailEstimate_ARunWithNothingLeftReadsItsWorkAsItsTotal(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 80, 24, answers("y\n"))
	estimating(r, r.clock, typicalPlan(map[string]time.Duration{"pre_tag": secs(60)}, secs(2), true))
	r.clock.Advance(secs(318.6))
	r.ticks.tick(t)
	if got := timeOn(t, r, "v1.4.0"); got != "5m 20s / ~5m 20s" {
		t.Errorf("the end station reads %q, want 5m 20s / ~5m 20s", got)
	}
}

// TestRailEstimate_ASettledStageCountsTheWorkTheEngineMeasured pins the rest done as
// the run's work less a settled stage's measured time, not the rail's own clock of it:
// 62s of work, pre_tag measured at 50s of it, leaves 8s of the rest's 20s to do.
func TestRailEstimate_ASettledStageCountsTheWorkTheEngineMeasured(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 80, 24, answers("y\n"))
	estimating(r, r.clock, typicalPlan(map[string]time.Duration{"pre_tag": secs(60)}, secs(20), true))
	r.clock.Advance(secs(60))
	r.StageSucceeded(presenter.StageSuccess{Name: "pre_tag", Key: "pre_tag", Blocking: true, Elapsed: secs(50), Detail: "npm ci && npm run build"})
	if got := timeOn(t, r, "v1.4.0"); got != "1m 02s / ~1m 10s" {
		t.Errorf("the end station reads %q, want 1m 02s / ~1m 10s", got)
	}
}

// TestRailEstimate_TheExclusionCheckHoldsTheNotesToCome pins that the notes the check
// holds back count whole, as a stage to come: 3s in, the check's 2s left and the
// notes' 40s.
func TestRailEstimate_TheExclusionCheckHoldsTheNotesToCome(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 80, 24, answers("y\n"))
	r.RunStarted(releaseStarted(false))
	r.ShowPlan(typicalPlan(map[string]time.Duration{"check": secs(5), "notes": secs(40)}, 0, true))
	r.StageStarted(notesStarted())
	r.NotesChecking(presenter.NotesCheck{Key: "check"})
	r.clock.Advance(secs(3))
	r.ticks.tick(t)
	if got := timeOn(t, r, "v1.4.0"); got != "3s / ~45s" {
		t.Errorf("the end station reads %q, want 3s / ~45s", got)
	}
}

// TestRailEstimate_AStageADryRunPassesByAddsNothing pins that a stage a dry run went
// past, which never runs, adds nothing: 10s into the notes, their 30s left and the
// rest's 8s, none of pre_tag's.
func TestRailEstimate_AStageADryRunPassesByAddsNothing(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 80, 24, answers())
	r.RunStarted(releaseStarted(true))
	r.StageSucceeded(presenter.StageSuccess{Name: "version", Key: "version", Detail: "v1.4.0 (minor bump)"})
	r.StageSucceeded(presenter.StageSuccess{Name: "preflight", Key: "preflight", Detail: preflightDetail})
	r.ShowPlan(typicalPlan(map[string]time.Duration{"pre_tag": secs(preTagTypical), "notes": secs(40)}, secs(8), true))
	r.StageStarted(notesStarted())
	r.clock.Advance(secs(10))
	r.ticks.tick(t)
	if got := timeOn(t, r, "v1.4.0"); got != "10s / ~48s" {
		t.Errorf("the end station reads %q, want 10s / ~48s", got)
	}
}

// messageTimed drives a commit to its message written in 2s and shown for review.
func messageTimed(r *railTerm) {
	commitRun(r)
	r.StageStarted(presenter.StageStart{Name: "commit message", Key: "message", Blocking: true, Text: "writing the commit message…"})
	r.clock.Advance(secs(2))
	r.StageSucceeded(presenter.StageSuccess{Name: "commit message", Key: "message", Blocking: true, Elapsed: secs(2), Detail: "written"})
	r.ShowMessage(presenter.Message{Title: "commit message", Body: "feat: retry deliveries\n"})
}

func TestRailRunClock_StandsStillWhileAQuestionWaits_ThenGoesOnFromWhereItStood(t *testing.T) {
	t.Parallel()
	in := answers("y\n")
	r := newRailTerm(t, 80, 24, in)
	messageTimed(r)
	in.asked = func(int) {
		r.clock.Advance(10 * time.Minute)
		r.Warn(presenter.Warning{Label: "editor", Message: "could not launch editor"})
		if got := timeOn(t, r, "main"); got != "2s" {
			t.Errorf("ten minutes into the question the run's clock reads %q, want it still at 2s", got)
		}
	}
	_, _ = r.Prompt(commitGate())
	r.clock.Advance(secs(1))
	r.StageStarted(presenter.StageStart{Name: "commit", Key: "commit", Blocking: true, Text: "committing…"})
	if got := timeOn(t, r, "main"); got != "3s" {
		t.Errorf("a second after the answer the run's clock reads %q, want 3s", got)
	}
}

func TestRailRunClock_StandsStillWhileTheEditorHasTheTerminal(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 80, 24, answers())
	messageTimed(r)
	r.SuspendSpinner()
	r.clock.Advance(time.Minute)
	r.ResumeSpinner()
	if got := timeOn(t, r, "main"); got != "2s" {
		t.Errorf("back from the editor the run's clock reads %q, want it still at 2s", got)
	}
	r.clock.Advance(secs(1))
	r.StageStarted(presenter.StageStart{Name: "commit", Key: "commit", Blocking: true, Text: "committing…"})
	if got := timeOn(t, r, "main"); got != "3s" {
		t.Errorf("a second later the run's clock reads %q, want 3s", got)
	}
}

func TestRailRunClock_TheCloseShowsTheRunsTimeAlone(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 80, 24, answers("y\n"))
	estimating(r, r.clock, estimatedPlan())
	r.clock.Advance(secs(72))
	r.RunFinished(presenter.RunResult{
		Project: "pigeon", Version: "1.4.0", Outcome: presenter.OutcomeReleased,
		End: presenter.Station{Name: "v1.4.0", Detail: "released"}, Elapsed: secs(74.3),
	})
	if got := timeOn(t, r, "v1.4.0"); got != "1m 14s" {
		t.Errorf("the end station reads %q, want the run's time alone, 1m 14s", got)
	}
}

func TestRailEstimate_BelowSeventyColumnsTheEstimatesAndTheRunClockDrop(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 69, 30, answers("y\n"))
	estimating(r, r.clock, estimatedPlan())
	r.clock.Advance(secs(72))
	r.ticks.tick(t)
	for _, line := range r.screen(t) {
		if strings.Contains(line, "/ ~") || strings.Contains(line, "1m 1") {
			t.Errorf("at 69 columns the row %q carries a time", line)
		}
	}
	if got := timeOn(t, r, "v1.4.0"); got != "v1.4.0" {
		t.Errorf("the end station reads %q, want its name alone", got)
	}
}

func TestPlain_IgnoresTheRailsEstimates(t *testing.T) {
	t.Parallel()
	plan := func(estimated bool) string {
		var out bytes.Buffer
		p := presenter.NewPlainPresenter(&out, &bytes.Buffer{})
		pl := typicalPlan(nil, 0, false)
		if estimated {
			pl = estimatedPlan()
		}
		pl.Quiet = false
		pl.Steps = []presenter.PlanStep{{Verb: "tag", Target: "v1.4.0"}}
		p.ShowPlan(pl)
		return out.String()
	}
	if with, without := plan(true), plan(false); with != without {
		t.Errorf("plain writes %q for a plan with estimates, want %q as without", with, without)
	}
}

// estimates draws a release with history 100 columns wide: pre_tag running 1m 12s
// into its ~3m 10s, then past it, the check running under the 10s an estimate needs,
// and the notes running in parts, each with the end station's run work against its
// projected total; and a commit, which has no estimates, its message running, then
// its review's question waiting, the run's clock standing still under it.
func estimates(t *testing.T, drawn map[string]string) {
	r := newRailTerm(t, 100, 40, answers("y\n"))
	estimating(r, r.clock, estimatedPlan())
	r.clock.Advance(secs(72))
	r.ticks.tick(t)
	drawn["estimate-running-100"] = r.frame(t)
	r.clock.Advance(secs(178))
	r.ticks.tick(t)
	drawn["estimate-overrun-100"] = r.frame(t)
	r.StageSucceeded(presenter.StageSuccess{
		Name: "pre_tag", Key: "pre_tag", Blocking: true, Elapsed: secs(249.8),
		Detail: "npm ci && npm run build", Commit: "chore(release): pre-tag artifacts",
	})
	r.StageStarted(notesStarted())
	r.NotesChecking(presenter.NotesCheck{Key: "check"})
	r.clock.Advance(secs(3))
	r.ticks.tick(t)
	drawn["estimate-under-floor-100"] = r.frame(t)
	r.clock.Advance(secs(1.4))
	r.NotesChecked(presenter.NotesCheck{Key: "check", Elapsed: secs(4.4), Detail: "nothing to leave out"})
	r.StageStarted(notesRestarted())
	r.NotesProgress(presenter.NotesProgress{PromptBytes: 412_000, Parts: 4, Done: 2})
	r.clock.Advance(secs(20))
	r.ticks.tick(t)
	drawn["estimate-projected-100"] = r.frame(t)

	in := answers("y\n")
	c := newRailTerm(t, 100, 40, in)
	commitRun(c)
	c.StageStarted(presenter.StageStart{Name: "commit message", Key: "message", Blocking: true, Text: "writing the commit message…"})
	c.clock.Advance(secs(2.5))
	c.ticks.tick(t)
	drawn["run-clock-100"] = c.frame(t)
	c.StageSucceeded(presenter.StageSuccess{Name: "commit message", Key: "message", Blocking: true, Elapsed: secs(2.5), Detail: "written"})
	c.ShowMessage(presenter.Message{Title: "commit message", Body: "feat: retry deliveries\n"})
	in.asked = func(int) {
		c.clock.Advance(10 * time.Minute)
		c.Warn(presenter.Warning{Label: "editor", Message: "could not launch editor"})
		drawn["run-clock-asked-100"] = c.frame(t)
	}
	_, _ = c.Prompt(commitGate())
}

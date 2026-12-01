package presenter

import "time"

// stopwatch counts work: it stands still while stopped and goes on from where it
// stood, so it never counts the time it stood.
type stopwatch struct {
	// from is when it would have started had it never stood still; stopped is when it
	// last stood still, zero while it runs.
	from, stopped time.Time
}

// start sets it going at now, from nothing.
func (w *stopwatch) start(now time.Time) { *w = stopwatch{from: now} }

// stop stands it still at now; one already still stays where it stood.
func (w *stopwatch) stop(now time.Time) {
	if w.stopped.IsZero() {
		w.stopped = now
	}
}

// resume sets it going again at now from where it stood; one going goes on.
func (w *stopwatch) resume(now time.Time) {
	if !w.stopped.IsZero() {
		w.from = w.from.Add(now.Sub(w.stopped))
		w.stopped = time.Time{}
	}
}

// read is the work counted at now.
func (w stopwatch) read(now time.Time) time.Duration {
	if !w.stopped.IsZero() {
		now = w.stopped
	}
	return now.Sub(w.from)
}

// estimateFloor is the least typical time a running stage shows beside its own: a
// shorter stage is over before its estimate would tell the reader anything.
const estimateFloor = 10 * time.Second

// runningTime is a running stage's time, work so far, against its typical time where
// that, to the nearest second, is estimateFloor or more.
func runningTime(work, typical time.Duration) string {
	typical = typical.Round(time.Second)
	if typical < estimateFloor {
		return liveTime(work)
	}
	return against(work, typical)
}

// against is work so far against the estimate of its whole, both in the live clock's
// whole seconds, cut alike: "1m 12s / ~3m 10s". So a projected total that has nothing
// left beyond the work reads the same as the work.
func against(work, estimate time.Duration) string {
	return liveTime(work) + " / ~" + liveTime(estimate)
}

// timing is what the plan knows of the run's time, and the work its stages did:
// typical, by key, each planned stage's typical time where it has one; rest, the
// run's usual work outside those stages; estimated, whether the run's total may be
// projected from them; and worked, by key, the engine-measured work of the stage's
// nodes that have settled.
type timing struct {
	typical   map[string]time.Duration
	rest      time.Duration
	estimated bool
	worked    map[string]time.Duration
}

func newTiming() timing {
	return timing{typical: map[string]time.Duration{}, worked: map[string]time.Duration{}}
}

// plan takes what p knows of the run's time: the last plan's word stands.
func (t *timing) plan(p Plan) {
	t.rest, t.estimated = p.Rest, p.Estimated
	for _, s := range p.Stages {
		if s.Typical > 0 {
			t.typical[s.Key] = s.Typical
		} else {
			delete(t.typical, s.Key)
		}
	}
}

// stageWork is a stage with a typical time as the run stands: to come, running for
// live on its node's clock, or neither, over or passed by; worked is the
// engine-measured work of its nodes that have ended.
type stageWork struct {
	typical         time.Duration
	toCome, running bool
	live, worked    time.Duration
}

// projected is the run's total work as it stands at runWork: the work done, each
// running stage's typical time left (none once it has run past it), each stage to
// come's typical time, and the rest's, the run's usual work outside those stages,
// left. The rest done is the run's work less the stages', never below none: a stage
// measured past the run's own clock leaves the rest all to do, not more.
func projected(runWork, rest time.Duration, stages []stageWork) time.Duration {
	total, restDone := runWork, runWork
	for _, s := range stages {
		restDone -= s.worked + s.live
		switch {
		case s.running:
			total += max(s.typical-s.live, 0)
		case s.toCome:
			total += s.typical
		}
	}
	return total + max(rest-max(restDone, 0), 0)
}

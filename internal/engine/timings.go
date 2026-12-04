package engine

import (
	"strings"
	"time"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/hooks"
	"mint/internal/presenter"
	"mint/internal/timings"
)

// Timings is the engine's seam onto the per-releasable history of how long a release's
// stages take, a repo released whole being one releasable: Load reads a releasable's,
// never nil and empty where it has none, and Save writes it back. It is defined HERE (the
// consumer) per the accept-interfaces convention; timings.Store satisfies it.
type Timings interface {
	Load(releasable timings.Releasable) *timings.History
	Save(releasable timings.Releasable, h *timings.History) error
}

// The series of the run's rest, its work outside the stages it times: a dry run keeps
// its own, as it does less of mint's own work.
const (
	restSeries       = "rest"
	dryRunRestSeries = "rest-dry-run"
)

// stageTimes is what a release knows of its stages' times: the history it loaded,
// the stages it times this run, and what each took. It only ever adds what the run
// measured, so it never fails, warns or slows the run. A nil stageTimes, a run with no
// history to keep, knows nothing and records nothing.
type stageTimes struct {
	store Timings
	// releasable is the releasable released, which its history is kept by, so each
	// releasable's stages are timed apart.
	releasable gitrepo.Releasable
	history    *timings.History
	// timed is each stage the run times, by key, with the fingerprint its samples are
	// taken under: its hook's command, or "" for a stage that runs no hook. rest is the
	// series the run's rest goes in.
	timed map[string]string
	rest  string
	// samples are the times of the timed stages that succeeded, by key, and worked the
	// summed time of every timed stage that ran, however it ended.
	samples map[string]time.Duration
	worked  time.Duration
	// skewed marks a rest that is no measure of the run's usual work: a step it covers
	// warned.
	skewed bool
}

// newStageTimes keeps a run's stage times in store, nil where there is none.
func newStageTimes(store Timings) *stageTimes {
	if store == nil {
		return nil
	}
	return &stageTimes{store: store, samples: map[string]time.Duration{}}
}

// load reads releasable's history once the run knows its releasable.
func (t *stageTimes) load(releasable gitrepo.Releasable) {
	if t == nil {
		return
	}
	t.releasable, t.history = releasable, t.store.Load(releasable)
}

// expect sets the stages the run times, by key, each with its fingerprint, and the
// series its rest goes in.
func (t *stageTimes) expect(timed map[string]string, rest string) {
	if t == nil {
		return
	}
	t.timed, t.rest = timed, rest
}

// typical is the typical time of the stage keyed key, and whether it has one: where
// the run times it and it has history under its fingerprint.
func (t *stageTimes) typical(key string) (time.Duration, bool) {
	if t == nil {
		return 0, false
	}
	fingerprint, timed := t.timed[key]
	if !timed {
		return 0, false
	}
	return t.history.Typical(key, fingerprint)
}

// estimate is plan with what the history knows of the run's time: each stage the run
// times carrying its typical time, the rest's typical time, and Estimated where every
// stage the run times, and its rest, has one.
func (t *stageTimes) estimate(plan presenter.Plan) presenter.Plan {
	if t == nil {
		return plan
	}
	for i, s := range plan.Stages {
		plan.Stages[i].Typical, _ = t.typical(s.Key)
	}
	rest, estimated := t.history.Typical(t.rest, "")
	for key := range t.timed {
		_, known := t.typical(key)
		estimated = estimated && known
	}
	plan.Rest, plan.Estimated = rest, estimated
	return plan
}

// took records that the stage keyed key, where the run times it, took d: its time is
// no part of the run's rest, and, sampled, it succeeded at work its typical time is
// taken from.
func (t *stageTimes) took(key string, d time.Duration, sampled bool) {
	if t == nil {
		return
	}
	if _, timed := t.timed[key]; !timed {
		return
	}
	t.worked += d
	if sampled {
		t.samples[key] = d
	}
}

// skewRest marks the run's rest as no measure of its usual work, for a step it covers
// that warned: its publish.
func (t *stageTimes) skewRest() {
	if t != nil {
		t.skewed = true
	}
}

// save adds the run's samples to the history and writes it, ignoring a failure:
// each stage's that succeeded, and, for a run that landed with its rest unskewed, its
// rest: the run's work less the time of the stages it timed.
func (t *stageTimes) save(work time.Duration, landed bool) {
	if t == nil || t.history == nil {
		return
	}
	for key, d := range t.samples {
		t.history.Add(key, t.timed[key], d)
	}
	if landed && !t.skewed && t.rest != "" {
		t.history.Add(t.rest, "", max(work-t.worked, 0))
	}
	_ = t.store.Save(t.releasable, t.history)
}

// releaseTimed is each stage a release with cfg and opts, its notes taking route,
// times, by key, with the fingerprint its samples are taken under: a hook that runs,
// under its command; the exclusion check and the notes where the AI writes them; and
// the push, which a dry run never makes.
func releaseTimed(cfg config.Config, opts ReleaseOptions, route notesRoute) map[string]string {
	timed := map[string]string{}
	for key, value := range map[string]config.HookValue{
		stagePreflight:   cfg.Release.Hooks.Preflight,
		stagePreTag:      cfg.Release.Hooks.PreTag,
		stagePostRelease: cfg.Release.Hooks.PostRelease,
	} {
		if hookRuns(value, opts.DryRun) {
			timed[key] = fingerprint(value)
		}
	}
	if route.checks {
		timed[stageCheck] = ""
	}
	if route.aiWrites() {
		timed[stageNotes] = ""
	}
	if !opts.DryRun {
		timed[stagePush] = ""
	}
	return timed
}

// restSeriesOf is the series a run's rest goes in: a dry run's own, or a release's.
func restSeriesOf(dryRun bool) string {
	if dryRun {
		return dryRunRestSeries
	}
	return restSeries
}

// fingerprint is a hook's configured value as a stable string, the one its samples
// are taken under: its commands, one per line.
func fingerprint(value config.HookValue) string {
	return strings.Join(hooks.Entries(value), "\n")
}

package engine_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"mint/internal/engine"
	"mint/internal/git"
	"mint/internal/gitrepo"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/release"
	"mint/internal/runner"
	"mint/internal/timings"
)

// timedHooks configures all three hooks, each its own command, the fingerprint its
// samples are taken under.
const timedHooks = "[release.hooks]\npreflight = \"check.sh\"\npre_tag = \"build.sh\"\npost_release = \"notify.sh\"\n"

// The time each piece of a timed release's work takes on its clock: the fetch inside
// preflight's gates, each hook, the check's and the notes' calls, the push and the
// provider release; and each wait on an answer.
const (
	fetchTime       = 1 * time.Second
	preflightTime   = 4 * time.Second
	preTagTime      = 30 * time.Second
	checkTime       = 3 * time.Second
	notesTime       = 20 * time.Second
	pushTime        = 2 * time.Second
	publishTime     = 5 * time.Second
	postReleaseTime = 12 * time.Second
	answerWait      = time.Minute
)

// commandTimes is how long each command takes, by what its command line contains.
var commandTimes = map[string]time.Duration{
	"fetch":           fetchTime,
	"sh -c check.sh":  preflightTime,
	"sh -c build.sh":  preTagTime,
	"push --atomic":   pushTime,
	"release create":  publishTime,
	"sh -c notify.sh": postReleaseTime,
}

// clockedRunner is a FakeRunner whose commands each take, on clock, the time
// commandTimes gives what its command line contains, none where it contains none, and
// run what during gives what it contains as they do.
type clockedRunner struct {
	*runner.FakeRunner
	clock  *manualClock
	during map[string]func()
}

func (r clockedRunner) spend(name string, args []string) {
	line := name + " " + strings.Join(args, " ")
	for part, f := range r.during {
		if strings.Contains(line, part) {
			f()
		}
	}
	for part, d := range commandTimes {
		if strings.Contains(line, part) {
			r.clock.advance(d)
		}
	}
}

func (r clockedRunner) RunWith(ctx context.Context, stdin io.Reader, name string, args ...string) (runner.Result, error) {
	r.spend(name, args)
	return r.FakeRunner.RunWith(ctx, stdin, name, args...)
}

func (r clockedRunner) Run(ctx context.Context, name string, args ...string) (runner.Result, error) {
	return r.RunWith(ctx, nil, name, args...)
}

func (r clockedRunner) RunInDir(ctx context.Context, dir string, env []string, name string, args ...string) (runner.Result, error) {
	r.spend(name, args)
	return r.FakeRunner.RunInDir(ctx, dir, env, name, args...)
}

// fakeTimings is a timings store holding one repo's history, as the test seeds it,
// keeping what each save writes, and failing saves with failSave.
type fakeTimings struct {
	history  *timings.History
	saves    int
	savedFor timings.Releasable
	failSave error
}

func (s *fakeTimings) Load(timings.Releasable) *timings.History { return s.history }

func (s *fakeTimings) Save(releasable timings.Releasable, h *timings.History) error {
	s.saves++
	s.savedFor, s.history = releasable, h
	return s.failSave
}

// timedRelease is a prior-tag release of root, every hook configured, its work timed
// on clock by its commands and its AI calls, each question answered with its default
// a minute after it is asked, its stage times kept in store.
type timedRelease struct {
	root  string
	f     *runner.FakeRunner
	clock *manualClock
	rec   *presentertest.RecordingPresenter
	store *fakeTimings
	deps  engine.ReleaseDeps
	opts  engine.ReleaseOptions
	// during is what runs as a command runs, by what its command line contains, and ctx
	// the context the release runs under, the test's where nil.
	during map[string]func()
	ctx    context.Context
}

// timedMode is how a timed release's notes are written and what it does: the git
// its notes read, and its options.
type timedMode struct {
	dryRun bool
	notes  func(f *runner.FakeRunner)
	opts   func(t *testing.T, o *engine.ReleaseOptions)
}

// The timed release's modes.
var (
	timedAI     = timedMode{notes: seedNormalAINotes, opts: func(*testing.T, *engine.ReleaseOptions) {}}
	timedDryRun = timedMode{dryRun: true, notes: seedNormalAINotes, opts: func(_ *testing.T, o *engine.ReleaseOptions) { o.DryRun = true }}
	timedNoAI   = timedMode{
		notes: func(f *runner.FakeRunner) {
			f.SeedSequence("git", ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)) // diff, then log --format=%s
		},
		opts: func(_ *testing.T, o *engine.ReleaseOptions) { o.NoAI = true },
	}
	timedNotesFile = timedMode{
		notes: func(*runner.FakeRunner) {},
		opts: func(t *testing.T, o *engine.ReleaseOptions) {
			o.NotesFile = writeNotesFile(t, t.TempDir(), "notes.md", suppliedBody)
		},
	}
)

// newTimedRelease is a timed release in mode over history.
func newTimedRelease(t *testing.T, mode timedMode, history *timings.History) *timedRelease {
	t.Helper()
	r := &timedRelease{
		root:  t.TempDir(),
		f:     runner.NewFakeRunner(),
		clock: &manualClock{now: railEpoch},
		rec:   &presentertest.RecordingPresenter{},
		store: &fakeTimings{history: history},
		opts:  priorTagNormalAIOptions(),
	}
	writeConfig(t, r.root, timedHooks)
	seedPriorTagReadGates(r.f, r.root, "main")
	if !mode.dryRun {
		r.f.SeedSequence("git", ScriptedOut("")) // status --porcelain after pre_tag: clean
	}
	mode.notes(r.f)
	if !mode.dryRun {
		seedRecordTagPush(r.f, r.root)
		r.f.Seed("gh", runner.Result{}, nil)
	}
	r.f.Seed("sh", runner.Result{}, nil)
	answeringSlowly(r.rec, r.clock)
	r.during = map[string]func(){}
	run := clockedRunner{FakeRunner: r.f, clock: r.clock, during: r.during}
	mut := git.NewMutator(run)
	r.deps = engine.ReleaseDeps{
		Presenter: r.rec,
		Runner:    run,
		Mutator:   mut,
		Releaser:  release.NewReleaser(mut),
		Clock:     r.clock.Now,
		Transport: timedTransport{clock: r.clock, check: "none", checkTime: checkTime, notesTime: notesTime},
		Timings:   r.store,
	}
	mode.opts(t, &r.opts)
	return r
}

// run runs the release, returning its error.
func (r *timedRelease) run(t *testing.T) error {
	t.Helper()
	ctx := r.ctx
	if ctx == nil {
		ctx = t.Context()
	}
	return engine.Release(ctx, r.deps, r.opts)
}

// landed runs the release, failing the test unless it lands.
func (r *timedRelease) landed(t *testing.T) {
	t.Helper()
	if err := r.run(t); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}
}

// recorded is each series' one sample in the history the run saved, by series, under
// the fingerprints fingerprints gives a hook's series ("" for the rest), found
// false for a series with none.
func (r *timedRelease) recorded(t *testing.T) map[string]time.Duration {
	t.Helper()
	if r.store.saves != 1 || r.store.savedFor != (gitrepo.Releasable{Root: r.root}) {
		t.Fatalf("saves = %d for %+v, want one for the repo %q", r.store.saves, r.store.savedFor, r.root)
	}
	got := map[string]time.Duration{}
	for _, series := range []string{"preflight", "pre_tag", "check", "notes", "push", "post_release", "rest", "rest-dry-run"} {
		if d, ok := r.store.history.Typical(series, fingerprints[series]); ok {
			got[series] = d
		}
	}
	return got
}

// fingerprints is the fingerprint each hook's series is taken under in a timed
// release: its command.
var fingerprints = map[string]string{"preflight": "check.sh", "pre_tag": "build.sh", "post_release": "notify.sh"}

// assertRecorded fails unless the run recorded exactly want, a sample by series.
func assertRecorded(t *testing.T, got, want map[string]time.Duration) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("recorded %v, want %v", got, want)
		return
	}
	for series, d := range want {
		if got[series] != d {
			t.Errorf("recorded %v, want %v", got, want)
			return
		}
	}
}

func TestRelease_Timings_ALandedReleaseRecordsEachStagesTimeAndTheRest(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	r.landed(t)

	assertRecorded(t, r.recorded(t), map[string]time.Duration{
		"preflight":    fetchTime + preflightTime,
		"pre_tag":      preTagTime,
		"check":        checkTime,
		"notes":        notesTime,
		"push":         pushTime,
		"post_release": postReleaseTime,
		// The work outside the stages it timed: the provider release.
		"rest": publishTime,
	})
}

func TestRelease_Timings_ADryRunRecordsItsCheckItsNotesAndItsOwnRest(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedDryRun, new(timings.History))
	r.landed(t)

	assertRecorded(t, r.recorded(t), map[string]time.Duration{
		"check": checkTime,
		"notes": notesTime,
		// Preflight runs no hook in a dry run, so its fetch is the rest's.
		"rest-dry-run": fetchTime,
	})
}

func TestRelease_Timings_NotesTheAIDidNotWriteOnTheRunAreNoSample(t *testing.T) {
	t.Parallel()

	hooksPushAndRest := map[string]time.Duration{
		"preflight":    fetchTime + preflightTime,
		"pre_tag":      preTagTime,
		"push":         pushTime,
		"post_release": postReleaseTime,
		"rest":         publishTime,
	}
	for _, tc := range []struct {
		name string
		mode timedMode
	}{
		{name: "--no-ai", mode: timedNoAI},
		{name: "--notes-file", mode: timedNotesFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newTimedRelease(t, tc.mode, new(timings.History))
			r.landed(t)

			assertRecorded(t, r.recorded(t), hooksPushAndRest)
		})
	}
}

// TestRelease_Timings_NotesReusedFromTheCacheAreNoSample pins that notes the cache
// held are no sample of the AI's time, while the check, which ran, is; the notes'
// own time stays out of the rest.
func TestRelease_Timings_NotesReusedFromTheCacheAreNoSample(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedMode{
		notes: func(f *runner.FakeRunner) { f.SeedSequence("git", ScriptedOut(priorTagDiff)) },
		opts:  func(*testing.T, *engine.ReleaseOptions) {},
	}, new(timings.History))
	cacheBase := t.TempDir()
	seedCacheEntry(t, cacheBase, r.root, priorTagDiff, "1.2.4", aiBody)
	r.deps.NoteCache = notescache.NewStore(cacheBase, func() time.Time { return cacheWriteClock })
	r.landed(t)

	got := r.recorded(t)
	if _, sampled := got["notes"]; sampled {
		t.Errorf("recorded the notes at %v, want no sample for notes reused from the cache", got["notes"])
	}
	if got["check"] != checkTime || got["rest"] != publishTime {
		t.Errorf("recorded %v, want the check at %v and the rest at %v", got, checkTime, publishTime)
	}
}

func TestRelease_Timings_AFailedStageRecordsNothing_TheStagesBeforeItStand(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	r.f.SeedSequence("sh", ScriptedOut(""), ScriptedNonZero()) // preflight's hook passes, pre_tag's fails

	if err := r.run(t); err == nil {
		t.Fatal("Release returned nil, want the pre_tag hook's failure")
	}

	// No rest either: the run never landed.
	assertRecorded(t, r.recorded(t), map[string]time.Duration{"preflight": fetchTime + preflightTime})
}

// TestRelease_Timings_APostReleaseThatWarnedIsNoSample pins that a warned post_release
// is no sample, while the run, which landed, keeps the rest, its hook's time no part of
// it.
func TestRelease_Timings_APostReleaseThatWarnedIsNoSample(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	r.f.SeedSequence("sh", ScriptedOut(""), ScriptedOut(""), ScriptedNonZero()) // post_release's hook fails
	r.landed(t)

	got := r.recorded(t)
	if _, sampled := got["post_release"]; sampled {
		t.Errorf("recorded the post_release at %v, want no sample for a hook that warned", got["post_release"])
	}
	if got["rest"] != publishTime {
		t.Errorf("recorded the rest at %v, want %v, the hook's time left out", got["rest"], publishTime)
	}
}

// TestRelease_Timings_ASaveThatFailsNeitherFailsNorWarnsTheRun pins timings as best
// effort: a history that can't be written changes nothing the run shows.
func TestRelease_Timings_ASaveThatFailsNeitherFailsNorWarnsTheRun(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	r.store.failSave = errors.New("disk full")
	r.landed(t)

	if got := countKind(r.rec, presentertest.KindWarn); got != 0 {
		t.Errorf("warnings = %d, want none for a history that couldn't be saved", got)
	}
}

// TestRelease_Timings_NoStoreLeavesThePlanUnestimated pins that a release with no
// history to keep times nothing and estimates nothing.
func TestRelease_Timings_NoStoreLeavesThePlanUnestimated(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, nil)
	r.deps.Timings = nil
	r.landed(t)

	if got := timedPlan(t, r.rec); got.Estimated || got.Rest != 0 || len(typicalsOf(got)) != 0 {
		t.Errorf("plan = %+v, want no typical times and no estimate", got)
	}
}

// fullHistory is a history with every series of a timed release.
func fullHistory() *timings.History {
	h := new(timings.History)
	for series, d := range map[string]time.Duration{
		"preflight": 50 * time.Second, "pre_tag": 190 * time.Second, "check": 5 * time.Second,
		"notes": 40 * time.Second, "push": 3 * time.Second, "post_release": 12 * time.Second,
		"rest": 8 * time.Second, "rest-dry-run": 2 * time.Second,
	} {
		h.Add(series, fingerprints[series], d)
	}
	return h
}

// timedPlan is the plan the run laid its stages out in.
func timedPlan(t *testing.T, rec *presentertest.RecordingPresenter) presenter.Plan {
	t.Helper()
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindShowPlan && len(ev.ShowPlan.Stages) > 0 {
			return ev.ShowPlan
		}
	}
	t.Fatalf("no plan of stages; kinds = %v", rec.Kinds())
	return presenter.Plan{}
}

// typicalsOf is each stage of plan that carries a typical time, by key.
func typicalsOf(plan presenter.Plan) map[string]time.Duration {
	got := map[string]time.Duration{}
	for _, s := range plan.Stages {
		if s.Typical != 0 {
			got[s.Key] = s.Typical
		}
	}
	return got
}

// preflightTypical is the typical time preflight's first start carried.
func preflightTypical(t *testing.T, rec *presentertest.RecordingPresenter) time.Duration {
	t.Helper()
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindStageStarted && ev.StageStarted.Key == "preflight" {
			return ev.StageStarted.Typical
		}
	}
	t.Fatalf("preflight never started; kinds = %v", rec.Kinds())
	return 0
}

func TestRelease_Timings_ThePlanCarriesTheTypicalTimeOfEachStageTheRunTimes(t *testing.T) {
	t.Parallel()

	everyStage := map[string]time.Duration{
		"preflight": 50 * time.Second, "pre_tag": 190 * time.Second, "check": 5 * time.Second,
		"notes": 40 * time.Second, "push": 3 * time.Second, "post_release": 12 * time.Second,
	}
	hooksAndPush := map[string]time.Duration{
		"preflight": 50 * time.Second, "pre_tag": 190 * time.Second, "push": 3 * time.Second, "post_release": 12 * time.Second,
	}
	for _, tc := range []struct {
		name      string
		mode      timedMode
		history   func() *timings.History
		typicals  map[string]time.Duration
		rest      time.Duration
		estimated bool
		preflight time.Duration
	}{
		{
			name: "history of every stage", mode: timedAI, history: fullHistory,
			typicals: everyStage, rest: 8 * time.Second, estimated: true, preflight: 50 * time.Second,
		},
		{
			name: "no history", mode: timedAI, history: func() *timings.History { return new(timings.History) },
			typicals: map[string]time.Duration{},
		},
		{
			name: "a changed hook command", mode: timedAI,
			history: func() *timings.History {
				h := fullHistory()
				h.Add("pre_tag", "old-build.sh", 190*time.Second)
				return h
			},
			typicals: map[string]time.Duration{
				"preflight": 50 * time.Second, "check": 5 * time.Second, "notes": 40 * time.Second,
				"push": 3 * time.Second, "post_release": 12 * time.Second,
			},
			rest: 8 * time.Second, preflight: 50 * time.Second,
		},
		{
			name: "no history of the rest", mode: timedAI,
			history: func() *timings.History {
				h := fullHistory()
				h.Add("rest", "other", time.Second)
				return h
			},
			typicals: everyStage, preflight: 50 * time.Second,
		},
		{
			name: "a dry run: no hooks, no push, a rest of its own", mode: timedDryRun, history: fullHistory,
			typicals: map[string]time.Duration{"check": 5 * time.Second, "notes": 40 * time.Second},
			rest:     2 * time.Second, estimated: true,
		},
		{
			name: "--no-ai: no check, no notes", mode: timedNoAI, history: fullHistory,
			typicals: hooksAndPush, rest: 8 * time.Second, estimated: true, preflight: 50 * time.Second,
		},
		{
			name: "--notes-file: no check, no notes", mode: timedNotesFile, history: fullHistory,
			typicals: hooksAndPush, rest: 8 * time.Second, estimated: true, preflight: 50 * time.Second,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newTimedRelease(t, tc.mode, tc.history())
			r.landed(t)

			plan := timedPlan(t, r.rec)
			assertRecordedTypicals(t, typicalsOf(plan), tc.typicals)
			if plan.Rest != tc.rest || plan.Estimated != tc.estimated {
				t.Errorf("plan's rest %v, estimated %v; want %v, %v", plan.Rest, plan.Estimated, tc.rest, tc.estimated)
			}
			if got := preflightTypical(t, r.rec); got != tc.preflight {
				t.Errorf("preflight started with a typical time of %v, want %v", got, tc.preflight)
			}
		})
	}
}

func assertRecordedTypicals(t *testing.T, got, want map[string]time.Duration) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("plan's typical times = %v, want %v", got, want)
		return
	}
	for key, d := range want {
		if got[key] != d {
			t.Errorf("plan's typical times = %v, want %v", got, want)
			return
		}
	}
}

// TestRelease_TheRunsTimeLeavesOutEveryWaitOnAnAnswer pins the run's time as its work:
// the version question and three answers at the review, each a minute, and five minutes
// in the editor, are none of it.
func TestRelease_TheRunsTimeLeavesOutEveryWaitOnAnAnswer(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	answers := []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceEdit, presenter.ChoiceYes}
	r.rec.PromptResult = func(presenter.Gate) (presenter.Choice, error) {
		r.clock.advance(answerWait)
		c := answers[0]
		answers = answers[1:]
		return c, nil
	}
	r.deps.Editor = slowEditor{clock: r.clock, spent: 5 * time.Minute}
	r.landed(t)

	fin, _ := r.rec.At(len(r.rec.Events) - 1)
	want := fetchTime + preflightTime + preTagTime + checkTime + notesTime + pushTime + publishTime + postReleaseTime
	if fin.Kind != presentertest.KindRunFinished || fin.RunFinished.Elapsed != want {
		t.Errorf("run closed with %+v, want its work alone, %v", fin, want)
	}
}

func TestRelease_PreflightSettlesTimedWhereItsHookRan(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		mode timedMode
		want string
	}{
		{name: "its hook ran", mode: timedAI, want: "preflight: tree clean, on main, v1.2.4 free, origin in sync, gh signed in (5.0s)\n"},
		{name: "a dry run skips it", mode: timedDryRun, want: "preflight: tree clean, on main, v1.2.4 free, origin in sync\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			r := newTimedRelease(t, tc.mode, new(timings.History))
			r.deps.Presenter = presenter.NewPlainPresenterWithInput(&out, io.Discard, strings.NewReader("y\ny\n"))
			r.landed(t)

			if !strings.Contains(out.String(), tc.want) {
				t.Errorf("plain's run =\n%s\nwant the preflight line %q", out.String(), tc.want)
			}
		})
	}
}

// TestRelease_APreflightWhoseHookRanFailsWithItsTime pins a timed preflight's failure
// carrying its time on the rail, as pre_tag's does.
func TestRelease_APreflightWhoseHookRanFailsWithItsTime(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	r.f.SeedSequence("sh", ScriptedNonZero()) // the preflight hook fails

	if err := r.run(t); err == nil {
		t.Fatal("Release returned nil, want the preflight hook's failure")
	}

	failures := failedStages(r.rec)
	if len(failures) != 1 || failures[0].Key != "preflight" || failures[0].Elapsed != fetchTime+preflightTime {
		t.Errorf("failures = %+v, want preflight's one, timed at %v", failures, fetchTime+preflightTime)
	}
}

// failedStages is every StageFailed rec holds, in order.
func failedStages(rec *presentertest.RecordingPresenter) []presenter.StageFailure {
	var failures []presenter.StageFailure
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindStageFailed {
			failures = append(failures, ev.StageFailed)
		}
	}
	return failures
}

// TestRelease_Timings_ARunWhosePublishWarnedKeepsNoRest pins the rest as a measure of a
// clean run: a provider release that failed, however long it took, sits inside the
// rest, so the run records none, while the stages it timed stand.
func TestRelease_Timings_ARunWhosePublishWarnedKeepsNoRest(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	r.f.SeedSequence("gh", ScriptedOut(""), ScriptedNonZero()) // auth status, then release create fails
	r.landed(t)

	if got := countKind(r.rec, presentertest.KindWarn); got != 1 {
		t.Fatalf("warnings = %d, want the publish's one", got)
	}
	assertRecorded(t, r.recorded(t), map[string]time.Duration{
		"preflight":    fetchTime + preflightTime,
		"pre_tag":      preTagTime,
		"check":        checkTime,
		"notes":        notesTime,
		"push":         pushTime,
		"post_release": postReleaseTime,
	})
}

// TestRelease_Timings_ARunInterruptedPastThePushKeepsNoRest pins that a run whose
// context was cancelled, which still lands once past the push, records no rest: its
// work was cut short.
func TestRelease_Timings_ARunInterruptedPastThePushKeepsNoRest(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.ctx = ctx
	r.during["release create"] = cancel
	r.landed(t)

	if got, kept := r.recorded(t)["rest"]; kept {
		t.Errorf("recorded the rest at %v, want none for an interrupted run", got)
	}
}

// TestRelease_Timings_TheCheckIsASampleWhereItsCallFinished pins the check's sample on
// how its call ended: one that answered is a sample, whatever it flagged; one whose
// answer was unusable, or that the run's interrupt cancelled, is none.
func TestRelease_Timings_TheCheckIsASampleWhereItsCallFinished(t *testing.T) {
	t.Parallel()

	designNotes := timedMode{
		notes: func(f *runner.FakeRunner) {
			seedCommitsBehind(f)
			f.SeedSequence("git",
				ScriptedOut(exportGoDiff+designDocDiff),
				ScriptedOut("M\tsrc/export.go\nA\tdocs/design/export.md\n"),       // diff --name-status
				ScriptedOut("1\t1\tsrc/export.go\n1\t0\tdocs/design/export.md\n"), // diff --numstat
			)
		},
		opts: func(*testing.T, *engine.ReleaseOptions) {},
	}
	for _, tc := range []struct {
		name    string
		mode    timedMode
		answer  func() (string, error)
		landed  bool
		sampled bool
	}{
		{name: "nothing to leave out", mode: timedAI, answer: answering("none"), landed: true, sampled: true},
		{name: "a path flagged", mode: designNotes, answer: answering(designDocAnswer), landed: true, sampled: true},
		{name: "an unusable answer", mode: timedAI, answer: answering("no paths here"), landed: true},
		{name: "cancelled", mode: timedAI, answer: func() (string, error) { return "", context.Canceled }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newTimedRelease(t, tc.mode, new(timings.History))
			r.deps.Transport = transportFunc(func(_ context.Context, prompt string) (string, error) {
				if isCheckPrompt(prompt) {
					r.clock.advance(checkTime)
					return tc.answer()
				}
				r.clock.advance(notesTime)
				return aiBody, nil
			})
			if err := r.run(t); (err == nil) != tc.landed {
				t.Fatalf("Release returned %v, want landed %v", err, tc.landed)
			}

			if got, sampled := r.recorded(t)["check"]; sampled != tc.sampled || (sampled && got != checkTime) {
				t.Errorf("check recorded %v (%v), want sampled %v at its call's %v", got, sampled, tc.sampled, checkTime)
			}
		})
	}
}

// answering is a check's call that answers answer.
func answering(answer string) func() (string, error) {
	return func() (string, error) { return answer, nil }
}

// TestRelease_Timings_AnRAtTheReviewIsNeitherTheNotesSampleNorTheRest pins that the
// notes an r writes again are no part of the notes' sample, the first writing's, nor
// of the rest.
func TestRelease_Timings_AnRAtTheReviewIsNeitherTheNotesSampleNorTheRest(t *testing.T) {
	t.Parallel()

	r := newTimedRelease(t, timedAI, new(timings.History))
	answers := []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceRegen, presenter.ChoiceYes}
	r.rec.PromptResult = func(presenter.Gate) (presenter.Choice, error) {
		r.clock.advance(answerWait)
		c := answers[0]
		answers = answers[1:]
		return c, nil
	}
	r.rec.AskLineResult = func(string) (string, error) {
		r.clock.advance(answerWait)
		return "shorter", nil
	}
	r.deps.StdinInteractive = true
	r.deps.Regenerator = slowRegenerator{clock: r.clock, work: 7 * time.Second}
	r.landed(t)

	got := r.recorded(t)
	if got["notes"] != notesTime || got["rest"] != publishTime {
		t.Errorf("recorded %v, want the notes at %v and the rest at %v, the r's 7s in neither", got, notesTime, publishTime)
	}
}

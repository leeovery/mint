package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"mint/internal/engine"
	"mint/internal/notes"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/publish"
	"mint/internal/runner"
	"mint/internal/version"
)

// interruptedRead is a runner on which a Ctrl-C lands while git reads one argv, read:
// the run's context is cancelled as the read runs, and the read returns the cancel as
// the runner returns a child the interrupt killed.
type interruptedRead struct {
	*runner.FakeRunner
	read   []string
	cancel context.CancelFunc
}

func (r *interruptedRead) RunInDir(ctx context.Context, dir string, env []string, name string, args ...string) (runner.Result, error) {
	if name != "git" || !slices.Equal(args, r.read) {
		return r.FakeRunner.RunInDir(ctx, dir, env, name, args...)
	}
	if _, err := r.FakeRunner.RunInDir(ctx, dir, env, name, args...); err != nil {
		return runner.Result{}, err
	}
	r.cancel()
	return runner.Result{}, fmt.Errorf("running %q: %w", name, ctx.Err())
}

// interruptingLeftOut is deps over f whose left-out read of priorTag..HEAD is
// interrupted, and the context the interrupt cancels.
func interruptingLeftOut(t *testing.T, deps engine.ReleaseDeps, f *runner.FakeRunner) (engine.ReleaseDeps, context.Context) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	read := leftOutArgs(priorTag+"..HEAD", ".")
	seedLeftOut(f, priorTag+"..HEAD", ".", ".github/workflows/build.yml")
	deps.Runner = &interruptedRead{FakeRunner: f, read: read, cancel: cancel}
	return deps, ctx
}

// A Ctrl-C while the run reads what the exclusions left out ends the run as a cancel:
// the review's node fails as interrupted, the notes it was read for never show, and the
// release runs nothing after the read. Each body shown reads it while it has not
// been read, so a Ctrl-C lands there wherever the maintenance line first shows: as the
// notes first show, unasked under -y too, or once an edit or an r makes them one line.
func TestRelease_ACtrlCDuringTheLeftOutRead_EndsTheRunAsACancel(t *testing.T) {
	t.Parallel()

	const oneLine = "Maintenance release — no user-facing changes\n"
	tests := []struct {
		name    string
		yes     bool
		body    string
		choices []presenter.Choice
		edited  string
		regen   []string
		// shown is how many bodies show before the interrupted one.
		shown int
	}{
		{name: "as the notes first show", body: oneLine, choices: []presenter.Choice{presenter.ChoiceYes}},
		{name: "as the notes first show, unasked under -y", yes: true, body: oneLine},
		{name: "as an edit's notes show", body: railNotes, choices: []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceEdit}, edited: oneLine, shown: 1},
		{name: "as an r's notes show", body: railNotes, choices: []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceRegen}, regen: []string{oneLine}, shown: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeConfig(t, root, githubExcluded)
			f := runner.NewFakeRunner()
			seedReleaseFrom(f, root, "v1.2.3")
			rec := &presentertest.RecordingPresenter{NextChoices: tt.choices}
			deps := newDeps(rec, f)
			deps.Yes = tt.yes
			deps.Editor = &fakeEditor{edited: tt.edited}
			deps.Regenerator = &fakeRegenerator{bodies: tt.regen}
			deps, ctx := interruptingLeftOut(t, deps, f)

			err := engine.Release(ctx, deps, injectedNotes(engine.ReleaseOptions{Bump: version.BumpMinor}, tt.body))

			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Release returned %v, want it to end as a cancel", err)
			}
			assertAbortNonZero(t, err)
			failures := failedStages(rec)
			if len(failures) != 1 || failures[0].Key != "review" || failures[0].Name != "review" || !failures[0].Interrupted {
				t.Errorf("failures = %+v, want the review's node failed as interrupted", failures)
			}
			if shown := shownNotes(rec); len(shown) != tt.shown {
				t.Errorf("notes shown = %+v, want %d: the body read for is never shown", shown, tt.shown)
			}
			if countKind(rec, presentertest.KindWarn) != 0 {
				t.Errorf("events = %v, want no warning: the read the line needs never finished", rec.Kinds())
			}
			if calls := f.Invocations(); !slices.Equal(calls[len(calls)-1].Args, leftOutArgs(priorTag+"..HEAD", ".")) {
				t.Errorf("commands = %v, want none after the interrupted read", commandLines(calls))
			}
		})
	}
}

// A Ctrl-C during the left-out read of a --all version under -y, which asks no review,
// fails that version's node as interrupted, timed and labelled as the batch fails a
// version, and ends the batch, writing no release for it.
func TestRegenerateAll_UnderYes_ACtrlCDuringTheLeftOutRead_EndsTheBatch(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	w := newRegenWorld(t, rec, true)
	w.gh()
	w.cfg.Release.DiffExclude = []string{".github/"}
	read := leftOutArgs("v1.0.0..v1.1.0", ".")
	seedLeftOut(w.f, "v1.0.0..v1.1.0", ".", ".github/workflows/build.yml")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	w.deps.Runner = &interruptedRead{FakeRunner: w.f, read: read, cancel: cancel}
	maintenance := func(context.Context, engine.RegenerateSource, version.Resolution, string, engine.NotesSinks) (string, error) {
		return notes.StubBody(), nil
	}

	err := engine.RegenerateAllRun(ctx, w.deps, allRunAt(w.root, engine.RegenerateAllRunRequest{
		Source:           engine.SourceOf(engine.RegenerateSourceFresh),
		Target:           engine.TargetOf(engine.RegenerateTargetRelease),
		ChangelogEnabled: true,
		Project:          "pigeon",
		Prepare: func(context.Context, engine.RegenerateSource, engine.RegenerateTarget) (engine.BatchRegenerateRequest, publish.Publisher, error) {
			return engine.BatchRegenerateRequest{
				Source:      engine.RegenerateSourceFresh,
				Versions:    resolutions(3),
				Project:     "pigeon",
				TagPrefix:   "v",
				Config:      w.cfg,
				Yes:         true,
				Target:      engine.RegenerateTargetRelease,
				ProduceBody: maintenance,
			}, w.publisher, nil
		},
	}))

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("regenerate --all returned %v, want it to end as a cancel", err)
	}
	failures := failedStages(rec)
	if len(failures) != 1 || failures[0].Key != "v1.1.0" || failures[0].Name != "notes" || !failures[0].Interrupted || failures[0].Elapsed <= 0 {
		t.Errorf("failures = %+v, want v1.1.0's node failed as interrupted, timed and labelled notes, as the batch fails a version", failures)
	}
	for _, inv := range w.f.Invocations() {
		if inv.Name == "gh" && (slices.Contains(inv.Args, "v1.1.0") || slices.Contains(inv.Args, "v1.2.0")) {
			t.Errorf("gh wrote past the cancel: %v", commandLines(w.f.Invocations()))
		}
	}
}

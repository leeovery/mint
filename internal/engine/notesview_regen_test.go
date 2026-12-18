package engine_test

import (
	"context"
	"reflect"
	"testing"

	"mint/internal/engine"
	"mint/internal/notes"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/publish"
	"mint/internal/version"
)

// regenBreaking is the breaking line a minor from 1.0.0 shows, as a regenerate of v1.4.0,
// a minor from v1.3.2, does.
var regenBreaking = &presenter.Breaking{Version: "v2.0.0", Major: true}

// regenerateNotes regenerates v1.4.0 from source to its GitHub release, its notes body,
// the version before it v1.3.2, its config's [release] list leaving out excluded.
func regenerateNotes(t *testing.T, rec *presentertest.RecordingPresenter, yes bool, source engine.RegenerateSource, body string, excluded ...string) *regenWorld {
	t.Helper()
	w := newRegenWorld(t, rec, yes)
	w.gh()
	req := w.single(engine.SourceOf(source), engine.TargetOf(engine.RegenerateTargetRelease))
	req.PreviousTag = "v1.3.2"
	req.Config.Release.DiffExclude = excluded
	req.ProduceBody = func(context.Context, engine.RegenerateSource, engine.NotesSinks) (string, error) { return body, nil }
	if err := w.regenerate(t, req); err != nil {
		t.Fatalf("regenerate returned unexpected error: %v", err)
	}
	return w
}

// A fresh regenerate's maintenance line names what the exclusions left out of the
// version's own range.
func TestRegenerate_AFreshMaintenanceLine_NamesWhatTheExclusionsLeftOutOfItsRange(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	w := newRegenWorld(t, rec, false)
	seedLeftOut(w.f, "v1.3.2..v1.4.0", ".", ".github/workflows/build.yml", "src/main.go")
	w.gh()
	req := w.single(engine.SourceOf(engine.RegenerateSourceFresh), engine.TargetOf(engine.RegenerateTargetRelease))
	req.PreviousTag = "v1.3.2"
	req.Config.Release.DiffExclude = []string{".github/"}
	req.ProduceBody = func(context.Context, engine.RegenerateSource, engine.NotesSinks) (string, error) {
		return notes.StubBody(), nil
	}

	if err := w.regenerate(t, req); err != nil {
		t.Fatalf("regenerate returned unexpected error: %v", err)
	}

	if !invokedWith(w.f, "git", leftOutArgs("v1.3.2..v1.4.0", ".")...) {
		t.Errorf("no left-out read of the version's range; got %v", commandLines(w.f.Invocations()))
	}
	want := &presenter.LeftOut{Paths: []string{".github/workflows/build.yml"}}
	if shown := shownNotes(rec); len(shown) != 1 || !reflect.DeepEqual(shown[0].LeftOut, want) {
		t.Errorf("notes shown = %+v, want the left-out line %+v", shown, want)
	}
}

// A body read from the tag was not written from a diff: nothing is named as left out,
// but its breaking change is pointed out, as for any notes.
func TestRegenerate_TagNotes_PointOutABreakingChangeButNothingLeftOut(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	w := regenerateNotes(t, rec, false, engine.RegenerateSourceTag, notes.StubBody()+"\n\n"+breakingNotes, ".github/")

	if invokedWith(w.f, "git", leftOutArgs("v1.3.2..v1.4.0", ".")...) {
		t.Errorf("the left-out read ran for notes read from the tag")
	}
	if shown := shownNotes(rec); len(shown) != 1 || shown[0].LeftOut != nil || !reflect.DeepEqual(shown[0].Breaking, regenBreaking) {
		t.Errorf("notes shown = %+v, want the breaking line %+v alone", shown, regenBreaking)
	}
}

// Under -y the breaking change warns on the notes node, as a release's does.
func TestRegenerate_UnderYes_TheBreakingChangeWarns(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	regenerateNotes(t, rec, true, engine.RegenerateSourceFresh, breakingNotes)

	shown := indexOfKind(rec, presentertest.KindShowNotes)
	if shown < 0 || rec.Events[shown].ShowNotes.Breaking != nil {
		t.Fatalf("events = %v, want the notes shown with no breaking line", rec.Kinds())
	}
	want := presenter.Warning{Key: "notes", Label: "notes", Message: regenBreaking.Text()}
	if next := rec.Events[shown+1]; next.Kind != presentertest.KindWarn || next.Warn != want {
		t.Errorf("after the notes = %+v, want the warning %+v", next, want)
	}
}

// Each version --all reviews reads its own step from the version before it.
func TestRegenerateAll_EachVersionsReview_ReadsItsOwnStep(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	w := newRegenWorld(t, rec, false)
	w.gh()
	err := w.all(t, 4, engine.RegenerateTargetRelease, func(context.Context, engine.RegenerateSource, version.Resolution, string, engine.NotesSinks) (string, error) {
		return breakingNotes, nil
	})
	if err != nil {
		t.Fatalf("regenerate --all returned unexpected error: %v", err)
	}

	// v1.0.0 is the oldest, with no step; v1.1.0 and v1.2.0 are minors, and v1.2.1 a
	// patch, each falling short of the next major.
	want := []*presenter.Breaking{nil, regenBreaking, regenBreaking, regenBreaking}
	shown := shownNotes(rec)
	if len(shown) != len(want) {
		t.Fatalf("notes shown %d times, want once a version", len(shown))
	}
	for i, n := range shown {
		if !reflect.DeepEqual(n.Breaking, want[i]) {
			t.Errorf("v%s's breaking line = %+v, want %+v", n.Version, n.Breaking, want[i])
		}
	}
}

// Each fresh version --all reviews names what the exclusions left out of its own range
// under a maintenance line; the oldest, with no range, reads nothing.
func TestRegenerateAll_AFreshMaintenanceLine_NamesWhatTheExclusionsLeftOutOfItsRange(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	w := newRegenWorld(t, rec, false)
	w.gh()
	seedLeftOut(w.f, "v1.0.0..v1.1.0", ".", ".github/workflows/build.yml")
	w.cfg.Release.DiffExclude = []string{".github/"}
	err := engine.RegenerateAllRun(t.Context(), w.deps, allRunAt(w.root, engine.RegenerateAllRunRequest{
		Source:           engine.SourceOf(engine.RegenerateSourceFresh),
		Target:           engine.TargetOf(engine.RegenerateTargetRelease),
		ChangelogEnabled: true,
		Project:          "pigeon",
		Prepare: func(context.Context, engine.RegenerateSource, engine.RegenerateTarget) (engine.BatchRegenerateRequest, publish.Publisher, error) {
			return engine.BatchRegenerateRequest{
				Source:    engine.RegenerateSourceFresh,
				Versions:  resolutions(2),
				Project:   "pigeon",
				TagPrefix: "v",
				Config:    w.cfg,
				Target:    engine.RegenerateTargetRelease,
				ProduceBody: func(context.Context, engine.RegenerateSource, version.Resolution, string, engine.NotesSinks) (string, error) {
					return notes.StubBody(), nil
				},
			}, w.publisher, nil
		},
	}))
	if err != nil {
		t.Fatalf("regenerate --all returned unexpected error: %v", err)
	}

	shown := shownNotes(rec)
	want := &presenter.LeftOut{Paths: []string{".github/workflows/build.yml"}}
	if len(shown) != 2 || shown[0].LeftOut != nil || !reflect.DeepEqual(shown[1].LeftOut, want) {
		t.Errorf("notes shown = %+v, want nothing under v1.0.0's and %+v under v1.1.0's", shown, want)
	}
}

// Under -y --all asks nothing, but each version's notes still warn of what the review
// would have pointed out, on the version's node once it is done, so the warning never
// ends the node while it goes on to write the release.
func TestRegenerateAll_UnderYes_EachVersionWarnsOnceItsNodeIsDone(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	w := newRegenWorld(t, rec, true)
	w.gh()
	w.cfg.Release.DiffExclude = []string{".github/"}
	seedLeftOut(w.f, "v1.1.0..v1.2.0", ".", ".github/workflows/build.yml")
	if err := w.all(t, 3, engine.RegenerateTargetRelease, pointedNotes); err != nil {
		t.Fatalf("regenerate --all returned unexpected error: %v", err)
	}

	if shown := shownNotes(rec); len(shown) != 0 {
		t.Errorf("notes shown = %+v, want none: -y asks no review", shown)
	}
	want := map[string]string{
		"v1.1.0": regenBreaking.Text(),
		"v1.2.0": "left out of the diff these notes read: .github/workflows/build.yml",
	}
	var warned int
	for i, ev := range rec.Events {
		if ev.Kind != presentertest.KindWarn {
			continue
		}
		warned++
		if ev.Warn.Label != "notes" || ev.Warn.Message != want[ev.Warn.Key] {
			t.Errorf("warning = %+v, want the notes' on a version's node, saying %q", ev.Warn, want[ev.Warn.Key])
		}
		if prev := rec.Events[i-1]; prev.Kind != presentertest.KindStageSucceeded || prev.StageSucceeded.Key != ev.Warn.Key {
			t.Errorf("before %s's warning = %+v, want its node done", ev.Warn.Key, prev)
		}
	}
	if warned != len(want) {
		t.Errorf("warnings = %d, want %d", warned, len(want))
	}
}

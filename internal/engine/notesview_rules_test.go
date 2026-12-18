package engine_test

import (
	"reflect"
	"slices"
	"testing"

	"mint/internal/engine"
	"mint/internal/notes"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

// seedReleaseFrom scripts a release of a repo whose last tag is prior through its read
// gates, its notes injected so it reads none; seedRecordTagPush scripts the rest.
func seedReleaseFrom(f *runner.FakeRunner, root, prior string) {
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(prior+"\n"),    // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(""),            // status --porcelain (clean)
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/<next> (absent)
		ScriptedOut("0\t1"),        // rev-list left-right count
		ScriptedOut(""),            // ls-remote --tags (tag free remote)
		ScriptedOut(startingSHA),   // rev-parse HEAD (capture the clean start)
	)
}

// injectedNotes is opts releasing body as the AI's notes.
func injectedNotes(opts engine.ReleaseOptions, body string) engine.ReleaseOptions {
	opts.Now, opts.NotesBody, opts.NotesKind = fixedClock, body, notes.KindNormalAI
	return opts
}

func TestRelease_TheBreakingLine_ReadsTheStepByComparingTheVersions(t *testing.T) {
	t.Parallel()

	major := &presenter.Breaking{Version: "v2.0.0", Major: true}
	tests := []struct {
		name  string
		prior string
		opts  engine.ReleaseOptions
		tag   string
		body  string
		want  *presenter.Breaking
	}{
		{name: "a patch from 1.0.0", prior: "v1.2.3", opts: engine.ReleaseOptions{Bump: version.BumpPatch}, tag: "v1.2.4", body: breakingNotes, want: major},
		{name: "a minor from 1.0.0", prior: "v1.2.3", opts: engine.ReleaseOptions{Bump: version.BumpMinor}, tag: "v1.3.0", body: breakingNotes, want: major},
		{name: "a major", prior: "v1.2.3", opts: engine.ReleaseOptions{Bump: version.BumpMajor}, tag: "v2.0.0", body: breakingNotes},
		{name: "a set version jumping minors", prior: "v1.2.3", opts: engine.ReleaseOptions{SetVersion: "1.5.0"}, tag: "v1.5.0", body: breakingNotes, want: major},
		{name: "a set version jumping majors", prior: "v1.2.3", opts: engine.ReleaseOptions{SetVersion: "3.0.0"}, tag: "v3.0.0", body: breakingNotes},
		{name: "a patch below 1.0.0", prior: "v0.6.0", opts: engine.ReleaseOptions{Bump: version.BumpPatch}, tag: "v0.6.1", body: breakingNotes, want: &presenter.Breaking{Version: "v0.7.0"}},
		{name: "a minor below 1.0.0", prior: "v0.6.0", opts: engine.ReleaseOptions{Bump: version.BumpMinor}, tag: "v0.7.0", body: breakingNotes},
		{name: "a minor whose notes list no breaking change", prior: "v1.2.3", opts: engine.ReleaseOptions{Bump: version.BumpMinor}, tag: "v1.3.0", body: railNotes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			f := runner.NewFakeRunner()
			seedReleaseFrom(f, root, tt.prior)
			seedRecordTagPush(f, root)
			rec := &presentertest.RecordingPresenter{}

			if err := engine.Release(t.Context(), newDeps(rec, f), injectedNotes(tt.opts, tt.body)); err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			shown := shownNotes(rec)
			if len(shown) != 1 || !reflect.DeepEqual(shown[0].Breaking, tt.want) {
				t.Errorf("notes shown = %+v, want the breaking line %+v", shown, tt.want)
			}
			// The line changes nothing: the version the run picked is the one tagged, and
			// the notes it tags are the notes as written.
			if got := tagAnnotationBody(t, f, tt.tag); got != terminatedAnnotationBody(tt.body) {
				t.Errorf("tag %s annotation body = %q, want the notes as written", tt.tag, got)
			}
		})
	}
}

func TestRelease_AFirstRelease_PointsOutNoBreakingChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedHappyGit(f, root, "main", "v0.0.1")
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), injectedNotes(patchOptions(), breakingNotes)); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if shown := shownNotes(rec); len(shown) != 1 || shown[0].Breaking != nil {
		t.Errorf("notes shown = %+v, want no breaking line: a first release has no step to fall short", shown)
	}
}

// Under -y the rail draws no notes, so the breaking change warns on the notes node
// instead of showing under them, and plain prints it once.
func TestRelease_UnderYes_TheBreakingChangeWarnsInsteadOfShowingUnderTheNotes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedReleaseFrom(f, root, "v1.2.3")
	seedRecordTagPush(f, root)
	rec := &presentertest.RecordingPresenter{}
	deps := newDeps(rec, f)
	deps.Yes = true

	if err := engine.Release(t.Context(), deps, injectedNotes(engine.ReleaseOptions{Bump: version.BumpMinor}, breakingNotes)); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	shown := indexOfKind(rec, presentertest.KindShowNotes)
	if shown < 0 || rec.Events[shown].ShowNotes.Breaking != nil {
		t.Fatalf("events = %v, want the notes shown with no breaking line", rec.Kinds())
	}
	want := presenter.Warning{Key: "notes", Label: "notes", Message: "these notes list a breaking change, which calls for a major: v2.0.0"}
	if next := rec.Events[shown+1]; next.Kind != presentertest.KindWarn || next.Warn != want {
		t.Errorf("after the notes = %+v, want the warning %+v", next, want)
	}
}

// Under -y what the exclusions left out warns on the notes node too, in place of the line
// under them, so plain prints it once.
func TestRelease_UnderYes_WhatTheExclusionsLeftOutWarnsInsteadOfShowingUnderTheNotes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, githubExcluded)
	f := runner.NewFakeRunner()
	seedReleaseFrom(f, root, "v1.2.3")
	seedLeftOut(f, priorTag+"..HEAD", ".", ".github/workflows/build.yml", "src/main.go")
	seedRecordTagPush(f, root)
	rec := &presentertest.RecordingPresenter{}
	deps := newDeps(rec, f)
	deps.Yes = true

	if err := engine.Release(t.Context(), deps, injectedNotes(engine.ReleaseOptions{Bump: version.BumpMinor}, notes.StubBody())); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	shown := indexOfKind(rec, presentertest.KindShowNotes)
	if shown < 0 || rec.Events[shown].ShowNotes.LeftOut != nil {
		t.Fatalf("events = %v, want the notes shown with no left-out line", rec.Kinds())
	}
	want := presenter.Warning{Key: "notes", Label: "notes", Message: "left out of the diff these notes read: .github/workflows/build.yml"}
	if next := rec.Events[shown+1]; next.Kind != presentertest.KindWarn || next.Warn != want {
		t.Errorf("after the notes = %+v, want the warning %+v", next, want)
	}
	if n := countKind(rec, presentertest.KindWarn); n != 1 {
		t.Errorf("warnings = %d, want the one", n)
	}
}

func TestRelease_ReviewAbortedOverABreakingChange_OffersTheVersionItCallsFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		prior string
		opts  engine.ReleaseOptions
		want  presenter.NextMove
	}{
		{
			name:  "a minor from 1.0.0, as a major",
			prior: "v1.2.3",
			opts:  engine.ReleaseOptions{Bump: version.BumpMinor},
			want:  presenter.NextMove{Lead: "Release it as a major:", Command: "mint release -M", Sentence: "release it as a major with mint release -M"},
		},
		{
			name:  "a set version, its flag replaced",
			prior: "v1.2.3",
			opts:  engine.ReleaseOptions{SetVersion: "1.4.0"},
			want:  presenter.NextMove{Lead: "Release it as a major:", Command: "mint release -M", Sentence: "release it as a major with mint release -M"},
		},
		{
			name:  "a patch below 1.0.0, as a minor",
			prior: "v0.6.0",
			opts:  engine.ReleaseOptions{Bump: version.BumpPatch},
			want:  presenter.NextMove{Lead: "Release it as a minor:", Command: "mint release -m", Sentence: "release it as a minor with mint release -m"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			f := runner.NewFakeRunner()
			seedReleaseFrom(f, root, tt.prior)
			rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceNo}}

			err := engine.Release(t.Context(), newDeps(rec, f), injectedNotes(tt.opts, breakingNotes))

			assertAbortNonZero(t, err)
			want := presenter.NextMoves{Stage: "review", Moves: []presenter.NextMove{tt.want}}
			if got := recordedMoves(rec); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Errorf("next moves = %+v, want %+v", got, want)
			}
		})
	}
}

// The notes are read again each time they show: an edit that takes the breaking
// change out takes the line with it, and an abort after it offers no other version.
func TestRelease_NotesEditedFreeOfTheBreakingChange_LoseTheLineAndTheMove(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedReleaseFrom(f, root, "v1.2.3")
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceEdit, presenter.ChoiceNo}}
	deps := newDepsWithEditor(rec, f, &fakeEditor{edited: railNotes})

	err := engine.Release(t.Context(), deps, injectedNotes(engine.ReleaseOptions{Bump: version.BumpMinor}, breakingNotes))

	assertAbortNonZero(t, err)
	shown := shownNotes(rec)
	if len(shown) != 2 || shown[0].Breaking == nil || shown[1].Breaking != nil {
		t.Errorf("notes shown = %+v, want the line under the notes as written and none under the edit", shown)
	}
	if got := recordedMoves(rec); len(got) != 0 {
		t.Errorf("next moves = %+v, want none: the notes aborted list no breaking change", got)
	}
}

// A dry run previews the review, the line under its notes.
func TestRelease_ADryRun_PointsOutTheBreakingChangeUnderItsNotes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedReleaseFrom(f, root, "v1.2.3")
	rec := &presentertest.RecordingPresenter{}
	opts := injectedNotes(engine.ReleaseOptions{Bump: version.BumpPatch, DryRun: true}, breakingNotes)

	if err := engine.Release(t.Context(), newDeps(rec, f), opts); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	want := &presenter.Breaking{Version: "v2.0.0", Major: true}
	if shown := shownNotes(rec); len(shown) != 1 || !reflect.DeepEqual(shown[0].Breaking, want) {
		t.Errorf("notes shown = %+v, want the breaking line %+v", shown, want)
	}
}

// A dry run under -y keeps its notes on the rail as its preview, so the line stays under
// them, and nothing warns.
func TestRelease_ADryRunUnderYes_KeepsTheLineUnderItsNotes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedReleaseFrom(f, root, "v1.2.3")
	rec := &presentertest.RecordingPresenter{}
	deps := newDeps(rec, f)
	deps.Yes = true
	opts := injectedNotes(engine.ReleaseOptions{Bump: version.BumpMinor, DryRun: true}, breakingNotes)

	if err := engine.Release(t.Context(), deps, opts); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	want := &presenter.Breaking{Version: "v2.0.0", Major: true}
	if shown := shownNotes(rec); len(shown) != 1 || !reflect.DeepEqual(shown[0].Breaking, want) {
		t.Errorf("notes shown = %+v, want the breaking line %+v", shown, want)
	}
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindWarn && ev.Warn.Key == "notes" {
			t.Errorf("warned %+v, want no warning on the notes: the line is under them", ev.Warn)
		}
	}
}

// A maintenance line whose left-out read fails shows with nothing under it, and the
// release goes on as it would have.
func TestRelease_AFailedLeftOutRead_ShowsNoLineAndFailsNothing(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, githubExcluded)
	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	f.SeedSequence("git", ScriptedOut("")) // diff v1.2.3..HEAD: every change under .github/
	f.SeedCall("git", leftOutArgs(priorTag+"..HEAD", "."), gitFailing("fatal: bad revision 'v1.2.3..HEAD'\n"))
	seedRecordTagPush(f, root)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if !invokedWith(f, "git", leftOutArgs(priorTag+"..HEAD", ".")...) {
		t.Fatalf("the left-out read never ran; got %v", commandLines(f.Invocations()))
	}
	if shown := shownNotes(rec); len(shown) != 1 || shown[0].Body != notes.StubBody() || shown[0].LeftOut != nil {
		t.Errorf("notes shown = %+v, want the maintenance line with nothing under it", shown)
	}
	if countKind(rec, presentertest.KindWarn) != 0 || countKind(rec, presentertest.KindStageFailed) != 0 {
		t.Errorf("events = %v, want no warning and no failure for a read that only shows a line", rec.Kinds())
	}
}

// The AI writes the maintenance line in its own words: any one-line notes it wrote name
// what the exclusions left out, and notes with sections never do.
func TestRelease_TheAIsMaintenanceLineInItsOwnWords_NamesWhatTheDiffLeftOut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want *presenter.LeftOut
	}{
		{name: "one line", body: "Maintenance release — no user-facing changes\n", want: &presenter.LeftOut{Paths: []string{".github/workflows/build.yml"}}},
		{name: "a headline and its sections", body: railNotes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeConfig(t, root, githubExcluded)
			f := runner.NewFakeRunner()
			seedReleaseFrom(f, root, "v1.2.3")
			seedLeftOut(f, priorTag+"..HEAD", ".", ".github/workflows/build.yml", "src/main.go")
			seedRecordTagPush(f, root)
			rec := &presentertest.RecordingPresenter{}

			if err := engine.Release(t.Context(), newDeps(rec, f), injectedNotes(engine.ReleaseOptions{Bump: version.BumpMinor}, tt.body)); err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			if shown := shownNotes(rec); len(shown) != 1 || !reflect.DeepEqual(shown[0].LeftOut, tt.want) {
				t.Errorf("notes shown = %+v, want the left-out line %+v", shown, tt.want)
			}
		})
	}
}

// Notes not written from the diff never name what it left out, even where they are the
// maintenance line: a --notes-file body is the person's own.
func TestRelease_SuppliedNotes_NeverNameWhatTheDiffLeftOut(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, githubExcluded)
	f := runner.NewFakeRunner()
	seedReleaseFrom(f, root, "v1.2.3")
	seedLeftOut(f, priorTag+"..HEAD", ".", ".github/workflows/build.yml")
	seedRecordTagPush(f, root)
	rec := &presentertest.RecordingPresenter{}
	opts := injectedNotes(engine.ReleaseOptions{Bump: version.BumpMinor}, notes.StubBody())
	opts.NotesKind = notes.KindSupplied

	if err := engine.Release(t.Context(), newDeps(rec, f), opts); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if invokedWith(f, "git", leftOutArgs(priorTag+"..HEAD", ".")...) {
		t.Errorf("the left-out read ran for notes the diff never wrote")
	}
	if shown := shownNotes(rec); len(shown) != 1 || shown[0].LeftOut != nil {
		t.Errorf("notes shown = %+v, want nothing named as left out", shown)
	}
}

// recordedMoves is every set of next moves rec recorded, in order.
func recordedMoves(rec *presentertest.RecordingPresenter) []presenter.NextMoves {
	var moves []presenter.NextMoves
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindNextMoves {
			moves = append(moves, ev.NextMoves)
		}
	}
	return slices.Clip(moves)
}

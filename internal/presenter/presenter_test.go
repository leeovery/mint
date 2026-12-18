package presenter_test

import (
	"testing"
	"time"

	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
)

// nopPresenter is a trivial no-op implementation used to prove that an ordinary
// value can satisfy the Presenter interface. Task 1-2 owns the full recording
// presenter; this is just enough to lock the contract here.
type nopPresenter struct {
	lastRun presenter.RunInfo
}

func (p *nopPresenter) RunStarted(info presenter.RunInfo)                    { p.lastRun = info }
func (p *nopPresenter) StageStarted(presenter.StageStart)                    {}
func (p *nopPresenter) StageSucceeded(presenter.StageSuccess)                {}
func (p *nopPresenter) StageFailed(presenter.StageFailure)                   {}
func (p *nopPresenter) StageStopping(presenter.StageStop)                    {}
func (p *nopPresenter) NotesProgress(presenter.NotesProgress)                {}
func (p *nopPresenter) NotesMerging(presenter.NotesMerge)                    {}
func (p *nopPresenter) NotesChecking(presenter.NotesCheck)                   {}
func (p *nopPresenter) NotesChecked(presenter.NotesCheck)                    {}
func (p *nopPresenter) NotesHalving(presenter.NotesHalving)                  {}
func (p *nopPresenter) NextMoves(presenter.NextMoves)                        {}
func (p *nopPresenter) ExclusionSuggestions(presenter.ExclusionSuggestions)  {}
func (p *nopPresenter) PreviewGate(presenter.Gate)                           {}
func (p *nopPresenter) ExclusionAnswersRecorded(presenter.ExclusionAnswers)  {}
func (p *nopPresenter) ExclusionAnswersUnwritten(presenter.UnwrittenAnswers) {}
func (p *nopPresenter) Warn(presenter.Warning)                               {}
func (p *nopPresenter) Unwound(presenter.Unwind)                             {}
func (p *nopPresenter) ShowPlan(presenter.Plan)                              {}
func (p *nopPresenter) ShowNotes(presenter.Notes)                            {}
func (p *nopPresenter) ShowMessage(presenter.Message)                        {}
func (p *nopPresenter) ShowVersion(presenter.Version)                        {}
func (p *nopPresenter) SuspendSpinner()                                      {}
func (p *nopPresenter) ResumeSpinner()                                       {}
func (p *nopPresenter) InitResult(presenter.InitOutcome)                     {}
func (p *nopPresenter) RunFinished(presenter.RunResult)                      {}
func (p *nopPresenter) Prompt(g presenter.Gate) (presenter.Choice, error) {
	return g.Default, nil
}
func (p *nopPresenter) AskLine(string) (string, error) { return "", nil }

// Compile-time proof that the no-op value satisfies the interface.
var _ presenter.Presenter = (*nopPresenter)(nil)

func TestNopPresenterSatisfiesInterface(t *testing.T) {
	// Assigning to the interface variable exercises the compile-time contract;
	// driving every method confirms the no-op value is usable as a Presenter.
	var p presenter.Presenter = &nopPresenter{}

	p.RunStarted(presenter.RunInfo{})
	p.StageStarted(presenter.StageStart{})
	p.StageSucceeded(presenter.StageSuccess{})
	p.StageFailed(presenter.StageFailure{})
	p.StageStopping(presenter.StageStop{})
	p.Warn(presenter.Warning{})
	p.Unwound(presenter.Unwind{})
	p.ShowPlan(presenter.Plan{})
	p.ShowNotes(presenter.Notes{})
	p.ShowMessage(presenter.Message{})
	p.ShowVersion(presenter.Version{})
	p.SuspendSpinner()
	p.ResumeSpinner()
	p.InitResult(presenter.InitOutcome{})
	p.RunFinished(presenter.RunResult{})
	if _, err := p.Prompt(presenter.Gate{}); err != nil {
		t.Errorf("Prompt returned error: %v", err)
	}
	if _, err := p.AskLine("context"); err != nil {
		t.Errorf("AskLine returned error: %v", err)
	}
}

// TestUnwindTextRecomposesTheEngineSuppliedParts proves Text joins the engine's
// separate unwind parts — what it undid, what it kept, the repo's state — into
// the one sentence plain has always printed, skipping any part the engine left
// empty. The presenter composes no part itself.
func TestUnwindTextRecomposesTheEngineSuppliedParts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		unwind presenter.Unwind
		want   string
	}{
		{
			name:   "undone and repo state",
			unwind: presenter.Unwind{Undone: "removed tag v1.4.0, reset 2 commits", Repo: "repo clean"},
			want:   "removed tag v1.4.0, reset 2 commits; repo clean",
		},
		{
			name: "kept answers sit between the undone part and the repo state",
			unwind: presenter.Unwind{
				Undone: "removed tag v1.4.0, reset 3 commits",
				Kept:   "kept your exclusion answers in .mint.toml",
				Repo:   "repo clean",
			},
			want: "removed tag v1.4.0, reset 3 commits; kept your exclusion answers in .mint.toml; repo clean",
		},
		{
			name:   "manual cleanup",
			unwind: presenter.Unwind{Undone: "removed tag v1.4.0", Repo: "manual cleanup required"},
			want:   "removed tag v1.4.0; manual cleanup required",
		},
		{
			name:   "nothing undone",
			unwind: presenter.Unwind{Repo: "repo clean"},
			want:   "repo clean",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := c.unwind.Text(); got != c.want {
				t.Errorf("Text() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestUnwoundPayloadRoundTripsThroughRecorder proves the recorder captures the
// full Unwind payload so an engine-driven test can round-trip the unwind's parts
// independent of any rendering.
func TestUnwoundPayloadRoundTripsThroughRecorder(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}
	u := presenter.Unwind{Undone: "removed tag v1.4.0, reset 2 commits; repo clean"}

	rec.Unwound(u)

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.Kind != presentertest.KindUnwound {
		t.Fatalf("Kind = %v, want %v", ev.Kind, presentertest.KindUnwound)
	}
	if ev.Unwound != u {
		t.Errorf("Unwound = %+v, want %+v", ev.Unwound, u)
	}
	if ev.Unwound.Text() != "removed tag v1.4.0, reset 2 commits; repo clean" {
		t.Errorf("Summary = %q, want %q", ev.Unwound.Text(), "removed tag v1.4.0, reset 2 commits; repo clean")
	}
}

// TestWarningCarriesStructuredLabelAndMessage proves the Warn payload carries a
// structured label and message as SEPARATE fields — the presenter never parses a
// label out of a single combined string. Both renderings are label-prefixed from
// these independent inputs.
func TestWarningCarriesStructuredLabelAndMessage(t *testing.T) {
	w := presenter.Warning{Label: "post_release", Message: "hook failed: scripts/notify.sh exited 1"}

	if w.Label != "post_release" {
		t.Errorf("Label = %q, want %q", w.Label, "post_release")
	}
	if w.Message != "hook failed: scripts/notify.sh exited 1" {
		t.Errorf("Message = %q, want %q", w.Message, "hook failed: scripts/notify.sh exited 1")
	}
}

// TestWarnPayloadRoundTripsThroughRecorder proves the recorder captures the full
// Warn payload — label and message — so an engine-driven test can round-trip the
// warning independent of any rendering.
func TestWarnPayloadRoundTripsThroughRecorder(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}
	w := presenter.Warning{Label: "post_release", Message: "hook failed: scripts/notify.sh exited 1"}

	rec.Warn(w)

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.Kind != presentertest.KindWarn {
		t.Fatalf("Kind = %v, want %v", ev.Kind, presentertest.KindWarn)
	}
	if ev.Warn != w {
		t.Errorf("Warn = %+v, want %+v", ev.Warn, w)
	}
	if ev.Warn.Label != "post_release" {
		t.Errorf("Label = %q, want %q", ev.Warn.Label, "post_release")
	}
	if ev.Warn.Message != "hook failed: scripts/notify.sh exited 1" {
		t.Errorf("Message = %q, want %q", ev.Warn.Message, "hook failed: scripts/notify.sh exited 1")
	}
}

// TestShowNotesPayloadRoundTripsThroughRecorder proves the recorder captures the
// full Notes payload — version and verbatim body — so an engine-driven test can
// round-trip the notes independent of any rendering.
func TestShowNotesPayloadRoundTripsThroughRecorder(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}
	notes := presenter.Notes{
		Version: "1.4.0",
		Body:    "Faster cold starts.\n\n✨ Features\n- Parallel warm-up",
	}

	rec.ShowNotes(notes)

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.Kind != presentertest.KindShowNotes {
		t.Fatalf("Kind = %v, want %v", ev.Kind, presentertest.KindShowNotes)
	}
	if ev.ShowNotes != notes {
		t.Errorf("ShowNotes = %+v, want %+v", ev.ShowNotes, notes)
	}
	if ev.ShowNotes.Version != "1.4.0" {
		t.Errorf("Version = %q, want %q", ev.ShowNotes.Version, "1.4.0")
	}
	if ev.ShowNotes.Body != notes.Body {
		t.Errorf("Body = %q, want %q", ev.ShowNotes.Body, notes.Body)
	}
}

func TestStageStartCarriesBlockingFlag(t *testing.T) {
	s := presenter.StageStart{Name: "notes", Blocking: true}

	if s.Name != "notes" {
		t.Errorf("Name = %q, want %q", s.Name, "notes")
	}
	if !s.Blocking {
		t.Error("Blocking = false, want true")
	}
}

func TestStageSuccessCarriesEngineSuppliedElapsedAndBlocking(t *testing.T) {
	elapsed := 1100 * time.Millisecond
	s := presenter.StageSuccess{
		Name:     "notes",
		Detail:   "generated",
		Elapsed:  elapsed,
		Blocking: true,
	}

	if s.Detail != "generated" {
		t.Errorf("Detail = %q, want %q", s.Detail, "generated")
	}
	if s.Elapsed != elapsed {
		t.Errorf("Elapsed = %v, want %v", s.Elapsed, elapsed)
	}
	if !s.Blocking {
		t.Error("Blocking = false, want true")
	}
}

func TestStageFailureCarriesMessageAndCapturedOutput(t *testing.T) {
	s := presenter.StageFailure{
		Name:    "tag/push",
		Message: "push rejected: remote moved",
		Output:  "fatal: failed to push some refs",
	}

	if s.Message != "push rejected: remote moved" {
		t.Errorf("Message = %q, want %q", s.Message, "push rejected: remote moved")
	}
	if s.Output != "fatal: failed to push some refs" {
		t.Errorf("Output = %q, want %q", s.Output, "fatal: failed to push some refs")
	}
}

func TestRunInfoActionRoundTripsThroughPresenter(t *testing.T) {
	p := &nopPresenter{}
	info := presenter.RunInfo{
		Project: "acme",
		Version: "1.4.0",
		Action:  "regenerating",
	}

	p.RunStarted(info)

	if p.lastRun.Action != "regenerating" {
		t.Errorf("Action = %q, want %q", p.lastRun.Action, "regenerating")
	}
	if p.lastRun.Project != "acme" {
		t.Errorf("Project = %q, want %q", p.lastRun.Project, "acme")
	}
	if p.lastRun.Version != "1.4.0" {
		t.Errorf("Version = %q, want %q", p.lastRun.Version, "1.4.0")
	}
}

func TestRunResultCarriesProjectVersionAndOptionalURL(t *testing.T) {
	r := presenter.RunResult{
		Project: "acme",
		Version: "1.4.0",
		URL:     "https://github.com/acme/acme/releases/tag/v1.4.0",
	}

	if r.Project != "acme" {
		t.Errorf("Project = %q, want %q", r.Project, "acme")
	}
	if r.Version != "1.4.0" {
		t.Errorf("Version = %q, want %q", r.Version, "1.4.0")
	}
	if r.URL != "https://github.com/acme/acme/releases/tag/v1.4.0" {
		t.Errorf("URL = %q, want %q", r.URL, "https://github.com/acme/acme/releases/tag/v1.4.0")
	}
}

// TestRunResultDefaultOutcomeIsReleased locks the iota-0 invariant: a RunResult
// literal that sets no Outcome closes as a release, so every Outcome-less
// RunResult literal keeps rendering the release footer.
func TestRunResultDefaultOutcomeIsReleased(t *testing.T) {
	t.Parallel()

	r := presenter.RunResult{Project: "acme", Version: "1.4.0"}

	if r.Outcome != presenter.OutcomeReleased {
		t.Errorf("zero-value Outcome = %v, want OutcomeReleased (iota 0)", r.Outcome)
	}
	if presenter.OutcomeReleased != 0 {
		t.Errorf("OutcomeReleased = %d, want 0", presenter.OutcomeReleased)
	}
}

// TestRunResultRoundTripsThroughRecorder proves the recorder captures the whole
// RunResult — the Outcome, the engine-supplied Summary, the end station and the
// run's elapsed — so an engine-driven test can assert the closing payload
// independent of any rendering.
func TestRunResultRoundTripsThroughRecorder(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	want := presenter.RunResult{
		Project: "acme",
		Outcome: presenter.OutcomeAllRegenerated,
		Summary: "v1.2.0–v1.4.0 (3 versions)",
		End:     presenter.Station{Name: "v1.4.0", Detail: "regenerated"},
		Elapsed: 3 * time.Second,
	}

	rec.RunFinished(want)

	ev, ok := rec.At(0)
	if !ok {
		t.Fatalf("no RunFinished event recorded")
	}
	if ev.Kind != presentertest.KindRunFinished {
		t.Fatalf("event kind = %v, want KindRunFinished", ev.Kind)
	}
	if ev.RunFinished != want {
		t.Errorf("recorded RunFinished = %+v, want %+v", ev.RunFinished, want)
	}
}

// TestStageStartPayloadRoundTripsThroughRecorder proves the recorder captures the
// full StageStart payload — name and the engine-supplied blocking flag — so an
// engine-driven test can assert the flag the renderers depend on.
func TestStageStartPayloadRoundTripsThroughRecorder(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}

	rec.StageStarted(presenter.StageStart{Name: "notes", Blocking: true})

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.Kind != presentertest.KindStageStarted {
		t.Fatalf("Kind = %v, want %v", ev.Kind, presentertest.KindStageStarted)
	}
	if ev.StageStarted.Name != "notes" {
		t.Errorf("Name = %q, want %q", ev.StageStarted.Name, "notes")
	}
	if !ev.StageStarted.Blocking {
		t.Error("Blocking = false, want true")
	}
}

// TestStageSuccessPayloadRoundTripsThroughRecorder proves the recorder captures the
// full extended StageSuccess payload — name, detail, engine-supplied elapsed, and
// the blocking flag — with no field dropped.
func TestStageSuccessPayloadRoundTripsThroughRecorder(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}
	elapsed := 1100 * time.Millisecond

	rec.StageSucceeded(presenter.StageSuccess{
		Name:     "notes",
		Detail:   "generated",
		Elapsed:  elapsed,
		Blocking: true,
	})

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.Kind != presentertest.KindStageSucceeded {
		t.Fatalf("Kind = %v, want %v", ev.Kind, presentertest.KindStageSucceeded)
	}
	if ev.StageSucceeded.Name != "notes" {
		t.Errorf("Name = %q, want %q", ev.StageSucceeded.Name, "notes")
	}
	if ev.StageSucceeded.Detail != "generated" {
		t.Errorf("Detail = %q, want %q", ev.StageSucceeded.Detail, "generated")
	}
	if ev.StageSucceeded.Elapsed != elapsed {
		t.Errorf("Elapsed = %v, want %v", ev.StageSucceeded.Elapsed, elapsed)
	}
	if !ev.StageSucceeded.Blocking {
		t.Error("Blocking = false, want true")
	}
}

// TestShortStageSuccessCarriesNoMeaningfulElapsed locks the first zero-value
// semantic: a short stage (Blocking==false) carries no meaningful elapsed. The
// payload does not enforce a zero — renderers honour the flag and must not print
// elapsed regardless of the Elapsed value. This contract test asserts the field
// shape only; rendering lives in the pretty/plain tasks.
func TestShortStageSuccessCarriesNoMeaningfulElapsed(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}

	rec.StageSucceeded(presenter.StageSuccess{Name: "preflight", Detail: "ok", Blocking: false})

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.StageSucceeded.Blocking {
		t.Error("Blocking = true, want false for a short stage")
	}
	// The blocking flag — not the Elapsed value — is what gates elapsed rendering.
	if ev.StageSucceeded.Detail != "ok" {
		t.Errorf("Detail = %q, want %q", ev.StageSucceeded.Detail, "ok")
	}
}

// TestZeroElapsedIsLegalOnBlockingStage locks the second zero-value semantic:
// Elapsed==0 is legal even when Blocking==true and must NOT be treated as "no
// elapsed". Constructing and recording such a payload is valid — no panic, no
// special-casing.
func TestZeroElapsedIsLegalOnBlockingStage(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}

	rec.StageSucceeded(presenter.StageSuccess{Name: "notes", Blocking: true, Elapsed: 0})

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if !ev.StageSucceeded.Blocking {
		t.Error("Blocking = false, want true")
	}
	if ev.StageSucceeded.Elapsed != 0 {
		t.Errorf("Elapsed = %v, want 0", ev.StageSucceeded.Elapsed)
	}
}

// TestEmptyDetailIsLegal locks the third zero-value semantic: Detail=="" is legal;
// the payload supplies no default. Renderers fall back to the ok/detail-less form.
func TestEmptyDetailIsLegal(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}

	rec.StageSucceeded(presenter.StageSuccess{Name: "record", Detail: ""})

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.StageSucceeded.Detail != "" {
		t.Errorf("Detail = %q, want empty", ev.StageSucceeded.Detail)
	}
}

// TestShowPlanPayloadRoundTripsThroughRecorder proves the recorder captures the
// full structured Plan payload — every step's verb and target, in order — so an
// engine-driven test can assert the plan independent of any rendering.
func TestShowPlanPayloadRoundTripsThroughRecorder(t *testing.T) {
	rec := &presentertest.RecordingPresenter{}
	steps := []presenter.PlanStep{
		{Verb: "commit", Target: "changelog+version"},
		{Verb: "tag", Target: "v1.4.0"},
		{Verb: "publish", Target: ""},
	}

	rec.ShowPlan(presenter.Plan{Steps: steps})

	ev, ok := rec.At(0)
	if !ok {
		t.Fatal("expected one recorded event, got none")
	}
	if ev.Kind != presentertest.KindShowPlan {
		t.Fatalf("Kind = %v, want %v", ev.Kind, presentertest.KindShowPlan)
	}
	got := ev.ShowPlan.Steps
	if len(got) != len(steps) {
		t.Fatalf("recorded %d steps, want %d", len(got), len(steps))
	}
	for i, want := range steps {
		if got[i] != want {
			t.Errorf("step %d = %+v, want %+v", i, got[i], want)
		}
	}
}

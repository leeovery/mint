// Package presentertest provides test doubles for the presenter seam. It ships
// in its own subpackage (mirroring net/http/httptest) so these helpers stay out
// of the production presenter package's surface, and consequently works only
// against presenter's exported types.
//
// RecordingPresenter is the core double: it satisfies presenter.Presenter by
// capturing every call — in order, with its full payload — so that engine-driven
// tests can assert which events fired and with what data, independent of any
// rendering. It performs no rendering and no I/O.
package presentertest

import "mint/internal/presenter"

// EventKind identifies which Presenter method produced a recorded Event. The
// zero value (KindUnknown) is a sentinel that never corresponds to a real call,
// so an Event read before being populated is self-evidently invalid.
type EventKind int

const (
	KindUnknown EventKind = iota
	KindRunStarted
	KindStageStarted
	KindStageSucceeded
	KindStageFailed
	KindWarn
	KindUnwound
	KindShowPlan
	KindShowNotes
	KindShowVersion
	KindPrompt
	KindSuspendSpinner
	KindResumeSpinner
	KindInitResult
	KindRunFinished
	// KindShowMessage and KindAskLine are appended after the original vocabulary
	// (rather than slotted beside their ShowNotes/Prompt siblings) so the earlier
	// kinds keep their established values.
	KindShowMessage
	KindAskLine
	KindNotesProgress
	KindNotesMerging
	KindNotesHalving
	KindNextMoves
	KindNotesChecking
	KindNotesChecked
	KindExclusionSuggestions
	KindPreviewGate
	KindExclusionAnswersRecorded
	KindStageStopping
	KindExclusionAnswersUnwritten
)

// String renders the kind for readable test failure output.
func (k EventKind) String() string {
	switch k {
	case KindRunStarted:
		return "RunStarted"
	case KindStageStarted:
		return "StageStarted"
	case KindStageSucceeded:
		return "StageSucceeded"
	case KindStageFailed:
		return "StageFailed"
	case KindWarn:
		return "Warn"
	case KindUnwound:
		return "Unwound"
	case KindShowPlan:
		return "ShowPlan"
	case KindShowNotes:
		return "ShowNotes"
	case KindShowVersion:
		return "ShowVersion"
	case KindPrompt:
		return "Prompt"
	case KindSuspendSpinner:
		return "SuspendSpinner"
	case KindResumeSpinner:
		return "ResumeSpinner"
	case KindInitResult:
		return "InitResult"
	case KindRunFinished:
		return "RunFinished"
	case KindShowMessage:
		return "ShowMessage"
	case KindAskLine:
		return "AskLine"
	case KindNotesProgress:
		return "NotesProgress"
	case KindNotesMerging:
		return "NotesMerging"
	case KindNotesHalving:
		return "NotesHalving"
	case KindNextMoves:
		return "NextMoves"
	case KindNotesChecking:
		return "NotesChecking"
	case KindNotesChecked:
		return "NotesChecked"
	case KindExclusionSuggestions:
		return "ExclusionSuggestions"
	case KindPreviewGate:
		return "PreviewGate"
	case KindExclusionAnswersRecorded:
		return "ExclusionAnswersRecorded"
	case KindStageStopping:
		return "StageStopping"
	case KindExclusionAnswersUnwritten:
		return "ExclusionAnswersUnwritten"
	default:
		return "Unknown"
	}
}

// Event is one recorded Presenter call. The tagged-struct form (a Kind
// discriminator plus one field per payload type) is chosen over parallel
// per-kind slices because a single ordered slice of these is what preserves
// call order across different event kinds — and assertions read naturally:
// inspect Kind to know which method fired, then read the matching payload field.
// Only the field named by Kind is populated; the rest are zero values.
type Event struct {
	Kind                 EventKind
	RunStarted           presenter.RunInfo
	StageStarted         presenter.StageStart
	StageSucceeded       presenter.StageSuccess
	StageFailed          presenter.StageFailure
	StageStopping        presenter.StageStop
	NotesProgress        presenter.NotesProgress
	NotesMerging         presenter.NotesMerge
	NotesHalving         presenter.NotesHalving
	NotesCheck           presenter.NotesCheck
	NextMoves            presenter.NextMoves
	ExclusionSuggestions presenter.ExclusionSuggestions
	ExclusionAnswers     presenter.ExclusionAnswers
	UnwrittenAnswers     presenter.UnwrittenAnswers
	Warn                 presenter.Warning
	Unwound              presenter.Unwind
	ShowPlan             presenter.Plan
	ShowNotes            presenter.Notes
	ShowMessage          presenter.Message
	ShowVersion          presenter.Version
	Prompt               presenter.Gate
	PreviewGate          presenter.Gate
	// AskLine is the engine-supplied prompt label the AskLine call carried (the
	// scripted ANSWER is configured on the recorder, not stored here).
	AskLine     string
	InitResult  presenter.InitOutcome
	RunFinished presenter.RunResult
}

// RecordingPresenter satisfies presenter.Presenter by appending every call to a
// single ordered slice. Its zero value is ready to use: a freshly constructed
// recorder has a nil Events slice, records nothing, and its accessors return
// empty results without panicking.
type RecordingPresenter struct {
	// Events is the ordered log of every recorded call, including interleaving
	// across kinds. Tests may read it directly or via the accessors below.
	Events []Event
	// NextChoices is the FIFO queue of scripted gate answers: each Prompt call pops
	// the front entry and returns it (with a nil error), letting an engine-driven
	// test script a sequence of gate responses (e.g. r, r, y across a regenerate
	// loop). When the queue is empty, Prompt falls back to the gate's own Default —
	// the sensible no-script default — so a test that only cares about which gate
	// fired need not script anything. For scripting an error or inspecting the gate,
	// PromptResult takes precedence; see below.
	NextChoices []presenter.Choice
	// PromptResult, when non-nil, fully overrides the answer for EVERY Prompt call:
	// it is handed the gate and returns the (choice, error) to surface. It takes
	// precedence over NextChoices and is the hook for scripting an error path or a
	// gate-dependent answer. When nil, the NextChoices queue (then the gate Default)
	// decides the choice and the error is always nil.
	PromptResult func(presenter.Gate) (presenter.Choice, error)
	// NextLines is the FIFO queue of scripted free-text answers: each AskLine call
	// pops the front entry and returns it (with a nil error), mirroring NextChoices
	// for the free-text seam. When the queue is empty, AskLine falls back to the
	// empty string with a nil error — the "no input" answer — so an unscripted
	// recorder stays usable. For scripting an error, AskLineResult takes
	// precedence; see below.
	NextLines []string
	// AskLineResult, when non-nil, fully overrides the answer for EVERY AskLine
	// call: it is handed the prompt label and returns the (line, error) to surface
	// — the hook for scripting ErrInputClosed/ErrNotInteractive paths or a
	// prompt-dependent answer. It takes precedence over NextLines, mirroring
	// PromptResult's precedence over NextChoices.
	AskLineResult func(prompt string) (string, error)
}

// Compile-time proof the recorder satisfies the interface it records.
var _ presenter.Presenter = (*RecordingPresenter)(nil)

// RunStarted records the start-of-run event.
func (r *RecordingPresenter) RunStarted(info presenter.RunInfo) {
	r.Events = append(r.Events, Event{Kind: KindRunStarted, RunStarted: info})
}

// StageStarted records the beginning of a stage.
func (r *RecordingPresenter) StageStarted(s presenter.StageStart) {
	r.Events = append(r.Events, Event{Kind: KindStageStarted, StageStarted: s})
}

// StageSucceeded records a stage's successful completion.
func (r *RecordingPresenter) StageSucceeded(s presenter.StageSuccess) {
	r.Events = append(r.Events, Event{Kind: KindStageSucceeded, StageSucceeded: s})
}

// StageFailed records a stage's failure.
func (r *RecordingPresenter) StageFailed(s presenter.StageFailure) {
	r.Events = append(r.Events, Event{Kind: KindStageFailed, StageFailed: s})
}

// StageStopping records that mint waits for a running stage's command to stop.
func (r *RecordingPresenter) StageStopping(s presenter.StageStop) {
	r.Events = append(r.Events, Event{Kind: KindStageStopping, StageStopping: s})
}

// ExclusionAnswersRecorded records the exclusion check's answers being recorded.
func (r *RecordingPresenter) ExclusionAnswersRecorded(a presenter.ExclusionAnswers) {
	r.Events = append(r.Events, Event{Kind: KindExclusionAnswersRecorded, ExclusionAnswers: a})
}

// ExclusionAnswersUnwritten records the answers a release left unwritten, once it is
// over.
func (r *RecordingPresenter) ExclusionAnswersUnwritten(u presenter.UnwrittenAnswers) {
	r.Events = append(r.Events, Event{Kind: KindExclusionAnswersUnwritten, UnwrittenAnswers: u})
}

// NotesChecking records the exclusion check's call starting.
func (r *RecordingPresenter) NotesChecking(c presenter.NotesCheck) {
	r.Events = append(r.Events, Event{Kind: KindNotesChecking, NotesCheck: c})
}

// NotesChecked records the exclusion check's call ending, with its elapsed.
func (r *RecordingPresenter) NotesChecked(c presenter.NotesCheck) {
	r.Events = append(r.Events, Event{Kind: KindNotesChecked, NotesCheck: c})
}

// NotesProgress records a chunked notes run's progress.
func (r *RecordingPresenter) NotesProgress(n presenter.NotesProgress) {
	r.Events = append(r.Events, Event{Kind: KindNotesProgress, NotesProgress: n})
}

// NotesHalving records a re-cut of a call too big for the model.
func (r *RecordingPresenter) NotesHalving(h presenter.NotesHalving) {
	r.Events = append(r.Events, Event{Kind: KindNotesHalving, NotesHalving: h})
}

// NotesMerging records a chunked notes run's merge.
func (r *RecordingPresenter) NotesMerging(m presenter.NotesMerge) {
	r.Events = append(r.Events, Event{Kind: KindNotesMerging, NotesMerging: m})
}

// NextMoves records the ways forward from a failure.
func (r *RecordingPresenter) NextMoves(m presenter.NextMoves) {
	r.Events = append(r.Events, Event{Kind: KindNextMoves, NextMoves: m})
}

// PreviewGate records the gate a dry run showed without asking.
func (r *RecordingPresenter) PreviewGate(gate presenter.Gate) {
	r.Events = append(r.Events, Event{Kind: KindPreviewGate, PreviewGate: gate})
}

// ExclusionSuggestions records the exclusion check's suggestions.
func (r *RecordingPresenter) ExclusionSuggestions(s presenter.ExclusionSuggestions) {
	r.Events = append(r.Events, Event{Kind: KindExclusionSuggestions, ExclusionSuggestions: s})
}

// Warn records a warning with its full structured payload — label and message —
// so an engine-driven test can round-trip the warning independent of any rendering.
func (r *RecordingPresenter) Warn(w presenter.Warning) {
	r.Events = append(r.Events, Event{Kind: KindWarn, Warn: w})
}

// Unwound records the auto-unwind event with its full payload — the verbatim
// summary — so an engine-driven test can round-trip the unwind independent of any
// rendering.
func (r *RecordingPresenter) Unwound(u presenter.Unwind) {
	r.Events = append(r.Events, Event{Kind: KindUnwound, Unwound: u})
}

// ShowPlan records the plan event with its full structured payload so an
// engine-driven test can round-trip the steps independent of any rendering.
func (r *RecordingPresenter) ShowPlan(plan presenter.Plan) {
	r.Events = append(r.Events, Event{Kind: KindShowPlan, ShowPlan: plan})
}

// ShowNotes records the notes event with its full payload — version and verbatim
// body — so an engine-driven test can round-trip the notes independent of any
// rendering.
func (r *RecordingPresenter) ShowNotes(notes presenter.Notes) {
	r.Events = append(r.Events, Event{Kind: KindShowNotes, ShowNotes: notes})
}

// ShowMessage records the titled-message event with its full payload — title and
// verbatim body — so an engine-driven test can round-trip the message block
// independent of any rendering.
func (r *RecordingPresenter) ShowMessage(m presenter.Message) {
	r.Events = append(r.Events, Event{Kind: KindShowMessage, ShowMessage: m})
}

// ShowVersion records the version event with its full payload so an engine-driven
// test can round-trip the version event independent of any rendering.
func (r *RecordingPresenter) ShowVersion(v presenter.Version) {
	r.Events = append(r.Events, Event{Kind: KindShowVersion, ShowVersion: v})
}

// Prompt records the gate (its full declared payload) so an engine-driven test
// can assert which gate fired, then returns a configurable canned answer so the
// same test can SCRIPT the response and drive the engine's gate logic without any
// real input. The answer is resolved in precedence order: a non-nil PromptResult
// hook decides (choice AND error); else the next entry popped from the NextChoices
// queue (nil error); else the gate's own Default (nil error). The Default fallback
// keeps an unscripted recorder usable — it returns a member of the declared set.
func (r *RecordingPresenter) Prompt(gate presenter.Gate) (presenter.Choice, error) {
	r.Events = append(r.Events, Event{Kind: KindPrompt, Prompt: gate})
	if r.PromptResult != nil {
		return r.PromptResult(gate)
	}
	if len(r.NextChoices) > 0 {
		choice := r.NextChoices[0]
		r.NextChoices = r.NextChoices[1:]
		return choice, nil
	}
	return gate.Default, nil
}

// AskLine records the free-text ask (its prompt label) so an engine-driven test
// can assert which ask fired, then returns a configurable scripted answer so the
// same test can drive the engine's free-text flow without any real input. The
// answer is resolved in precedence order, mirroring Prompt: a non-nil
// AskLineResult hook decides (line AND error); else the next entry popped from
// the NextLines queue (nil error); else the empty string (nil error) — the
// legal "no input" answer that keeps an unscripted recorder usable.
func (r *RecordingPresenter) AskLine(prompt string) (string, error) {
	r.Events = append(r.Events, Event{Kind: KindAskLine, AskLine: prompt})
	if r.AskLineResult != nil {
		return r.AskLineResult(prompt)
	}
	if len(r.NextLines) > 0 {
		line := r.NextLines[0]
		r.NextLines = r.NextLines[1:]
		return line, nil
	}
	return "", nil
}

// SuspendSpinner records the engine's request to stop the spinner around its own
// $EDITOR hand-off. The hook carries no payload (it is a control signal, not
// narration), so the recorded Event is just the Kind — recorded rather than
// dropped so an engine-driven test can assert the suspend/resume ORDERING around
// the hand-off (e.g. SuspendSpinner precedes the e/r work and ResumeSpinner
// follows). The recorder itself runs no spinner, so this has no other effect.
func (r *RecordingPresenter) SuspendSpinner() {
	r.Events = append(r.Events, Event{Kind: KindSuspendSpinner})
}

// ResumeSpinner records the engine's request to restart the spinner after its own
// $EDITOR hand-off — the paired control signal to SuspendSpinner (see above),
// recorded as a payload-less Event so the ordering is assertable.
func (r *RecordingPresenter) ResumeSpinner() {
	r.Events = append(r.Events, Event{Kind: KindResumeSpinner})
}

// InitResult records the init outcome event with its full payload — the
// engine-resolved action, target, and reason — so an engine-driven test can
// round-trip the init outcome independent of any rendering.
func (r *RecordingPresenter) InitResult(o presenter.InitOutcome) {
	r.Events = append(r.Events, Event{Kind: KindInitResult, InitResult: o})
}

// RunFinished records the end-of-run event.
func (r *RecordingPresenter) RunFinished(res presenter.RunResult) {
	r.Events = append(r.Events, Event{Kind: KindRunFinished, RunFinished: res})
}

// Kinds returns the ordered list of recorded event kinds — the ergonomic way to
// assert the exact sequence of calls without reaching into payloads. An empty
// recorder returns an empty (nil) slice.
func (r *RecordingPresenter) Kinds() []EventKind {
	kinds := make([]EventKind, len(r.Events))
	for i, ev := range r.Events {
		kinds[i] = ev.Kind
	}
	return kinds
}

// At returns the nth recorded Event and true, or the zero Event and false if n
// is out of range. The comma-ok form lets tests probe positions without
// panicking on an empty or short log.
func (r *RecordingPresenter) At(n int) (Event, bool) {
	if n < 0 || n >= len(r.Events) {
		return Event{}, false
	}
	return r.Events[n], true
}

package presenter

import "slices"

// Choice is one of the semantic answers an interactive gate can return. The values
// below are the ENGINE's vocabulary — the engine owns what each choice means and
// owns the e/r re-entry loop; the presenter only renders the declared set and
// returns one of these. Choice is a distinct string type (not a bare string) so a
// gate answer cannot be confused with arbitrary text at a call boundary.
type Choice string

// The semantic choices. Not every gate declares them all — a gate carries only
// the choices it offers (see NotesReviewGate vs ReuseConfirmGate). These
// constants name the vocabulary; the declared SET lives on each Gate value, so no
// renderer hardcodes "y/n/e/r" — membership and order are always read from the
// gate via Has/Keys.
const (
	// ChoiceYes accepts the gated content and proceeds — the default-yes 99% path.
	ChoiceYes Choice = "y"
	// ChoiceNo aborts the run (the engine then auto-unwinds).
	ChoiceNo Choice = "n"
	// ChoiceEdit opens the notes in $EDITOR (engine-driven; presenter never invokes
	// $EDITOR itself).
	ChoiceEdit Choice = "e"
	// ChoiceRegen regenerates the notes with context (engine-driven; presenter never
	// invokes claude itself).
	ChoiceRegen Choice = "r"
	// ChoiceCommitSubjects takes the release's commit-subject list as its notes.
	ChoiceCommitSubjects Choice = "c"
	// ChoiceAbort aborts the run, on a gate whose keys are not y/n.
	ChoiceAbort Choice = "a"
	// ChoiceExclude takes a suggested glob's files out of the release's notes.
	ChoiceExclude Choice = "e"
	// ChoiceKeep keeps a suggested glob's files in the release's notes.
	ChoiceKeep Choice = "k"
)

// aborted is how a gate's abort reads once it is the answer.
const aborted = "aborted"

// gateFailLabel is the FIXED label both presenters render for the
// forbidden-combination gate failure (non-TTY stdin without -y): "gate". It is the
// gate MECHANISM that is failing, not the gate's Subject (the notes content), so
// the label is this fixed word rather than gate.Subject — a reader sees the gate
// itself failed, not that "notes" failed.
const gateFailLabel = "gate"

// inputFailLabel is the FIXED label both presenters render when AskLine hits the
// same forbidden combination: "input". An AskLine is not a gate (no choice set, no
// default), so its fail-loud line names the free-text input mechanism rather than
// the gate — the message text and dual out+err rendering are otherwise identical
// to the gate failure's.
const inputFailLabel = "input"

// previewMarker stands where a gate's choices would be when PreviewGate shows it.
const previewMarker = "dry run: not asked"

// gateNotTTYMessageASCII is the byte-pure ASCII message text for the plain
// forbidden-combination failure: a semicolon form (NOT the em-dash) so the plain
// byte-purity guard stays green. The Rail renders the spec's em-dash form
// (gateNotTTYMessagePretty) instead.
const gateNotTTYMessageASCII = "not a TTY; pass -y to run unattended"

// gateNotTTYMessagePretty is the spec's message text for the Rail's
// forbidden-combination failure, with the em dash allowed in pretty mode (no
// byte-purity constraint there). The plain presenter uses the ASCII form above.
const gateNotTTYMessagePretty = "not a TTY — pass -y to run unattended"

// GateChoice pairs a Choice key with its human-facing action label (e.g.
// "accept & proceed"). The slice ORDER on a Gate is significant: it is the render
// order of the vertical menu (the spec lists y, n, e, r top-to-bottom), so a
// GateChoice carries no separate ordering field — position in Gate.Choices is the
// order.
type GateChoice struct {
	// Key is the semantic answer this menu line returns when chosen.
	Key Choice
	// Action is the engine/spec-supplied label rendered beside the key (verbatim).
	Action string
	// Answered is how the choice reads once it is the answer, on the Rail's node it
	// settles ("aborted" for an "abort"); empty reads as Action. Plain ignores it.
	Answered string
	// Aborts marks the choice that aborts the run. The Rail draws it as a failed row
	// of its own, named for what was asked, where the node asked about keeps its own
	// result, or as that node failed where it had none yet. Plain ignores it.
	Aborts bool
}

// Gate is a pure DATA model of one interactive prompt: the question text, the
// ordered set of choices it offers, and which choice is the default. It carries
// NO rendering — no fmt, no styling — so both presenters render the same gate
// value their own way, and engine-driven tests can script answers against the
// model alone.
//
// A gate is described by the choices it offers: Prompt(gate) renders WHATEVER set
// the gate declares and returns one of them, so a single method renders every
// gate variant (four-choice notes-review, two-choice reuse confirm). Membership
// and order are read from the value via Has/Keys — nothing hardcodes the y/n/e/r
// set.
//
// The Question field (the "Continue?" prompt text) and the Presenter.Prompt
// METHOD share the word "prompt" in the spec but are deliberately kept in
// separate namespaces here: the field is named Question to avoid any confusion
// with the interface method Prompt(Gate).
//
// Default invariant: Default MUST be one of Choices' keys. The model does NOT
// assume a yes-default — a gate may declare any declared choice as its default
// (see the non-y-default case). The constructors below all declare default-yes
// per the spec, but the type itself is default-agnostic.
type Gate struct {
	// Question is the prompt text rendered last, below the menu (e.g. "Continue?").
	Question string
	// Subject names what this gate is accepting — "notes" for the notes-review and
	// reuse-confirm gates, "source"/"target" for regenerate's selection prompts. It
	// is the LEFT side of the -y auto-accept echo: when the gate is skipped under -y
	// the presenter renders "{Subject}: {AcceptEcho} (-y)" from this field, so the
	// echo subject is carried in the payload and NO renderer hardcodes "notes". It
	// plays no part in the interactive render (the menu reads Question and Choices),
	// only in the skip echo.
	Subject string
	// AcceptEcho is the word/value shown after the subject in the -y auto-accept
	// echo: plain renders "{Subject}: {AcceptEcho} (-y)"; the Rail settles the node
	// asked about with a "· accepted (-y)" tail. For the notes/reuse gates it is the
	// fixed word "accepted" (so the echo reads "notes: accepted (-y)"); for the
	// source/target gates it is the CHOSEN value — the engine-set flag/default —
	// so a captured log shows which source/target was used ("source: github (-y)").
	// Carrying it in the payload generalises the echo word per gate; no renderer
	// hardcodes "accepted". The value must stay byte-pure ASCII for the plain echo
	// (the notes word and the option keys both are).
	AcceptEcho string
	// Choices is the ordered set of offered choices; the order is the render order.
	Choices []GateChoice
	// Default is the choice that fires on a deliberate empty Enter. It must be a
	// member of Choices.
	Default Choice
	// Stage is the Key of the plan stage the gate asks about, empty for a gate asked
	// before the run's stages begin (regenerate's source and target).
	Stage string
	// Detail is what Stage settles to once the gate is answered, for a gate no stage
	// event settles (the version confirmation); empty otherwise.
	Detail string
	// Suggestion is the exclusion check's suggestion the gate pauses on, nil for any
	// other gate: what the Question asks about, kept whole so the rail need not read
	// it out of the Question. Its Line is empty.
	Suggestion *ExclusionSuggestion
	// Quiet marks a gate a dry run previews only to fill in the run's structure (the
	// review it stops short of): plain's log, pinned byte for byte from before the rail,
	// has no line for that preview, so plain writes nothing for it.
	// It is never set on a gate asked.
	Quiet bool
	// Review marks the review of a body shown, whose e edits that body and asks the
	// gate again: the rail draws that e as the question's loop, not as an answer. Any
	// other gate's e, the notes floor's, is an answer like the rest. Plain ignores
	// it.
	Review bool
	// AfterRun marks a gate asked once the run is over, the question about unwritten
	// answers: the rail takes the stages the run never reached off the rail before
	// drawing it, as the run's close would, the end station alone staying below it, and
	// draws nothing for its answer, as the events that follow it draw what came of it
	// (its write may still fail or be refused). Plain ignores it.
	AfterRun bool
}

// Has reports whether c is a member of the gate's DECLARED choice set. It reads
// the gate's own choices — there is no hardcoded y/n/e/r list — so a choice the
// gate does not offer (e.g. ChoiceEdit on the two-choice reuse confirm) returns
// false.
func (g Gate) Has(c Choice) bool {
	for _, choice := range g.Choices {
		if choice.Key == c {
			return true
		}
	}
	return false
}

// Keys returns the gate's choice keys in declared (render) order. It is the
// ordered, key-only view of Choices used to assert and render the menu without
// reaching for a hardcoded set.
func (g Gate) Keys() []Choice {
	keys := make([]Choice, len(g.Choices))
	for i, choice := range g.Choices {
		keys[i] = choice.Key
	}
	return keys
}

// NotesReviewGate is the four-choice notes-review gate used on regenerate-fresh:
// y/n/e/r in that order, default-yes. Regenerate updates a tag annotation /
// changelog / provider release — it does NOT cut a release — so its accept reads as
// a plain "accept" (the release path uses ReleaseReviewGate, whose accept says
// "release"). The engine owns the e/r re-entry loop — Prompt only renders this set
// and returns one key.
func NotesReviewGate() Gate {
	return Gate{
		Question: "Use these notes?",
		Subject:  "notes",
		// "accepted" keeps the notes echo "notes: accepted (-y)" after the echo word
		// was generalised onto AcceptEcho (the source/target gates carry their chosen
		// value here instead).
		AcceptEcho: "accepted",
		Choices: []GateChoice{
			{Key: ChoiceYes, Action: "accept"},
			{Key: ChoiceNo, Action: "abort", Answered: aborted, Aborts: true},
			{Key: ChoiceEdit, Action: "edit"},
			{Key: ChoiceRegen, Action: "regenerate"},
		},
		Default: ChoiceYes,
		Review:  true,
	}
}

// NotesReviewGateNoRegen is NotesReviewGate without `r`: y/n/e, for a regenerate body
// no AI wrote, so there is no output to redo.
func NotesReviewGateNoRegen() Gate {
	g := NotesReviewGate()
	g.Choices = slices.DeleteFunc(g.Choices, func(c GateChoice) bool { return c.Key == ChoiceRegen })
	return g
}

// ReleaseReviewGate is the four-choice notes-review gate on the RELEASE path
// (normal-AI notes): y/n/e/r, default-yes. It is the FINAL gate of a release — there
// is no further confirmation, so accepting it records, tags, pushes, and publishes.
// The wording makes that explicit ("Release with these notes?" / "[y] release")
// rather than the bare "accept" of the regenerate gate, so the user is never left
// thinking acceptance only approves the text with a separate go-ahead still to come.
func ReleaseReviewGate() Gate {
	return Gate{
		Question:   "Release with these notes?",
		Subject:    "notes",
		AcceptEcho: "accepted",
		Choices: []GateChoice{
			{Key: ChoiceYes, Action: "release"},
			{Key: ChoiceNo, Action: "abort", Answered: aborted, Aborts: true},
			{Key: ChoiceEdit, Action: "edit"},
			{Key: ChoiceRegen, Action: "regenerate"},
		},
		Default: ChoiceYes,
		Review:  true,
	}
}

// ReuseConfirmGate is the reduced two-choice confirm used on regenerate that
// reuses existing notes: y/n only, default-yes, rendered in the same "Continue?"
// vocabulary. It declares NO e/r — there are no freshly-generated notes to edit
// or regenerate.
func ReuseConfirmGate() Gate {
	return Gate{
		Question: "Use these notes?",
		// The reuse confirm is also a notes-acceptance gate in the same Continue?
		// vocabulary, so its -y echo is "notes: accepted (-y)" — same subject and
		// AcceptEcho word as the notes-review gate.
		Subject:    "notes",
		AcceptEcho: "accepted",
		Choices: []GateChoice{
			{Key: ChoiceYes, Action: "accept"},
			{Key: ChoiceNo, Action: "abort", Answered: aborted, Aborts: true},
		},
		Default: ChoiceYes,
	}
}

// SourceGate is regenerate's interactive SOURCE selection prompt, expressed as a
// Gate so it flows through the same Prompt(gate) method as the notes gate — the
// shared line-read loop, the -y skip+echo, and the forbidden-combination fail-loud
// path. It is an ENUMERATED choice set: options are the engine-supplied available
// sources as GateChoice keys (no free-form value entry), and def is the
// engine-supplied default (from the source flag/default). The Question is the terse
// "Source?" form, which renders well as a plain key:value-style prompt line
// ("Source? [github/gitlab]"). AcceptEcho is the chosen value string(def), so the
// -y echo reads "source: {chosen} (-y)" and a captured log shows which source was
// used. The presenter invents none of these — they all arrive via the args.
//
// Precondition: the supplied options keys and def MUST be ASCII enumerated values
// only. The shared parseChoice case-folds the input (strings.ToLower) before
// matching it against these keys, and AcceptEcho = string(def) must stay byte-pure
// ASCII for the plain "{Subject}: {AcceptEcho} (-y)" echo. A non-ASCII source value
// would render the plain echo wrong (or trip the plain byte-purity guard) and would
// not case-fold reliably. This contract is NOT enforced here — it holds because the
// engine's source enumeration is ASCII; a future change that broadens source values
// beyond ASCII must revisit it.
func SourceGate(options []GateChoice, def Choice) Gate {
	return Gate{
		Question:   "Source?",
		Subject:    "source",
		AcceptEcho: string(def),
		Choices:    valued(options),
		Default:    def,
	}
}

// TargetGate is regenerate's interactive TARGET selection prompt, the target
// counterpart of SourceGate: same enumerated-choice, shared-Prompt wiring. options
// are the engine-supplied available targets and def the engine-supplied default
// (from the target flag/default). The Question is the terse "Target?" form
// ("Target? [stable/beta]" in plain); Subject is "target"; AcceptEcho is the chosen
// value so the -y echo reads "target: {chosen} (-y)".
//
// Precondition: the supplied options keys and def MUST be ASCII enumerated values
// only, for the same reason as SourceGate. The shared parseChoice case-folds the
// input (strings.ToLower) before matching it against these keys, and
// AcceptEcho = string(def) must stay byte-pure ASCII for the plain
// "{Subject}: {AcceptEcho} (-y)" echo. A non-ASCII target value would render the
// plain echo wrong (or trip the plain byte-purity guard) and would not case-fold
// reliably. This contract is NOT enforced here — it holds because the engine's
// target enumeration is ASCII; a future change that broadens target values beyond
// ASCII must revisit it.
func TargetGate(options []GateChoice, def Choice) Gate {
	return Gate{
		Question:   "Target?",
		Subject:    "target",
		AcceptEcho: string(def),
		Choices:    valued(options),
		Default:    def,
	}
}

// valued is options as an enumerated gate offers them: each reads once it is the
// answer as the value it chose, as AcceptEcho reads the default, not as what that
// value is about.
func valued(options []GateChoice) []GateChoice {
	out := make([]GateChoice, len(options))
	for i, o := range options {
		out[i] = o
		if o.Answered == "" {
			out[i].Answered = string(o.Key)
		}
	}
	return out
}

// WriteAnswersGate asks, once the run is over, whether to write u to its File, mint
// committing nothing: the answers where the run answered any pause, else the drops.
// It is asked once the run is over (AfterRun), and its answer draws nothing: what came
// of it follows, the write's stage done, a warning, or the node left alone
// (ExclusionAnswersUnwritten).
func WriteAnswersGate(u UnwrittenAnswers) Gate {
	question := "Write this run's answers to " + u.File + "?"
	if !u.Answered {
		question = "Drop " + droppedEntries(u.Dropped) + " from " + u.File + ", as " + matchingNoFile(u.Dropped) + "?"
	}
	return Gate{
		Question:   question + " Nothing is committed, as " + pushBranchOff,
		Subject:    u.Node,
		AcceptEcho: "write",
		Choices: []GateChoice{
			{Key: ChoiceYes, Action: "write"},
			{Key: ChoiceNo, Action: "leave it to me"},
		},
		Default:  ChoiceYes,
		Stage:    u.Node,
		AfterRun: true,
	}
}

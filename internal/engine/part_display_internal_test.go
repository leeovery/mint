package engine

// White-box proofs that what mint prints about the exclusion answers and the
// [release] settings names the release's own .mint.toml: in a part its file, never
// the root's, which only mint commit reads.

import (
	"errors"
	"testing"
	"time"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter/presentertest"
)

const partDisplayFile = "apps/v1/.mint.toml"

func TestUnwind_InAPart_NamesThePartsConfigForTheAnswersItKept(t *testing.T) {
	t.Parallel()

	made := MadeState{answersFile: partDisplayFile}
	event := unwindEvent(StartState{Tag: "apps/v1/v0.3.4", Part: gitrepo.Part{Root: "/repo", Dir: "apps/v1"}}, made, unwindOutcome{answersKept: true, clean: true})
	if want := "kept your exclusion answers in " + partDisplayFile; event.Kept != want || event.KeptRow != want {
		t.Errorf("Kept, KeptRow = %q, %q, want both %q", event.Kept, event.KeptRow, want)
	}
	if want := "apps/v1 clean"; event.Repo != want {
		t.Errorf("Repo = %q, want %q: another part's work was never the unwind's to clean", event.Repo, want)
	}
	if got, want := unwoundTo(event, made.answersFile, true, true), "+ 1 commit (the "+partDisplayFile+" answers) · nothing pushed"; got != want {
		t.Errorf("close = %q, want %q", got, want)
	}

	left := MadeState{answersFile: partDisplayFile, answersLeft: true}
	if got, want := leftBehind(true, left), "your exclusion answers kept in "+partDisplayFile+" · nothing pushed"; got != want {
		t.Errorf("close with nothing to unwind = %q, want %q", got, want)
	}
	if got, want := unwindEvent(StartState{Tag: "apps/v1/v0.3.4", Part: gitrepo.Part{Root: "/repo", Dir: "apps/v1"}}, left, unwindOutcome{}).KeptRow, "kept your exclusion answers in "+partDisplayFile; got != want {
		t.Errorf("KeptRow of answers an ignored file holds = %q, want %q", got, want)
	}
}

func TestNotesFloorMoves_InAPart_SetOnNotesFailureInThePartsConfig(t *testing.T) {
	t.Parallel()

	moves := ReleaseDeps{}.notesFloorMoves(errors.New("notes failed"), config.Config{}, releaseRerun(ReleaseOptions{}, gitrepo.Part{Root: "/repo", Dir: "apps/v1"}), "", partDisplayFile)

	want := "Ship that list whenever the AI fails, under [release] in " + partDisplayFile + ":"
	for _, move := range moves.Moves {
		if move.Command == `on_notes_failure = "fallback"` {
			if move.Lead != want {
				t.Errorf("fallback move lead = %q, want %q", move.Lead, want)
			}
			return
		}
	}
	t.Errorf("no fallback move among %+v", moves.Moves)
}

func TestShowSuggestions_InAPart_NamesThePartsConfig(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	stage := startNotesStage(rec, time.Now)
	stage.suggested(notes.Suggestion{Glob: "docs/", Reason: "design notes"}, notes.Matches{})

	stage.showSuggestions(gitrepo.Part{Root: "/repo", Dir: "apps/v1"}, nil)

	for _, e := range rec.Events {
		if e.Kind == presentertest.KindExclusionSuggestions {
			if e.ExclusionSuggestions.File != partDisplayFile || !e.ExclusionSuggestions.NameFile {
				t.Errorf("suggestions File = %q, NameFile %v, want %q named", e.ExclusionSuggestions.File, e.ExclusionSuggestions.NameFile, partDisplayFile)
			}
			return
		}
	}
	t.Errorf("no suggestions shown among %v", rec.Kinds())
}

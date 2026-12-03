package engine

// White-box proofs that what mint prints about the exclusion answers and the
// [release] settings names the release's own .mint.toml: in a releasable its file, never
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

const releasableDisplayFile = "apps/v1/.mint.toml"

func TestUnwind_InAReleasable_NamesTheReleasablesConfigForTheAnswersItKept(t *testing.T) {
	t.Parallel()

	made := MadeState{answersFile: releasableDisplayFile}
	event := unwindEvent(StartState{Tag: "apps/v1/v0.3.4", Releasable: gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}}, made, unwindOutcome{answersKept: true, clean: true})
	if want := "kept your exclusion answers in " + releasableDisplayFile; event.Kept != want || event.KeptRow != want {
		t.Errorf("Kept, KeptRow = %q, %q, want both %q", event.Kept, event.KeptRow, want)
	}
	if want := "apps/v1 clean"; event.Repo != want {
		t.Errorf("Repo = %q, want %q: another releasable's work was never the unwind's to clean", event.Repo, want)
	}
	if got, want := unwoundTo(event, made.answersFile, true, true), "+ 1 commit (the "+releasableDisplayFile+" answers) · nothing pushed"; got != want {
		t.Errorf("close = %q, want %q", got, want)
	}

	left := MadeState{answersFile: releasableDisplayFile, answersLeft: true}
	if got, want := leftBehind(true, left), "your exclusion answers kept in "+releasableDisplayFile+" · nothing pushed"; got != want {
		t.Errorf("close with nothing to unwind = %q, want %q", got, want)
	}
	if got, want := unwindEvent(StartState{Tag: "apps/v1/v0.3.4", Releasable: gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}}, left, unwindOutcome{}).KeptRow, "kept your exclusion answers in "+releasableDisplayFile; got != want {
		t.Errorf("KeptRow of answers an ignored file holds = %q, want %q", got, want)
	}
}

func TestNotesFloorMoves_InAReleasable_SetOnNotesFailureInTheReleasablesConfig(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name               string
		releasable         gitrepo.Releasable
		file, wantSentence string
	}{
		{
			name: "a releasable", releasable: gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}, file: releasableDisplayFile,
			wantSentence: `set on_notes_failure = "fallback" under [release] in ` + releasableDisplayFile + ` to ship the commit-subject list rather than stop`,
		},
		{
			name: "a repo released whole", releasable: gitrepo.Releasable{Root: "/repo"}, file: ".mint.toml",
			wantSentence: `set on_notes_failure = "fallback" under [release] to ship the commit-subject list rather than stop`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			moves := ReleaseDeps{}.notesFloorMoves(errors.New("notes failed"), config.Config{}, releaseRerun(ReleaseOptions{}, tc.releasable), "", tc.releasable)

			want := "Ship that list whenever the AI fails, under [release] in " + tc.file + ":"
			for _, move := range moves.Moves {
				if move.Command == `on_notes_failure = "fallback"` {
					if move.Lead != want || move.Sentence != tc.wantSentence {
						t.Errorf("fallback move = %q / %q, want %q / %q", move.Lead, move.Sentence, want, tc.wantSentence)
					}
					return
				}
			}
			t.Errorf("no fallback move among %+v", moves.Moves)
		})
	}
}

func TestShowSuggestions_InAReleasable_NamesTheReleasablesConfig(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	stage := startNotesStage(rec, time.Now)
	stage.suggested(notes.Suggestion{Glob: "docs/", Reason: "design notes"}, notes.Matches{})

	stage.showSuggestions(gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}, nil)

	for _, e := range rec.Events {
		if e.Kind == presentertest.KindExclusionSuggestions {
			if e.ExclusionSuggestions.File != releasableDisplayFile || !e.ExclusionSuggestions.NameFile {
				t.Errorf("suggestions File = %q, NameFile %v, want %q named", e.ExclusionSuggestions.File, e.ExclusionSuggestions.NameFile, releasableDisplayFile)
			}
			return
		}
	}
	t.Errorf("no suggestions shown among %v", rec.Kinds())
}

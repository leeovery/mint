package engine

// White-box proofs that what mint prints about the exclusion answers and the
// [release] settings names the release's own .mint.toml: in a releasable its file, never
// the root's, which only mint commit reads.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mint/internal/ai"
	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter"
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

// Each notes-floor move that sets a key names the releasable's .mint.toml in a releasable
// below the root, for a release and a regenerate alike; a repo released whole keeps the
// wording it has always had.
func TestCauseMoves_InAReleasable_NameTheReleasablesConfig(t *testing.T) {
	t.Parallel()

	const in = " in " + releasableDisplayFile
	withPrompt := config.Config{Release: config.Release{Prompt: "Write the notes."}}
	for _, tc := range []struct {
		name    string
		failure error
		cfg     config.Config
		want    []string
	}{
		{name: "a timeout", failure: ai.ErrTimeout, want: []string{"raise [release].timeout%s"}},
		{name: "no AI tool", failure: ai.ErrCommandMissing, want: []string{"install the AI tool, or set ai_command%s"}},
		{
			name: "too large for the model", failure: notes.ErrTooLargeForModel,
			want: []string{"lower max_prompt_bytes%s, since the model accepts less than the cap", leanCommandMove, "exclude generated paths with [release].diff_exclude%s"},
		},
		{name: "no room, from the cap", failure: notes.ErrNoRoomForDiff, want: []string{"raise max_prompt_bytes%s, since it is below the fixed part of mint's own instructions"}},
		{
			name: "no room, from the prompt", failure: notes.ErrNoRoomForDiff, cfg: withPrompt,
			want: []string{"shorten [release].prompt%s, which every call carries in full, to leave room for the diff under max_prompt_bytes"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for _, where := range []struct {
				releasable gitrepo.Releasable
				in         string
			}{
				{releasable: gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}, in: in},
				{releasable: gitrepo.Releasable{Root: "/repo"}},
			} {
				want := make([]string, len(tc.want))
				for i, sentence := range tc.want {
					if strings.Contains(sentence, "%s") {
						sentence = fmt.Sprintf(sentence, where.in)
					}
					want[i] = sentence
				}
				release := ReleaseDeps{Yes: true}.notesFloorMoves(tc.failure, tc.cfg, releaseRerun(ReleaseOptions{}, where.releasable), "", where.releasable).Moves[3:]
				regenerate := regenerateNotesFloorMoves(tc.failure, tc.cfg, regenerateRerun("0.3.6", RegenerateTargetRelease, ""), "", where.releasable).Moves[1:]
				for verb, moves := range map[string][]presenter.NextMove{"release": release, "regenerate": regenerate} {
					var got []string
					for _, move := range moves {
						got = append(got, move.Sentence)
					}
					if !slices.Equal(got, want) {
						t.Errorf("%s in %q: cause moves = %q, want %q", verb, where.releasable.Dir, got, want)
					}
				}
			}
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

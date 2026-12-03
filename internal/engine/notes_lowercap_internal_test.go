package engine

import (
	"testing"

	"mint/internal/gitrepo"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
)

func TestNotesStage_HalvedRun_HintsTheLargestCallsExactByteCount(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	stage := &notesStage{p: rec}
	stage.CallSucceeded(1_259_999)
	stage.Halved(3, 2)
	stage.CallSucceeded(1_260_001)
	stage.CallSucceeded(630_000)
	stage.Merged(5)
	rec.Events = nil

	hintLowerCap(rec, stage.lowerCap(), gitrepo.Releasable{Root: "/repo"})

	want := presenter.Warning{
		Label:   "max_prompt_bytes",
		Message: "set higher than this model accepts; set max_prompt_bytes = 1260001, the largest call that succeeded",
	}
	if len(rec.Events) != 1 || rec.Events[0].Kind != presentertest.KindWarn || rec.Events[0].Warn != want {
		t.Fatalf("events = %+v, want only the hint %+v", rec.Events, want)
	}
}

// In a releasable below the root, the hint names the releasable's .mint.toml, as the
// repo's root also has one the releasable never reads.
func TestHintLowerCap_InAReleasable_NamesItsConfig(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}

	hintLowerCap(rec, 630_000, gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"})

	want := "set higher than this model accepts; set max_prompt_bytes = 630000 in apps/v1/.mint.toml, the largest call that succeeded"
	if len(rec.Events) != 1 || rec.Events[0].Warn.Message != want {
		t.Fatalf("events = %+v, want only the hint %q", rec.Events, want)
	}
}

func TestNotesStage_RunWithNoHalving_NoHint(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	stage := &notesStage{p: rec}
	stage.CallSucceeded(1_260_001)

	hintLowerCap(rec, stage.lowerCap(), gitrepo.Releasable{Root: "/repo"})

	if len(rec.Events) != 0 {
		t.Fatalf("events = %+v, want none", rec.Events)
	}
}

func TestNotesStage_HalvedRunWithNoMerge_NoCap(t *testing.T) {
	t.Parallel()

	stage := &notesStage{p: &presentertest.RecordingPresenter{}}
	stage.Halved(0, 2)
	stage.CallSucceeded(630_000)

	if got := stage.lowerCap(); got != 0 {
		t.Errorf("lowerCap() = %d, want 0 for a halved run whose notes were not written", got)
	}
}

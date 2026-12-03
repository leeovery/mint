package engine_test

// A regenerate given --part prints its commands with the --part as given, so pasted
// where it ran they regenerate the same part; with none given they carry none.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

// assertCommandsCarry fails unless every mint command among commands carries arg, and
// no other --part, and at least one is there.
func assertCommandsCarry(t *testing.T, commands []string, arg string) {
	t.Helper()
	commands = slices.DeleteFunc(commands, func(command string) bool { return !strings.HasPrefix(command, "mint ") })
	if len(commands) == 0 {
		t.Fatal("no next move named a mint command")
	}
	for _, command := range commands {
		if carries := strings.Contains(command, " --part "); carries != (arg != "") || !strings.Contains(command, arg) {
			t.Errorf("next move command = %q, want it to carry %q and no other --part", command, arg)
		}
	}
}

func TestRegenerateRun_NotesFloorInAPart_NamesItsMovesWithThePartGiven(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ given, want string }{
		{given: "apps/v1", want: " --part apps/v1"},
		{given: "", want: ""},
	} {
		run := newPartRun(t, regenFloorTag, "v1.1.0")
		folderAt(run.git(), folderEntry, regenFloorTag)
		run.req.PartFlag = tc.given
		run.req.ProduceBody = func(ctx context.Context, _ engine.RegenerateSource, sinks engine.NotesSinks) (string, error) {
			return singlePassFailsUnder("")(ctx, version.Resolution{Tag: regenFloorTag, PreviousTag: "v1.1.0"}, sinks)
		}

		assertExitsOne(t, run.regenerate(t))
		assertCommandsCarry(t, nextMoveCommands(run.rec), tc.want)
	}
}

func TestRegenerateAll_SkipInAPart_NamesItsMoveWithThePartGiven(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ given, want string }{
		{given: "apps/v1", want: " --part apps/v1"},
		{given: "", want: ""},
	} {
		f := runner.NewFakeRunner()
		folderAt(f, folderEntry, "apps/v1/v0.2.0")
		f.Seed("git", runner.Result{}, nil)
		f.Seed("gh", runner.Result{}, nil)
		rec := &presentertest.RecordingPresenter{}
		produced := 0
		req := partBatch([]version.Resolution{{Tag: "apps/v1/v0.2.0", PreviousTag: "apps/v1/v0.1.0"}}, &produced)
		req.PartFlag = tc.given
		req.ProduceBody = func(context.Context, engine.RegenerateSource, version.Resolution, string, engine.NotesSinks) (string, error) {
			return "", errors.New("the AI failed")
		}

		if err := engine.RegenerateAllValidated(t.Context(), batchDeps(rec, f), newFakePublisher(), req, true); err != nil {
			t.Fatalf("RegenerateAllValidated returned unexpected error: %v", err)
		}
		assertCommandsCarry(t, nextMoveCommands(rec), tc.want)
	}
}

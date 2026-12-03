package engine_test

// A regenerate given --releasable prints its commands with the --releasable as given, so
// pasted where it ran they regenerate the same releasable; with none given they carry
// none. A releasable's regenerate sets out for the releasable's own tag.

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
// no other --releasable, and at least one is there.
func assertCommandsCarry(t *testing.T, commands []string, arg string) {
	t.Helper()
	commands = slices.DeleteFunc(commands, func(command string) bool { return !strings.HasPrefix(command, "mint ") })
	if len(commands) == 0 {
		t.Fatal("no next move named a mint command")
	}
	want := 0
	if arg != "" {
		want = 1
	}
	for _, command := range commands {
		if strings.Count(command, " --releasable ") != want || !strings.Contains(command, arg) {
			t.Errorf("next move command = %q, want it to carry %q and no other --releasable", command, arg)
		}
	}
}

func TestRegenerateRun_NotesFloorInAReleasable_NamesItsMovesWithTheReleasableGiven(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ given, want string }{
		{given: "apps/v1", want: " --releasable apps/v1"},
		{given: "", want: ""},
	} {
		run := newReleasableRun(t, regenFloorTag, "v1.1.0")
		folderAt(run.git(), folderEntry, regenFloorTag)
		run.req.ReleasableFlag = tc.given
		run.req.ProduceBody = func(ctx context.Context, _ engine.RegenerateSource, sinks engine.NotesSinks) (string, error) {
			return singlePassFailsUnder("")(ctx, version.Resolution{Tag: regenFloorTag, PreviousTag: "v1.1.0"}, sinks)
		}

		assertExitsOne(t, run.regenerate(t))
		assertCommandsCarry(t, nextMoveCommands(run.rec), tc.want)
	}
}

func TestRegenerateAll_SkipInAReleasable_NamesItsMoveWithTheReleasableGiven(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ given, want string }{
		{given: "apps/v1", want: " --releasable apps/v1"},
		{given: "", want: ""},
	} {
		f := runner.NewFakeRunner()
		folderAt(f, folderEntry, "apps/v1/v0.2.0")
		f.Seed("git", runner.Result{}, nil)
		f.Seed("gh", runner.Result{}, nil)
		rec := &presentertest.RecordingPresenter{}
		produced := 0
		req := releasableBatch([]version.Resolution{{Tag: "apps/v1/v0.2.0", PreviousTag: "apps/v1/v0.1.0"}}, &produced)
		req.ReleasableFlag = tc.given
		req.ProduceBody = func(context.Context, engine.RegenerateSource, version.Resolution, string, engine.NotesSinks) (string, error) {
			return "", errors.New("the AI failed")
		}

		if err := engine.RegenerateAllValidated(t.Context(), batchDeps(rec, f), newFakePublisher(), req, true); err != nil {
			t.Fatalf("RegenerateAllValidated returned unexpected error: %v", err)
		}
		assertCommandsCarry(t, nextMoveCommands(rec), tc.want)
	}
}

// A releasable's regenerate sets out for the version's tag under the releasable's folder,
// which the rail's end station waits at.
func TestRegenerateRun_InAReleasable_SetsOutForTheReleasablesTag(t *testing.T) {
	t.Parallel()

	run := newReleasableRun(t, "apps/v1/v0.3.4", "apps/v1/v0.3.3")
	folderAt(run.git(), folderEntry, "apps/v1/v0.3.4")
	if err := run.regenerate(t); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	at := slices.IndexFunc(run.rec.Events, func(ev presentertest.Event) bool {
		return ev.Kind == presentertest.KindRunStarted && ev.RunStarted.Start.Name != ""
	})
	if at < 0 {
		t.Fatalf("kinds = %v, want the run's start station", run.rec.Kinds())
	}
	if got, want := run.rec.Events[at].RunStarted.Tag, "apps/v1/v0.3.4"; got != want {
		t.Errorf("RunStarted Tag = %q, want %q", got, want)
	}
}

package engine

// White-box proofs that every command mint prints for a run given --part carries the
// folder as given, so pasted where the run started it finds the same part, and that a
// run with no --part, or one on the repo's root, prints its commands as it always has.

import (
	"errors"
	"strings"
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter/presentertest"
)

var (
	argPart = gitrepo.Part{Root: "/repo", Dir: "apps/v1"}
	argRoot = gitrepo.Part{Root: "/repo"}
)

func TestPartArg(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		given string
		part  gitrepo.Part
		want  string
	}{
		{name: "a part given --part", given: "apps/v1", part: argPart, want: " --part apps/v1"},
		{name: "as given, relative to the caller's folder", given: "../v1", part: argPart, want: " --part ../v1"},
		{name: "shell-quoted", given: "my app", part: gitrepo.Part{Root: "/repo", Dir: "my app"}, want: " --part 'my app'"},
		{name: "a part found from where it ran", given: "", part: argPart, want: ""},
		{name: "the root, from the root shim", given: ".", part: argRoot, want: ""},
		{name: "a repo released whole", given: "", part: argRoot, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := partArg(tc.given, tc.part); got != tc.want {
				t.Errorf("partArg(%q, %+v) = %q, want %q", tc.given, tc.part, got, tc.want)
			}
		})
	}
}

func TestReleaseRerun_CarriesThePartItWasGiven(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		opts ReleaseOptions
		part gitrepo.Part
		want string
	}{
		{name: "a part given --part", opts: ReleaseOptions{Part: "apps/v1", DryRun: true}, part: argPart, want: "mint release --dry-run --part apps/v1"},
		{name: "a part found from where it ran", opts: ReleaseOptions{DryRun: true}, part: argPart, want: "mint release --dry-run"},
		{name: "the root shim's --part .", opts: ReleaseOptions{Part: ".", DryRun: true}, part: argRoot, want: "mint release --dry-run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := releaseRerun(tc.opts, tc.part).command; got != tc.want {
				t.Errorf("releaseRerun command = %q, want %q", got, tc.want)
			}
		})
	}
}

// A part's run given --part prints each command it names with the --part.
func TestPrintedCommands_InAPartGivenPart_CarryThePart(t *testing.T) {
	t.Parallel()

	const arg = " --part apps/v1"
	release := releaseRerun(ReleaseOptions{Part: "apps/v1"}, argPart)
	regenerate := regenerateRerun("0.3.6", RegenerateTargetBoth, arg)
	saved := savedFailure(t)

	commands := map[string]string{
		"the notes floor's --notes-file": ReleaseDeps{}.notesFloorMoves(errors.New("failed"), config.Config{}, release, "", "apps/v1/.mint.toml").Moves[0].Command,
		"the notes floor's --no-ai":      ReleaseDeps{}.notesFloorMoves(errors.New("failed"), config.Config{}, release, "", "apps/v1/.mint.toml").Moves[1].Command,
		"the regenerate floor's":         regenerateNotesFloorMoves(errors.New("failed"), config.Config{}, regenerate, "").Moves[0].Command,
		"the preview again":              previewAgainMoves(release).Moves[0].Command,
		"the publish heal":               publishHeal(t, arg),
		"a skip's saved notes":           skippedVersion{Tag: "apps/v1/v0.3.6", saved: "/cache/n.md"}.move(RegenerateSourceFresh, RegenerateTargetBoth, arg).Command,
		"a bodiless skip's":              skippedVersion{Tag: "apps/v1/v0.3.6", bodiless: true}.move(RegenerateSourceTag, RegenerateTargetBoth, arg).Command,
		"a skip's try again":             skippedVersion{Tag: "apps/v1/v0.3.6"}.move(RegenerateSourceTag, RegenerateTargetBoth, arg).Command,
		"a skip's saved-notes pointer":   savedNotesPointer(saved, regenerate),
		"a regenerate heal":              healCommand(arg),
		"the fallback's regenerate":      fallbackWarning(t, release, saved),
	}
	for name, command := range commands {
		if !strings.Contains(command, arg) {
			t.Errorf("%s: %q, want it to carry %q", name, command, arg)
		}
	}
}

// A run found from where it ran, or on the root, prints its commands with no --part.
func TestPrintedCommands_WithNoPartArg_CarryNone(t *testing.T) {
	t.Parallel()

	for _, opts := range []ReleaseOptions{{}, {Part: "."}} {
		release := releaseRerun(opts, argRoot)
		saved := savedFailure(t)
		for name, command := range map[string]string{
			"the release again":         release.command,
			"the publish heal":          publishHeal(t, partArg(opts.Part, argRoot)),
			"the fallback's regenerate": fallbackWarning(t, release, saved),
			"a regenerate heal":         healCommand(partArg(opts.Part, argRoot)),
		} {
			if strings.Contains(command, "--part") {
				t.Errorf("%s with --part %q: %q, want no --part", name, opts.Part, command)
			}
		}
	}
}

// savedFailure is a notes failure whose chunk notes were saved.
func savedFailure(t *testing.T) error {
	t.Helper()
	failure := notes.KeepPartNotes(errors.New("failed"), notes.MergeInputs{}, func(string) (string, error) { return "/cache/n.md", nil })
	if notes.SavedChunkNotesPath(failure) == "" {
		t.Fatal("no chunk notes saved")
	}
	return failure
}

// publishHeal is the command the publish failure's next move names.
func publishHeal(t *testing.T, arg string) string {
	t.Helper()
	rec := &presentertest.RecordingPresenter{}
	warnPublishFailed(rec, errors.New("gh failed"), "0.3.6", arg)
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindNextMoves {
			return ev.NextMoves.Moves[0].Command
		}
	}
	t.Fatal("no next moves")
	return ""
}

// healCommand is the regenerate heal's command, its notes unsaved.
func healCommand(arg string) string {
	_, with := healMove(ReleaseDeps{}, argPart, "apps/v1/v0.3.6", "notes\n", "GitHub release", arg)
	return with
}

// fallbackWarning is the warning a real run's fallback to the commit subjects prints,
// naming the regenerate that puts the saved notes on the release.
func fallbackWarning(t *testing.T, again rerun, cause error) string {
	t.Helper()
	rec := &presentertest.RecordingPresenter{}
	(&notesStage{p: rec, fallbackCause: cause}).warnFallback(again, "0.3.6")
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindWarn {
			_, regenerate, _ := strings.Cut(ev.Warn.Message, "put them on it with ")
			regenerate, _, _ = strings.Cut(regenerate, ", or if")
			return regenerate
		}
	}
	t.Fatal("no warning")
	return ""
}

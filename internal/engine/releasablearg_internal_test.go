package engine

// White-box proofs that every command mint prints for a run given --releasable carries the
// folder as given, so pasted where the run started it finds the same releasable, and that a
// run with no --releasable, or one on the repo's root, prints its commands as it always
// has.

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"mint/internal/config"
	"mint/internal/git"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

var (
	argReleasable = gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}
	argRoot       = gitrepo.Releasable{Root: "/repo"}
)

func TestReleasableArg(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		given      string
		releasable gitrepo.Releasable
		want       string
	}{
		{name: "a releasable given --releasable", given: "apps/v1", releasable: argReleasable, want: " --releasable apps/v1"},
		{name: "as given, relative to the caller's folder", given: "../v1", releasable: argReleasable, want: " --releasable ../v1"},
		{name: "shell-quoted", given: "my app", releasable: gitrepo.Releasable{Root: "/repo", Dir: "my app"}, want: " --releasable 'my app'"},
		{name: "a releasable found from where it ran", given: "", releasable: argReleasable, want: ""},
		{name: "the root, from the root shim", given: ".", releasable: argRoot, want: ""},
		{name: "a repo released whole", given: "", releasable: argRoot, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := releasableArg(tc.given, tc.releasable); got != tc.want {
				t.Errorf("releasableArg(%q, %+v) = %q, want %q", tc.given, tc.releasable, got, tc.want)
			}
		})
	}
}

func TestReleaseRerun_CarriesTheReleasableItWasGiven(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		opts       ReleaseOptions
		releasable gitrepo.Releasable
		want       string
	}{
		{name: "a releasable given --releasable", opts: ReleaseOptions{Releasable: "apps/v1", DryRun: true}, releasable: argReleasable, want: "mint release --dry-run --releasable apps/v1"},
		{name: "a releasable found from where it ran", opts: ReleaseOptions{DryRun: true}, releasable: argReleasable, want: "mint release --dry-run"},
		{name: "the root shim's --releasable .", opts: ReleaseOptions{Releasable: ".", DryRun: true}, releasable: argRoot, want: "mint release --dry-run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := releaseRerun(tc.opts, tc.releasable).command; got != tc.want {
				t.Errorf("releaseRerun command = %q, want %q", got, tc.want)
			}
		})
	}
}

// A releasable's run given --releasable prints each command it names with the --releasable.
func TestPrintedCommands_InAReleasableGivenReleasable_CarryTheReleasable(t *testing.T) {
	t.Parallel()

	const arg = " --releasable apps/v1"
	release := releaseRerun(ReleaseOptions{Releasable: "apps/v1"}, argReleasable)
	regenerate := regenerateRerun("0.3.6", RegenerateTargetBoth, arg)
	saved := savedFailure(t)

	commands := map[string]string{
		"the notes floor's --notes-file": ReleaseDeps{}.notesFloorMoves(errors.New("failed"), config.Config{}, release, "", argReleasable).Moves[0].Command,
		"the notes floor's --no-ai":      ReleaseDeps{}.notesFloorMoves(errors.New("failed"), config.Config{}, release, "", argReleasable).Moves[1].Command,
		"the regenerate floor's":         regenerateNotesFloorMoves(errors.New("failed"), config.Config{}, regenerate, "", argReleasable).Moves[0].Command,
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

// A run found from where it ran, or on the root, prints its commands with no --releasable.
func TestPrintedCommands_WithNoReleasableArg_CarryNone(t *testing.T) {
	t.Parallel()

	for _, opts := range []ReleaseOptions{{}, {Releasable: "."}} {
		release := releaseRerun(opts, argRoot)
		saved := savedFailure(t)
		for name, command := range map[string]string{
			"the release again":         release.command,
			"the publish heal":          publishHeal(t, releasableArg(opts.Releasable, argRoot)),
			"the fallback's regenerate": fallbackWarning(t, release, saved),
			"a regenerate heal":         healCommand(releasableArg(opts.Releasable, argRoot)),
		} {
			if strings.Contains(command, "--releasable") {
				t.Errorf("%s with --releasable %q: %q, want no --releasable", name, opts.Releasable, command)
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
	_, with := healMove(ReleaseDeps{}, argReleasable, "apps/v1/v0.3.6", "notes\n", "GitHub release", arg)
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

// --set-version takes a lone leading v in a releasable below the root, and at the root
// only where the prefix is exactly that v.
func TestResolveNextVersion_ALoneVOnlyInAReleasable(t *testing.T) {
	t.Parallel()

	opts := ReleaseOptions{SetVersion: "v0.4.0"}
	if next, _, err := resolveNextVersion(version.SemVer{}, "apps/v1/v", true, opts); err != nil || next.String("") != "0.4.0" {
		t.Errorf("in a releasable = %v, %v, want 0.4.0", next, err)
	}
	if _, _, err := resolveNextVersion(version.SemVer{}, "release-v", false, opts); err == nil {
		t.Error("at the root under release-v, v0.4.0 was taken, want a rejection")
	}
}

// A printed regenerate quotes its tag where the shell would read it otherwise, beside
// the quoted --releasable; a tag of plain characters prints as it always has.
func TestPrintedRegenerates_QuoteTheTag(t *testing.T) {
	t.Parallel()

	arg := releasableArg("apps/a&b", gitrepo.Releasable{Root: "/repo", Dir: "apps/a&b"})
	for _, tc := range []struct{ got, want string }{
		{got: regenerateRerun("apps/a&b/v0.3.6", RegenerateTargetRelease, arg).command, want: "mint release regenerate 'apps/a&b/v0.3.6' --target release --releasable 'apps/a&b'"},
		{got: regenerateMoveCommand("apps/a&b/v0.3.6", RegenerateSourceTag, RegenerateTargetRelease, arg), want: "mint release regenerate 'apps/a&b/v0.3.6' --source tag --target release --releasable 'apps/a&b'"},
		{got: regenerateRerun("v1.2.3", RegenerateTargetRelease, "").command, want: "mint release regenerate v1.2.3 --target release"},
		{got: regenerateMoveCommand("apps/v1/v1.2.3", RegenerateSourceTag, RegenerateTargetRelease, ""), want: "mint release regenerate apps/v1/v1.2.3 --source tag --target release"},
	} {
		if tc.got != tc.want {
			t.Errorf("command = %q, want %q", tc.got, tc.want)
		}
	}
}

// The unwind's manual step for a tag it could not delete quotes the tag where the shell
// would read it otherwise; a tag of plain characters prints as it always has.
func TestDeleteTagIfMade_ManualStepQuotesTheTag(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ tag, want string }{
		{tag: "apps/a&b/v0.0.1", want: "git tag -d 'apps/a&b/v0.0.1'"},
		{tag: "v0.0.1", want: "git tag -d v0.0.1"},
	} {
		f := runner.NewFakeRunner()
		f.Seed("git", runner.Result{ExitCode: 1, Stderr: "error: cannot delete\n"}, errors.New("exit status 1"))
		rec := &presentertest.RecordingPresenter{}
		deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f)}

		deleteTagIfMade(t.Context(), deps, StartState{Tag: tc.tag}, MadeState{TagCreated: true})

		var commands []string
		for _, ev := range rec.Events {
			if ev.Kind == presentertest.KindNextMoves {
				for _, move := range ev.NextMoves.Moves {
					commands = append(commands, move.Command)
				}
			}
		}
		if !slices.Equal(commands, []string{tc.want}) {
			t.Errorf("manual step commands = %q, want %q", commands, tc.want)
		}
	}
}

package engine_test

// This file pins the exclusion check's answers where the release branch takes no
// pushes ([release] push_branch = false): they shape this release's notes, and mint
// writes and commits nothing, handing over the lines to land by pull request instead.

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// tagAloneRelease runs an attended prior-tag release whose branch takes no pushes and
// is in sync with origin, under config, git listing tree as HEAD's and the prior tag's
// files and answering the notes calls with gitCalls, then the tag, then each call after
// it with pushed in turn, the push first; claude answering the check with checkAnswer and
// the notes with aiBody.
func tagAloneRelease(t *testing.T, rec *presentertest.RecordingPresenter, config string, tree []string, gitCalls []runner.ScriptedCall, checkAnswer string, pushed ...runner.ScriptedCall) (*runner.FakeRunner, string, error) {
	t.Helper()
	root := t.TempDir()
	writeConfig(t, root, config)
	f := runner.NewFakeRunner()
	seedPriorTagReadGatesSynced(f, root, "main", "0\t0")
	seedTrees(f, tree...)
	f.SeedSequence("git", gitCalls...)
	f.SeedSequence("git", append([]runner.ScriptedCall{ScriptedOut("")}, pushed...)...) // tag -a, then the push on
	f.SeedSequence("claude", ScriptedOut(checkAnswer), ScriptedOut(aiBody))
	f.SeedFallback("gh", runner.Result{}, nil)
	return f, root, engine.Release(t.Context(), attendedDeps(rec, f), priorTagNormalAIOptions())
}

// notesStepsFrom is the git steps f recorded from the first notes diff on, a step
// piping anything but pathspecs shown as its command line alone.
func notesStepsFrom(t *testing.T, f *runner.FakeRunner) []string {
	t.Helper()
	lines := pathspecStepLines(f)
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "git diff --src-prefix=a/") })
	if i < 0 {
		t.Fatalf("no notes diff among the git steps:\n  %s", strings.Join(lines, "\n  "))
	}
	return lines[i:]
}

// assertNothingAddedOrCommitted fails if the run staged or committed anything.
func assertNothingAddedOrCommitted(t *testing.T, f *runner.FakeRunner) {
	t.Helper()
	for _, inv := range invocationsNamed(f, "git") {
		args := inv.Args
		if len(args) > 2 && args[0] == "-C" {
			args = args[2:]
		}
		if len(args) > 0 && (args[0] == "add" || args[0] == "commit") {
			t.Errorf("the run ran git %q", inv.Args)
		}
	}
}

// tagAloneNotes is a tag-alone release's git steps from its notes on: the diff the
// check reads, less loaded, the [release] list's exclusions; where readsTrees, the
// reads of HEAD's and the prior tag's files for the entries matching none; where the
// run answered Exclude, the diff again less excluded too; the commit text and the
// Change Map's reads; then the tag and its push, the tag alone.
func tagAloneNotes(loaded []string, readsTrees bool, excluded []string) []string {
	git := func(head string, pathspecs []string) string {
		return "git " + head + " " + priorTag + "..HEAD -- " + strings.Join(append([]string{"."}, pathspecs...), " ")
	}
	const diff = "diff --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff"
	base := slices.Concat(builtinExcludes, loaded)
	steps := []string{git(diff, base)}
	if readsTrees {
		steps = append(steps, "git "+strings.Join(lsTree("HEAD"), " "), "git "+strings.Join(lsTree(priorTag), " "))
	}
	all := slices.Concat(base, excluded)
	if len(excluded) > 0 {
		steps = append(steps, git(diff, all))
	}
	return append(steps,
		git("log --full-history --reverse -z --format=%H%n%P%n%B", all),
		git("diff --name-status", all),
		git("diff --numstat", all),
		"git tag -a --cleanup=verbatim "+nextTag+" -F -",
		"git push origin "+nextTag,
	)
}

// An attended release whose branch takes no pushes, answering the check or finding
// entries that match no file, writes nothing to .mint.toml and stages and commits
// nothing: the narration hands over each changed [release] list as it would read.
func TestRelease_BranchTakesNoPushes_AnswersWriteAndCommitNothingAndHandOverTheLines(t *testing.T) {
	t.Parallel()

	const base = "[release]\npush_branch = false\nchangelog = false\n"
	tree := []string{"src/export.go", "docs/design/a.md", "test/fixtures/export.json", "specs/a.md", "docs/api/index.md"}
	for _, tc := range []struct {
		name     string
		lists    string
		pauses   []presenter.Choice
		answer   string
		calls    []runner.ScriptedCall
		steps    []string
		answered bool
		dropped  []string
		land     []string
	}{
		{
			name:   "an exclude answer",
			pauses: []presenter.Choice{presenter.ChoiceExclude},
			answer: designDocAnswer,
			calls:  append([]runner.ScriptedCall{ScriptedOut(exportGoDiff + designDocDiff), ScriptedOut(exportGoDiff)}, exportOnlyChangeMap...),
			steps:  tagAloneNotes(nil, false, []string{":(exclude)docs/design/"}), answered: true,
			land: []string{`diff_exclude = ["docs/design/"]`},
		},
		{
			name:   "a keep answer, beside lists that match files",
			lists:  "diff_exclude = [\"specs/\"]\ndiff_keep = [\"docs/api/\"]\n",
			pauses: []presenter.Choice{presenter.ChoiceKeep},
			answer: "test/fixtures/: test data\n",
			calls: []runner.ScriptedCall{
				ScriptedOut(exportGoDiff + fixturesDiff),
				ScriptedOut("M\tsrc/export.go\nA\ttest/fixtures/export.json\n"),
				ScriptedOut("1\t1\tsrc/export.go\n1\t0\ttest/fixtures/export.json\n"),
			},
			steps:    tagAloneNotes([]string{":(exclude)specs/"}, true, nil),
			answered: true,
			land:     []string{`diff_keep = ["docs/api/", "test/fixtures/"]`},
		},
		{
			name:   "exclude and keep answers, with an entry matching no file",
			lists:  "diff_exclude = [\"specs/\", \"old/\"]\n",
			pauses: []presenter.Choice{presenter.ChoiceExclude, presenter.ChoiceKeep},
			answer: designAndFixturesAnswer,
			calls: []runner.ScriptedCall{
				ScriptedOut(exportGoDiff + designDocDiff + fixturesDiff),
				ScriptedOut(exportGoDiff + fixturesDiff),
				ScriptedOut("M\tsrc/export.go\nA\ttest/fixtures/export.json\n"),
				ScriptedOut("1\t1\tsrc/export.go\n1\t0\ttest/fixtures/export.json\n"),
			},
			steps:    tagAloneNotes([]string{":(exclude)specs/", ":(exclude)old/"}, true, []string{":(exclude)docs/design/"}),
			answered: true,
			dropped:  []string{"old/"},
			land:     []string{`diff_exclude = ["specs/", "docs/design/"]`, `diff_keep = ["test/fixtures/"]`},
		},
		{
			name:    "entries matching no file, nothing asked",
			lists:   "diff_exclude = [\"specs/\", \".github/workflows/\"]\ndiff_keep = [\".goreleaser.yaml\"]\n",
			answer:  "none",
			calls:   notesCallsAskingNothing(),
			steps:   tagAloneNotes([]string{":(exclude)specs/", ":(exclude).github/workflows/"}, true, nil),
			dropped: []string{".github/workflows/", ".goreleaser.yaml"},
			land:    []string{`diff_exclude = ["specs/"]`, `diff_keep = []`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			config := base + tc.lists
			rec := answeringGates(tc.pauses, nil)
			f, root, err := tagAloneRelease(t, rec, config, tree, tc.calls, tc.answer, ScriptedOut(""))
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			if got := notesStepsFrom(t, f); !slices.Equal(got, tc.steps) {
				t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tc.steps, "\n  "))
			}
			assertNothingAddedOrCommitted(t, f)
			if got := readConfigFile(t, root); got != config {
				t.Errorf(".mint.toml =\n%s\nwant it as it was\n%s", got, config)
			}
			want := presenter.ExclusionAnswers{Stage: "notes", Key: "check", File: ".mint.toml", Table: "[release]",
				Answered: tc.answered, Dropped: tc.dropped, Land: tc.land}
			if got := answersPayload(t, rec); !reflect.DeepEqual(got, want) {
				t.Errorf("answers payload = %+v, want %+v", got, want)
			}
		})
	}
}

// An Exclude answer still leaves its files out of the release's notes where nothing
// records it: the notes call carries the diff without them.
func TestRelease_BranchTakesNoPushes_AnExcludeAnswerStillShapesThisReleasesNotes(t *testing.T) {
	t.Parallel()

	rec := answeringGates([]presenter.Choice{presenter.ChoiceExclude}, nil)
	f, _, err := tagAloneRelease(t, rec, tagAloneConfig, nil,
		append([]runner.ScriptedCall{ScriptedOut(exportGoDiff + designDocDiff), ScriptedOut(exportGoDiff)}, exportOnlyChangeMap...),
		designDocAnswer, ScriptedOut(""))
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	assertNotesGitCallsExclude(t, f, priorTag+"..HEAD", append(slices.Clone(builtinExcludes), ":(exclude)docs/design/")...)
	notesCalls := notesInvocations(f, "claude")
	if len(notesCalls) != 1 {
		t.Fatalf("notes calls = %d, want one", len(notesCalls))
	}
	if !strings.Contains(notesCalls[0].Stdin, "\n\n"+exportGoDiff+"\n\n") {
		t.Errorf("the notes call does not carry the post-answer diff:\n%s", notesCalls[0].Stdin)
	}
	assertNoNotesCallCarries(t, f, "docs/design/")
}

// A push rejected after the check was answered unwinds with nothing of the answers to
// keep: the tag deleted, no commit reset or made, and .mint.toml as it was.
func TestRelease_BranchTakesNoPushes_ARejectedPushAfterAnswering_RecommitsNoAnswers(t *testing.T) {
	t.Parallel()

	rec := answeringGates([]presenter.Choice{presenter.ChoiceExclude}, nil)
	f, root, err := tagAloneRelease(t, rec, tagAloneConfig, nil,
		append([]runner.ScriptedCall{ScriptedOut(exportGoDiff + designDocDiff), ScriptedOut(exportGoDiff)}, exportOnlyChangeMap...),
		designDocAnswer, gitRejected(pushRejectedStderr), ScriptedOut(""))
	if err == nil {
		t.Fatal("Release returned nil, want the rejected push to fail it")
	}

	want := append(tagAloneNotes(nil, false, []string{":(exclude)docs/design/"}), "git tag -d "+nextTag)
	if got := notesStepsFrom(t, f); !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	assertNothingAddedOrCommitted(t, f)
	if got := readConfigFile(t, root); got != tagAloneConfig {
		t.Errorf(".mint.toml =\n%s\nwant it as it was\n%s", got, tagAloneConfig)
	}
	unwound := rec.Events[indexOfKind(rec, presentertest.KindUnwound)].Unwound
	if want := (presenter.Unwind{Undone: "deleted tag " + nextTag, Repo: "repo clean", Key: "unwind"}); unwound != want {
		t.Errorf("unwind = %+v, want %+v", unwound, want)
	}
}

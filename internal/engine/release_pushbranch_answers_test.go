package engine_test

// This file pins the exclusion check's answers where the release branch takes no
// pushes ([release] push_branch = false): they shape this release's notes, mint writes
// and commits nothing as the check records them, and once the run is over an attended
// run asks whether to write them, a yes writing them uncommitted.

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/git"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/release"
	"mint/internal/runner"
	"mint/internal/timings"
)

// tagAloneRelease runs an attended prior-tag release whose branch takes no pushes and
// is in sync with origin, under config, git listing tree as HEAD's and the prior tag's
// files and answering the notes calls with gitCalls, then the tag, then each call after
// it with pushed in turn, the push first; claude answering the check with checkAnswer and
// the notes with aiBody.
func tagAloneRelease(t *testing.T, rec *presentertest.RecordingPresenter, config string, tree []string, gitCalls []runner.ScriptedCall, checkAnswer string, pushed ...runner.ScriptedCall) (*runner.FakeRunner, string, error) {
	t.Helper()
	return tagAloneReleaseWith(t, t.Context(), nil, rec, config, tree, gitCalls, checkAnswer, pushed...)
}

// tagAloneReleaseWith is tagAloneRelease under ctx, its deps set further by set, given
// the repo's root, where it is given.
func tagAloneReleaseWith(t *testing.T, ctx context.Context, set func(d *engine.ReleaseDeps, root string), rec *presentertest.RecordingPresenter, config string, tree []string, gitCalls []runner.ScriptedCall, checkAnswer string, pushed ...runner.ScriptedCall) (*runner.FakeRunner, string, error) {
	t.Helper()
	root := t.TempDir()
	writeConfig(t, root, config)
	f := runner.NewFakeRunner()
	seedCommitsBehind(f)
	seedPriorTagReadGatesSynced(f, root, "main", "0\t0")
	seedTrees(f, tree...)
	f.SeedSequence("git", gitCalls...)
	f.SeedSequence("git", append([]runner.ScriptedCall{ScriptedOut("")}, pushed...)...) // tag -a, then the push on
	f.SeedSequence("claude", ScriptedOut(checkAnswer), ScriptedOut(aiBody))
	f.SeedFallback("gh", runner.Result{}, nil)
	deps := attendedDeps(rec, f)
	if set != nil {
		set(&deps, root)
	}
	return f, root, engine.Release(ctx, deps, priorTagNormalAIOptions())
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
// check reads, less loaded, the [release] list's exclusions; the read of the commits
// behind each glob the check asked about, in turn, less those and the globs answered
// Exclude before it; where readsTrees, the
// reads of HEAD's and the prior tag's files for the entries matching none; where the
// run answered Exclude, the diff again less excluded too; the commit text and the
// Change Map's reads; then the tag and its push, the tag alone.
func tagAloneNotes(loaded, asked []string, readsTrees bool, excluded []string) []string {
	git := func(head string, pathspecs []string) string {
		return "git " + head + " " + priorTag + "..HEAD -- " + strings.Join(append([]string{"."}, pathspecs...), " ")
	}
	const diff = "diff --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff"
	base := slices.Concat(builtinExcludes, loaded)
	steps := []string{git(diff, base)}
	var answered []string
	for _, glob := range asked {
		read := "git log --reverse --format=%s " + priorTag + "..HEAD -- :(top)" + glob
		steps = append(steps, strings.Join(slices.Concat([]string{read}, base, answered), " "))
		if exclude := ":(exclude)" + glob; slices.Contains(excluded, exclude) {
			answered = append(answered, exclude)
		}
	}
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

// answeringAtEnd answers the pauses and the reviews as answeringGates does, and the
// question about the unwritten answers at the run's end with end, or with endErr where
// it is set.
func answeringAtEnd(pauses, reviews []presenter.Choice, end presenter.Choice, endErr error) *presentertest.RecordingPresenter {
	rec := answeringGates(pauses, reviews)
	gates := rec.PromptResult
	rec.PromptResult = func(g presenter.Gate) (presenter.Choice, error) {
		if g.Stage == "answers" {
			return end, endErr
		}
		return gates(g)
	}
	return rec
}

// writeGates are the questions rec was asked about unwritten answers.
func writeGates(rec *presentertest.RecordingPresenter) []presenter.Gate {
	var gates []presenter.Gate
	for _, e := range rec.Events {
		if e.Kind == presentertest.KindPrompt && e.Prompt.Stage == "answers" {
			gates = append(gates, e.Prompt)
		}
	}
	return gates
}

// unwrittenPayloads are the unwritten answers rec showed once the run was over.
func unwrittenPayloads(rec *presentertest.RecordingPresenter) []presenter.UnwrittenAnswers {
	var left []presenter.UnwrittenAnswers
	for _, e := range rec.Events {
		if e.Kind == presentertest.KindExclusionAnswersUnwritten {
			left = append(left, e.UnwrittenAnswers)
		}
	}
	return left
}

// answersGuard is the step that reads whether the user changed root's .mint.toml.
func answersGuard(root string) string {
	return "git -C " + root + " --no-optional-locks status --porcelain -z --no-renames -- :(top,literal).mint.toml"
}

// excludeAnswered are the notes calls of a check answered exclude about the design
// document, its notes read without it.
func excludeAnswered() []runner.ScriptedCall {
	return append([]runner.ScriptedCall{ScriptedOut(exportGoDiff + designDocDiff), ScriptedOut(exportGoDiff)}, exportOnlyChangeMap...)
}

// An attended release whose branch takes no pushes, answering the check or finding
// entries that match no file, writes nothing to .mint.toml as the check records them,
// and stages and commits nothing: the check's line says they are not written yet, and
// once the run is over it asks whether to write them, here answered no, which leaves
// each changed [release] list, whole, to the person.
func TestRelease_BranchTakesNoPushes_AnswersAreAskedAboutAtTheEndAndANoLeavesThemUnwritten(t *testing.T) {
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
		keys     []string
		question string
	}{
		{
			name:   "an exclude answer",
			pauses: []presenter.Choice{presenter.ChoiceExclude},
			answer: designDocAnswer,
			calls:  excludeAnswered(),
			steps:  tagAloneNotes(nil, []string{"docs/design/"}, false, []string{":(exclude)docs/design/"}), answered: true,
			keys:     []string{`diff_exclude = ["docs/design/"]`},
			question: "Write this run's answers to .mint.toml? Nothing is committed, as push_branch = false",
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
			steps:    tagAloneNotes([]string{":(exclude)specs/"}, []string{"test/fixtures/"}, true, nil),
			answered: true,
			keys:     []string{"diff_keep = [\n  \"docs/api/\",\n  \"test/fixtures/\",\n]"},
			question: "Write this run's answers to .mint.toml? Nothing is committed, as push_branch = false",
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
			steps:    tagAloneNotes([]string{":(exclude)specs/", ":(exclude)old/"}, []string{"docs/design/", "test/fixtures/"}, true, []string{":(exclude)docs/design/"}),
			answered: true,
			dropped:  []string{"old/"},
			keys:     []string{"diff_exclude = [\n  \"specs/\",\n  \"docs/design/\",\n]", `diff_keep = ["test/fixtures/"]`},
			question: "Write this run's answers to .mint.toml? Nothing is committed, as push_branch = false",
		},
		{
			name:     "entries matching no file, nothing asked",
			lists:    "diff_exclude = [\"specs/\", \".github/workflows/\"]\ndiff_keep = [\".goreleaser.yaml\"]\n",
			answer:   "none",
			calls:    notesCallsAskingNothing(),
			steps:    tagAloneNotes([]string{":(exclude)specs/", ":(exclude).github/workflows/"}, nil, true, nil),
			dropped:  []string{".github/workflows/", ".goreleaser.yaml"},
			keys:     []string{`diff_exclude = ["specs/"]`, `diff_keep = []`},
			question: "Drop .github/workflows/ and .goreleaser.yaml from .mint.toml, as they match no file? Nothing is committed, as push_branch = false",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			config := base + tc.lists
			rec := answeringAtEnd(tc.pauses, nil, presenter.ChoiceNo, nil)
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
				Answered: tc.answered, Dropped: tc.dropped, Unwritten: true}
			if got := answersPayload(t, rec); !reflect.DeepEqual(got, want) {
				t.Errorf("answers payload = %+v, want %+v", got, want)
			}
			if gates := writeGates(rec); len(gates) != 1 || gates[0].Question != tc.question || gates[0].Default != presenter.ChoiceYes {
				t.Errorf("questions at the end = %+v, want one, %q, Enter writing", gates, tc.question)
			}
			left := presenter.UnwrittenAnswers{Stage: "notes", Node: "answers", File: ".mint.toml", Table: "[release]",
				Answered: tc.answered, Dropped: tc.dropped, Keys: tc.keys}
			if got := unwrittenPayloads(rec); len(got) != 1 || !reflect.DeepEqual(got[0], left) {
				t.Errorf("unwritten answers = %+v, want one: %+v", got, left)
			}
			assertEndsBeforeTheClose(t, rec)
		})
	}
}

// assertEndsBeforeTheClose fails unless the question about the unwritten answers came
// after every stage of the run and right before its close.
func assertEndsBeforeTheClose(t *testing.T, rec *presentertest.RecordingPresenter) {
	t.Helper()
	asked := slices.IndexFunc(rec.Events, func(e presentertest.Event) bool {
		return e.Kind == presentertest.KindPrompt && e.Prompt.Stage == "answers"
	})
	closed := indexOfKind(rec, presentertest.KindRunFinished)
	if asked < 0 || closed < asked || closed != len(rec.Events)-1 {
		t.Fatalf("asked at %d, closed at %d of %v, want the question before the close, which ends the run", asked, closed, rec.Kinds())
	}
	for _, e := range rec.Events[asked+1 : closed] {
		if e.Kind != presentertest.KindExclusionAnswersUnwritten && e.Kind != presentertest.KindStageSucceeded && e.Kind != presentertest.KindWarn {
			t.Errorf("after the question came %v, want only what came of it", e.Kind)
		}
	}
}

// A yes at the end writes the answers to .mint.toml as a release whose branch takes
// pushes would, the [release] entries matching no file dropped, once the guard finds
// the file unchanged, and stages and commits nothing.
func TestRelease_BranchTakesNoPushes_AYesAtTheEndWritesTheAnswersUncommitted(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, lists, answer string
		pauses              []presenter.Choice
		calls               []runner.ScriptedCall
		tree                []string
		written             string
	}{
		{
			name:    "an exclude answer",
			pauses:  []presenter.Choice{presenter.ChoiceExclude},
			answer:  designDocAnswer,
			calls:   excludeAnswered(),
			written: tagAloneConfig + "diff_exclude = [\"docs/design/\"]\n",
		},
		{
			name:   "exclude and keep answers, with an entry matching no file",
			lists:  "diff_exclude = [\"specs/\", \"old/\"]  # kept\n",
			pauses: []presenter.Choice{presenter.ChoiceExclude, presenter.ChoiceKeep},
			answer: designAndFixturesAnswer,
			calls: []runner.ScriptedCall{
				ScriptedOut(exportGoDiff + designDocDiff + fixturesDiff),
				ScriptedOut(exportGoDiff + fixturesDiff),
				ScriptedOut("M\tsrc/export.go\nA\ttest/fixtures/export.json\n"),
				ScriptedOut("1\t1\tsrc/export.go\n1\t0\ttest/fixtures/export.json\n"),
			},
			tree:    []string{"src/export.go", "specs/a.md"},
			written: tagAloneConfig + "diff_exclude = [\"specs/\", \"docs/design/\"]  # kept\ndiff_keep = [\"test/fixtures/\"]\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := answeringAtEnd(tc.pauses, nil, presenter.ChoiceYes, nil)
			f, root, err := tagAloneRelease(t, rec, tagAloneConfig+tc.lists, tc.tree, tc.calls, tc.answer, ScriptedOut(""), ScriptedOut(""))
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			if got := readConfigFile(t, root); got != tc.written {
				t.Errorf(".mint.toml =\n%s\nwant\n%s", got, tc.written)
			}
			steps := notesStepsFrom(t, f)
			if got := steps[len(steps)-2:]; !slices.Equal(got, []string{"git push origin " + nextTag, answersGuard(root)}) {
				t.Errorf("git steps end\n  %s\nwant the push, then the guard alone", strings.Join(got, "\n  "))
			}
			assertNothingAddedOrCommitted(t, f)
			done := rec.Events[len(rec.Events)-2]
			if want := (presenter.StageSuccess{Name: "answers", Key: "answers", Detail: "written to .mint.toml, uncommitted"}); done.Kind != presentertest.KindStageSucceeded || done.StageSucceeded != want {
				t.Errorf("before the close came %v %+v, want %+v", done.Kind, done.StageSucceeded, want)
			}
			if got := unwrittenPayloads(rec); len(got) != 0 {
				t.Errorf("unwritten answers = %+v, want none", got)
			}
			assertEndsBeforeTheClose(t, rec)
		})
	}
}

// A yes at the end over a .mint.toml the user changed while the run went on writes
// nothing over the change: each changed key shows, saying the file changed.
func TestRelease_BranchTakesNoPushes_AYesOverAChangedFileWritesNothing(t *testing.T) {
	t.Parallel()

	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, presenter.ChoiceYes, nil)
	f, root, err := tagAloneRelease(t, rec, tagAloneConfig, nil, excludeAnswered(), designDocAnswer,
		ScriptedOut(""), ScriptedOut(" M .mint.toml\x00"))
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := readConfigFile(t, root); got != tagAloneConfig {
		t.Errorf(".mint.toml =\n%s\nwant it as it was\n%s", got, tagAloneConfig)
	}
	assertNothingAddedOrCommitted(t, f)
	want := presenter.UnwrittenAnswers{Stage: "notes", Node: "answers", File: ".mint.toml", Table: "[release]",
		Answered: true, Keys: []string{`diff_exclude = ["docs/design/"]`}, Changed: true}
	if got := unwrittenPayloads(rec); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("unwritten answers = %+v, want one: %+v", got, want)
	}
	assertEndsBeforeTheClose(t, rec)
}

// interruptingAtThePush is rec whose run is interrupted as its push lands, through
// cancel.
type interruptingAtThePush struct {
	*presentertest.RecordingPresenter
	cancel func()
}

func (p interruptingAtThePush) StageSucceeded(s presenter.StageSuccess) {
	p.RecordingPresenter.StageSucceeded(s)
	if s.Key == "push" {
		p.cancel()
	}
}

// A run interrupted after answering asks nothing at its end: each changed key shows,
// no node standing for a question.
func TestRelease_BranchTakesNoPushes_AnInterruptedRunAsksNothingAndShowsTheKeys(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, tagAloneConfig)
	f := runner.NewFakeRunner()
	seedCommitsBehind(f)
	seedPriorTagReadGatesSynced(f, root, "main", "0\t0")
	f.SeedSequence("git", excludeAnswered()...)
	f.SeedSequence("git", ScriptedOut(""), ScriptedOut("")) // tag -a, the push
	f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(aiBody))
	f.SeedFallback("gh", runner.Result{}, nil)
	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, presenter.ChoiceYes, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deps := attendedDeps(rec, f)
	deps.Presenter = interruptingAtThePush{RecordingPresenter: rec, cancel: cancel}

	_ = engine.Release(ctx, deps, priorTagNormalAIOptions())

	if gates := writeGates(rec); len(gates) != 0 {
		t.Errorf("questions at the end = %+v, want none", gates)
	}
	if got := readConfigFile(t, root); got != tagAloneConfig {
		t.Errorf(".mint.toml =\n%s\nwant it as it was\n%s", got, tagAloneConfig)
	}
	want := presenter.UnwrittenAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
		Answered: true, Keys: []string{`diff_exclude = ["docs/design/"]`}}
	if got := unwrittenPayloads(rec); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("unwritten answers = %+v, want one: %+v", got, want)
	}
}

// A run that stops short after answering, its push rejected or its review declined,
// asks at its end too, once its unwind is done, and a yes writes the answers; the run
// still fails or declines as it did.
func TestRelease_BranchTakesNoPushes_ARunThatStopsShortAsksAfterItsUnwind(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		reviews []presenter.Choice
		tail    []runner.ScriptedCall
		outcome presenter.Outcome
	}{
		{
			name:    "its push rejected",
			tail:    []runner.ScriptedCall{ScriptedOut(""), gitRejected(pushRejectedStderr), ScriptedOut(""), ScriptedOut("")}, // tag -a, the push, tag -d, the guard
			outcome: presenter.OutcomeUnwound,
		},
		{
			name:    "its review declined",
			reviews: []presenter.Choice{presenter.ChoiceNo},
			tail:    []runner.ScriptedCall{ScriptedOut("")}, // the guard
			outcome: presenter.OutcomeDeclined,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeConfig(t, root, tagAloneConfig)
			f := runner.NewFakeRunner()
			seedCommitsBehind(f)
			seedPriorTagReadGatesSynced(f, root, "main", "0\t0")
			f.SeedSequence("git", excludeAnswered()...)
			f.SeedSequence("git", tc.tail...)
			f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(aiBody))
			f.SeedFallback("gh", runner.Result{}, nil)
			rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, tc.reviews, presenter.ChoiceYes, nil)

			err := engine.Release(t.Context(), attendedDeps(rec, f), priorTagNormalAIOptions())

			if err == nil {
				t.Fatal("Release returned nil, want the run stopped short")
			}
			assertEndsBeforeTheClose(t, rec)
			asked := slices.IndexFunc(rec.Events, func(e presentertest.Event) bool {
				return e.Kind == presentertest.KindPrompt && e.Prompt.Stage == "answers"
			})
			if unwound := indexOfKind(rec, presentertest.KindUnwound); unwound > asked {
				t.Errorf("the unwind came at %d, after the question at %d", unwound, asked)
			}
			if got := rec.Events[len(rec.Events)-1].RunFinished.Outcome; got != tc.outcome {
				t.Errorf("outcome = %v, want %v", got, tc.outcome)
			}
			if got, want := readConfigFile(t, root), tagAloneConfig+"diff_exclude = [\"docs/design/\"]\n"; got != want {
				t.Errorf(".mint.toml =\n%s\nwant\n%s", got, want)
			}
			assertNothingAddedOrCommitted(t, f)
		})
	}
}

// Input closed at the question at the end is a no: nothing is written, each changed
// key shows, and the release that landed still lands, nothing failed.
func TestRelease_BranchTakesNoPushes_InputClosedAtTheEndIsANo(t *testing.T) {
	t.Parallel()

	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, "", presenter.ErrInputClosed)
	f, root, err := tagAloneRelease(t, rec, tagAloneConfig, nil, excludeAnswered(), designDocAnswer, ScriptedOut(""))
	if err != nil {
		t.Fatalf("Release returned %v, want the release that landed to stand", err)
	}

	if got := readConfigFile(t, root); got != tagAloneConfig {
		t.Errorf(".mint.toml =\n%s\nwant it as it was\n%s", got, tagAloneConfig)
	}
	if got := notesStepsFrom(t, f); got[len(got)-1] != "git push origin "+nextTag {
		t.Errorf("git steps end %q, want the push, no guard", got[len(got)-1])
	}
	if got := indexOfKind(rec, presentertest.KindStageFailed); got >= 0 {
		t.Errorf("a stage failed: %+v", rec.Events[got].StageFailed)
	}
	if got := unwrittenPayloads(rec); len(got) != 1 || got[0].Node != "answers" {
		t.Errorf("unwritten answers = %+v, want one, its node left alone", got)
	}
	if got := rec.Events[len(rec.Events)-1].RunFinished.Outcome; got != presenter.OutcomeReleased {
		t.Errorf("outcome = %v, want released", got)
	}
}

// An Exclude answer still leaves its files out of the release's notes where nothing
// records it: the notes call carries the diff without them.
func TestRelease_BranchTakesNoPushes_AnExcludeAnswerStillShapesThisReleasesNotes(t *testing.T) {
	t.Parallel()

	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, presenter.ChoiceNo, nil)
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
// keep: the tag deleted, no commit reset or made, and .mint.toml as it was, the
// question at the end answered no.
func TestRelease_BranchTakesNoPushes_ARejectedPushAfterAnswering_RecommitsNoAnswers(t *testing.T) {
	t.Parallel()

	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, presenter.ChoiceNo, nil)
	f, root, err := tagAloneRelease(t, rec, tagAloneConfig, nil,
		append([]runner.ScriptedCall{ScriptedOut(exportGoDiff + designDocDiff), ScriptedOut(exportGoDiff)}, exportOnlyChangeMap...),
		designDocAnswer, gitRejected(pushRejectedStderr), ScriptedOut(""))
	if err == nil {
		t.Fatal("Release returned nil, want the rejected push to fail it")
	}

	want := append(tagAloneNotes(nil, []string{"docs/design/"}, false, []string{":(exclude)docs/design/"}), "git tag -d "+nextTag)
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

// editingAtTheEnd answers the pause exclude and the question at the end with end, after
// adding CLAUDE.md to the [release] list of the .mint.toml in *root, as the person
// might while the run waits.
func editingAtTheEnd(root *string, end presenter.Choice) *presentertest.RecordingPresenter {
	rec := answeringGates([]presenter.Choice{presenter.ChoiceExclude}, nil)
	gates := rec.PromptResult
	rec.PromptResult = func(g presenter.Gate) (presenter.Choice, error) {
		if g.Stage != "answers" {
			return gates(g)
		}
		edited := tagAloneConfig + "diff_exclude = [\"CLAUDE.md\"]\n"
		if err := os.WriteFile(filepath.Join(*root, ".mint.toml"), []byte(edited), 0o644); err != nil {
			return "", err
		}
		return end, nil
	}
	return rec
}

// The keys shown once the run is over hold the file as it stands then: an entry the
// person added to the list while the run went on is in them, on a no and where a yes
// finds the file changed alike, so the key shown, replacing the one there, drops none
// of it.
func TestRelease_BranchTakesNoPushes_TheKeysShownHoldAnEditMadeDuringTheRun(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		end     presenter.Choice
		pushed  []runner.ScriptedCall
		changed bool
	}{
		{name: "answered no", end: presenter.ChoiceNo, pushed: []runner.ScriptedCall{ScriptedOut("")}},
		{name: "answered yes, the file changed", end: presenter.ChoiceYes, pushed: []runner.ScriptedCall{ScriptedOut(""), ScriptedOut(" M .mint.toml\x00")}, changed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var root string
			rec := editingAtTheEnd(&root, tc.end)
			_, _, err := tagAloneReleaseWith(t, t.Context(), func(_ *engine.ReleaseDeps, r string) { root = r }, rec, tagAloneConfig, nil, excludeAnswered(), designDocAnswer, tc.pushed...)
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			want := presenter.UnwrittenAnswers{Stage: "notes", Node: "answers", File: ".mint.toml", Table: "[release]", Answered: true,
				Keys: []string{"diff_exclude = [\n  \"CLAUDE.md\",\n  \"docs/design/\",\n]"}, Changed: tc.changed}
			if got := unwrittenPayloads(rec); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Errorf("unwritten answers = %+v, want one: %+v", got, want)
			}
		})
	}
}

// A Ctrl-C at the question at the end of a release that landed keeps the release's
// rest among its stage times: the question waits past the run's work, which it never
// cut short.
func TestRelease_BranchTakesNoPushes_ACtrlCAtTheEndKeepsTheRestsTime(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, "", presenter.ErrInputClosed)
	gates := rec.PromptResult
	rec.PromptResult = func(g presenter.Gate) (presenter.Choice, error) {
		if g.Stage == "answers" {
			cancel()
		}
		return gates(g)
	}
	store := &fakeTimings{history: new(timings.History)}
	_, _, err := tagAloneReleaseWith(t, ctx, func(d *engine.ReleaseDeps, _ string) { d.Timings = store }, rec,
		tagAloneConfig, nil, excludeAnswered(), designDocAnswer, ScriptedOut(""))
	if err != nil {
		t.Fatalf("Release returned %v, want the release that landed to stand", err)
	}

	if store.saves != 1 {
		t.Fatalf("saves = %d, want one", store.saves)
	}
	if _, ok := store.history.Typical("rest", ""); !ok {
		t.Error("the history holds no rest, want the landed release's")
	}
}

// A release that stops at the notes floor's abort, after answering, asks at its end
// too, once the run is over and before its close.
func TestRelease_BranchTakesNoPushes_AnAbortAtTheNotesFloorAsksAtTheEnd(t *testing.T) {
	t.Parallel()

	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, presenter.ChoiceNo, nil)
	gates := rec.PromptResult
	rec.PromptResult = func(g presenter.Gate) (presenter.Choice, error) {
		if g.Has(presenter.ChoiceCommitSubjects) {
			return presenter.ChoiceAbort, nil
		}
		return gates(g)
	}
	_, root, err := tagAloneReleaseWith(t, t.Context(), func(d *engine.ReleaseDeps, _ string) {
		d.Transport = &answeredTransport{notes: notesFailing}
	}, rec, tagAloneConfig, nil, excludeAnswered(), designDocAnswer, ScriptedOut(""))
	if err == nil {
		t.Fatal("Release returned nil, want the abort at the floor")
	}

	if got := len(floorGates(rec)); got != 1 {
		t.Fatalf("floor gates = %d, want the one choice", got)
	}
	assertEndsBeforeTheClose(t, rec)
	if gates := writeGates(rec); len(gates) != 1 {
		t.Errorf("questions at the end = %d, want one", len(gates))
	}
	if got := readConfigFile(t, root); got != tagAloneConfig {
		t.Errorf(".mint.toml =\n%s\nwant it as it was\n%s", got, tagAloneConfig)
	}
}

// configStashingRunner is f, but where the run pushes its autostash, root's .mint.toml goes
// back to head, as the stash takes the person's change to it.
type configStashingRunner struct {
	*runner.FakeRunner
	t          *testing.T
	root, head string
}

func (r configStashingRunner) RunWith(ctx context.Context, stdin io.Reader, name string, args ...string) (runner.Result, error) {
	if name == "git" && len(args) > 1 && args[0] == "stash" && args[1] == "push" {
		writeConfig(r.t, r.root, r.head)
	}
	return r.FakeRunner.RunWith(ctx, stdin, name, args...)
}

func (r configStashingRunner) Run(ctx context.Context, name string, args ...string) (runner.Result, error) {
	return r.RunWith(ctx, nil, name, args...)
}

// configStashRead is the argv of the read, ahead of the autostash, of whether it takes
// root's .mint.toml.
func configStashRead(root string) []string {
	return []string{"-C", root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--", ":(top,literal).mint.toml"}
}

// autostashedTagAlone runs an attended --autostash release whose branch takes no
// pushes, docs/design/ excluded at the pause and end answering yes, over a work tree
// whose .mint.toml reads working and, once stashed, head, the read of whether the
// stash takes it answering read. It returns the recorder, the runner and the root.
func autostashedTagAlone(t *testing.T, working, head string, read runner.ScriptedCall) (*presentertest.RecordingPresenter, *runner.FakeRunner, string) {
	t.Helper()
	rec := answeringAtEnd([]presenter.Choice{presenter.ChoiceExclude}, nil, presenter.ChoiceYes, nil)
	root := t.TempDir()
	writeConfig(t, root, working)
	f := runner.NewFakeRunner()
	seedCommitsBehind(f)
	seedPriorTagReadGatesSynced(f, root, "main", "0\t0")
	seedTrees(f, "src/export.go", "wip/notes.md")
	f.SeedCall("git", configStashRead(root), read)
	f.SeedCall("git", guardOf(root), ScriptedOut(""))
	f.SeedCallPrefix("git", []string{"stash", "push"}, stashSaved())
	f.SeedCall("git", []string{"stash", "pop"}, ScriptedOut(""))
	f.SeedSequence("git", excludeAnswered()...)
	f.SeedSequence("git", ScriptedOut(""), ScriptedOut("")) // tag -a, the push
	f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(aiBody))
	f.SeedFallback("gh", runner.Result{}, nil)
	stashing := configStashingRunner{FakeRunner: f, t: t, root: root, head: head}
	deps := attendedDeps(rec, f)
	deps.Runner, deps.Mutator = stashing, git.NewMutator(stashing)
	deps.Releaser = release.NewReleaser(deps.Mutator)
	opts := priorTagNormalAIOptions()
	opts.AutoStash = true

	if err := engine.Release(t.Context(), deps, opts); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}
	return rec, f, root
}

// guardOf is the argv of the read of whether the user changed root's .mint.toml.
func guardOf(root string) []string {
	return strings.Fields(strings.TrimPrefix(answersGuard(root), "git "))
}

// Where the run's autostash holds a change of the person's to .mint.toml, or the read
// of whether it does fails, mint asks nothing and writes nothing at the end, as the pop
// after the close puts the change back: the keys show as the run read the file, change
// and all, saying it is stashed.
func TestRelease_BranchTakesNoPushes_AnAutostashHoldingTheConfigAsksNothingAndWritesNothing(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		read runner.ScriptedCall
	}{
		{name: "the read naming the file", read: ScriptedOut(" M .mint.toml\x00")},
		{name: "the read failing", read: ScriptedNonZero()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec, f, root := autostashedTagAlone(t, tagAloneConfig+"diff_exclude = [\"wip/\"]\n", tagAloneConfig, tc.read)

			if gates := writeGates(rec); len(gates) != 0 {
				t.Errorf("questions at the end = %+v, want none", gates)
			}
			if got := readConfigFile(t, root); got != tagAloneConfig {
				t.Errorf(".mint.toml =\n%s\nwant it as the stash left it\n%s", got, tagAloneConfig)
			}
			assertNothingAddedOrCommitted(t, f)
			want := presenter.UnwrittenAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]", Answered: true,
				Keys: []string{"diff_exclude = [\n  \"wip/\",\n  \"docs/design/\",\n]"}, Stashed: true}
			if got := unwrittenPayloads(rec); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Errorf("unwritten answers = %+v, want one: %+v", got, want)
			}
		})
	}
}

// Where the autostash takes other work but not .mint.toml, the read finding it
// unchanged, the end asks as ever and a yes writes the answers.
func TestRelease_BranchTakesNoPushes_AnAutostashNotHoldingTheConfigStillAsks(t *testing.T) {
	t.Parallel()

	rec, f, root := autostashedTagAlone(t, tagAloneConfig, tagAloneConfig, ScriptedOut(""))

	if gates := writeGates(rec); len(gates) != 1 {
		t.Errorf("questions at the end = %+v, want one", gates)
	}
	if got, want := readConfigFile(t, root), tagAloneConfig+"diff_exclude = [\"docs/design/\"]\n"; got != want {
		t.Errorf(".mint.toml =\n%s\nwant the answers written\n%s", got, want)
	}
	if n := countCmd(f, "git", configStashRead(root)...); n != 1 {
		t.Errorf("the read of whether the stash takes .mint.toml ran %d times, want once", n)
	}
	if got := unwrittenPayloads(rec); len(got) != 0 {
		t.Errorf("unwritten answers = %+v, want none, the answers written", got)
	}
}

// A dry run stashes nothing, so with --autostash on a branch that takes no pushes it
// never reads whether the stash would take .mint.toml.
func TestRelease_BranchTakesNoPushes_ADryRunNeverReadsWhetherTheStashTakesTheConfig(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, tagAloneConfig)
	f := runner.NewFakeRunner()
	seedNoReleasables(f, root)
	f.SeedCall("git", configStashRead(root), ScriptedOut(" M .mint.toml\x00")) // answered, were it read
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list (no tags)
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1 (absent)
		ScriptedOut("0\t0"),        // rev-list left-right count (in sync)
		ScriptedOut(""),            // ls-remote --tags (tag free remote)
		ScriptedOut(startingSHA),   // rev-parse HEAD (capture the clean start)
	)
	rec := &presentertest.RecordingPresenter{}
	opts := dryRunAutostashOptions()

	if err := engine.Release(t.Context(), attendedDeps(rec, f), opts); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if n := countCmd(f, "git", configStashRead(root)...); n != 0 {
		t.Errorf("the read of whether the stash takes .mint.toml ran %d times, want none", n)
	}
	assertRunFinished(t, rec)
}

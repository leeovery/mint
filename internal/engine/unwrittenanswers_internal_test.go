package engine

// White-box proofs of how a release settles the answers it left unwritten, its branch
// taking no pushes: driven directly, past what a whole release can reach (a releasable's
// file, a write that fails, a run that asks nothing), and timed by the run they end.

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mint/internal/config"
	"mint/internal/git"
	"mint/internal/gitrepo"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// heldInReleasable is the answers a release of the releasable apps/v1 under root left
// unwritten: docs/design/ excluded, gone/ matching no file, its list read as
// heldReleasableConfig holds it, vendor/ in it neither dropped nor answered.
func heldInReleasable(root string) *unwrittenAnswers {
	return &unwrittenAnswers{
		releasable: gitrepo.Releasable{Root: root, Dir: "apps/v1"},
		add:        config.ReleaseGlobs{DiffExclude: []string{"docs/design/"}},
		drop:       config.ReleaseGlobs{DiffExclude: []string{"gone/"}},
		loaded:     config.ReleaseGlobs{DiffExclude: []string{"gone/", "vendor/"}},
		shown: presenter.UnwrittenAnswers{Stage: "notes", File: "apps/v1/.mint.toml", Table: "[release]", Answered: true,
			Dropped: []string{"gone/"}},
	}
}

// shownWith is u's answers as shown with keys, unloaded where the file no longer loads.
func shownWith(u *unwrittenAnswers, unloaded bool, keys ...string) presenter.UnwrittenAnswers {
	shown := u.shown
	shown.Keys, shown.Unloaded = keys, unloaded
	return shown
}

const heldReleasableConfig = "[release]\npush_branch = false\nchangelog = false\ndiff_exclude = [\"gone/\", \"vendor/\"]\n"

// heldKeys is the key heldInReleasable's answers leave the list as the run read it.
var heldKeys = "diff_exclude = [\n  \"vendor/\",\n  \"docs/design/\",\n]"

// guardOf is the read of whether the user changed file in the repo at root.
func guardOf(root, file string) []string {
	return []string{"-C", root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames", "--", ":(top,literal)" + file}
}

// A yes writes the releasable's own .mint.toml, its guard naming that file, and
// nothing else runs.
func TestUnwrittenAnswers_AYesInAReleasable_WritesTheReleasablesFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := filepath.Join(root, "apps", "v1", config.FileName)
	writeTestFile(t, file, heldReleasableConfig)
	f := runner.NewFakeRunner()
	f.SeedCall("git", guardOf(root, "apps/v1/.mint.toml"), gitOut(""))
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}
	deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f), StdinInteractive: true}

	heldInReleasable(root).settle(t.Context(), deps, ReleaseOptions{})

	if got, want := readTestFile(t, file), "[release]\npush_branch = false\nchangelog = false\ndiff_exclude = [\"vendor/\", \"docs/design/\"]\n"; got != want {
		t.Errorf("the releasable's .mint.toml =\n%s\nwant\n%s", got, want)
	}
	assertGitCalls(t, f, []gitCall{{args: guardOf(root, "apps/v1/.mint.toml")}})
	if got := rec.Events[0].Prompt.Question; got != "Write this run's answers to apps/v1/.mint.toml? Nothing is committed, as push_branch = false" {
		t.Errorf("question = %q", got)
	}
	want := presenter.StageSuccess{Name: "answers", Key: "answers", Detail: "written to apps/v1/.mint.toml, uncommitted"}
	if last := rec.Events[len(rec.Events)-1]; last.Kind != presentertest.KindStageSucceeded || last.StageSucceeded != want {
		t.Errorf("last event = %v %+v, want %+v", last.Kind, last.StageSucceeded, want)
	}
}

// The guard on settle: a run that can't ask, unattended or a dry run, shows the keys
// without asking, no node standing for a question, and writes nothing. No run reaches
// it today, as the check records answers only where it asks at a terminal.
func TestUnwrittenAnswers_GuardsARunThatCantAskWhichNoRunReachesToday(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		yes    bool
		stdin  bool
		dryRun bool
	}{
		{name: "-y", yes: true, stdin: true},
		{name: "stdin not a terminal"},
		{name: "a dry run", stdin: true, dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			file := filepath.Join(root, "apps", "v1", config.FileName)
			writeTestFile(t, file, heldReleasableConfig)
			f := runner.NewFakeRunner()
			rec := &presentertest.RecordingPresenter{}
			deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f), Yes: tc.yes, StdinInteractive: tc.stdin}
			held := heldInReleasable(root)

			held.settle(t.Context(), deps, ReleaseOptions{DryRun: tc.dryRun})

			want := shownWith(held, false, heldKeys)
			if len(rec.Events) != 1 || rec.Events[0].Kind != presentertest.KindExclusionAnswersUnwritten || !reflect.DeepEqual(rec.Events[0].UnwrittenAnswers, want) {
				t.Errorf("events = %+v, want the keys shown alone: %+v", rec.Events, want)
			}
			if got := readTestFile(t, file); got != heldReleasableConfig {
				t.Errorf("the releasable's .mint.toml =\n%s\nwant it as it was", got)
			}
			if len(f.Invocations()) != 0 {
				t.Errorf("ran %+v, want nothing", f.Invocations())
			}
		})
	}
}

// A yes whose guard or write fails warns, the failure verbatim, on the answers node,
// shows the keys with no node of the question's, and writes nothing.
func TestUnwrittenAnswers_AYesWhoseWriteFails_WarnsAndShowsTheKeys(t *testing.T) {
	t.Parallel()

	const stderr = "fatal: unable to read index\n"
	for _, tc := range []struct {
		name     string
		config   string
		guard    runner.ScriptedCall
		output   string
		unloaded bool
	}{
		{
			name:   "the guard's read fails",
			config: heldReleasableConfig,
			guard:  runner.ScriptedCall{Result: runner.Result{Stderr: stderr, ExitCode: 128}, Err: errors.New("exit status 128")},
			output: stderr,
		},
		{
			name:     "the file no longer parses",
			config:   "[release\n",
			guard:    gitOut(""),
			output:   "parsing .mint.toml: ",
			unloaded: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			file := filepath.Join(root, "apps", "v1", config.FileName)
			writeTestFile(t, file, tc.config)
			f := runner.NewFakeRunner()
			f.SeedCall("git", guardOf(root, "apps/v1/.mint.toml"), tc.guard)
			rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}
			deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f), StdinInteractive: true}
			held := heldInReleasable(root)

			held.settle(t.Context(), deps, ReleaseOptions{})

			if got := readTestFile(t, file); got != tc.config {
				t.Errorf("the releasable's .mint.toml =\n%s\nwant it as it was", got)
			}
			kinds := rec.Kinds()
			if len(kinds) != 3 || kinds[1] != presentertest.KindWarn || kinds[2] != presentertest.KindExclusionAnswersUnwritten {
				t.Fatalf("events = %v, want the question, a warning, then the keys", kinds)
			}
			w := rec.Events[1].Warn
			if w.Key != "answers" || w.Label != "answers" || w.Message != "could not write the answers to apps/v1/.mint.toml" || !strings.HasPrefix(w.Output, tc.output) {
				t.Errorf("warning = %+v, want on answers, its output opening %q", w, tc.output)
			}
			want := shownWith(held, tc.unloaded, heldKeys)
			if got := rec.Events[2].UnwrittenAnswers; !reflect.DeepEqual(got, want) {
				t.Errorf("keys shown = %+v, want %+v, no node", got, want)
			}
		})
	}
}

// The wait on the question at the end is no part of the run's time, as no wait on an
// answer is.
func TestUnwrittenAnswers_TheWaitOnTheQuestionIsLeftOutOfTheRunsTime(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	rec := &presentertest.RecordingPresenter{PromptResult: func(presenter.Gate) (presenter.Choice, error) {
		now = now.Add(time.Hour)
		return presenter.ChoiceNo, nil
	}}
	deps := ReleaseDeps{Presenter: rec, StdinInteractive: true, Clock: clock}.beginRun()
	deps.run.Start(presenter.RunInfo{Project: "pigeon", Start: presenter.Station{Name: "v1.2.3"}})
	now = now.Add(3 * time.Second)

	heldInReleasable(t.TempDir()).settle(t.Context(), deps, ReleaseOptions{})

	if work := deps.run.Close(false); work != 3*time.Second {
		t.Errorf("the run's time = %v, want its 3s of work, the hour's wait left out", work)
	}
}

// cancellingRunner is a FakeRunner that cancels the run once a command it runs ends,
// as a Ctrl-C arriving just after it would.
type cancellingRunner struct {
	*runner.FakeRunner
	cancel context.CancelFunc
}

func (r cancellingRunner) Run(ctx context.Context, name string, args ...string) (runner.Result, error) {
	defer r.cancel()
	return r.FakeRunner.Run(ctx, name, args...)
}

// A cancel after a yes is no failed write, whether it ends the guard or comes once the
// guard has passed, before the write: the keys show as an interrupted run's do, with no
// warning and no node, and nothing is written.
func TestUnwrittenAnswers_ACancelAfterAYes_ShowsTheKeysAsAnInterruptedRunDoes(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		guard runner.ScriptedCall
	}{
		{name: "the cancel ending the guard", guard: runner.ScriptedCall{Err: context.Canceled}},
		{name: "the cancel after the guard passed", guard: gitOut("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			file := filepath.Join(root, "apps", "v1", config.FileName)
			writeTestFile(t, file, heldReleasableConfig)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := runner.NewFakeRunner()
			f.SeedCall("git", guardOf(root, "apps/v1/.mint.toml"), tc.guard)
			cancelling := cancellingRunner{FakeRunner: f, cancel: cancel}
			rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes}}
			deps := ReleaseDeps{Presenter: rec, Runner: cancelling, Mutator: git.NewMutator(cancelling), StdinInteractive: true}
			held := heldInReleasable(root)

			held.settle(ctx, deps, ReleaseOptions{})

			if got := readTestFile(t, file); got != heldReleasableConfig {
				t.Errorf("the releasable's .mint.toml =\n%s\nwant it as it was", got)
			}
			want := shownWith(held, false, heldKeys)
			if kinds := rec.Kinds(); len(kinds) != 2 || kinds[1] != presentertest.KindExclusionAnswersUnwritten || !reflect.DeepEqual(rec.Events[1].UnwrittenAnswers, want) {
				t.Errorf("events = %+v, want the question, then the keys %+v alone", rec.Events, want)
			}
		})
	}
}

// The keys shown hold the file as it stands once the run is over, not as the run read
// it: an entry the person added while the run went on is in them, beside the answers;
// entries they took out are gone, a held dead entry among them, not dropped twice; and
// an answer they wrote by hand shows once. A file that no longer loads leaves them as
// the run read it, saying so.
func TestUnwrittenAnswers_TheKeysHoldTheFileAsItStandsNow(t *testing.T) {
	t.Parallel()

	const head = "[release]\npush_branch = false\nchangelog = false\n"
	for _, tc := range []struct {
		name, now string
		unloaded  bool
		keys      []string
	}{
		{
			name: "an entry added during the run",
			now:  head + "diff_exclude = [\"gone/\", \"vendor/\", \"CLAUDE.md\"]\n",
			keys: []string{"diff_exclude = [\n  \"vendor/\",\n  \"CLAUDE.md\",\n  \"docs/design/\",\n]"},
		},
		{
			name: "the dead entry and vendor/ taken out, specs/ added",
			now:  head + "diff_exclude = [\"specs/\"]\n",
			keys: []string{"diff_exclude = [\n  \"specs/\",\n  \"docs/design/\",\n]"},
		},
		{
			name: "the answer written by hand during the run",
			now:  head + "diff_exclude = [\"gone/\", \"vendor/\", \"docs/design/\"]\n",
			keys: []string{heldKeys},
		},
		{
			name:     "the file no longer loading",
			now:      "[release]\npush_branch = flase\n",
			unloaded: true,
			keys:     []string{heldKeys},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "apps", "v1", config.FileName), tc.now)
			rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceNo}}
			held := heldInReleasable(root)

			held.settle(t.Context(), ReleaseDeps{Presenter: rec, StdinInteractive: true}, ReleaseOptions{})

			want := shownWith(held, tc.unloaded, tc.keys...)
			want.Node = "answers"
			if got := rec.Events[len(rec.Events)-1].UnwrittenAnswers; !reflect.DeepEqual(got, want) {
				t.Errorf("keys shown = %+v, want %+v", got, want)
			}
		})
	}
}

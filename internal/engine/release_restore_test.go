package engine_test

// This file pins the unwind putting back what a release wrote or staged before any
// commit of its own held it: the version file projected, the changelog written,
// pre_tag's changes staged. It restores exactly those paths to HEAD and removes the
// files mint created, naming every path it touches, so nothing else in the tree, a
// notes file inside the repo or the user's own edits, is touched; with no commit it
// moves no HEAD. The fake runner never moves git's tree, so these runs pin the exact
// git steps the unwind takes and the files mint removes itself.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mint/internal/cmdline"
	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// gitStep is one git call a run makes: its command line, and git's answer.
type gitStep struct {
	line string
	call runner.ScriptedCall
}

func scripted(steps []gitStep) []runner.ScriptedCall {
	out := make([]runner.ScriptedCall, len(steps))
	for i, s := range steps {
		out[i] = s.call
	}
	return out
}

// piped is the pathspecs a step pipes to git for paths, as stepLine shows them.
func piped(paths ...string) string {
	return " <<< " + literalPathspecsOf(paths)
}

// stepLine is inv as these tests write a git step: its command line, then the
// NUL-ended entries it pipes on stdin, if any.
func stepLine(inv runner.Invocation) string {
	line := commandLine(inv)
	if inv.Stdin != "" {
		line += " <<< " + strings.Join(strings.FieldsFunc(inv.Stdin, func(r rune) bool { return r == 0 }), " ")
	}
	return line
}

// stepLines are the git steps f recorded, as stepLine writes them.
func stepLines(f *runner.FakeRunner) []string {
	var lines []string
	for _, inv := range invocationsNamed(f, "git") {
		lines = append(lines, stepLine(inv))
	}
	return lines
}

func commandLinesOf(steps []gitStep) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.line
	}
	return out
}

// restoreRepo is the repo a restoring run releases from: its root, and the notes file
// it keeps out, "" for none, with whether that file has edits staged.
type restoreRepo struct {
	root        string
	notes       string
	notesStaged bool
}

func (r restoreRepo) git(args string) string { return "git -C " + r.root + " " + args }

// keepingOut is the exclusion pathspec a step ends with while a notes file is kept out.
func (r restoreRepo) keepingOut() string {
	if r.notes == "" {
		return ""
	}
	return " -- " + excludePathspec(r.notes)
}

// failedCommitPaths is mint's commit of the paths it names under subject, whatever the
// notes file holds, after its read of HEAD, git failing it with failure.
func (r restoreRepo) failedCommitPaths(subject string, failure runner.ScriptedCall, paths ...string) []gitStep {
	return []gitStep{
		{headRead(r.root), headBeforeCommit},
		{r.git("commit -m "+subject+" --pathspec-from-file=- --pathspec-file-nul") + piped(paths...), failure},
	}
}

// commit is the artifact commit of what is staged under subject, as CommitStaged makes it,
// git answering it with outcome; staged is the staged-path list it reads where the
// notes file has staged edits, the commit then naming those paths alone and, once it
// lands, reading the paths it changed.
func (r restoreRepo) commit(subject, staged string, outcome runner.ScriptedCall) []gitStep {
	if r.notes == "" {
		return []gitStep{{r.git("commit -m " + subject), outcome}}
	}
	probe := r.git("diff --cached --name-only -z --no-renames -- :(top,literal)" + r.notes)
	if !r.notesStaged {
		return []gitStep{{probe, ScriptedOut("")}, {r.git("commit -m " + subject), outcome}}
	}
	steps := []gitStep{
		{probe, ScriptedOut(r.notes + "\x00")},
		{r.git("diff --cached --name-only -z --no-renames" + r.keepingOut()), ScriptedOut(staged)},
		{headRead(r.root), headBeforeCommit},
		{r.git("commit -m "+subject+" --pathspec-from-file=- --pathspec-file-nul") + piped(strings.FieldsFunc(staged, func(r rune) bool { return r == 0 })...), outcome},
	}
	if outcome.Err != nil {
		return steps
	}
	return append(steps, gitStep{headRead(r.root), headAfterCommit}, gitStep{committedPathsRead(r.root, r.notes), committedPaths})
}

// artifacts is the pre_tag hook leaving bundle.js changed and mint committing it,
// git answering the commit with outcome.
func (r restoreRepo) artifacts(outcome runner.ScriptedCall) []gitStep {
	return append([]gitStep{
		{r.git("status --porcelain" + r.keepingOut()), ScriptedOut(" M bundle.js\n")},
		{r.git("add -A" + r.keepingOut()), ScriptedOut("")},
	}, r.commit(pretagArtifactSubject("v0.0.1"), stagedArtifacts, outcome)...)
}

// spellingRead is the record stage's read of how git spells VERSION, git listing it
// as spelled.
func (r restoreRepo) spellingRead() gitStep {
	return gitStep{spellingRead(r.root, "VERSION"), ScriptedOut("VERSION\x00")}
}

// recordChecked is the record stage's read of whether the user changed CHANGELOG.md or
// VERSION, the files it writes, git answering that neither holds a change.
func (r restoreRepo) recordChecked() gitStep {
	return gitStep{userChangesRead(r.root, "CHANGELOG.md", "VERSION"), unchangedFiles}
}

// unstageCreated is the unwind taking paths, files mint created, out of the index,
// whether or not a stage that failed part-way put them there.
func (r restoreRepo) unstageCreated(paths ...string) gitStep {
	return gitStep{r.git("rm --cached -q --ignore-unmatch --pathspec-from-file=- --pathspec-file-nul") + piped(paths...), ScriptedOut("")}
}

// restore is the unwind returning exactly paths to HEAD, git answering with outcome.
func (r restoreRepo) restore(outcome runner.ScriptedCall, paths ...string) gitStep {
	return gitStep{r.git("restore --source=HEAD --staged --worktree --pathspec-from-file=- --pathspec-file-nul") + piped(paths...), outcome}
}

// knownRead is the unwind asking which of paths, files mint wrote over and never
// staged, git holds in HEAD or the index, git answering known.
func (r restoreRepo) knownRead(known string, paths ...string) gitStep {
	return gitStep{r.git("ls-files -z --cached --with-tree=HEAD -- " + literalPathspecsOf(paths)), ScriptedOut(known)}
}

// stagedRead is the unwind reading which paths mint staged, the notes file left out,
// git answering staged.
func (r restoreRepo) stagedRead(staged runner.ScriptedCall) gitStep {
	return gitStep{r.git("diff --cached --name-only -z --no-renames" + r.keepingOut()), staged}
}

func literalPathspecsOf(paths []string) string {
	specs := make([]string, len(paths))
	for i, path := range paths {
		specs[i] = ":(top,literal)" + path
	}
	return strings.Join(specs, " ")
}

// stagedTree is the tree git writes the index as ahead of a reset.
const stagedTree = "5e1f0a7b"

// resetCommits is the unwind's reset of the commits mint made, a reset that keeps every
// change of the user's: a read of what the index holds, then the reset, and where the
// notes file has edits staged, the index written as a tree first and the file staged
// again from it after.
func (r restoreRepo) resetCommits() []gitStep {
	read := indexRead(r.root)
	reset := gitStep{"git reset --keep " + startingSHA, ScriptedOut("")}
	if !r.notesStaged {
		return []gitStep{{read, nothingStaged}, reset}
	}
	return []gitStep{
		{read, indexHolds("M.", r.notes)},
		{"git write-tree", ScriptedOut(stagedTree + "\n")},
		reset,
		{"git restore --source=" + stagedTree + " --staged --pathspec-from-file=- --pathspec-file-nul" + piped(r.notes), ScriptedOut("")},
	}
}

const (
	bookkeepingSubject = "🌿 Release v0.0.1"
	// previousVersion is what VERSION holds at the start, the version file the record
	// stage writes over.
	previousVersion = "0.0.0\n"
)

// treeFailure is a release stopping once mint wrote or staged in the tree and before
// a commit held it.
type treeFailure struct {
	name   string
	config string
	// changelogUnreadable makes CHANGELOG.md a directory, so the changelog write fails.
	changelogUnreadable bool
	// changelogBefore puts a CHANGELOG.md in the repo before the run writes over it.
	changelogBefore bool
	// fails is the git steps from the stage's start to its failure.
	fails func(restoreRepo) []gitStep
	// restores is the unwind's steps putting back what mint wrote or staged, git
	// answering its restore with outcome.
	restores func(r restoreRepo, outcome runner.ScriptedCall) []gitStep
	// created is a file mint created and never staged, which the unwind removes itself.
	created string
	// undone is what the unwind says it undid with no commit to reset, afterCommit
	// once the pre_tag hook's artifacts were committed first.
	undone, afterCommit string
	// end is the close's detail, and unrestored its detail where the restore fails.
	end, unrestored string
}

var (
	changelogWriteFails = treeFailure{
		name:                "the version file projected, then the changelog write failing",
		config:              plainVersionFile,
		changelogUnreadable: true,
		fails:               func(r restoreRepo) []gitStep { return []gitStep{r.spellingRead(), r.recordChecked()} },
		restores: func(r restoreRepo, outcome runner.ScriptedCall) []gitStep {
			return []gitStep{r.knownRead("VERSION\x00", "VERSION"), r.restore(outcome, "VERSION")}
		},
		undone:      "restored VERSION",
		afterCommit: "reset 1 commit and restored VERSION",
		end:         "back where it started · nothing pushed",
		unrestored:  "manual cleanup required · VERSION written, not committed · nothing pushed",
	}
	stagedBookkeepingFails = treeFailure{
		name:   "the bookkeeping commit failing once its files are staged",
		config: plainVersionFile,
		fails: func(r restoreRepo) []gitStep {
			return append([]gitStep{r.spellingRead(), r.recordChecked(), {r.git("add CHANGELOG.md VERSION"), ScriptedOut("")}},
				r.failedCommitPaths(bookkeepingSubject, gitFailing(commitStderr), "CHANGELOG.md", "VERSION")...)
		},
		restores: func(r restoreRepo, outcome runner.ScriptedCall) []gitStep {
			return []gitStep{r.restore(outcome, "VERSION", "CHANGELOG.md")}
		},
		undone:      "restored VERSION and removed CHANGELOG.md",
		afterCommit: "reset 1 commit, restored VERSION and removed CHANGELOG.md",
		end:         "back where it started · nothing pushed",
		unrestored:  "manual cleanup required · VERSION + CHANGELOG.md written, not committed · nothing pushed",
	}
	bookkeepingStageFails = treeFailure{
		name:   "the bookkeeping commit failing to stage its files",
		config: plainVersionFile,
		fails: func(r restoreRepo) []gitStep {
			return []gitStep{r.spellingRead(), r.recordChecked(), {r.git("add CHANGELOG.md VERSION"), gitFailing(stageStderr)}}
		},
		restores: func(r restoreRepo, outcome runner.ScriptedCall) []gitStep {
			return []gitStep{r.knownRead("VERSION\x00", "VERSION"), r.restore(outcome, "VERSION"), r.unstageCreated("CHANGELOG.md")}
		},
		created:     "CHANGELOG.md",
		undone:      "restored VERSION and removed CHANGELOG.md",
		afterCommit: "reset 1 commit, restored VERSION and removed CHANGELOG.md",
		end:         "back where it started · nothing pushed",
		// The restore fails, but CHANGELOG.md, which mint created, is still removed.
		unrestored: "manual cleanup required · VERSION written, not committed · nothing pushed",
	}
	artifactsCommitFails = treeFailure{
		name:   "pre_tag's changes staged, then their commit failing",
		config: preTagHookConfig,
		fails:  func(r restoreRepo) []gitStep { return r.artifacts(gitFailing(commitStderr)) },
		restores: func(r restoreRepo, outcome runner.ScriptedCall) []gitStep {
			return []gitStep{r.stagedRead(ScriptedOut(stagedArtifacts)), r.restore(outcome, "bundle.js")}
		},
		undone: "unstaged and removed pre_tag's changes",
		// The pre_tag hook ran, and could have moved HEAD itself, so the close never
		// claims the run is back where it started.
		end:        "nothing pushed",
		unrestored: "manual cleanup required · pre_tag's changes staged, not committed · nothing pushed",
	}
	treeFailures = []treeFailure{changelogWriteFails, stagedBookkeepingFails, bookkeepingStageFails, artifactsCommitFails}
)

// restoringRun is a first release from repo stopped by failure, the git steps from
// the starting commit's capture on being before, then the failure's, then the
// unwind's restore, git answering it with restoreAnswer, then its reset of the
// commits before made, then after. stash scripts an autostash's push.
type restoringRun struct {
	repo          restoreRepo
	failure       treeFailure
	config        string
	before        []gitStep
	after         []gitStep
	restoreAnswer *runner.ScriptedCall
	stash         []runner.ScriptedCall
	opts          func(*engine.ReleaseOptions)
}

// tail is every git step the run takes once it has captured its starting commit.
func (r restoringRun) tail() []gitStep {
	answer := ScriptedOut("")
	if r.restoreAnswer != nil {
		answer = *r.restoreAnswer
	}
	var reset []gitStep
	if len(r.before) > 0 {
		reset = r.repo.resetCommits()
	}
	return slices.Concat(r.before, r.failure.fails(r.repo), r.failure.restores(r.repo, answer), reset, r.after)
}

// release runs r, returning what it recorded, its runner and its error.
func (r restoringRun) release(t *testing.T) (*presentertest.RecordingPresenter, *runner.FakeRunner, error) {
	t.Helper()
	rec := &presentertest.RecordingPresenter{}
	f, err := r.releaseTo(t, rec)
	return rec, f, err
}

// releaseTo runs r narrating to p, returning its runner and its error.
func (r restoringRun) releaseTo(t *testing.T, p presenter.Presenter) (*runner.FakeRunner, error) {
	t.Helper()
	root := r.repo.root
	writeConfig(t, root, r.failure.config+r.config)
	if strings.Contains(r.failure.config, "version_file") {
		writeRepoFile(t, root, "VERSION", previousVersion)
	}
	if r.failure.changelogUnreadable {
		if err := os.Mkdir(filepath.Join(root, "CHANGELOG.md"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if r.failure.changelogBefore {
		writeRepoFile(t, root, "CHANGELOG.md", "# Changelog\n")
	}
	f := runner.NewFakeRunner()
	seedProvider(f)
	if r.repo.notes != "" {
		seedNoReleasables(f, root)
		f.SeedSequence("git", firstReleaseGates(root, "", r.stash...)...)
	} else {
		seedNoReleasables(f, root)
		f.SeedSequence("git", bareFirstReleaseGates(root, r.stash...)...)
	}
	f.SeedSequence("git", scripted(r.tail())...)
	f.Seed("sh", runner.Result{}, nil)
	opts := patchOptions()
	if r.repo.notes != "" {
		opts = inRepoNotesFileOptions(root, r.repo.notes)
	}
	if r.opts != nil {
		r.opts(&opts)
	}
	deps := newDeps(nil, f)
	deps.Presenter = p
	deps.Clock = func() time.Time { return railEpoch }
	err := engine.Release(t.Context(), deps, opts)
	return f, err
}

// bareFirstReleaseGates is firstReleaseGates for a release with no notes file kept
// out, which probes no ignore rule.
func bareFirstReleaseGates(root string, stash ...runner.ScriptedCall) []runner.ScriptedCall {
	gates := firstReleaseGates(root, "", stash...)
	return slices.Delete(gates, 1, 2)
}

func writeRepoFile(t *testing.T, root, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

// assertGitTail fails unless the git steps the run took after capturing its starting
// commit are want, exactly and in order: the unwind touched no path but those its
// steps name.
func assertGitTail(t *testing.T, f *runner.FakeRunner, want []string) {
	t.Helper()
	var got []string
	captured := false
	for _, inv := range invocationsNamed(f, "git") {
		line := stepLine(inv)
		if captured {
			got = append(got, line)
		}
		captured = captured || line == "git rev-parse HEAD"
	}
	if !slices.Equal(got, want) {
		t.Errorf("git after the start's capture =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// assertNoReset fails if the run reset anything: with no commit of mint's, the unwind
// moves no HEAD and rewrites no path beyond those it names.
func assertNoReset(t *testing.T, f *runner.FakeRunner) {
	t.Helper()
	if got := argsOf(f, "reset"); len(got) != 0 {
		t.Errorf("an unwind with no commit to reset ran git %q", got)
	}
}

// assertNoDiscard fails if the run issued a reset that discards changes of the user's
// rather than refusing over them: a --hard, or a --soft and a restore of the whole tree.
func assertNoDiscard(t *testing.T, f *runner.FakeRunner) {
	t.Helper()
	for _, mode := range []string{"--hard", "--soft", "--mixed", "--merge"} {
		if got := argsOf(f, "reset", mode); len(got) != 0 {
			t.Errorf("the unwind ran git %q, want only reset --keep", got)
		}
	}
}

// assertCreatedRemoved fails unless the file mint created, if any, is gone.
func assertCreatedRemoved(t *testing.T, root, created string) {
	t.Helper()
	if created == "" {
		return
	}
	if _, err := os.Stat(filepath.Join(root, created)); !os.IsNotExist(err) {
		t.Errorf("%s, which mint created, is still there (stat: %v)", created, err)
	}
}

// assertTreeRestored fails unless the run stopped, unwound saying undone and closed
// unwound at its start station saying end.
func assertTreeRestored(t *testing.T, rec *presentertest.RecordingPresenter, err error, undone, end string) {
	t.Helper()
	assertAbortNonZero(t, err)
	assertStageFailedThenUnwound(t, rec)
	if got := unwoundEvent(t, rec); got.Undone != undone || got.Repo != "repo clean" {
		t.Errorf("Unwound = %+v, want %q with the repo clean", got, undone)
	}
	assertClosesUnwound(t, rec, end)
	if fin := closingEvent(t, rec); fin.End.Name != startStation(t, rec).Name {
		t.Errorf("closed at %q, want the start station %q", fin.End.Name, startStation(t, rec).Name)
	}
}

func unwoundEvent(t *testing.T, rec *presentertest.RecordingPresenter) presenter.Unwind {
	t.Helper()
	n := indexOfKind(rec, presentertest.KindUnwound)
	if n == -1 {
		t.Fatalf("no Unwound recorded; kinds = %v", rec.Kinds())
	}
	return rec.Events[n].Unwound
}

func TestRelease_AFailureBeforeAnyCommit_PutsBackExactlyWhatMintWroteOrStaged(t *testing.T) {
	t.Parallel()

	for _, tf := range treeFailures {
		t.Run(tf.name, func(t *testing.T) {
			t.Parallel()

			run := restoringRun{repo: restoreRepo{root: t.TempDir()}, failure: tf}
			rec, f, err := run.release(t)

			assertTreeRestored(t, rec, err, tf.undone, tf.end)
			assertGitTail(t, f, commandLinesOf(run.tail()))
			assertNoReset(t, f)
			assertCreatedRemoved(t, run.repo.root, tf.created)
		})
	}
}

func TestRelease_AFailureAfterAnArtifactsCommit_PutsBackTheWritesThenResetsTheCommit(t *testing.T) {
	t.Parallel()

	for _, tf := range treeFailures {
		if tf.afterCommit == "" {
			// pre_tag's artifacts commit is the run's first: nothing commits before it.
			continue
		}
		t.Run(tf.name, func(t *testing.T) {
			t.Parallel()

			repo := restoreRepo{root: t.TempDir()}
			run := restoringRun{repo: repo, failure: tf, config: preTagHookConfig, before: repo.artifacts(ScriptedOut(""))}
			rec, f, err := run.release(t)

			assertTreeRestored(t, rec, err, tf.afterCommit, tf.end)
			assertGitTail(t, f, commandLinesOf(run.tail()))
			assertCreatedRemoved(t, repo.root, tf.created)
		})
	}
}

// The reset after the put-back keeps the notes file's edits, and stages again what the
// index held staged of it: no step discards a change mint did not make.
func TestRelease_AFailureAfterAnArtifactsCommit_LeavesAnInRepoNotesFileAlone(t *testing.T) {
	t.Parallel()

	for _, tf := range []treeFailure{changelogWriteFails, stagedBookkeepingFails} {
		for _, nc := range notesResetCases {
			t.Run(tf.name+"/"+nc.name, func(t *testing.T) {
				t.Parallel()

				repo := restoreRepo{root: t.TempDir(), notes: nc.file, notesStaged: nc.notesStaged != ""}
				path := writeNotesFile(t, repo.root, nc.file, suppliedBody)
				run := restoringRun{repo: repo, failure: tf, config: preTagHookConfig, before: repo.artifacts(ScriptedOut(""))}
				rec, f, err := run.release(t)

				assertTreeRestored(t, rec, err, tf.afterCommit, tf.end)
				assertGitTail(t, f, commandLinesOf(run.tail()))
				assertNoDiscard(t, f)
				assertFileUnchanged(t, path, suppliedBody)
			})
		}
	}
}

func TestRelease_AFailureBeforeAnyCommit_LeavesAnInRepoNotesFileAlone(t *testing.T) {
	t.Parallel()

	for _, tf := range treeFailures {
		for _, nc := range notesResetCases {
			t.Run(tf.name+"/"+nc.name, func(t *testing.T) {
				t.Parallel()

				repo := restoreRepo{root: t.TempDir(), notes: nc.file, notesStaged: nc.notesStaged != ""}
				path := writeNotesFile(t, repo.root, nc.file, suppliedBody)
				run := restoringRun{repo: repo, failure: tf}
				rec, f, err := run.release(t)

				assertTreeRestored(t, rec, err, tf.undone, tf.end)
				assertGitTail(t, f, commandLinesOf(run.tail()))
				assertNoReset(t, f)
				assertNotesFileOnlyExcluded(t, f, nc.file)
				assertFileUnchanged(t, path, suppliedBody)
			})
		}
	}
}

func TestRelease_AFailureBeforeAnyCommit_Autostash_PopsOntoThePutBackTree(t *testing.T) {
	t.Parallel()

	for _, tf := range treeFailures {
		t.Run(tf.name, func(t *testing.T) {
			t.Parallel()

			run := restoringRun{
				repo:    restoreRepo{root: t.TempDir()},
				failure: tf,
				stash:   []runner.ScriptedCall{stashSaved()},
				after:   []gitStep{{"git stash pop", stashPopped()}},
				opts:    func(o *engine.ReleaseOptions) { o.AutoStash = true },
			}
			rec, f, err := run.release(t)

			assertTreeRestored(t, rec, err, tf.undone, tf.end)
			assertGitArgs(t, f, 2, []string{"stash", "push", "--include-untracked"})
			// The tail ends restore then pop: the WIP goes back onto the put-back tree.
			assertGitTail(t, f, commandLinesOf(run.tail()))
		})
	}
}

func TestRelease_AFailureBeforeAnyCommit_ARestoreThatFails_SaysSoWithTheManualStep(t *testing.T) {
	t.Parallel()

	for _, tf := range []treeFailure{stagedBookkeepingFails, artifactsCommitFails} {
		t.Run(tf.name, func(t *testing.T) {
			t.Parallel()

			repo := restoreRepo{root: t.TempDir()}
			failing := gitFailing(stageStderr)
			run := restoringRun{repo: repo, failure: tf, restoreAnswer: &failing}
			rec, f, err := run.release(t)

			assertAbortNonZero(t, err)
			restoring := tf.restores(repo, failing)
			_, paths, _ := strings.Cut(restoring[len(restoring)-1].line, " <<< ")
			names := strings.ReplaceAll(strings.ReplaceAll(paths, ":(top,literal)", ""), " ", " + ")
			var quoted []string
			for _, spec := range strings.Fields(paths) {
				quoted = append(quoted, cmdline.Quote(spec))
			}
			command := "git restore --source=HEAD --staged --worktree -- " + strings.Join(quoted, " ")
			warn := recoveryWarn(t, rec).Warn
			if want := "automatic recovery failed; manually restore " + names + " to HEAD (`" + command + "`)"; warn.Message != want || warn.Output != stageStderr || !warn.Failed {
				t.Errorf("recovery warning = %+v, want %q with git's output", warn, want)
			}
			if got := unwoundEvent(t, rec); got.Undone != "" || got.Repo != "manual cleanup required" {
				t.Errorf("Unwound = %+v, want nothing claimed undone and manual cleanup required", got)
			}
			if got := nextMoveCommands(rec); !slices.Equal(got, []string{command}) {
				t.Errorf("next moves' commands = %q, want the manual step %q", got, command)
			}
			assertClosesUnwound(t, rec, tf.unrestored)
			assertGitTail(t, f, commandLinesOf(run.tail()))
		})
	}
}

func TestRelease_PreTagsChangesStaged_AnUnreadableIndex_SaysSoAndTouchesNothing(t *testing.T) {
	t.Parallel()

	repo := restoreRepo{root: t.TempDir()}
	failure := artifactsCommitFails
	failure.restores = func(r restoreRepo, _ runner.ScriptedCall) []gitStep {
		return []gitStep{r.stagedRead(gitFailing(stageStderr))}
	}
	run := restoringRun{repo: repo, failure: failure}
	rec, f, err := run.release(t)

	assertAbortNonZero(t, err)
	warn := recoveryWarn(t, rec).Warn
	if want := "automatic recovery failed; manually unstage and remove the pre_tag changes mint staged"; warn.Message != want || warn.Output != stageStderr {
		t.Errorf("recovery warning = %+v, want %q with git's output", warn, want)
	}
	assertClosesUnwound(t, rec, failure.unrestored)
	assertGitTail(t, f, commandLinesOf(run.tail()))
}

// nextMoveCommands is the command of every next move the run recorded.
func nextMoveCommands(rec *presentertest.RecordingPresenter) []string {
	var commands []string
	for _, ev := range rec.Events {
		if ev.Kind != presentertest.KindNextMoves {
			continue
		}
		for _, move := range ev.NextMoves.Moves {
			commands = append(commands, move.Command)
		}
	}
	return commands
}

func TestRelease_AFailureWithNothingWrittenOrStaged_IssuesNoResetAndNoUnwound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		config  string
		version string
		hook    runner.ScriptedCall
		git     []runner.ScriptedCall
	}{
		{name: "a pre_tag hook that fails", config: preTagHookConfig, hook: hookFails},
		{name: "pre_tag's changes failing to stage", config: preTagHookConfig, git: []runner.ScriptedCall{dirtyAfterHook, gitFailing(stageStderr)}},
		{
			name:    "a version pattern matching nothing in the version file",
			config:  "[release]\nversion_file = \"version.go\"\nversion_pattern = 'const Version = \"(.*)\"'\n",
			version: "package main\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeConfig(t, root, tt.config)
			if tt.version != "" {
				writeRepoFile(t, root, "version.go", tt.version)
			}
			f := runner.NewFakeRunner()
			seedProvider(f)
			seedNoReleasables(f, root)
			f.SeedSequence("git", bareFirstReleaseGates(root)...)
			f.SeedSequence("git", tt.git...)
			f.SeedSequence("sh", tt.hook)
			rec := &presentertest.RecordingPresenter{}

			err := engine.Release(t.Context(), newDeps(rec, f), patchOptions())

			assertAbortNonZero(t, err)
			if recorded(rec, presentertest.KindUnwound) {
				t.Error("an unwind with nothing to take back emitted an Unwound")
			}
			for _, args := range [][]string{{"reset"}, {"-C", root, "restore"}} {
				if got := argsOf(f, args...); len(got) != 0 {
					t.Errorf("an unwind with nothing to take back ran git %q", got)
				}
			}
		})
	}
}

func TestRelease_ARestoreWithNoCommit_PlainTranscripts(t *testing.T) {
	t.Parallel()

	const restoreBundleIncomplete = "unwind incomplete: WARN - automatic recovery failed; manually restore bundle.js to HEAD " +
		"(`git restore --source=HEAD --staged --worktree -- ':(top,literal)bundle.js'`)\n"
	restoreFails := gitFailing(stageStderr)
	tests := []struct {
		name    string
		failure treeFailure
		// restore is git's answer to the restore, success where nil.
		restore *runner.ScriptedCall
		want    string
	}{
		{
			name:    "pre_tag's changes, then a restore that fails",
			failure: artifactsCommitFails,
			restore: &restoreFails,
			want: "mint: releasing pigeon v0.0.1\n" +
				"version: v0.0.1 (-y)\n" +
				"preflight: tree clean, on main, v0.0.1 free, origin in sync, gh signed in\n" +
				"pre_tag: running...\n" +
				"pre_tag: FAILED - committing dirty tree \"chore(release): pre-tag artifacts for v0.0.1\": exit status 1\n" +
				"--- output ---\n" +
				commitStderr + "\n" +
				"--- end output ---\n" +
				restoreBundleIncomplete +
				"--- output ---\n" +
				stageStderr + "\n" +
				"--- end output ---\n" +
				"unwound: manual cleanup required\n" +
				"--- stderr ---\n" +
				"pre_tag: FAILED - committing dirty tree \"chore(release): pre-tag artifacts for v0.0.1\": exit status 1\n" +
				restoreBundleIncomplete,
		},
		{
			name:    "the record's files",
			failure: stagedBookkeepingFails,
			want: "mint: releasing pigeon v0.0.1\n" +
				"version: v0.0.1 (-y)\n" +
				"preflight: tree clean, on main, v0.0.1 free, origin in sync, gh signed in\n" +
				"notes: running...\n" +
				"notes: generated (0.0s)\n" +
				"plan: commit bookkeeping; tag v0.0.1; publish v0.0.1\n" +
				"--- release notes v0.0.1 ---\n" +
				"Initial release.\n" +
				"--- end notes ---\n" +
				"notes: accepted (-y)\n" +
				"record: FAILED - committing release bookkeeping \"🌿 Release v0.0.1\": exit status 1\n" +
				"--- output ---\n" +
				commitStderr + "\n" +
				"--- end output ---\n" +
				"unwound: restored VERSION and removed CHANGELOG.md; repo clean\n" +
				"--- stderr ---\n" +
				"record: FAILED - committing release bookkeeping \"🌿 Release v0.0.1\": exit status 1\n",
		},
		{
			name:    "pre_tag's changes",
			failure: artifactsCommitFails,
			want: "mint: releasing pigeon v0.0.1\n" +
				"version: v0.0.1 (-y)\n" +
				"preflight: tree clean, on main, v0.0.1 free, origin in sync, gh signed in\n" +
				"pre_tag: running...\n" +
				"pre_tag: FAILED - committing dirty tree \"chore(release): pre-tag artifacts for v0.0.1\": exit status 1\n" +
				"--- output ---\n" +
				commitStderr + "\n" +
				"--- end output ---\n" +
				"unwound: unstaged and removed pre_tag's changes; repo clean\n" +
				"--- stderr ---\n" +
				"pre_tag: FAILED - committing dirty tree \"chore(release): pre-tag artifacts for v0.0.1\": exit status 1\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := filepath.Join(t.TempDir(), "pigeon")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			p, read := plainUnderYes(t)
			run := restoringRun{repo: restoreRepo{root: root}, failure: tt.failure, restoreAnswer: tt.restore}
			_, err := run.releaseTo(t, p)

			assertAbortNonZero(t, err)
			if got, want := read(), tt.want; got != want {
				t.Errorf("plain transcript =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// A version_file written as a path git would not match literally is named as git names
// it: the stage, the commit and the unwind's put-back all match the file.
func TestRelease_AnUncleanVersionFilePath_IsNamedAsGitNamesIt(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"./VERSION", "sub/../VERSION", "/VERSION"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			tf := stagedBookkeepingFails
			tf.config = "[release]\nversion_file = \"" + path + "\"\n"
			run := restoringRun{repo: restoreRepo{root: t.TempDir()}, failure: tf}
			rec, f, err := run.release(t)

			assertTreeRestored(t, rec, err, tf.undone, tf.end)
			assertGitTail(t, f, commandLinesOf(run.tail()))
			want := ":(top,literal)CHANGELOG.md\x00:(top,literal)VERSION\x00"
			if got := stdinOf(t, f, "git", pathsCommit(run.repo.root, bookkeepingSubject)...); got != want {
				t.Errorf("bookkeeping commit stdin = %q, want %q", got, want)
			}
		})
	}
}

// A file mint wrote over that git holds no copy of, in neither HEAD nor the index,
// such as a CHANGELOG.md git ignores, is left as mint wrote it, and said so; the files
// git can restore are still put back, and only what is left is narrated as left.
func TestRelease_AFailureBeforeAnyCommit_AFileGitHoldsNoCopyOf_IsLeftAndTheRestPutBack(t *testing.T) {
	t.Parallel()

	tf := treeFailure{
		config:          plainVersionFile,
		changelogBefore: true,
		fails: func(r restoreRepo) []gitStep {
			return []gitStep{r.spellingRead(), r.recordChecked(), {r.git("add CHANGELOG.md VERSION"), gitFailing(stageStderr)}}
		},
		restores: func(r restoreRepo, outcome runner.ScriptedCall) []gitStep {
			return []gitStep{r.knownRead("VERSION\x00", "VERSION", "CHANGELOG.md"), r.restore(outcome, "VERSION")}
		},
	}
	run := restoringRun{repo: restoreRepo{root: t.TempDir()}, failure: tf}
	rec, f, err := run.release(t)

	assertAbortNonZero(t, err)
	assertGitTail(t, f, commandLinesOf(run.tail()))
	onlyWarning(t, rec, presenter.Warning{
		Label:   "unwind incomplete",
		Message: "automatic recovery failed; manually put back CHANGELOG.md, which mint wrote over and git holds no copy of",
		Key:     "unwind",
		Failed:  true,
		Row:     "automatic recovery failed",
	})
	if got := unwoundEvent(t, rec); got.Undone != "restored VERSION" || got.Repo != "manual cleanup required" {
		t.Errorf("Unwound = %+v, want VERSION restored and the cleanup left to do", got)
	}
	assertClosesUnwound(t, rec, "manual cleanup required · CHANGELOG.md written, not committed · nothing pushed")
}

// A stage that fails part-way, on an ignored path beside them, has already staged the
// others, so the files mint created are taken out of the index whatever the stage's
// error, then off the disk. Where that unstaging fails, the unwind says so with the step
// that does it, and the close names the file as left.
func TestRelease_AFailureBeforeAnyCommit_TheFilesMintCreatedLeaveTheIndex(t *testing.T) {
	t.Parallel()

	const unstageStderr = "fatal: Unable to write new index file\n"
	for _, tc := range []struct {
		name    string
		unstage runner.ScriptedCall
		warning bool
		undone  string
		end     string
	}{
		{name: "unstaged", unstage: ScriptedOut(""), undone: "restored VERSION and removed CHANGELOG.md", end: "back where it started · nothing pushed"},
		{name: "the unstaging failing", unstage: gitFailing(unstageStderr), warning: true, undone: "restored VERSION",
			end: "manual cleanup required · CHANGELOG.md written, not committed · nothing pushed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tf := bookkeepingStageFails
			tf.restores = func(r restoreRepo, outcome runner.ScriptedCall) []gitStep {
				unstage := r.unstageCreated("CHANGELOG.md")
				unstage.call = tc.unstage
				return []gitStep{r.knownRead("VERSION\x00", "VERSION"), r.restore(outcome, "VERSION"), unstage}
			}
			root := t.TempDir()
			run := restoringRun{repo: restoreRepo{root: root}, failure: tf}
			rec, f, err := run.release(t)

			assertAbortNonZero(t, err)
			assertGitTail(t, f, commandLinesOf(run.tail()))
			if tc.warning {
				step := "git -C " + root + " rm --cached -q --ignore-unmatch -- ':(top,literal)CHANGELOG.md'"
				onlyWarning(t, rec, unwindIncomplete("unstage CHANGELOG.md, which mint created (`"+step+"`)", unstageStderr))
			} else if got := warnings(rec); len(got) != 0 {
				t.Errorf("warnings = %+v, want none", got)
			}
			if got := unwoundEvent(t, rec); got.Undone != tc.undone {
				t.Errorf("Unwound = %+v, want %q", got, tc.undone)
			}
			assertClosesUnwound(t, rec, tc.end)
		})
	}
}

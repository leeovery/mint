package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/runner"
)

// releasableNotesDiff is the releasable's notes diff the exclusion check reads: its
// source change and a design document it suggests leaving out, both under apps/v1.
func releasableNotesDiff() string {
	diff := exportGoDiff + designDocDiff
	for _, side := range []string{" a/", " b/", "--- a/", "+++ b/"} {
		diff = strings.ReplaceAll(diff, side, side+"apps/v1/")
	}
	return diff
}

// A releasable's exclusion answers that fail to commit are put back: the releasable's
// .mint.toml is unstaged to the starting commit and its edit reverted, and nothing else
// is named by any step of the unwind.
func TestRelease_InAReleasable_AFailedAnswersCommitPutsBackTheReleasablesConfigAlone(t *testing.T) {
	t.Parallel()

	const releasableConfig = "[release]\n"
	root := releasableRepo(t, map[string]string{"apps/v1": releasableConfig, "pipeline": ""})
	r := releasableRelease{root: root}
	f := runner.NewFakeRunner()
	seedReleasableReads(f, root, "apps/v1/", "apps/v1/.mint.toml", "pipeline/.mint.toml")
	f.SeedFallback("gh", runner.Result{}, nil)
	for _, rev := range []string{"HEAD", "apps/v1/v0.3.3"} {
		f.SeedCall("git", deadEntryScanArgs(rev), ScriptedOut("apps/v1/src/export.go\x00"))
	}
	const nextTag = "apps/v1/v0.3.4"
	steps := []gitStep{
		{"git symbolic-ref --short refs/remotes/origin/HEAD", ScriptedOut("origin/main")},
		{"git tag --list", ScriptedOut("apps/v1/v0.3.3\nv0.9.0\n")},
		{"git rev-parse HEAD --abbrev-ref HEAD", ScriptedHead()},
		{"git fetch --tags", ScriptedOut("")},
		{"git status --porcelain -- :(top,literal)apps/v1", ScriptedOut("")},
		{"git rev-parse --abbrev-ref HEAD", ScriptedOut("main")},
		{"git rev-parse -q --verify refs/tags/" + nextTag, ScriptedNonZero()},
		{"git rev-list --left-right --count @{u}...HEAD", ScriptedOut("0\t1")},
		{"git ls-remote --tags origin refs/tags/" + nextTag, ScriptedOut("")},
		{"git remote get-url origin", ScriptedOut(githubRemoteURL)},
		{"git rev-parse HEAD", ScriptedOut(startingSHA)},
		{"git diff -M --name-status -z apps/v1/v0.3.3..HEAD", ScriptedOut("")},
		{"git diff --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff -M apps/v1/v0.3.3..HEAD -- :(top,literal)apps/v1 :(top,exclude,literal)apps/v1/CHANGELOG.md :(top,exclude,literal)apps/v1/.mint.toml :(top,exclude)apps/v1/releas[e]", ScriptedOut(releasableNotesDiff())},
		{"git log --reverse --format=%s apps/v1/v0.3.3..HEAD -- :(top,literal)apps/v1/docs/design/ :(top,exclude,literal)apps/v1/CHANGELOG.md :(top,exclude,literal)apps/v1/.mint.toml :(top,exclude)apps/v1/releas[e]", ScriptedOut("")},
		{userChangesRead(root, "apps/v1/.mint.toml"), unchangedFiles},
		{r.git("check-ignore -q -- apps/v1/.mint.toml"), configNotIgnored},
		{r.git("add apps/v1/.mint.toml"), ScriptedOut("")},
		{headRead(root), headBeforeCommit},
		{r.git("commit -m chore(release): release-notes path answers for "+nextTag+" --pathspec-from-file=- --pathspec-file-nul") + piped("apps/v1/.mint.toml"), gitFailing(commitStderr)},
		{r.git("reset -q " + startingSHA + " -- apps/v1/.mint.toml"), ScriptedOut("")},
	}
	f.SeedSequence("git", scripted(steps)...)
	f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(aiBody))
	rec := answeringGates([]presenter.Choice{presenter.ChoiceExclude}, nil)

	assertAbortNonZero(t, engine.Release(t.Context(), attendedDeps(rec, f), patchOptions()))

	assertGitSteps(t, f, root, commandLinesOf(steps))
	assertFileUnchanged(t, filepath.Join(root, "apps", "v1", ".mint.toml"), releasableConfig)
	if _, err := os.Stat(filepath.Join(root, ".mint.toml")); !os.IsNotExist(err) {
		t.Errorf("a .mint.toml at the repo root: %v, want none", err)
	}
	if notesCallMade(f) {
		t.Errorf("a notes call was made after the answers failed to commit")
	}
	if got := invocationsNamed(f, "git"); slices.ContainsFunc(got, func(inv runner.Invocation) bool { return strings.Contains(stepLine(inv), "pipeline") }) {
		t.Errorf("a git step named the other releasable")
	}
}

// deadEntryScanArgs is the read of the files in rev the answers commit's dead-entry
// scan matches.
func deadEntryScanArgs(rev string) []string {
	return []string{"ls-tree", "-r", "-z", "--name-only", "--full-tree", rev}
}

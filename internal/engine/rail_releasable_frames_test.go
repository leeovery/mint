package engine_test

// This file holds the golden run of a release of one releasable in a repo on the rail: the
// releasable apps/v1 of pigeon, beside the releasable pipeline, released through its
// review. Its header names the releasable's folder and its stations the releasable's tags.

import (
	"testing"
)

// The releasable a releasable's golden run releases, its tags, and where its release is
// published.
const (
	railReleasable     = "apps/v1"
	railReleasablePrev = railReleasable + "/v1.2.3"
	railReleasableTag  = railReleasable + "/v1.3.0"
	railReleasableURL  = "https://github.com/acme/pigeon/releases/tag/" + railReleasableTag
)

// railReleasableDiff is the releasable's notes diff: one new file under apps/v1.
const railReleasableDiff = "diff --git a/apps/v1/auth/login.go b/apps/v1/auth/login.go\n@@ -0,0 +1 @@\n+package auth\n"

// releaseReleasable releases the releasable apps/v1 of pigeon, run from its folder,
// through its review, holding git to the releasable's steps.
func releaseReleasable(t *testing.T) (string, error) {
	t.Helper()
	w := newRailWorld(t, "", "y\ny\n", false)
	writeFile(t, w.root, railReleasable+"/.mint.toml", "")
	writeFile(t, w.root, "pipeline/.mint.toml", "")
	seedReleasableReads(w.f, w.root, railReleasable+"/", railReleasable+"/.mint.toml", "pipeline/.mint.toml")
	steps := railReleasableSteps(w.root)
	w.f.SeedSequence("git", scripted(steps)...)
	seedClaudeAfterCheck(w.f, ScriptedOut(railNotes))
	w.published(ScriptedOut(railReleasableURL + "\n"))
	screen, err := w.release(t, nil)
	assertGitSteps(t, w.f, w.root, commandLinesOf(steps))
	return screen, err
}

// railReleasableSteps are git's steps in a release of the releasable from pigeon at root
// after releasable resolution: the repo-wide gates with the releasable's clean-tree
// check, the releasable's notes and the commit messages they read, its CHANGELOG.md
// committed, then the tag and the push.
func railReleasableSteps(root string) []gitStep {
	r := releasableRelease{root: root}
	inReleasable := " -- :(top,literal)" + railReleasable + " :(top,exclude,literal)" + railReleasable + "/CHANGELOG.md :(top,exclude,literal)" + railReleasable + "/.mint.toml :(top,exclude)" + railReleasable + "/releas[e]"
	notesRange := railReleasablePrev + "..HEAD"
	return []gitStep{
		{"git symbolic-ref --short refs/remotes/origin/HEAD", ScriptedOut("origin/main")},
		{"git tag --list", ScriptedOut(priorTag + "\n" + railReleasablePrev + "\npipeline/v0.2.0\n")},
		{"git rev-parse HEAD --abbrev-ref HEAD", ScriptedHead()},
		{"git fetch --tags", ScriptedOut("")},
		{"git status --porcelain -- :(top,literal)" + railReleasable, ScriptedOut("")},
		{"git rev-parse --abbrev-ref HEAD", ScriptedOut("main")},
		{"git rev-parse -q --verify refs/tags/" + railReleasableTag, ScriptedNonZero()},
		{"git rev-list --left-right --count @{u}...HEAD", ScriptedOut("0\t1")},
		{"git ls-remote --tags origin refs/tags/" + railReleasableTag, ScriptedOut("")},
		{"git remote get-url origin", ScriptedOut(githubRemoteURL)},
		{"git rev-parse HEAD", ScriptedOut(startingSHA)},
		{"git diff -M --name-status -z " + notesRange, ScriptedOut("A\x00" + railReleasable + "/auth/login.go\x00")},
		{"git diff --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff -M " + notesRange + inReleasable, ScriptedOut(railReleasableDiff)},
		{"git log --full-history --reverse -z --format=%H%n%P%n%B " + notesRange + inReleasable, ScriptedOut("")},
		{"git diff --name-status -M " + notesRange + inReleasable, ScriptedOut("A\t" + railReleasable + "/auth/login.go\n")},
		{"git diff --numstat -M " + notesRange + inReleasable, ScriptedOut("20\t0\t" + railReleasable + "/auth/login.go\n")},
		{userChangesRead(root, railReleasable+"/CHANGELOG.md"), unchangedFiles},
		{r.git("add " + railReleasable + "/CHANGELOG.md"), ScriptedOut("")},
		{headRead(root), headBeforeCommit},
		{r.git("commit -m 🌿 Release "+railReleasableTag+" --pathspec-from-file=- --pathspec-file-nul") + piped(railReleasable+"/CHANGELOG.md"), ScriptedOut("")},
		{headRead(root), headAfterCommit},
		{committedPathsRead(root), committedPaths},
		{"git tag -a --cleanup=verbatim " + railReleasableTag + " -F -", ScriptedOut("")},
		{"git push --atomic origin HEAD " + railReleasableTag, ScriptedOut("")},
	}
}

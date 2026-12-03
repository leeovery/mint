package engine_test

// This file holds the golden run of a release of one part of a repo on the rail: the
// part apps/v1 of pigeon, beside the part pipeline, released through its review. Its
// header names the part's folder and its stations the part's tags.

import (
	"testing"
)

// The part a part's golden run releases, its tags, and where its release is published.
const (
	railPart     = "apps/v1"
	railPartPrev = railPart + "/v1.2.3"
	railPartTag  = railPart + "/v1.3.0"
	railPartURL  = "https://github.com/acme/pigeon/releases/tag/" + railPartTag
)

// railPartDiff is the part's notes diff: one new file under apps/v1.
const railPartDiff = "diff --git a/apps/v1/auth/login.go b/apps/v1/auth/login.go\n@@ -0,0 +1 @@\n+package auth\n"

// releasePart releases the part apps/v1 of pigeon, run from its folder, through its
// review, holding git to the part's steps.
func releasePart(t *testing.T) (string, error) {
	t.Helper()
	w := newRailWorld(t, "", "y\ny\n", false)
	writeFile(t, w.root, railPart+"/.mint.toml", "")
	writeFile(t, w.root, "pipeline/.mint.toml", "")
	seedPartReads(w.f, w.root, railPart+"/", railPart+"/.mint.toml", "pipeline/.mint.toml")
	steps := railPartSteps(w.root)
	w.f.SeedSequence("git", scripted(steps)...)
	seedClaudeAfterCheck(w.f, ScriptedOut(railNotes))
	w.published(ScriptedOut(railPartURL + "\n"))
	screen, err := w.release(t, nil)
	assertGitSteps(t, w.f, w.root, commandLinesOf(steps))
	return screen, err
}

// railPartSteps are git's steps in a release of the part from pigeon at root after
// part resolution: the repo-wide gates with the part's clean-tree check, the part's
// notes, its CHANGELOG.md committed, then the tag and the push.
func railPartSteps(root string) []gitStep {
	r := partRelease{root: root}
	inPart := " -- :(top,literal)" + railPart + " :(top,exclude,literal)" + railPart + "/CHANGELOG.md :(top,exclude,literal)" + railPart + "/.mint.toml"
	notesRange := railPartPrev + "..HEAD"
	return []gitStep{
		{"git symbolic-ref --short refs/remotes/origin/HEAD", ScriptedOut("origin/main")},
		{"git tag --list", ScriptedOut(priorTag + "\n" + railPartPrev + "\npipeline/v0.2.0\n")},
		{"git rev-parse HEAD --abbrev-ref HEAD", ScriptedHead()},
		{"git fetch --tags", ScriptedOut("")},
		{"git status --porcelain -- :(top,literal)" + railPart, ScriptedOut("")},
		{"git rev-parse --abbrev-ref HEAD", ScriptedOut("main")},
		{"git rev-parse -q --verify refs/tags/" + railPartTag, ScriptedNonZero()},
		{"git rev-list --left-right --count @{u}...HEAD", ScriptedOut("0\t1")},
		{"git ls-remote --tags origin refs/tags/" + railPartTag, ScriptedOut("")},
		{"git remote get-url origin", ScriptedOut(githubRemoteURL)},
		{"git rev-parse HEAD", ScriptedOut(startingSHA)},
		{"git diff -M --name-status -z " + notesRange, ScriptedOut("A\x00" + railPart + "/auth/login.go\x00")},
		{"git diff --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff -M " + notesRange + inPart, ScriptedOut(railPartDiff)},
		{"git diff --name-status -M " + notesRange + inPart, ScriptedOut("A\t" + railPart + "/auth/login.go\n")},
		{"git diff --numstat -M " + notesRange + inPart, ScriptedOut("20\t0\t" + railPart + "/auth/login.go\n")},
		{userChangesRead(root, railPart+"/CHANGELOG.md"), unchangedFiles},
		{r.git("add " + railPart + "/CHANGELOG.md"), ScriptedOut("")},
		{headRead(root), headBeforeCommit},
		{r.git("commit -m 🌿 Release "+railPartTag+" --pathspec-from-file=- --pathspec-file-nul") + piped(railPart+"/CHANGELOG.md"), ScriptedOut("")},
		{headRead(root), headAfterCommit},
		{committedPathsRead(root), committedPaths},
		{"git tag -a --cleanup=verbatim " + railPartTag + " -F -", ScriptedOut("")},
		{"git push --atomic origin HEAD " + railPartTag, ScriptedOut("")},
	}
}

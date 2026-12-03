package engine_test

// This file pins regenerate's writes in one part of a repo: the clean-tree check covers
// the part's folder, the single-version rewrite and the --all rebuild write and commit
// the part's own CHANGELOG.md alone, and a commit that fails puts back that file alone.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/gitrepo"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

const (
	partRegenTag       = "apps/v1/v1.4.0"
	partChangelog      = "apps/v1/CHANGELOG.md"
	rootChangelogStays = kacPreamble + "\n## [0.9.0] - 2023-12-01\n\nThe whole repo's notes.\n"
)

// partRegenRepo is a repo holding the part apps/v1, the part's CHANGELOG.md holding
// partLog ("" for none) and the root's its own notes, which no part's run touches.
func partRegenRepo(t *testing.T, partLog string) gitrepo.Part {
	t.Helper()
	part := gitrepo.Part{Root: partRepo(t, map[string]string{"apps/v1": ""}), Dir: "apps/v1"}
	seedChangelog(t, part.Root, rootChangelogStays)
	if partLog != "" {
		seedChangelog(t, part.Abs(), partLog)
	}
	return part
}

// partChangelogCommit is the commit of the part's changelog alone under subject, in the
// repo at root.
func partChangelogCommit(root, subject string) string {
	return "git -C " + root + " commit -m " + subject + " --pathspec-from-file=- --pathspec-file-nul" + piped(partChangelog)
}

// partChangelogWrite is the git steps from the read of whether the user changed the
// part's changelog to the push: that read, the stage and the commit under subject.
func partChangelogWrite(root, subject string) []string {
	return []string{
		userChangesRead(root, partChangelog),
		"git -C " + root + " add " + partChangelog,
		headRead(root),
		partChangelogCommit(root, subject),
		headRead(root),
		committedPathsRead(root),
		"git push origin HEAD",
	}
}

// partGates are the changelog-writing gates of a regenerate in the part: the part's
// folder clean, then the repo-wide branch and origin checks.
var partGates = []string{
	"git status --porcelain -- :(top,literal)apps/v1",
	"git rev-parse --abbrev-ref HEAD",
	"git fetch --tags",
	"git rev-list --left-right --count @{u}...HEAD",
}

func assertRootChangelogUntouched(t *testing.T, root string) {
	t.Helper()
	if got := readChangelogFile(t, root); got != rootChangelogStays {
		t.Errorf("the root's CHANGELOG.md = %q, want it untouched", got)
	}
}

func TestRegenerateRun_InAPart_CommitsThePartsChangelogAlone(t *testing.T) {
	t.Parallel()

	part := partRegenRepo(t, regenNotesStaleChangelog)
	path := writeNotesFile(t, t.TempDir(), "notes.md", suppliedBody)
	f := runner.NewFakeRunner()
	f.SeedSequence("git", regenChangelogGates("")...)
	f.SeedSequence("git", regenChangelogWrite()...)
	f.SeedSequence("git", headBeforeCommit, ScriptedOut(""), headAfterCommit, committedPaths, ScriptedOut(""))
	req := notesFileRunReq(t, path, engine.RegenerateTargetChangelog)
	req.Tag = partRegenTag
	req.Part = part

	if err := engine.RegenerateRun(t.Context(), freshRunDeps(&presentertest.RecordingPresenter{}, f), newFakePublisher(), part.Root, req); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	want := slices.Concat(partGates, []string{
		"git rev-parse HEAD",
		"git for-each-ref --format=%(creatordate:short) refs/tags/" + partRegenTag,
	}, partChangelogWrite(part.Root, "docs(changelog): regenerate notes for "+partRegenTag))
	if got := stepLines(f); !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if got := regenSectionBody(t, part.Abs()); got != suppliedBody {
		t.Errorf("the part's CHANGELOG body = %q, want %q", got, suppliedBody)
	}
	assertRootChangelogUntouched(t, part.Root)
}

// A stage or commit of the part's changelog that fails puts back that file alone, as
// it puts back a whole repo's: restored where it was there before, else taken out of
// the index and off the disk.
func TestRegenerateWrite_InAPart_AStageOrCommitThatFails_PutsBackThePartsChangelog(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		existed bool
		tail    []runner.ScriptedCall
		want    func(root string) []string
		undone  string
	}{
		{
			name:    "a commit that fails, the file there before",
			existed: true,
			tail:    []runner.ScriptedCall{unchangedFiles, ScriptedOut(""), headBeforeCommit, gitFailing(commitStderr), ScriptedOut("")},
			want: func(root string) []string {
				return []string{
					headRead(root),
					partChangelogCommit(root, "docs(changelog): regenerate notes for "+partRegenTag),
					"git -C " + root + " restore --source=HEAD --staged --worktree --pathspec-from-file=- --pathspec-file-nul" + piped(partChangelog),
				}
			},
			undone: "restored " + partChangelog,
		},
		{
			name: "a stage that fails, the file created",
			tail: []runner.ScriptedCall{unchangedFiles, gitFailing(stageStderr), ScriptedOut("")},
			want: func(root string) []string {
				return []string{"git -C " + root + " rm --cached -q --ignore-unmatch --pathspec-from-file=- --pathspec-file-nul" + piped(partChangelog)}
			},
			undone: "removed " + partChangelog,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			partLog := ""
			if tc.existed {
				partLog = regenNotesStaleChangelog
			}
			part := partRegenRepo(t, partLog)
			f := runner.NewFakeRunner()
			f.SeedSequence("git", ScriptedOut("startHEAD"), ScriptedOut(regenWriteHistorical))
			f.SeedSequence("git", tc.tail...)
			rec := &presentertest.RecordingPresenter{}
			req := freshWriteReq(engine.RegenerateTargetChangelog)
			req.Tag = partRegenTag
			req.Part = part

			assertAbortNonZero(t, engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), nil, part.Root, req))

			want := append([]string{userChangesRead(part.Root, partChangelog), "git -C " + part.Root + " add " + partChangelog}, tc.want(part.Root)...)
			assertGitTailFrom(t, f, want)
			if got := unwoundText(t, rec); got != tc.undone {
				t.Errorf("Unwound = %q, want %q", got, tc.undone)
			}
			_, err := os.Stat(filepath.Join(part.Abs(), "CHANGELOG.md"))
			if gone := os.IsNotExist(err); gone == tc.existed {
				t.Errorf("the part's CHANGELOG.md gone = %v, want it gone only where the rewrite created it", gone)
			}
			assertRootChangelogUntouched(t, part.Root)
		})
	}
}

func TestRegenerateAllValidated_InAPart_RebuildsThePartsChangelogAlone(t *testing.T) {
	t.Parallel()

	part := partRegenRepo(t, kacPreamble+"\n## [1.0.0] - 2024-01-01\n\nstale v1\n")
	f := runner.NewFakeRunner()
	seedRebuildGit(f, batchV1Date, batchV2Date, batchV3Date)
	folderAt(f, folderEntry, batchV2Tag, batchV3Tag)
	req := freshChangelogBatchReq(threeVersions(), engine.RegenerateTargetChangelog)
	req.Part = part

	if err := engine.RegenerateAllValidated(t.Context(), batchDeps(&presentertest.RecordingPresenter{}, f), newFakePublisher(), part.Root, req, true); err != nil {
		t.Fatalf("RegenerateAllValidated returned unexpected error: %v", err)
	}

	// A fresh source first checks the part's folder at every tag past the first.
	want := slices.Concat([]string{
		"git ls-tree -z " + batchV2Tag + " -- apps/v1",
		"git ls-tree -z " + batchV3Tag + " -- apps/v1",
	}, partGates, []string{"git rev-parse HEAD"})
	for _, res := range threeVersions() {
		want = append(want, "git for-each-ref --format=%(creatordate:short) refs/tags/"+res.Tag)
	}
	want = append(want, partChangelogWrite(part.Root, batchRebuildSubject)...)
	if got := stepLines(f); !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if got := readChangelogFile(t, part.Abs()); !strings.Contains(got, "## [2.0.0] - "+batchV3Date) {
		t.Errorf("the part's CHANGELOG.md =\n%s\nwant it rebuilt", got)
	}
	assertRootChangelogUntouched(t, part.Root)
}

package engine_test

// This file pins regenerate's writes in one releasable in a repo: the clean-tree check
// covers the releasable's folder, the single-version rewrite and the --all rebuild write
// and commit the releasable's own CHANGELOG.md alone, and a commit that fails puts back
// that file alone.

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
	releasableRegenTag  = "apps/v1/v1.4.0"
	releasableChangelog = "apps/v1/CHANGELOG.md"
	rootChangelogStays  = kacPreamble + "\n## [0.9.0] - 2023-12-01\n\nThe whole repo's notes.\n"
)

// releasableRegenRepo is a repo holding the releasable apps/v1, the releasable's
// CHANGELOG.md holding releasableLog ("" for none) and the root's its own notes, which no
// releasable's run touches.
func releasableRegenRepo(t *testing.T, releasableLog string) gitrepo.Releasable {
	t.Helper()
	releasable := gitrepo.Releasable{Root: releasableRepo(t, map[string]string{"apps/v1": ""}), Dir: "apps/v1"}
	seedChangelog(t, releasable.Root, rootChangelogStays)
	if releasableLog != "" {
		seedChangelog(t, releasable.Abs(), releasableLog)
	}
	return releasable
}

// releasableChangelogCommit is the commit of the releasable's changelog alone under
// subject, in the repo at root.
func releasableChangelogCommit(root, subject string) string {
	return "git -C " + root + " commit -m " + subject + " --pathspec-from-file=- --pathspec-file-nul" + piped(releasableChangelog)
}

// releasableChangelogWrite is the git steps from the read of whether the user changed the
// releasable's changelog to the push: that read, the stage and the commit under subject.
func releasableChangelogWrite(root, subject string) []string {
	return []string{
		userChangesRead(root, releasableChangelog),
		"git -C " + root + " add " + releasableChangelog,
		headRead(root),
		releasableChangelogCommit(root, subject),
		headRead(root),
		committedPathsRead(root),
		"git push origin HEAD",
	}
}

// releasableGates are the changelog-writing gates of a regenerate in the releasable: the
// releasable's folder clean, then the repo-wide branch and origin checks.
var releasableGates = []string{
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

func TestRegenerateRun_InAReleasable_CommitsTheReleasablesChangelogAlone(t *testing.T) {
	t.Parallel()

	releasable := releasableRegenRepo(t, regenNotesStaleChangelog)
	path := writeNotesFile(t, t.TempDir(), "notes.md", suppliedBody)
	f := runner.NewFakeRunner()
	f.SeedSequence("git", regenChangelogGates("")...)
	f.SeedSequence("git", regenChangelogWrite()...)
	f.SeedSequence("git", headBeforeCommit, ScriptedOut(""), headAfterCommit, committedPaths, ScriptedOut(""))
	req := notesFileRunReq(t, path, engine.RegenerateTargetChangelog)
	req.Tag = releasableRegenTag
	req.Releasable = releasable

	if err := engine.RegenerateRun(t.Context(), freshRunDeps(&presentertest.RecordingPresenter{}, f), newFakePublisher(), req); err != nil {
		t.Fatalf("RegenerateRun returned unexpected error: %v", err)
	}

	want := slices.Concat(releasableGates, []string{
		"git rev-parse HEAD",
		"git for-each-ref --format=%(creatordate:short) refs/tags/" + releasableRegenTag,
	}, releasableChangelogWrite(releasable.Root, "docs(changelog): regenerate notes for "+releasableRegenTag))
	if got := stepLines(f); !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if got := regenSectionBody(t, releasable.Abs()); got != suppliedBody {
		t.Errorf("the releasable's CHANGELOG body = %q, want %q", got, suppliedBody)
	}
	assertRootChangelogUntouched(t, releasable.Root)
}

// A stage or commit of the releasable's changelog that fails puts back that file alone, as
// it puts back a whole repo's: restored where it was there before, else taken out of
// the index and off the disk.
func TestRegenerateWrite_InAReleasable_AStageOrCommitThatFails_PutsBackTheReleasablesChangelog(t *testing.T) {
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
					releasableChangelogCommit(root, "docs(changelog): regenerate notes for "+releasableRegenTag),
					"git -C " + root + " restore --source=HEAD --staged --worktree --pathspec-from-file=- --pathspec-file-nul" + piped(releasableChangelog),
				}
			},
			undone: "restored " + releasableChangelog,
		},
		{
			name: "a stage that fails, the file created",
			tail: []runner.ScriptedCall{unchangedFiles, gitFailing(stageStderr), ScriptedOut("")},
			want: func(root string) []string {
				return []string{"git -C " + root + " rm --cached -q --ignore-unmatch --pathspec-from-file=- --pathspec-file-nul" + piped(releasableChangelog)}
			},
			undone: "removed " + releasableChangelog,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			releasableLog := ""
			if tc.existed {
				releasableLog = regenNotesStaleChangelog
			}
			releasable := releasableRegenRepo(t, releasableLog)
			f := runner.NewFakeRunner()
			f.SeedSequence("git", ScriptedOut("startHEAD"), ScriptedOut(regenWriteHistorical))
			f.SeedSequence("git", tc.tail...)
			rec := &presentertest.RecordingPresenter{}
			req := freshWriteReq(engine.RegenerateTargetChangelog)
			req.Tag = releasableRegenTag
			req.Releasable = releasable

			assertAbortNonZero(t, engine.RegenerateWrite(t.Context(), regenWriteDeps(rec, f), nil, req))

			want := append([]string{userChangesRead(releasable.Root, releasableChangelog), "git -C " + releasable.Root + " add " + releasableChangelog}, tc.want(releasable.Root)...)
			assertGitTailFrom(t, f, want)
			if got := unwoundText(t, rec); got != tc.undone {
				t.Errorf("Unwound = %q, want %q", got, tc.undone)
			}
			_, err := os.Stat(filepath.Join(releasable.Abs(), "CHANGELOG.md"))
			if gone := os.IsNotExist(err); gone == tc.existed {
				t.Errorf("the releasable's CHANGELOG.md gone = %v, want it gone only where the rewrite created it", gone)
			}
			assertRootChangelogUntouched(t, releasable.Root)
		})
	}
}

func TestRegenerateAllValidated_InAReleasable_RebuildsTheReleasablesChangelogAlone(t *testing.T) {
	t.Parallel()

	releasable := releasableRegenRepo(t, kacPreamble+"\n## [1.0.0] - 2024-01-01\n\nstale v1\n")
	f := runner.NewFakeRunner()
	seedRebuildGit(f, batchV1Date, batchV2Date, batchV3Date)
	folderAt(f, folderEntry, batchV2Tag, batchV3Tag)
	req := freshChangelogBatchReq(threeVersions(), engine.RegenerateTargetChangelog)
	req.Releasable = releasable

	if err := engine.RegenerateAllValidated(t.Context(), batchDeps(&presentertest.RecordingPresenter{}, f), newFakePublisher(), req, true); err != nil {
		t.Fatalf("RegenerateAllValidated returned unexpected error: %v", err)
	}

	// A fresh source first checks the releasable's folder at every tag past the first.
	want := slices.Concat([]string{
		"git ls-tree -z " + batchV2Tag + " -- apps/v1",
		"git ls-tree -z " + batchV3Tag + " -- apps/v1",
	}, releasableGates, []string{"git rev-parse HEAD"})
	for _, res := range threeVersions() {
		want = append(want, "git for-each-ref --format=%(creatordate:short) refs/tags/"+res.Tag)
	}
	want = append(want, releasableChangelogWrite(releasable.Root, batchRebuildSubject)...)
	if got := stepLines(f); !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if got := readChangelogFile(t, releasable.Abs()); !strings.Contains(got, "## [2.0.0] - "+batchV3Date) {
		t.Errorf("the releasable's CHANGELOG.md =\n%s\nwant it rebuilt", got)
	}
	assertRootChangelogUntouched(t, releasable.Root)
}

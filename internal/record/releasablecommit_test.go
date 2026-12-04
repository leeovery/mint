package record_test

import (
	"testing"

	"mint/internal/git"
	"mint/internal/gitrepo"
	"mint/internal/record"
	"mint/internal/runner"
)

// A releasable's pre_tag artifacts commit covers its folder alone: the probe and the stage
// read only the folder, and the commit names the paths staged there, so a change the
// user staged in another releasable stays staged and out of it. The notes file is left out
// beside the folder.
func TestCommitDirtyTree_InAReleasable_CommitsOnlyThePathsStagedInIt(t *testing.T) {
	t.Parallel()

	const dir = "/repo/root"
	for _, tt := range []struct {
		name  string
		scope git.Scope
		spec  []string
	}{
		{
			name:  "the folder",
			scope: git.Scope{Dir: "apps/v1"},
			spec:  []string{"--", ":(top,literal)apps/v1"},
		},
		{
			name:  "the folder less the notes file",
			scope: git.Scope{Dir: "apps/v1", KeepOut: "apps/v1/NEXT_RELEASE.md"},
			spec:  []string{"--", ":(top,literal)apps/v1", ":(top,literal,exclude)apps/v1/NEXT_RELEASE.md"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.SeedSequence("git",
				runner.ScriptedCall{Result: runner.Result{Stdout: " M apps/v1/bundle.js\n"}}, // status --porcelain (dirty)
				runner.ScriptedCall{}, // add -A
				runner.ScriptedCall{Result: runner.Result{Stdout: "apps/v1/bundle.js\x00apps/v1/gone.js\x00"}}, // diff --cached --name-only
				headBefore,
				runner.ScriptedCall{}, // commit --pathspec-from-file
				headAfter,
				runner.ScriptedCall{}, // diff (the commit changed nothing)
			)

			committed, err := record.CommitDirtyTree(t.Context(), mutator(r), dir, "subject", tt.scope)
			if err != nil {
				t.Fatalf("CommitDirtyTree returned unexpected error: %v", err)
			}
			if !committed {
				t.Errorf("committed = false, want true")
			}

			assertCalls(t, r, []wantCall{
				{args: append([]string{"-C", dir, "status", "--porcelain"}, tt.spec...)},
				{args: append([]string{"-C", dir, "add", "-A"}, tt.spec...)},
				{args: append([]string{"-C", dir, "diff", "--cached", "--name-only", "-z", "--no-renames"}, tt.spec...)},
				{args: headArgs(dir)},
				{args: pathspecCommitArgs(dir, "subject"), stdin: ":(top,literal)apps/v1/bundle.js\x00:(top,literal)apps/v1/gone.js\x00"},
				{args: headArgs(dir)},
				{args: committedPathsArgs(dir, tt.scope.KeepOut.Pathspec()...)},
			})
		})
	}
}

// With nothing staged in the releasable once its changes are added, no commit is made: an
// empty pathspec list would commit the whole index, another releasable's staged changes
// with it.
func TestCommitDirtyTree_InAReleasable_NothingStagedInIt_CommitsNothing(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: "?? apps/v1/vendor/\n"}}, // status --porcelain (dirty)
		runner.ScriptedCall{}, // add -A
		runner.ScriptedCall{}, // diff --cached --name-only (nothing staged in the releasable)
	)

	committed, err := record.CommitDirtyTree(t.Context(), mutator(r), "/repo", "subject", git.Scope{Dir: "apps/v1"})
	if err != nil {
		t.Fatalf("CommitDirtyTree returned unexpected error: %v", err)
	}
	if committed {
		t.Errorf("committed = true, want false")
	}
	if got := len(r.Invocations()); got != 3 {
		t.Errorf("invocations = %d, want 3 (no commit after an empty staged list)", got)
	}
}

// A releasable's bookkeeping commit stages and commits the releasable's changelog and its
// version file, each as a path from the repo root, in the repo at the root; a folder
// holding a glob character is staged literally, matching that file alone, in a releasable
// or not.
func TestCommitBookkeeping_RecordsTheReleasablesFilesEachExactly(t *testing.T) {
	t.Parallel()

	const root = "/repo/root"
	for _, tt := range []struct {
		name        string
		dir         string
		versionFile string
		wantAdd     []string
		wantPaths   []string
	}{
		{
			name:        "a plain folder",
			dir:         "apps/v1",
			versionFile: "apps/v1/VERSION",
			wantAdd:     []string{"apps/v1/CHANGELOG.md", "apps/v1/VERSION"},
			wantPaths:   []string{"apps/v1/CHANGELOG.md", "apps/v1/VERSION"},
		},
		{
			name:        "a folder with a glob character",
			dir:         "apps/v[1]",
			versionFile: "apps/v[1]/VERSION",
			wantAdd:     []string{":(top,literal)apps/v[1]/CHANGELOG.md", ":(top,literal)apps/v[1]/VERSION"},
			wantPaths:   []string{"apps/v[1]/CHANGELOG.md", "apps/v[1]/VERSION"},
		},
		{
			// A repo released whole stages a version file named with a glob character as
			// that file alone, not every path the glob matches; a plain name stays plain.
			name:        "the whole repo, its version file holding a glob character",
			versionFile: "pkg[1].json",
			wantAdd:     []string{"CHANGELOG.md", ":(top,literal)pkg[1].json"},
			wantPaths:   []string{"CHANGELOG.md", "pkg[1].json"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.Seed("git", runner.Result{}, nil)

			releasable := gitrepo.Releasable{Root: root, Dir: tt.dir}
			if err := record.CommitBookkeeping(t.Context(), mutator(r), releasable, "🌿", "apps/v1/v0.3.5", tt.versionFile, true, true, ""); err != nil {
				t.Fatalf("CommitBookkeeping returned unexpected error: %v", err)
			}

			invs := r.Invocations()
			if len(invs) != 5 {
				t.Fatalf("invocations = %d, want 5\n got: %v", len(invs), invs)
			}
			if want := append([]string{"-C", root, "add"}, tt.wantAdd...); invs[0].Name != "git" || !equalArgs(invs[0].Args, want) {
				t.Errorf("stage = %s %q, want git %q", invs[0].Name, invs[0].Args, want)
			}
			assertPathsCommit(t, invs[2], root, "🌿 Release apps/v1/v0.3.5", tt.wantPaths...)
		})
	}
}

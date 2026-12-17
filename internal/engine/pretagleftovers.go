package engine

import (
	"context"
	"fmt"
	"strings"

	"mint/internal/git"
	"mint/internal/record"
	"mint/internal/runner"
)

// preTagLeftoversError is what a pre_tag hook left in the releasable's folder where the
// release branch takes no pushes: the artifacts commit would have committed it, but no
// commit can reach the branch, so the release fails before the tag. The files stay as
// the hook left them: mint didn't make them, as with a pre_tag hook that fails.
type preTagLeftoversError struct {
	// where is the folder the commit would have covered, as the cause names it.
	where string
	paths []string
}

func (e *preTagLeftoversError) Error() string {
	return "the pre_tag hook left changes in " + e.where +
		" that the release can't commit, as the release branch takes no pushes (push_branch = false); have the hook write only where git ignores"
}

// output is the paths the hook left, one a line, as the failure shows them.
func (e *preTagLeftoversError) output() string {
	return strings.Join(e.paths, "\n") + "\n"
}

// refusePreTagLeftovers reads, read-only, what the pre_tag artifacts commit would
// stage in scope, the repo at root, and fails with a *preTagLeftoversError where
// anything shows. It reads what `git add -A` would take: the folder's tracked changes
// and its untracked files each by name, whatever the user's status.showUntrackedFiles,
// the notes file left out; a file git ignores shows nothing. Nothing is staged or
// committed, and the index is left as it was.
func refusePreTagLeftovers(ctx context.Context, r runner.CommandRunner, root string, scope git.Scope) error {
	args := append([]string{"--no-optional-locks", "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all"}, scope.Pathspec()...)
	res, err := r.RunInDir(ctx, root, nil, "git", args...)
	if err != nil {
		return fmt.Errorf("reading what the pre_tag hook left: %w", record.NewGitError(res.Stderr, err))
	}
	entries := porcelainEntries(res.Stdout)
	if len(entries) == 0 {
		return nil
	}
	leftovers := &preTagLeftoversError{where: "the repo"}
	if scope.Dir != "" {
		leftovers.where = scope.Dir
	}
	for _, entry := range entries {
		leftovers.paths = append(leftovers.paths, entry.path)
	}
	return leftovers
}

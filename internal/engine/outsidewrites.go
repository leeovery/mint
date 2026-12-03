package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"mint/internal/git"
	"mint/internal/presenter"
	"mint/internal/record"
	"mint/internal/runner"
)

// outsideWatch is the repo outside a part's folder as it stood before the part's
// pre_tag hook ran: what the hook writes there is no part of the release, so mint
// neither commits nor unwinds it, and says so once the hook is done.
type outsideWatch struct {
	r      runner.CommandRunner
	root   string
	scope  git.Scope
	before map[string]string
}

// watchOutside reads the status of the repo at root outside scope's folder, ahead of
// the pre_tag hook. A repo released whole has no outside: it reads nothing and returns
// nil, which warns of nothing.
func watchOutside(ctx context.Context, r runner.CommandRunner, root string, scope git.Scope) (*outsideWatch, error) {
	if scope.Dir == "" {
		return nil, nil
	}
	before, err := outsideStatus(ctx, r, root, scope)
	if err != nil {
		return nil, err
	}
	return &outsideWatch{r: r, root: root, scope: scope, before: before}, nil
}

// warnChanged reads the status outside the folder again and, where any file's entry
// is new, changed or gone since the watch began, warns once through p naming each
// such file, on the pre_tag stage still running. A failed read is its error.
func (w *outsideWatch) warnChanged(ctx context.Context, p presenter.Presenter) error {
	if w == nil {
		return nil
	}
	after, err := outsideStatus(ctx, w.r, w.root, w.scope)
	if err != nil {
		return err
	}
	changed := changedEntries(w.before, after)
	if len(changed) == 0 {
		return nil
	}
	p.Warn(presenter.Warning{
		Label:   stagePreTag,
		Message: "the pre_tag hook changed files outside " + w.scope.Dir + "; mint left them as they are: " + strings.Join(changed, ", "),
	})
	return nil
}

// outsideStatus is each entry of the status of the repo at root outside scope's
// folder, the notes file left out too: its two status letters, by path. It reads
// untracked files as the clean-tree check does, under the user's
// status.showUntrackedFiles, and takes no optional lock. A failed read carries git's
// stderr.
func outsideStatus(ctx context.Context, r runner.CommandRunner, root string, scope git.Scope) (map[string]string, error) {
	args := append([]string{"-C", root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames"}, scope.Outside()...)
	res, err := r.Run(ctx, "git", args...)
	if err != nil {
		return nil, fmt.Errorf("reading the status outside %s: %w", scope.Dir, record.NewGitError(res.Stderr, err))
	}
	status := map[string]string{}
	for _, entry := range porcelainEntries(res.Stdout) {
		status[entry.path] = entry.xy
	}
	return status, nil
}

// changedEntries are the paths whose entry differs from before to after, sorted: new,
// changed or gone. A file changed again under the same status letters reads the same,
// as a status shows no content.
func changedEntries(before, after map[string]string) []string {
	var changed []string
	for path, xy := range after {
		if before[path] != xy {
			changed = append(changed, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return changed
}

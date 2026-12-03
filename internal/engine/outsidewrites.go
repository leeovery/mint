package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"mint/internal/git"
	"mint/internal/presenter"
	"mint/internal/record"
	"mint/internal/runner"
)

// outsideWatch is the repo outside a releasable's folder as it stood before the
// releasable's pre_tag hook ran: what changes there is no part of the release, so mint
// neither commits nor unwinds it, and says so once the hook is done. The watch only
// warns, so a read that fails leaves it blind, never failing the stage. It can't tell the
// hook's writes from the user's own made while it ran.
//
// It is best effort, with two blind spots accepted: an edit inside an untracked nested
// repo or a submodule changes neither the status letters nor, as a rule, the folder's
// own size or time, so goes unnamed; and a hook that only touches a file already
// changed, its content left as it was, names it all the same.
type outsideWatch struct {
	r     runner.CommandRunner
	root  string
	scope git.Scope
	// before is each entry outside the folder by path; unread is why it couldn't be
	// read, which leaves the watch blind.
	before map[string]entryState
	unread error
}

// entryState is what an entry outside the folder looks like: its two status letters,
// and the file's size and modification time on disk, or why it has neither, so a write
// that leaves the letters as they were still shows.
type entryState struct {
	xy    string
	size  int64
	mtime int64
	disk  diskState
}

// diskState is what Lstat found at an entry's path.
type diskState int

const (
	onDisk diskState = iota
	// missing is a path with nothing at it, a folder on the way that is now a file
	// included.
	missing
	// unstattable is a path Lstat failed on otherwise; the letters alone tell of it.
	unstattable
)

// watchOutside reads the repo at root outside scope's folder, ahead of the pre_tag
// hook. A repo released whole has no outside: it reads nothing and returns nil, which
// warns of nothing.
func watchOutside(ctx context.Context, r runner.CommandRunner, root string, scope git.Scope) *outsideWatch {
	if scope.Dir == "" {
		return nil
	}
	w := &outsideWatch{r: r, root: root, scope: scope}
	w.before, w.unread = w.read(ctx)
	return w
}

// report reads the outside again and warns once through p, on the pre_tag stage,
// naming each file whose entry is new, changed or gone since the watch began. It reads
// past a cancel, as an interrupted hook may have written before it stopped. A watch
// that couldn't read, then or now, warns that it couldn't check, unless the hook
// failed, whose failure is the stage's news.
func (w *outsideWatch) report(ctx context.Context, p presenter.Presenter, hookFailed bool) {
	if w == nil {
		return
	}
	err := w.unread
	var after map[string]entryState
	if err == nil {
		after, err = w.read(context.WithoutCancel(ctx))
	}
	if err != nil {
		if !hookFailed {
			p.Warn(presenter.Warning{Label: stagePreTag, Message: "couldn't check for changes outside " + w.scope.Dir, Output: gitOutput(err)})
		}
		return
	}
	if changed := changedEntries(w.before, after); len(changed) > 0 {
		p.Warn(presenter.Warning{
			Label:   stagePreTag,
			Message: "files outside " + w.scope.Dir + " changed while the pre_tag hook ran; mint left them as they are: " + strings.Join(changed, ", "),
		})
	}
}

// read is each entry outside the folder, the notes file left out too, by path. It
// lists every untracked file, not the folders git would sum them up in, so a file
// added beside another shows; and takes no optional lock. A failed read carries git's
// stderr.
func (w *outsideWatch) read(ctx context.Context) (map[string]entryState, error) {
	args := append([]string{"-C", w.root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all"}, w.scope.Outside()...)
	res, err := w.r.Run(ctx, "git", args...)
	if err != nil {
		return nil, fmt.Errorf("reading the status outside %s: %w", w.scope.Dir, record.NewGitError(res.Stderr, err))
	}
	entries := map[string]entryState{}
	for _, entry := range porcelainEntries(res.Stdout) {
		entries[entry.path] = w.stat(entry)
	}
	return entries, nil
}

// stat is entry's state: its letters and what Lstat finds of its path from the root. A
// path it can't stat keeps its letters, so no one path blinds the watch.
func (w *outsideWatch) stat(entry porcelainEntry) entryState {
	info, err := os.Lstat(filepath.Join(w.root, filepath.FromSlash(entry.path)))
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return entryState{xy: entry.xy, disk: missing}
	case err != nil:
		return entryState{xy: entry.xy, disk: unstattable}
	}
	return entryState{xy: entry.xy, size: info.Size(), mtime: info.ModTime().UnixNano(), disk: onDisk}
}

// changedEntries are the paths whose state differs from before to after, sorted: new,
// changed or gone.
func changedEntries(before, after map[string]entryState) []string {
	var changed []string
	for path, state := range after {
		if was, ok := before[path]; !ok || was != state {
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

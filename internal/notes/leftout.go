package notes

import (
	"context"
	"fmt"
	pathpkg "path"
	"strings"

	"mint/internal/git"
)

// LeftOut is LeftOutOfRange over the forward path's range, lastTag..HEAD.
func (a *Assembler) LeftOut(ctx context.Context, lastTag string) ([]string, error) {
	return a.LeftOutOfRange(ctx, forwardRange(lastTag))
}

// LeftOutOfRange is each path changed over diffRange inside the releasable that the
// diff_exclude tier leaves out of the notes, the configured globs and the Exclude
// answers both, named as the exclusion check names paths: relative to the releasable's
// folder, in git's order. A path the built-in always-excludes leave out, or the
// configured version file in either mode, is bookkeeping, never listed, whatever glob also
// matches it: an embedded-mode version file is source the notes read, but its one change
// a range can hold that the glob covers is the version write. With no globs it reads
// nothing.
//
// It is for display alone. Its one read is a name-only diff of the releasable's folder,
// renames read as the paths they leave and add, and each path is matched to the
// exclusions here as git matches them (excludedBy), so the read's argv never grows with
// the paths it finds.
func (a *Assembler) LeftOutOfRange(ctx context.Context, diffRange string) ([]string, error) {
	if len(a.exclude.Globs) == 0 {
		return nil, nil
	}
	res, err := a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", "diff", "--name-only", "--no-renames", "--no-color", "-z", diffRange, "--", a.folderPathspec())
	if err != nil {
		return nil, fmt.Errorf("listing the paths the notes leave out over %s: %w", diffRange, err)
	}
	globbed := excludedBy(a.releasable, a.globExcludes())
	builtin := excludedBy(a.releasable, builtinExcludePathspecs)
	var paths []string
	for _, path := range strings.Split(res.Stdout, "\x00") {
		if path == "" || !a.releasable.Contains(path) || !globbed(path) || builtin(path) || a.isVersionFile(path) {
			continue
		}
		paths = append(paths, releasableRelative(a.releasable, path))
	}
	return paths, nil
}

// isVersionFile reports whether path, a repo path, is the configured version file, named
// relative to the releasable's folder and matched literally, as its glob characters name
// only themselves.
func (a *Assembler) isVersionFile(path string) bool {
	if a.exclude.VersionFile == "" {
		return false
	}
	rel, _ := a.releasable.Within(path)
	return rel == pathpkg.Clean(a.exclude.VersionFile)
}

// folderPathspec is the releasable's folder as the pathspec its reads open with: `.` for a
// repo released whole, git reading it at the root, and the folder, root-anchored and
// literal, for a releasable below it.
func (a *Assembler) folderPathspec() string {
	if a.releasable.IsRoot() {
		return "."
	}
	return git.LiteralPathspec(a.releasable.Dir)
}

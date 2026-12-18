package notes

import (
	"context"
	"fmt"
	pathpkg "path"
	"strings"

	"mint/internal/git"
)

// LeftOut is each path changed over the forward path's range, lastTag..HEAD, inside the
// releasable that the diff_exclude tier leaves out of the notes (leftOut). Mint has not
// written the version yet, so a change to an embedded-mode version file there is the
// person's, listed where a glob covers it; a plain-mode one is a built-in exclusion,
// never listed.
func (a *Assembler) LeftOut(ctx context.Context, lastTag string) ([]string, error) {
	return a.leftOut(ctx, forwardRange(lastTag), false)
}

// LeftOutOfRelease is LeftOut over diffRange, a range up to the tag a release cut, as
// regenerate reads one. The range holds mint's version write, so the version file is
// never listed, in either mode.
func (a *Assembler) LeftOutOfRelease(ctx context.Context, diffRange string) ([]string, error) {
	return a.leftOut(ctx, diffRange, true)
}

// leftOut is each path changed over diffRange inside the releasable that the diff_exclude
// tier leaves out of the notes, the configured globs and the Exclude answers both, named
// as the exclusion check names paths: relative to the releasable's folder, in git's
// order. A path the built-in always-excludes or a plain-mode version file leave out is
// bookkeeping, never listed, whatever glob also matches it, and so, where versionWritten
// says the range holds mint's version write, is the version file in either mode. With no
// globs it reads nothing.
//
// It is for display alone. Its one read is a name-only diff of the releasable's folder,
// renames read as the paths they leave and add, and each path is matched to the
// exclusions here as git matches them (excludedBy), so the read's argv never grows with
// the paths it finds.
func (a *Assembler) leftOut(ctx context.Context, diffRange string, versionWritten bool) ([]string, error) {
	if len(a.exclude.Globs) == 0 {
		return nil, nil
	}
	res, err := a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", "diff", "--name-only", "--no-renames", "--no-color", "-z", diffRange, "--", a.folderPathspec())
	if err != nil {
		return nil, fmt.Errorf("listing the paths the notes leave out over %s: %w", diffRange, err)
	}
	globbed := excludedBy(a.releasable, a.globExcludes())
	builtin := excludedBy(a.releasable, builtinExcludePathspecs)
	skipVersionFile := versionWritten || a.exclude.VersionPattern == ""
	var paths []string
	for _, path := range strings.Split(res.Stdout, "\x00") {
		if path == "" || !a.releasable.Contains(path) || !globbed(path) || builtin(path) || skipVersionFile && a.isVersionFile(path) {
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

package gitrepo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"mint/internal/config"
	"mint/internal/fsutil"
	"mint/internal/runner"
)

// Part is the folder a release reads and writes: the nearest folder holding a .mint.toml
// at or above where mint starts, or the repo root where none below it does. Root is the
// repo root as git reports it; Dir is the part's folder relative to it: clean,
// slash-separated, with no trailing slash, "" for the root itself.
type Part struct {
	Root string
	Dir  string
}

// IsRoot reports whether the part is the whole repo.
func (p Part) IsRoot() bool {
	return p.Dir == ""
}

// Abs is the part's folder as an absolute path: Root itself, byte for byte, for the
// root, so whatever is keyed by a repo released whole stays keyed as it was.
func (p Part) Abs() string {
	if p.IsRoot() {
		return p.Root
	}
	return filepath.Join(p.Root, filepath.FromSlash(p.Dir))
}

// Scope is the name mint's per-user caches (the notes cache and its preview, chunk
// notes, the stage times) file the part under, so no two parts and no two repos share
// one. For the root it is fsutil.RepoScope(Root), byte for byte, the name a repo
// released whole has always had. For a part it opens with "@", which no root's name
// can, a root being absolute, then the root's name, then "@" and Dir query-escaped,
// which holds no "@": so a part never shares a name with a repo (the part pipeline of
// /code/app none with the repo /code/app-pipeline), nor with another part (apps/v1
// none with apps-v1). A part's name longer than maxScope is cut to fit (boundedScope).
func (p Part) Scope() string {
	if p.IsRoot() {
		return fsutil.RepoScope(p.Root)
	}
	scope := "@" + fsutil.RepoScope(p.Root) + "@" + url.QueryEscape(p.Dir)
	if len(scope) <= maxScope {
		return scope
	}
	return boundedScope(scope)
}

// maxScope is the longest a part's Scope runs, in bytes: it is one path component, and
// most file systems allow 255, room left for what a store adds to it (".json").
// scopeHashLen is how many hex digits of its hash a cut one ends with.
const (
	maxScope     = 200
	scopeHashLen = 16
)

// boundedScope is scope, too long, cut to maxScope: as much of it as fits, cut where a
// character starts, then "#" and its hash. Escaping leaves no "#" after a name's last
// "@", where a cut one always has it, so a cut name never shares a whole one's; and the
// hash, of all of scope, tells cut ones apart however long their common start.
func boundedScope(scope string) string {
	sum := sha256.Sum256([]byte(scope))
	cut := maxScope - 1 - scopeHashLen
	for !utf8.RuneStart(scope[cut]) {
		cut--
	}
	return scope[:cut] + "#" + hex.EncodeToString(sum[:])[:scopeHashLen]
}

// RepoPath is rel, a slash path relative to the part's folder, as a path relative to the
// repo root. At the root it is rel unchanged.
func (p Part) RepoPath(rel string) string {
	if p.IsRoot() {
		return rel
	}
	return path.Join(p.Dir, rel)
}

// Contains reports whether repoPath, a slash path relative to the repo root, is the
// part's folder or lies inside it.
func (p Part) Contains(repoPath string) bool {
	return p.IsRoot() || repoPath == p.Dir || strings.HasPrefix(repoPath, p.Dir+"/")
}

// PartPath is repoPath made relative to the part's folder, "" for the folder itself. It
// reports false for a path outside the part.
func (p Part) PartPath(repoPath string) (string, bool) {
	if !p.Contains(repoPath) {
		return "", false
	}
	if p.IsRoot() {
		return repoPath, true
	}
	return strings.TrimPrefix(strings.TrimPrefix(repoPath, p.Dir), "/"), true
}

// partsPathspec lists every tracked .mint.toml in the repo, the root's own included.
const partsPathspec = ":(top,glob)**/.mint.toml"

// StartNotDirectoryError is a start folder that does not exist or is not a directory.
type StartNotDirectoryError struct {
	Start string
}

func (e StartNotDirectoryError) Error() string {
	return fmt.Sprintf("%s is not a directory", e.Start)
}

// OtherRepoError is a start folder in a repo other than the one mint runs in, whose
// later reads would land on the wrong repo. Root is the start's repo.
type OtherRepoError struct {
	Start string
	Root  string
}

func (e OtherRepoError) Error() string {
	return fmt.Sprintf("--part %s is in another repo (%s): run mint from inside it", e.Start, e.Root)
}

// StartOutsideRepoError is a start folder git finds no repository at or above.
type StartOutsideRepoError struct {
	Start string
}

func (e StartOutsideRepoError) Error() string {
	return fmt.Sprintf("--part %s is not inside a git repository", e.Start)
}

func (e StartOutsideRepoError) Unwrap() error { return ErrNotARepository }

// RootWithPartsError is a release started at the root of a repo that releases in parts.
// Parts holds the parts' folders, sorted.
type RootWithPartsError struct {
	Parts []string
}

func (e RootWithPartsError) Error() string {
	return fmt.Sprintf(
		"this repo releases in parts (%s): run mint in one of them, or pass --part",
		strings.Join(e.Parts, ", "),
	)
}

// NoPartError is a start folder below the root of a repo that releases in parts that
// holds no .mint.toml, nor does any folder above it short of the root, so it names no
// part. Parts holds the parts' folders, sorted.
type NoPartError struct {
	Start string
	Parts []string
}

func (e NoPartError) Error() string {
	return fmt.Sprintf(
		"--part %s holds no .mint.toml: this repo releases in parts (%s), so pass one of them",
		e.Start, strings.Join(e.Parts, ", "),
	)
}

// NestedPartError is a part inside another part, either of them the one being released.
type NestedPartError struct {
	Outer string
	Inner string
}

func (e NestedPartError) Error() string {
	return fmt.Sprintf("part %s sits inside part %s: a part can't hold another part", e.Inner, e.Outer)
}

// DuplicateTagPrefixError is a part whose tag prefix another part shares, so their tags
// would read as one release history.
type DuplicateTagPrefixError struct {
	Part   string
	Other  string
	Prefix string
}

func (e DuplicateTagPrefixError) Error() string {
	return fmt.Sprintf(
		"parts %s and %s share the tag prefix %q: give one its own [release].tag_prefix",
		e.Part, e.Other, e.Prefix,
	)
}

// ResolvePart locates the part a release runs on, which CheckPart then checks can
// release. start is where to begin looking: "" for the working directory, or a folder
// relative to it or absolute, which must lie in the working directory's repo. One git
// read gives the repo root and the start folder's prefix within it, so a symlinked or
// case-differing start can't mislead it; from that prefix it walks up on disk to the
// nearest folder holding a .mint.toml below the root, and with none found the part is
// the root. A start below the root whose walk finds none is refused in a repo with
// parts, which never releases its root: the folder the person named is no part, which
// the root's own refusal wouldn't say. Only that walk lists the repo's parts here.
func ResolvePart(ctx context.Context, r runner.CommandRunner, start string) (Part, error) {
	if err := checkStart(start); err != nil {
		return Part{}, err
	}
	root, prefix, err := locate(ctx, r, start)
	if err != nil {
		return Part{}, err
	}
	if err := checkSameRepo(ctx, r, start, root); err != nil {
		return Part{}, err
	}
	dir := nearestConfig(root, prefix)
	if start != "" && prefix != "" && dir == "" {
		if err := refuseNoPart(ctx, r, start, root); err != nil {
			return Part{}, err
		}
	}
	return Part{Root: root, Dir: dir}, nil
}

// refuseNoPart refuses start, a folder below root that names no part, where the repo
// has parts.
func refuseNoPart(ctx context.Context, r runner.CommandRunner, start, root string) error {
	parts, err := listParts(ctx, r, root)
	if err != nil {
		return err
	}
	if len(parts) > 0 {
		return NoPartError{Start: start, Parts: parts}
	}
	return nil
}

// ResolveFolder is the folder mint runs in as a part of its repo, whether or not it
// holds a .mint.toml: where mint init sets a part up. It reads the root and prefix as
// ResolvePart does, with no walk up.
func ResolveFolder(ctx context.Context, r runner.CommandRunner) (Part, error) {
	root, prefix, err := locate(ctx, r, "")
	if err != nil {
		return Part{}, err
	}
	return Part{Root: root, Dir: prefix}, nil
}

// CheckPart refuses part, as ResolvePart located it, where it can't release. The repo's
// parts are the folders of its tracked .mint.toml files below the root, which one git
// read lists. Where it has any, the root never releases. A part below the root is
// refused where a tracked part sits inside it, or where a tracked part or any
// .mint.toml on disk sits above it short of the root; and where another tracked part
// shares its tag prefix: the one thing parts share is the tag namespace, so that is the
// one read of another part's file.
func CheckPart(ctx context.Context, r runner.CommandRunner, part Part) error {
	parts, err := ListParts(ctx, r, part.Root)
	if err != nil {
		return err
	}
	return parts.Check(part)
}

// Parts is a repo's parts as one git read lists them: the folders of its tracked
// .mint.toml files below the root.
type Parts struct {
	root string
	dirs []string
}

// ListParts lists the parts of the repo at root.
func ListParts(ctx context.Context, r runner.CommandRunner, root string) (Parts, error) {
	dirs, err := listParts(ctx, r, root)
	if err != nil {
		return Parts{}, err
	}
	return Parts{root: root, dirs: dirs}, nil
}

// None reports that the repo has no parts: it is released whole.
func (ps Parts) None() bool {
	return len(ps.dirs) == 0
}

// Check refuses part where it can't release among ps, as CheckPart does. Its own tag
// prefix is its .mint.toml's, or, where its folder holds none yet, its folder's default.
func (ps Parts) Check(part Part) error {
	return ps.check(part, ownTagPrefix)
}

// CheckFresh is Check for a folder about to be given the template .mint.toml, which
// sets no tag prefix: its own is its folder's default, whatever its current file says.
func (ps Parts) CheckFresh(part Part) error {
	return ps.check(part, func(_, dir string) (string, bool) { return config.DefaultTagPrefix(dir), true })
}

func (ps Parts) check(part Part, prefixOf tagPrefixOf) error {
	if part.IsRoot() {
		if !ps.None() {
			return RootWithPartsError{Parts: ps.dirs}
		}
		return nil
	}
	if err := checkNesting(ps.root, part.Dir, ps.dirs); err != nil {
		return err
	}
	return checkTagPrefix(ps.root, part.Dir, ps.dirs, prefixOf)
}

// tagPrefixOf reads the tag prefix of the part in dir below root, reporting false where
// it can't be read.
type tagPrefixOf func(root, dir string) (string, bool)

// ownTagPrefix is the tag prefix of the part being checked: its .mint.toml's, or its
// folder's default where the folder holds none yet, as before mint init writes one.
func ownTagPrefix(root, dir string) (string, bool) {
	if !hasConfig(root, dir) {
		return config.DefaultTagPrefix(dir), true
	}
	return config.PartTagPrefix(root, dir)
}

// checkStart refuses a start that is not an existing directory before git runs, so the
// message names the folder rather than relaying git's.
func checkStart(start string) error {
	if start == "" {
		return nil
	}
	info, err := os.Stat(start)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return StartNotDirectoryError{Start: start}
	case err != nil:
		return fmt.Errorf("reading %s: %w", start, err)
	case !info.IsDir():
		return StartNotDirectoryError{Start: start}
	}
	return nil
}

// checkSameRepo refuses a start in a repo other than the working directory's, which every
// read and write after this one runs in. With no start, or a start of ".", the working
// directory itself, as a shim run from its own folder passes, the two are one and git is
// not asked again.
func checkSameRepo(ctx context.Context, r runner.CommandRunner, start, root string) error {
	if start == "" || start == "." {
		return nil
	}
	callerRoot, err := ResolveRoot(ctx, r)
	if err != nil {
		return err
	}
	if callerRoot != root {
		return OtherRepoError{Start: start, Root: root}
	}
	return nil
}

// locate reads the repo root and start's prefix within it, a slash path with no trailing
// slash, "" at the root. A start git ran in and refused lies in no repository.
func locate(ctx context.Context, r runner.CommandRunner, start string) (string, string, error) {
	args := []string{"rev-parse", "--show-toplevel", "--show-prefix"}
	if start != "" {
		args = append([]string{"-C", start}, args...)
	}
	res, err := r.Run(ctx, "git", args...)
	if err != nil {
		if start != "" && res.ExitCode > 0 && !errors.Is(err, context.Canceled) {
			return "", "", StartOutsideRepoError{Start: start}
		}
		return "", "", fmt.Errorf("%w: %w", ErrNotARepository, err)
	}
	root, prefix, _ := strings.Cut(strings.TrimSuffix(res.Stdout, "\n"), "\n")
	return root, strings.TrimSuffix(prefix, "/"), nil
}

// nearestConfig walks up from dir to the nearest folder below the root holding a
// .mint.toml, and is "" where none does. The root's own file is never looked at: with no
// part below it, the root is the part whether it holds one or not.
func nearestConfig(root, dir string) string {
	for ; dir != ""; dir = parentDir(dir) {
		if hasConfig(root, dir) {
			return dir
		}
	}
	return ""
}

func hasConfig(root, dir string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), config.FileName))
	return err == nil && !info.IsDir()
}

// parentDir is dir's parent folder, "" at the top.
func parentDir(dir string) string {
	if parent := path.Dir(dir); parent != "." {
		return parent
	}
	return ""
}

// listParts is the folders of the repo's tracked .mint.toml files, the root's own left
// out, sorted and each once: mid-merge, git lists an unmerged path once per stage.
func listParts(ctx context.Context, r runner.CommandRunner, root string) ([]string, error) {
	res, err := r.Run(ctx, "git", "-C", root, "ls-files", "-z", "--", partsPathspec)
	if err != nil {
		return nil, fmt.Errorf("listing the repo's parts: %w", err)
	}
	var parts []string
	for _, file := range strings.Split(res.Stdout, "\x00") {
		if dir := parentDir(file); dir != "" {
			parts = append(parts, dir)
		}
	}
	slices.Sort(parts)
	return slices.Compact(parts), nil
}

// checkNesting refuses a part with a part above it, tracked or on disk, or a tracked
// part below it. The root's own .mint.toml is never a part above: in a repo with parts
// it is the file mint commit reads.
func checkNesting(root, dir string, parts []string) error {
	part := Part{Dir: dir}
	for _, other := range parts {
		if other == dir {
			continue
		}
		switch {
		case (Part{Dir: other}).Contains(dir):
			return NestedPartError{Outer: other, Inner: dir}
		case part.Contains(other):
			return NestedPartError{Outer: dir, Inner: other}
		}
	}
	if above := nearestConfig(root, parentDir(dir)); above != "" {
		return NestedPartError{Outer: above, Inner: dir}
	}
	return nil
}

// checkTagPrefix refuses a part whose tag prefix, as prefixOf reads it, another part
// shares. Tags match on an anchored prefix, so only identical prefixes collide; a file
// that can't be read for its prefix is skipped, its own release being the one to fail
// on it.
func checkTagPrefix(root, dir string, parts []string, prefixOf tagPrefixOf) error {
	prefix, ok := prefixOf(root, dir)
	if !ok {
		return nil
	}
	for _, other := range parts {
		if other == dir {
			continue
		}
		if theirs, ok := config.PartTagPrefix(root, other); ok && theirs == prefix {
			return DuplicateTagPrefixError{Part: dir, Other: other, Prefix: prefix}
		}
	}
	return nil
}

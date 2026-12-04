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

// Releasable is the folder a release reads and writes: the nearest folder holding a
// .mint.toml at or above where mint starts, or the repo root where none below it does.
// Root is the repo root as git reports it; Dir is the releasable's folder relative to it:
// clean, slash-separated, with no trailing slash, "" for the root itself.
type Releasable struct {
	Root string
	Dir  string
}

// IsRoot reports whether the releasable is the whole repo.
func (r Releasable) IsRoot() bool {
	return r.Dir == ""
}

// Abs is the releasable's folder as an absolute path: Root itself, byte for byte, for the
// root, so whatever is keyed by a repo released whole stays keyed as it was.
func (r Releasable) Abs() string {
	if r.IsRoot() {
		return r.Root
	}
	return filepath.Join(r.Root, filepath.FromSlash(r.Dir))
}

// Scope is the name mint's per-user caches (the notes cache and its preview, chunk
// notes, the stage times) file the releasable under, so no two releasables and no two
// repos share one. For the root it is fsutil.RepoScope(Root), byte for byte, the name a
// repo released whole has always had. For a releasable it opens with "@", which no root's
// name can, a root being absolute, then the root's name, then "@" and Dir query-escaped,
// which holds no "@": so a releasable never shares a name with a repo (the releasable
// pipeline of /code/app none with the repo /code/app-pipeline), nor with another
// releasable (apps/v1 none with apps-v1). A releasable's name longer than maxScope is cut
// to fit (boundedScope).
func (r Releasable) Scope() string {
	if r.IsRoot() {
		return fsutil.RepoScope(r.Root)
	}
	scope := "@" + fsutil.RepoScope(r.Root) + "@" + url.QueryEscape(r.Dir)
	if len(scope) <= maxScope {
		return scope
	}
	return boundedScope(scope)
}

// maxScope is the longest a releasable's Scope runs, in bytes: it is one path component,
// and most file systems allow 255, room left for what a store adds to it (".json").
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

// RepoPath is rel, a slash path relative to the releasable's folder, as a path relative
// to the repo root. At the root it is rel unchanged.
func (r Releasable) RepoPath(rel string) string {
	if r.IsRoot() {
		return rel
	}
	return path.Join(r.Dir, rel)
}

// Contains reports whether repoPath, a slash path relative to the repo root, is the
// releasable's folder or lies inside it.
func (r Releasable) Contains(repoPath string) bool {
	return r.IsRoot() || repoPath == r.Dir || strings.HasPrefix(repoPath, r.Dir+"/")
}

// Within is repoPath made relative to the releasable's folder, "" for the folder itself. It
// reports false for a path outside the releasable.
func (r Releasable) Within(repoPath string) (string, bool) {
	if !r.Contains(repoPath) {
		return "", false
	}
	if r.IsRoot() {
		return repoPath, true
	}
	return strings.TrimPrefix(strings.TrimPrefix(repoPath, r.Dir), "/"), true
}

// releasablesPathspec lists every tracked .mint.toml in the repo, the root's own included.
const releasablesPathspec = ":(top,glob)**/.mint.toml"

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
	return fmt.Sprintf("--releasable %s is in another repo (%s): run mint from inside it", e.Start, e.Root)
}

// StartOutsideRepoError is a start folder git finds no repository at or above.
type StartOutsideRepoError struct {
	Start string
}

func (e StartOutsideRepoError) Error() string {
	return fmt.Sprintf("--releasable %s is not inside a git repository", e.Start)
}

func (e StartOutsideRepoError) Unwrap() error { return ErrNotARepository }

// StartRefusedError is a start folder git refused to read for any reason but its lying
// in no repository, such as dubious ownership or a permission denied. Stderr is what git
// wrote, verbatim, for the failure's output beneath the line naming the folder.
type StartRefusedError struct {
	Start  string
	Stderr string
	err    error
}

func (e *StartRefusedError) Error() string {
	return "git refused to read --releasable " + e.Start
}

// Unwrap exposes the runner error so errors.Is matches it.
func (e *StartRefusedError) Unwrap() error { return e.err }

// RootWithReleasablesError is a release started at the root of a repo with releasables.
// Releasables holds the releasables' folders, sorted.
type RootWithReleasablesError struct {
	Releasables []string
}

func (e RootWithReleasablesError) Error() string {
	return fmt.Sprintf(
		"the repo root doesn't release on its own here: its releasables are %s; run mint in one of them, or pass --releasable",
		strings.Join(e.Releasables, ", "),
	)
}

// NotReleasableError is a start folder below the root of a repo with releasables that
// holds no .mint.toml, nor does any folder above it short of the root, so it names no
// releasable. Releasables holds the releasables' folders, sorted.
type NotReleasableError struct {
	Start       string
	Releasables []string
}

func (e NotReleasableError) Error() string {
	return fmt.Sprintf(
		"--releasable %s holds no .mint.toml: this repo's releasables are %s, so pass one of them",
		e.Start, strings.Join(e.Releasables, ", "),
	)
}

// NestedReleasableError is a releasable inside another releasable, either of them the one
// being released.
type NestedReleasableError struct {
	Outer string
	Inner string
}

func (e NestedReleasableError) Error() string {
	return fmt.Sprintf("releasable %s sits inside releasable %s: a releasable can't hold another", e.Inner, e.Outer)
}

// DuplicateTagPrefixError is a releasable whose tag prefix another releasable shares, so
// their tags would read as one release history.
type DuplicateTagPrefixError struct {
	Releasable string
	Other      string
	Prefix     string
}

func (e DuplicateTagPrefixError) Error() string {
	return fmt.Sprintf(
		"releasables %s and %s share the tag prefix %q: give one its own [release].tag_prefix",
		e.Releasable, e.Other, e.Prefix,
	)
}

// ResolveReleasable locates the releasable a release runs on, which CheckReleasable then
// checks can release. start is where to begin looking: "" for the working directory, or a
// folder relative to it or absolute, which must lie in the working directory's repo. One
// git read gives the repo root and the start folder's prefix within it, so a symlinked or
// case-differing start can't mislead it; from that prefix it walks up on disk to the
// nearest folder holding a .mint.toml below the root, and with none found the releasable is
// the root. A start below the root whose walk finds none is refused in a repo with
// releasables, which never releases its root: the folder the person named is no
// releasable, which the root's own refusal wouldn't say. Only that walk lists the repo's
// releasables here.
func ResolveReleasable(ctx context.Context, r runner.CommandRunner, start string) (Releasable, error) {
	if err := checkStart(start); err != nil {
		return Releasable{}, err
	}
	root, prefix, err := locate(ctx, r, start)
	if err != nil {
		return Releasable{}, err
	}
	if err := checkSameRepo(ctx, r, start, root); err != nil {
		return Releasable{}, err
	}
	dir := nearestConfig(root, prefix)
	if start != "" && prefix != "" && dir == "" {
		if err := refuseNoReleasable(ctx, r, start, root); err != nil {
			return Releasable{}, err
		}
	}
	return Releasable{Root: root, Dir: dir}, nil
}

// refuseNoReleasable refuses start, a folder below root that names no releasable, where
// the repo has releasables.
func refuseNoReleasable(ctx context.Context, r runner.CommandRunner, start, root string) error {
	releasables, err := listReleasables(ctx, r, root)
	if err != nil {
		return err
	}
	if len(releasables) > 0 {
		return NotReleasableError{Start: start, Releasables: releasables}
	}
	return nil
}

// ResolveFolder is the folder mint runs in as a releasable of its repo, whether or not it
// holds a .mint.toml: where mint init sets a releasable up. It reads the root and prefix as
// ResolveReleasable does, with no walk up.
func ResolveFolder(ctx context.Context, r runner.CommandRunner) (Releasable, error) {
	root, prefix, err := locate(ctx, r, "")
	if err != nil {
		return Releasable{}, err
	}
	return Releasable{Root: root, Dir: prefix}, nil
}

// CheckReleasable refuses releasable, as ResolveReleasable located it, where it can't
// release. The repo's releasables are the folders of its tracked .mint.toml files below
// the root, which one git read lists. Where it has any, the root never releases. A
// releasable below the root is refused where a tracked releasable sits inside it, or
// where a tracked releasable or any .mint.toml on disk sits above it short of the root;
// and where another tracked releasable shares its tag prefix: the one thing releasables
// share is the tag namespace, so that is the one read of another releasable's file.
func CheckReleasable(ctx context.Context, r runner.CommandRunner, releasable Releasable) error {
	releasables, err := ListReleasables(ctx, r, releasable.Root)
	if err != nil {
		return err
	}
	return releasables.Check(releasable)
}

// Releasables is a repo's releasables as one git read lists them: the folders of its
// tracked .mint.toml files below the root.
type Releasables struct {
	root string
	dirs []string
}

// ListReleasables lists the releasables of the repo at root.
func ListReleasables(ctx context.Context, r runner.CommandRunner, root string) (Releasables, error) {
	dirs, err := listReleasables(ctx, r, root)
	if err != nil {
		return Releasables{}, err
	}
	return Releasables{root: root, dirs: dirs}, nil
}

// None reports that the repo has no releasables: it is released whole.
func (rs Releasables) None() bool {
	return len(rs.dirs) == 0
}

// Check refuses releasable where it can't release among ps, as CheckReleasable does. Its
// own tag prefix is its .mint.toml's, or, where its folder holds none yet, its folder's
// default.
func (rs Releasables) Check(releasable Releasable) error {
	return rs.check(releasable, ownTagPrefix)
}

// CheckFresh is Check for a folder about to be given the template .mint.toml, which
// sets no tag prefix: its own is its folder's default, whatever its current file says.
func (rs Releasables) CheckFresh(releasable Releasable) error {
	return rs.check(releasable, func(_, dir string) (string, bool) { return config.DefaultTagPrefix(dir), true })
}

func (rs Releasables) check(releasable Releasable, prefixOf tagPrefixOf) error {
	if releasable.IsRoot() {
		if !rs.None() {
			return RootWithReleasablesError{Releasables: rs.dirs}
		}
		return nil
	}
	if err := checkNesting(rs.root, releasable.Dir, rs.dirs); err != nil {
		return err
	}
	return checkTagPrefix(rs.root, releasable.Dir, rs.dirs, prefixOf)
}

// tagPrefixOf reads the tag prefix of the releasable in dir below root, reporting false
// where it can't be read.
type tagPrefixOf func(root, dir string) (string, bool)

// ownTagPrefix is the tag prefix of the releasable being checked: its .mint.toml's, or its
// folder's default where the folder holds none yet, as before mint init writes one.
func ownTagPrefix(root, dir string) (string, bool) {
	if !hasConfig(root, dir) {
		return config.DefaultTagPrefix(dir), true
	}
	return config.ReleasableTagPrefix(root, dir)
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

// notARepository is what git's stderr says of a folder in no repository. Git translates
// it under a non-English locale, where a start outside any repo keeps git's own error.
const notARepository = "not a git repository"

// locate reads the repo root and start's prefix within it, a slash path with no trailing
// slash, "" at the root. A start git says is notARepository lies in no repository;
// any other refusal of a start is a *StartRefusedError carrying git's stderr.
func locate(ctx context.Context, r runner.CommandRunner, start string) (string, string, error) {
	args := []string{"rev-parse", "--show-toplevel", "--show-prefix"}
	if start != "" {
		args = append([]string{"-C", start}, args...)
	}
	res, err := r.Run(ctx, "git", args...)
	if err != nil {
		switch {
		case start == "" || strings.TrimSpace(res.Stderr) == "":
			return "", "", fmt.Errorf("%w: %w", ErrNotARepository, err)
		case strings.Contains(res.Stderr, notARepository):
			return "", "", StartOutsideRepoError{Start: start}
		}
		return "", "", &StartRefusedError{Start: start, Stderr: res.Stderr, err: err}
	}
	root, prefix, _ := strings.Cut(strings.TrimSuffix(res.Stdout, "\n"), "\n")
	return root, strings.TrimSuffix(prefix, "/"), nil
}

// nearestConfig walks up from dir to the nearest folder below the root holding a
// .mint.toml, and is "" where none does. The root's own file is never looked at: with no
// releasable below it, the root is the releasable whether it holds one or not.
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

// listReleasables is the folders of the repo's tracked .mint.toml files, the root's own
// left out, sorted and each once: mid-merge, git lists an unmerged path once per stage.
func listReleasables(ctx context.Context, r runner.CommandRunner, root string) ([]string, error) {
	res, err := r.Run(ctx, "git", "-C", root, "ls-files", "-z", "--", releasablesPathspec)
	if err != nil {
		return nil, fmt.Errorf("listing the repo's releasables: %w", err)
	}
	var releasables []string
	for _, file := range strings.Split(res.Stdout, "\x00") {
		if dir := parentDir(file); dir != "" {
			releasables = append(releasables, dir)
		}
	}
	slices.Sort(releasables)
	return slices.Compact(releasables), nil
}

// checkNesting refuses a releasable with a releasable above it, tracked or on disk, or a
// tracked releasable below it. The root's own .mint.toml is never a releasable above: in
// a repo with releasables it is the file mint commit reads.
func checkNesting(root, dir string, releasables []string) error {
	releasable := Releasable{Dir: dir}
	for _, other := range releasables {
		if other == dir {
			continue
		}
		switch {
		case (Releasable{Dir: other}).Contains(dir):
			return NestedReleasableError{Outer: other, Inner: dir}
		case releasable.Contains(other):
			return NestedReleasableError{Outer: dir, Inner: other}
		}
	}
	if above := nearestConfig(root, parentDir(dir)); above != "" {
		return NestedReleasableError{Outer: above, Inner: dir}
	}
	return nil
}

// checkTagPrefix refuses a releasable whose tag prefix, as prefixOf reads it, another
// releasable shares. Tags match on an anchored prefix, so only identical prefixes
// collide; a file that can't be read for its prefix is skipped, its own release being the
// one to fail on it.
func checkTagPrefix(root, dir string, releasables []string, prefixOf tagPrefixOf) error {
	prefix, ok := prefixOf(root, dir)
	if !ok {
		return nil
	}
	for _, other := range releasables {
		if other == dir {
			continue
		}
		if theirs, ok := config.ReleasableTagPrefix(root, other); ok && theirs == prefix {
			return DuplicateTagPrefixError{Releasable: dir, Other: other, Prefix: prefix}
		}
	}
	return nil
}

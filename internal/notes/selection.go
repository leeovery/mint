package notes

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"mint/internal/git"
	"mint/internal/gitrepo"
	"mint/internal/runner"
)

// excludeMagic opens every exclusion pathspec in the root's form, the form the
// exclusion tiers are built in.
const excludeMagic = ":(exclude)"

// selection is the one owner of which paths a release's notes read over a range: the
// diff and the Change Map's two reads all end with the arguments it gives, and the
// exclusion check reads the diff they produce.
//
// For a repo released whole it is the tree at the root less the exclusions: `-- .`
// and the root-form `:(exclude)` pathspecs, as git has always been given them.
//
// For a part it is the part's folder followed through renames. A whole-repo rename
// pass over the range finds each rename with one side inside the folder and one
// outside; the outside side of each joins the folder's pathspec, so git's rename
// detection sees both sides and reads a move into the folder as the move it is, not as
// every file added. A pair whose inside side the exclusions leave out is not followed,
// so git, which leaves that side out too, drops the pair whole: the root's
// CHANGELOG.md moving to the part's stays out of the notes. Each exclusion is anchored
// at the folder with default magic, so a part's glob matches inside its folder as the
// same glob matches at the root, * crossing "/" in both.
type selection struct {
	part gitrepo.Part
	// excludes are the exclusion pathspecs in the root's form, `:(exclude)<spec>`, each
	// spec relative to the part's folder.
	excludes []string
}

// read is the arguments a notes read of diffRange ends with: for a repo released whole
// the range and its pathspecs; for a part, rename detection forced on so the read pairs
// what the rename pass paired, then the range and its pathspecs, after the pass.
func (s selection) read(ctx context.Context, r runner.CommandRunner, diffRange string) ([]string, error) {
	if s.part.IsRoot() {
		return slices.Concat([]string{diffRange, "--", "."}, s.excludes), nil
	}
	renames, err := s.renames(ctx, r, diffRange)
	if err != nil {
		return nil, err
	}
	pathspecs := []string{git.LiteralPathspec(s.part.Dir)}
	for _, outside := range s.followed(renames) {
		pathspecs = append(pathspecs, git.LiteralPathspec(outside))
	}
	for _, exclude := range s.excludes {
		pathspecs = append(pathspecs, s.anchored(exclude))
	}
	return slices.Concat([]string{"-M", diffRange, "--"}, pathspecs), nil
}

// rename is one path git found moved over a range, as paths from the repo root.
type rename struct {
	from, to string
}

// renames is every rename git finds over diffRange anywhere in the repo, read with no
// pathspec so a rename across the part's edge shows as one, both its sides named.
func (s selection) renames(ctx context.Context, r runner.CommandRunner, diffRange string) ([]rename, error) {
	res, err := r.RunInDir(ctx, s.part.Root, nil, "git", "diff", "-M", "--name-status", "-z", diffRange)
	if err != nil {
		return nil, fmt.Errorf("finding the renames into and out of %s: %w", s.part.Dir, err)
	}
	return parseRenames(res.Stdout), nil
}

// parseRenames reads the renames from `git diff --name-status -z` output, where each
// change is its status then its path, or for a rename or a copy its two paths, each
// field NUL-terminated and never quoted.
func parseRenames(out string) []rename {
	fields := strings.Split(out, "\x00")
	var renames []rename
	for i := 0; i < len(fields) && fields[i] != ""; {
		status := fields[i][0]
		paths := 1
		if status == 'R' || status == 'C' {
			paths = 2
		}
		if i+paths >= len(fields) {
			break
		}
		if status == 'R' {
			renames = append(renames, rename{from: fields[i+1], to: fields[i+2]})
		}
		i += 1 + paths
	}
	return renames
}

// followed is the outside side of each rename across the part's edge whose inside side
// the exclusions keep, in the pass's order: what the folder's pathspec needs beside it
// for git to pair each again. A rename that never touches the part, or stays inside it,
// adds nothing.
func (s selection) followed(renames []rename) []string {
	excluded := s.excluded()
	var outside []string
	for _, r := range renames {
		if in, out, crosses := s.across(r); crosses && !excluded(in) {
			outside = append(outside, out)
		}
	}
	return outside
}

// across splits r into its side inside the part and its side outside it, false for a
// rename that doesn't cross the part's edge: a rename into the part is inside at its
// new path, one out of it at its old.
func (s selection) across(r rename) (inside, outside string, crosses bool) {
	switch fromIn, toIn := s.part.Contains(r.from), s.part.Contains(r.to); {
	case toIn && !fromIn:
		return r.to, r.from, true
	case fromIn && !toIn:
		return r.from, r.to, true
	}
	return "", "", false
}

// excluded is whether the exclusions leave out a repo path inside the part: its path
// relative to the part's folder matched against each spec, as git matches the spec
// anchored at the folder.
func (s selection) excluded() func(path string) bool {
	matchers := make([]func(string) bool, len(s.excludes))
	for i, exclude := range s.excludes {
		matchers[i] = pathspecMatcher(strings.TrimPrefix(exclude, excludeMagic))
	}
	return func(path string) bool {
		rel, _ := s.part.PartPath(path)
		return slices.ContainsFunc(matchers, func(matches func(string) bool) bool { return matches(rel) })
	}
}

// anchored is exclude, a root-form exclusion, anchored at the part's folder. Its magic
// stays default, not glob, so * still crosses "/" as at the root; the folder's own
// glob characters are escaped so they match only themselves.
func (s selection) anchored(exclude string) string {
	return ":(top,exclude)" + escapeGlob(s.part.Dir) + "/" + strings.TrimPrefix(exclude, excludeMagic)
}

// escapeGlob is path with a backslash before each character a default-magic pathspec
// reads as a wildcard or an escape.
func escapeGlob(path string) string {
	var escaped strings.Builder
	for _, r := range path {
		if strings.ContainsRune(`*?[\`, r) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}

// partRelative is path, a repo path, relative to the part's folder where it lies inside
// it, else as it is: a rename's side outside the part keeps its full path.
func partRelative(part gitrepo.Part, path string) string {
	if rel, inside := part.PartPath(path); inside && rel != "" {
		return rel
	}
	return path
}

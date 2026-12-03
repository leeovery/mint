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

// globChars are the characters a default-magic pathspec reads as a wildcard or an
// escape.
const globChars = `*?[\`

// selection is the one owner of which paths a release's notes read over a range: the
// diff and the Change Map's two reads all end with the arguments it gives, the commit
// subjects' log reads its paths, and the exclusion check reads the diff they produce.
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
// at the folder (anchored), so a part's glob matches inside its folder as the same glob
// matches at the root, * crossing "/" in both.
type selection struct {
	part gitrepo.Part
	// excludes are the exclusion pathspecs in the root's form, `:(exclude)<spec>`, each
	// spec relative to the part's folder.
	excludes []string
	renames  *renamePass
}

// read is the arguments a notes read of diffRange ends with: for a repo released whole
// the range and its pathspecs; for a part, rename detection forced on so the read pairs
// what the rename pass paired, then the range, its paths and its exclusions.
func (s selection) read(ctx context.Context, diffRange string) ([]string, error) {
	if s.part.IsRoot() {
		return slices.Concat([]string{diffRange, "--", "."}, s.excludes), nil
	}
	pathspecs, err := s.paths(ctx, diffRange)
	if err != nil {
		return nil, err
	}
	for _, exclude := range s.excludes {
		pathspecs = append(pathspecs, s.anchored(exclude))
	}
	return slices.Concat([]string{"-M", diffRange, "--"}, pathspecs), nil
}

// paths is what a part's reads of diffRange cover before the exclusions, as
// root-anchored literal pathspecs: its folder, then the outside side of each rename
// across its edge the notes follow, in the pass's order.
func (s selection) paths(ctx context.Context, diffRange string) ([]string, error) {
	renames, err := s.renames.over(ctx, diffRange)
	if err != nil {
		return nil, err
	}
	pathspecs := []string{git.LiteralPathspec(s.part.Dir)}
	for _, outside := range s.followed(renames) {
		pathspecs = append(pathspecs, git.LiteralPathspec(outside))
	}
	return pathspecs, nil
}

// followed is the outside side of each rename across the part's edge whose inside side
// the exclusions keep, in the pass's order: what the folder's pathspec needs beside it
// for git to pair each again. A rename that never touches the part, or stays inside it,
// adds nothing.
func (s selection) followed(renames []rename) []string {
	excluded := s.excluded()
	var outside []string
	for _, r := range renames {
		if in, out, crosses := r.across(s.part); crosses && !excluded(in) {
			outside = append(outside, out)
		}
	}
	return outside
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

// anchored is exclude, a root-form exclusion, anchored at the part's folder. The spec
// is cleaned first, a trailing "/" kept, as git cleans a spec at the root but not one
// under top: apps/v1/./vendor would exclude nothing, where ./vendor at the root and
// the matcher the selection judges by both read vendor. A spec naming the folder
// itself, ".", excludes the folder. A spec with no wildcard goes literally, matching
// itself and, naming a folder, all beneath it, whatever glob characters the part's
// folder holds: escaped, the folder would match only as a pattern, which never takes in
// a folder's contents. A spec with a wildcard keeps default magic, not glob, so *
// crosses "/" as at the root, the folder's glob characters escaped to match only
// themselves.
func (s selection) anchored(exclude string) string {
	spec, whole := normalisePathspec(strings.TrimPrefix(exclude, excludeMagic))
	switch {
	case whole:
		return ":(top,exclude,literal)" + s.part.Dir
	case !strings.ContainsAny(spec, globChars):
		return ":(top,exclude,literal)" + s.part.Dir + "/" + spec
	}
	return ":(top,exclude)" + escapeGlob(s.part.Dir) + "/" + spec
}

// escapeGlob is path with a backslash before each of its glob characters.
func escapeGlob(path string) string {
	var escaped strings.Builder
	for _, r := range path {
		if strings.ContainsRune(globChars, r) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}

// rename is one path git found moved over a range, as paths from the repo root.
type rename struct {
	from, to string
}

// across splits r at part's edge into the side the part judges it by, inside it, and
// the side outside: a rename into the part is inside at its new path, one out of it at
// its old. It is false for a rename with both sides inside the part or both outside.
func (r rename) across(part gitrepo.Part) (inside, outside string, crosses bool) {
	switch fromIn, toIn := part.Contains(r.from), part.Contains(r.to); {
	case toIn && !fromIn:
		return r.to, r.from, true
	case fromIn && !toIn:
		return r.from, r.to, true
	}
	return "", "", false
}

// shown is r's two sides as a list names them for part: each relative to its folder
// where it lies inside it, but both from the repo root for a rename across its edge,
// whose inside side made relative can read the same as its outside side (each file of
// a folder moved into the part under its own name would read as renamed to itself).
func (r rename) shown(part gitrepo.Part) (from, to string) {
	if _, _, crosses := r.across(part); crosses {
		return r.from, r.to
	}
	return partRelative(part, r.from), partRelative(part, r.to)
}

// renamePass finds the renames over a range anywhere in the repo, once per range. It
// reads the whole repo with no pathspec, so a rename across a part's edge shows as
// one, both its sides named; that makes it the costliest read in a large repo, and as
// what it finds doesn't depend on the exclusions, every read of a range shares it: the
// diff's, the Change Map's, each read again after an Exclude answer, and the commit
// subjects'.
//
// Past diff.renameLimit candidates git pairs only exact renames, so a file both moved
// and edited reads as deleted and added, its outside side not followed and its inside
// side read as an add: a pairing missed, never a wrong one.
type renamePass struct {
	runner  runner.CommandRunner
	part    gitrepo.Part
	byRange map[string][]rename
}

func (p *renamePass) over(ctx context.Context, diffRange string) ([]rename, error) {
	if renames, done := p.byRange[diffRange]; done {
		return renames, nil
	}
	res, err := p.runner.RunInDir(ctx, p.part.Root, nil, "git", "diff", "-M", "--name-status", "-z", diffRange)
	if err != nil {
		return nil, fmt.Errorf("finding the renames into and out of %s: %w", p.part.Dir, err)
	}
	renames := parseRenames(res.Stdout)
	if p.byRange == nil {
		p.byRange = map[string][]rename{}
	}
	p.byRange[diffRange] = renames
	return renames, nil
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

// partRelative is path, a repo path, relative to the part's folder where it lies inside
// it, else as it is: a rename's side outside the part keeps its full path.
func partRelative(part gitrepo.Part, path string) string {
	if rel, inside := part.PartPath(path); inside && rel != "" {
		return rel
	}
	return path
}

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
// text the AI reads goes through the same pathspecs, the commit subjects' log reads its
// paths without the exclusions, and the exclusion check reads the diff they produce.
//
// For a repo released whole it is the tree at the root less the exclusions: `-- .`
// and the root-form `:(exclude)` pathspecs, as git has always been given them.
//
// For a releasable it is the releasable's folder followed through renames. A whole-repo
// rename pass over the range finds each rename with one side inside the folder and one
// outside; the outside side of each joins the folder's pathspec, so git's rename
// detection sees both sides and reads a move into the folder as the move it is, not as
// every file added. A pair whose inside side the exclusions leave out is not followed,
// so git, which leaves that side out too, drops the pair whole: the root's
// CHANGELOG.md moving to the releasable's stays out of the notes. Each exclusion is
// anchored at the folder (anchored), so a releasable's glob matches inside its folder as
// the same glob matches at the root, * crossing "/" in both.
type selection struct {
	releasable gitrepo.Releasable
	// excludes are the exclusion pathspecs in the root's form, `:(exclude)<spec>`, each
	// spec relative to the releasable's folder.
	excludes []string
	renames  *renamePass
}

// read is the arguments a notes read of diffRange ends with: for a repo released whole
// the range and its pathspecs; for a releasable, rename detection forced on so the read
// pairs what the rename pass paired, then the range and its pathspecs.
func (s selection) read(ctx context.Context, diffRange string) ([]string, error) {
	pathspecs, err := s.pathspecs(ctx, diffRange)
	if err != nil {
		return nil, err
	}
	if s.releasable.IsRoot() {
		return slices.Concat([]string{diffRange, "--"}, pathspecs), nil
	}
	return slices.Concat([]string{"-M", diffRange, "--"}, pathspecs), nil
}

// pathspecs is every pathspec a notes read of diffRange gives git, exclusions included:
// for a repo released whole `.` and the root-form exclusions; for a releasable its paths
// and its exclusions anchored at its folder. The diff, the Change Map and the commit
// text all read through them.
func (s selection) pathspecs(ctx context.Context, diffRange string) ([]string, error) {
	if s.releasable.IsRoot() {
		return slices.Concat([]string{"."}, s.exclusions()), nil
	}
	pathspecs, err := s.paths(ctx, diffRange)
	if err != nil {
		return nil, err
	}
	return slices.Concat(pathspecs, s.exclusions()), nil
}

// exclusions is the exclusion pathspecs a notes read gives git, then one for each of
// globs, more globs to leave out, written as the exclusions are: in the root's form for
// a repo released whole, and anchored at a releasable's folder.
func (s selection) exclusions(globs ...string) []string {
	excludes := slices.Clone(s.excludes)
	for _, glob := range globs {
		excludes = append(excludes, excludeMagic+glob)
	}
	if s.releasable.IsRoot() {
		return excludes
	}
	for i, exclude := range excludes {
		excludes[i] = s.anchored(exclude)
	}
	return excludes
}

// matchingOnly is the pathspecs for what glob, a suggestion's, matches that a notes read
// still carries: glob as a positive pathspec, then the read's exclusions and one for each
// of excluded, globs this run has already left out.
func (s selection) matchingOnly(glob string, excluded []string) []string {
	return append([]string{s.matching(glob)}, s.exclusions(excluded...)...)
}

// paths is what a releasable's reads of diffRange cover before the exclusions, as
// root-anchored literal pathspecs: its folder, then the outside side of each rename
// across its edge the notes follow, in the pass's order.
func (s selection) paths(ctx context.Context, diffRange string) ([]string, error) {
	renames, err := s.renames.over(ctx, diffRange)
	if err != nil {
		return nil, err
	}
	pathspecs := []string{git.LiteralPathspec(s.releasable.Dir)}
	for _, outside := range s.followed(renames) {
		pathspecs = append(pathspecs, git.LiteralPathspec(outside))
	}
	return pathspecs, nil
}

// followed is the outside side of each rename across the releasable's edge whose inside
// side the exclusions keep, in the pass's order: what the folder's pathspec needs beside it
// for git to pair each again. A rename that never touches the releasable, or stays inside
// it, adds nothing.
func (s selection) followed(renames []rename) []string {
	excluded := s.excluded()
	var outside []string
	for _, r := range renames {
		if in, out, crosses := r.across(s.releasable); crosses && !excluded(in) {
			outside = append(outside, out)
		}
	}
	return outside
}

// excluded is whether the selection's exclusions leave out a repo path inside the
// releasable (excludedBy).
func (s selection) excluded() func(path string) bool {
	return excludedBy(s.releasable, s.excludes)
}

// excludedBy is whether excludes, exclusion pathspecs in the root's form, leave out a
// repo path inside releasable: its path relative to the releasable's folder matched
// against each spec, as git matches the spec anchored at the folder.
func excludedBy(releasable gitrepo.Releasable, excludes []string) func(path string) bool {
	matchers := make([]func(string) bool, len(excludes))
	for i, exclude := range excludes {
		matchers[i] = pathspecMatcher(strings.TrimPrefix(exclude, excludeMagic))
	}
	return func(path string) bool {
		rel, _ := releasable.Within(path)
		return slices.ContainsFunc(matchers, func(matches func(string) bool) bool { return matches(rel) })
	}
}

// anchored is exclude, a root-form exclusion, anchored at the releasable's folder as
// anchoredAt anchors a spec.
func (s selection) anchored(exclude string) string {
	return anchoredAt(s.releasable, strings.TrimPrefix(exclude, excludeMagic), "top,exclude")
}

// matching is glob, a suggestion's, as a positive pathspec for what the same glob
// leaves out as an exclusion, with the same magic but exclude: anchored at a releasable's
// folder as anchored anchors it, and for a repo released whole under :(top), so a glob
// opening with ":" reads as its :(exclude) form reads it and never as git's short magic.
// As git cleans a default-magic spec but not one under top, the root's glob is cleaned
// first as anchoredAt cleans a releasable's, a trailing "/" kept, and one naming the top
// of the repo is :(top) alone, as :(top). matches nothing.
func (s selection) matching(glob string) string {
	if !s.releasable.IsRoot() {
		return anchoredAt(s.releasable, glob, "top")
	}
	spec, whole := normalisePathspec(glob)
	if whole {
		return ":(top)"
	}
	return ":(top)" + spec
}

// anchoredAt is spec, a pathspec relative to releasable's folder, anchored at the folder
// under magic, the comma-separated magic words it opens with. The spec is cleaned
// first, a trailing "/" kept, as git cleans a spec at the root but not one under top:
// apps/v1/./vendor would match nothing, where ./vendor at the root and the matcher the
// selection judges by both read vendor. A spec naming the folder itself, ".", names the
// folder. A spec with no wildcard goes literally, matching itself and, naming a folder,
// all beneath it, whatever glob characters the releasable's folder holds: escaped, the
// folder would match only as a pattern, which never takes in a folder's contents. A spec
// with a wildcard keeps default magic, not glob, so * crosses "/" as at the root, the
// folder's glob characters escaped to match only themselves.
func anchoredAt(releasable gitrepo.Releasable, spec, magic string) string {
	spec, whole := normalisePathspec(spec)
	switch {
	case whole:
		return ":(" + magic + ",literal)" + releasable.Dir
	case !strings.ContainsAny(spec, globChars):
		return ":(" + magic + ",literal)" + releasable.Dir + "/" + spec
	}
	return ":(" + magic + ")" + escapeGlob(releasable.Dir) + "/" + spec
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

// across splits r at releasable's edge into the side the releasable judges it by, inside
// it, and the side outside: a rename into the releasable is inside at its new path, one
// out of it at its old. It is false for a rename with both sides inside the releasable or
// both outside.
func (r rename) across(releasable gitrepo.Releasable) (inside, outside string, crosses bool) {
	switch fromIn, toIn := releasable.Contains(r.from), releasable.Contains(r.to); {
	case toIn && !fromIn:
		return r.to, r.from, true
	case fromIn && !toIn:
		return r.from, r.to, true
	}
	return "", "", false
}

// shown is r's two sides as a list names them for releasable: each relative to its folder
// where it lies inside it, but both from the repo root for a rename across its edge,
// whose inside side made relative can read the same as its outside side (each file of
// a folder moved into the releasable under its own name would read as renamed to itself).
func (r rename) shown(releasable gitrepo.Releasable) (from, to string) {
	if _, _, crosses := r.across(releasable); crosses {
		return r.from, r.to
	}
	return releasableRelative(releasable, r.from), releasableRelative(releasable, r.to)
}

// renamePass finds the renames over a range anywhere in the repo, once per range. It
// reads the whole repo with no pathspec, so a rename across a releasable's edge shows as
// one, both its sides named; that makes it the costliest read in a large repo, and as
// what it finds doesn't depend on the exclusions, every read of a range shares it: the
// diff's, the Change Map's, each read again after an Exclude answer, the commit text's
// and the commit subjects'.
//
// Past diff.renameLimit candidates git pairs only exact renames, so a file both moved
// and edited reads as deleted and added, its outside side not followed and its inside
// side read as an add: a pairing missed, never a wrong one.
type renamePass struct {
	runner     runner.CommandRunner
	releasable gitrepo.Releasable
	byRange    map[string][]rename
}

func (p *renamePass) over(ctx context.Context, diffRange string) ([]rename, error) {
	if renames, done := p.byRange[diffRange]; done {
		return renames, nil
	}
	res, err := p.runner.RunInDir(ctx, p.releasable.Root, nil, "git", "diff", "-M", "--name-status", "-z", diffRange)
	if err != nil {
		return nil, fmt.Errorf("finding the renames into and out of %s: %w", p.releasable.Dir, err)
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

// releasableRelative is path, a repo path, relative to the releasable's folder where it
// lies inside it, else as it is: a rename's side outside the releasable keeps its full
// path.
func releasableRelative(releasable gitrepo.Releasable, path string) string {
	if rel, inside := releasable.Within(path); inside && rel != "" {
		return rel
	}
	return path
}

package notes

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"mint/internal/gitrepo"
)

// BuildChangeMap assembles the diff-derived coverage preamble for lastTag..HEAD —
// the Change Map. The map is compact METADATA that precedes the diff in the prompt
// to show the AI where the release's changes landed, so that nothing large is
// missed; it is never a measure of importance (a new folder may hold tooling, the
// largest file is often a test or a deletion), and it is NOT a restatement of the
// diff — every change is described from the diff itself.
//
// Two cheap git calls feed it, run at the repo root like the diff and AFTER the SAME
// exclusion set the diff uses (the shared excludePathspecs, on BOTH), so excluded
// churn never appears in the map:
//
//   - `git diff --name-status {lastTag}..HEAD -- . {excludePathspecs}` —
//     A/M/D/R status per path, the STRUCTURAL NOVELTY signal.
//   - `git diff --numstat {lastTag}..HEAD -- . {excludePathspecs}` —
//     {added}\t{removed}\t{path} per file, the MAGNITUDE signal.
//
// The rendered map lists structural novelty first: new packages/directories and
// renamed/removed paths, then the per-area churn rollup, then individually-notable
// files (new top-level entries and the single largest file). A map that would take
// more than a tenth of maxPromptBytes condenses its removal and rename runs by
// folder, largest first, until it is within that share or no run left would shrink
// it.
//
// A missing git binary is surfaced as a condition matching runner.ErrCommandNotFound
// (via errors.Is); any other non-zero git exit is wrapped so an unexpected failure
// is never mistaken for a degenerate map.
func (a *Assembler) BuildChangeMap(ctx context.Context, lastTag string, maxPromptBytes int) (string, error) {
	return a.BuildChangeMapForRange(ctx, forwardRange(lastTag), maxPromptBytes)
}

// BuildChangeMapForRange is BuildChangeMap over an ARBITRARY git range — the
// regenerate fresh source (Phase 5) feeds it `{PreviousTag}..{Tag}` (5-3's DiffRange).
// It runs the SAME two git calls (--name-status, --numstat) over the range with the
// SAME post-exclusion set the diff uses (the shared excludePathspecs), so the map is
// computed AFTER exclusion
// and an excluded path NEVER appears — the regenerate map matches the forward map's
// ordering and exclusion exactly. BuildChangeMap is the forward wrapper that builds
// `{lastTag}..HEAD` and delegates here.
//
// A releasable's map reads what its diff reads (selection), and groups by paths relative to
// its folder, so its areas and new packages are the releasable's own. A rename across
// the releasable's edge names both its sides from the repo root (rename.shown), and
// condenses with the moves between the same two folders (renameRun), never with the
// renames inside the releasable.
func (a *Assembler) BuildChangeMapForRange(ctx context.Context, diffRange string, maxPromptBytes int) (string, error) {
	read, err := a.selection().read(ctx, diffRange)
	if err != nil {
		return "", fmt.Errorf("building change map for %s: %w", diffRange, err)
	}
	nameStatusRes, err := a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", append([]string{"diff", "--name-status"}, read...)...)
	if err != nil {
		return "", fmt.Errorf("building change map name-status for %s: %w", diffRange, err)
	}

	numstatRes, err := a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", append([]string{"diff", "--numstat"}, read...)...)
	if err != nil {
		return "", fmt.Errorf("building change map numstat for %s: %w", diffRange, err)
	}

	changes := a.releasableChanges(parseNameStatus(nameStatusRes.Stdout))
	churn := a.releasableChurn(parseNumstat(numstatRes.Stdout))

	return renderChangeMap(changes, churn, maxPromptBytes), nil
}

// releasableChanges is changes with each path relative to a's releasable folder where it
// lies inside it, each rename's sides named as rename.shown names them and its run
// keyed by renameRun; for a repo released whole they are as they were.
func (a *Assembler) releasableChanges(changes []pathChange) []pathChange {
	for i, c := range changes {
		if c.Status == statusRenamed {
			moved := rename{from: c.OldPath, to: c.Path}
			changes[i].OldPath, changes[i].ShownPath = moved.shown(a.releasable)
			changes[i].Run = renameRun(a.releasable, moved)
		}
		changes[i].Path = releasableRelative(a.releasable, c.Path)
	}
	return changes
}

// renameRun is the run r's Renamed line condenses in for releasable. A rename across
// the releasable's edge runs with the others moving between the same two folders, each
// named from the repo root (the inside one by the releasable's folder and its first
// folder in it, the outside one by outsideFolder), as "Moved in" or "Moved out":
// condensed, Ferry's move reads as from Ferry/ to apps/v1/Ferry/, never as the root's
// Ferry/, and stays apart from the renames inside apps/v1/Ferry/. A move whose outside
// side sits at the top of the repo has no folder there, and so no run. Any other rename
// runs under the folder it moved into, relative to the releasable.
func renameRun(releasable gitrepo.Releasable, r rename) runKey {
	inside, outside, crosses := r.across(releasable)
	if !crosses {
		return runOf("Renamed", releasableRelative(releasable, r.to))
	}
	outer, ok := outsideFolder(releasable, outside)
	if !ok {
		return runKey{}
	}
	inner := releasable.Dir
	if dir, ok := leadingDir(releasableRelative(releasable, inside)); ok {
		inner = path.Join(releasable.Dir, dir)
	}
	if inside == r.to {
		return runKey{kind: "Moved in", folder: outer, to: inner}
	}
	return runKey{kind: "Moved out", folder: inner, to: outer}
}

// outsideFolder is the folder a move across releasable's edge names for its side
// outside, at repo path outside: down to its first folder off the releasable's path, so
// a move from a sibling, apps/v2/Shared/ into apps/v1/, reads as from apps/v2/, never as
// from the apps/ the two share; a file beside the releasable's folder is named by the
// folder holding it. A file at the top of the repo has none.
func outsideFolder(releasable gitrepo.Releasable, outside string) (string, bool) {
	folder := path.Dir(outside)
	if folder == "." {
		return "", false
	}
	segments := strings.Split(folder, "/")
	shared := strings.Split(releasable.Dir, "/")
	for i, segment := range segments {
		if i >= len(shared) || segment != shared[i] {
			return strings.Join(segments[:i+1], "/"), true
		}
	}
	return folder, true
}

// releasableChurn is churn with each path relative to a's releasable folder where it lies
// inside it; for a repo released whole it is as it was.
func (a *Assembler) releasableChurn(churn []fileChurn) []fileChurn {
	for i, fc := range churn {
		churn[i].Path = releasableRelative(a.releasable, fc.Path)
	}
	return churn
}

// changeStatus is the structural status of one changed path from name-status.
type changeStatus int

const (
	statusOther    changeStatus = iota // unclassified (defensive default)
	statusAdded                        // A — a brand-new path
	statusModified                     // M — an edit to a pre-existing path
	statusDeleted                      // D — a removed path
	statusRenamed                      // R — a path moved (old -> new)
)

// pathChange is one structural change: a destination path, its status, and (for
// renames only) the source path it moved from. Path is always the NEW/current path
// so directory rollup and novelty grouping key off where the file lives now.
type pathChange struct {
	Path    string
	OldPath string // populated for renames only; "" otherwise.
	// ShownPath is a rename's new path as its line names it where that isn't Path: in
	// a releasable, from the repo root for a rename across the releasable's edge.
	ShownPath string
	// Run is the run a rename's line condenses in (renameRun).
	Run    runKey
	Status changeStatus
}

// shownPath is the new path c's rename line names.
func (c pathChange) shownPath() string {
	if c.ShownPath != "" {
		return c.ShownPath
	}
	return c.Path
}

// fileChurn is one file's magnitude from numstat: total added+removed lines. Binary
// files (numstat "-\t-\tpath") contribute zero churn — they carry no line signal.
type fileChurn struct {
	Path  string
	Lines int
}

// parseNameStatus turns `git diff --name-status` stdout into structural changes.
// Each line is tab-separated: "A\tpath", "M\tpath", "D\tpath", or for a rename
// "R{score}\told\tnew" (two paths). Blank lines and unparseable lines are skipped
// defensively so a stray git artifact never aborts the cheap map.
func parseNameStatus(out string) []pathChange {
	var changes []pathChange
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}

		code := fields[0]
		switch code[0] {
		case 'A':
			changes = append(changes, pathChange{Path: fields[1], Status: statusAdded})
		case 'M':
			changes = append(changes, pathChange{Path: fields[1], Status: statusModified})
		case 'D':
			changes = append(changes, pathChange{Path: fields[1], Status: statusDeleted})
		case 'R':
			if len(fields) < 3 {
				continue
			}
			changes = append(changes, pathChange{Path: fields[2], OldPath: fields[1], Status: statusRenamed})
		}
	}
	return changes
}

// parseNumstat turns `git diff --numstat` stdout into per-file churn. Each line is
// "{added}\t{removed}\t{path}", a rename's path in git's rename notation
// (numstatPath). Binary files show "-\t-\tpath" and contribute zero churn.
// Unparseable lines are skipped defensively.
func parseNumstat(out string) []fileChurn {
	var churn []fileChurn
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}

		added := parseCount(fields[0])
		removed := parseCount(fields[1])
		path := numstatPath(fields[2:])
		churn = append(churn, fileChurn{Path: path, Lines: added + removed})
	}
	return churn
}

// parseCount parses a numstat count field. "-" (binary file) parses as 0; any other
// non-numeric value defensively parses as 0 so a stray field never aborts the map.
func parseCount(s string) int {
	if s == "-" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// numstatPath resolves the path for a numstat row, its last field: for a rename the
// NEW path, as name-status keys a rename. Without -z git prints a rename in one field,
// as "old => new" or, where the two share a leading or trailing releasable, that
// releasable outside braces around what differs: "{Ferry => apps/v1/Ferry}/f1.swift",
// "{ => apps/v1}/x", "src/{a => }/b.go". A name that itself holds " => ", "{" or "}"
// can misparse and land in a wrong area; the map is a coverage hint, so that is
// accepted.
func numstatPath(pathFields []string) string {
	path := pathFields[len(pathFields)-1]
	before, after, renamed := strings.Cut(path, " => ")
	if !renamed {
		return path
	}
	open, end := strings.LastIndex(before, "{"), strings.Index(after, "}")
	if open < 0 || end < 0 {
		return after
	}
	to, rest := after[:end], after[end+1:]
	if to == "" {
		// "src/{a => }/b.go" is src/a/b.go moved to src/b.go: one "/" goes with the
		// emptied releasable.
		rest = strings.TrimPrefix(rest, "/")
	}
	return before[:open] + to + rest
}

// renderChangeMap composes the compact preamble: NOVELTY first (new packages, then
// renames and removals), then the MAGNITUDE rollup (per-area churn ranked desc),
// then NOTABLE files (new top-level entries, single largest file). Sections present
// only when they have content, so a small change set yields a small map.
func renderChangeMap(changes []pathChange, churn []fileChurn, maxPromptBytes int) string {
	novelty := noveltyLines(changes)
	magnitude := renderMagnitude(churn)
	notable := renderNotable(changes, churn)

	full := composeChangeMap(novelty, magnitude, notable)
	share := condenseShare(maxPromptBytes)
	if len(full) <= share {
		return full
	}
	return composeChangeMap(condenseRuns(novelty, len(full)-share, summarizeNoveltyRun), magnitude, notable)
}

func composeChangeMap(novelty []foldLine, magnitude, notable string) string {
	var sections []string
	for _, section := range []string{renderNovelty(novelty), magnitude, notable} {
		if section != "" {
			sections = append(sections, section)
		}
	}
	return strings.Join(sections, "\n")
}

// noveltyLines is the first section's content: structural novelty. New
// packages/directories are listed first, then renamed and removed paths reported as
// structural changes. A rename runs as renameRun keys it: under the folder it moved
// into, matching the rest of the map, or, across a releasable's edge, with the moves
// between the same two folders.
func noveltyLines(changes []pathChange) []foldLine {
	var lines []foldLine

	for _, dir := range newDirectories(changes) {
		lines = append(lines, foldLine{text: "New package/dir: " + dir})
	}
	for _, c := range changes {
		switch c.Status {
		case statusRenamed:
			lines = append(lines, foldLine{text: "Renamed: " + c.OldPath + " -> " + c.shownPath(), run: c.Run})
		case statusDeleted:
			lines = append(lines, foldLine{text: "Removed: " + c.Path, run: runOf("Removed", c.Path)})
		}
	}
	return lines
}

func summarizeNoveltyRun(key runKey, count, _ int) string {
	if key.to != "" {
		return fmt.Sprintf("%s: %s files from %s/ to %s/", key.kind, groupThousands(count), key.folder, key.to)
	}
	return fmt.Sprintf("%s: %s files under %s/", key.kind, groupThousands(count), key.folder)
}

func renderNovelty(lines []foldLine) string {
	if len(lines) == 0 {
		return ""
	}
	texts := make([]string, 0, len(lines))
	for _, l := range lines {
		texts = append(texts, l.text)
	}
	return "Structural novelty:\n" + indentLines(texts)
}

// newDirectories applies the documented novelty heuristic: group changed paths by
// their LEADING directory segment; a directory is NEW/novel when it has at least one
// path under it AND every changed path under it has status Added (none Modified,
// Deleted, or Renamed) — i.e. nothing pre-existing in that area was touched. So a
// brand-new auth/ package (all files added) is listed, while an existing area that
// is merely modified produces no false novelty line. Only the leading segment is
// read, on purpose: a new package under an existing internal/ or src/ never
// registers, since finding packages at any depth would flag internal packages the
// notes leave out. Top-level files (no directory segment) are NOT directories and
// are handled as notable entries instead.
// Result is sorted for deterministic output.
func newDirectories(changes []pathChange) []string {
	allAdded := make(map[string]bool)
	for _, c := range changes {
		dir, ok := leadingDir(c.Path)
		if !ok {
			continue // top-level file, not a directory.
		}
		if _, seen := allAdded[dir]; !seen {
			allAdded[dir] = true
		}
		if c.Status != statusAdded {
			allAdded[dir] = false
		}
	}

	var dirs []string
	for dir, novel := range allAdded {
		if novel {
			dirs = append(dirs, dir+"/")
		}
	}
	sort.Strings(dirs)
	return dirs
}

// renderMagnitude is the second section: per-file churn rolled up to area
// (leading-directory) granularity and ranked by total churn descending — the
// readable form, since a flat per-file list is itself mush on big releases.
// Top-level files roll up under their own filename as their "area". Ties break
// alphabetically for deterministic output.
func renderMagnitude(churn []fileChurn) string {
	totals := make(map[string]int)
	for _, fc := range churn {
		totals[areaOf(fc.Path)] += fc.Lines
	}
	if len(totals) == 0 {
		return ""
	}

	areas := make([]string, 0, len(totals))
	for area := range totals {
		areas = append(areas, area)
	}
	sort.Slice(areas, func(i, j int) bool {
		if totals[areas[i]] != totals[areas[j]] {
			return totals[areas[i]] > totals[areas[j]]
		}
		return areas[i] < areas[j]
	})

	lines := make([]string, 0, len(areas))
	for _, area := range areas {
		lines = append(lines, fmt.Sprintf("%s: %d lines", area, totals[area]))
	}
	return "Churn by area (largest first):\n" + indentLines(lines)
}

// renderNotable is the NOTABLE-files section: new TOP-LEVEL entries (added paths
// with no directory segment) and the SINGLE largest file by churn, each called out
// individually so a standout file is not buried in the area rollup.
func renderNotable(changes []pathChange, churn []fileChurn) string {
	var lines []string

	for _, c := range changes {
		if c.Status == statusAdded {
			if _, isDir := leadingDir(c.Path); !isDir {
				lines = append(lines, "New top-level: "+c.Path)
			}
		}
	}
	if largest, ok := largestFile(churn); ok {
		lines = append(lines, fmt.Sprintf("Largest file: %s (%d lines)", largest.Path, largest.Lines))
	}

	if len(lines) == 0 {
		return ""
	}
	return "Notable files:\n" + indentLines(lines)
}

// largestFile returns the single file with the most churn (added+removed). Ties
// break alphabetically for deterministic output. The bool is false when there is no
// churn at all (nothing to call out).
func largestFile(churn []fileChurn) (fileChurn, bool) {
	var best fileChurn
	found := false
	for _, fc := range churn {
		switch {
		case !found, fc.Lines > best.Lines, fc.Lines == best.Lines && fc.Path < best.Path:
			best = fc
			found = true
		}
	}
	return best, found
}

// areaOf is the rollup key for a path: its leading directory segment, or — for a
// top-level file with no directory — the file itself (a top-level file is its own
// area for magnitude purposes).
func areaOf(path string) string {
	if dir, ok := leadingDir(path); ok {
		return dir + "/"
	}
	return path
}

// leadingDir returns the leading directory segment of path (everything before the
// first "/") and true, or "" and false when the path has no directory segment (a
// top-level file). "auth/login.go" -> "auth"; "README.md" -> ("", false).
func leadingDir(path string) (string, bool) {
	i := strings.IndexByte(path, '/')
	if i < 0 {
		return "", false
	}
	return path[:i], true
}

// indentLines joins lines with a leading "  " indent each, producing the compact
// two-space-indented body under a section header.
func indentLines(lines []string) string {
	return "  " + strings.Join(lines, "\n  ")
}

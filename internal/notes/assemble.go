// Package notes is the ASSEMBLY half of mint's release-notes engine — the
// git-aware, release-specific side that builds what the AI describes (the
// content-agnostic AI transport lives in the sibling internal/ai package). This
// is the boundary the spec draws between context assembly and AI transport:
// quality work on the diff/context changes only this side, never transport.
//
// The diff base and exclusion tiers are layered in: the last_tag..HEAD diff with
// the built-in CHANGELOG.md, .mint.toml and release shim always-excludes, the
// configurable diff_exclude globs, and the strategy-aware version_file exclusion (plain
// mode excludes the bookkeeping file; embedded mode keeps the real source).
package notes

import (
	"context"
	"fmt"
	"slices"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/initgen"
	"mint/internal/record"
	"mint/internal/runner"
)

// builtinExcludePathspecs are the NON-configurable always-excludes, dropped from the
// diff in both the forward and regenerate paths: CHANGELOG.md is pure mint output, and
// .mint.toml and the release shim `mint init` writes beside it are about how releases are
// made, not what a release holds. After init the shim is the project's and may hold steps
// of its own, such as a keychain unlock, but it stays release tooling whatever it holds.
// Its pathspec is fileOnly's, so a folder named release keeps its files in the notes. The
// exclusion is performed by GIT via the :(exclude) pathspecs — mint does no Go-side text
// stripping — so a change set touching only these paths yields an empty post-exclusion
// diff straight from git.
var builtinExcludePathspecs = []string{
	":(exclude)" + record.ChangelogFileName,
	":(exclude)" + config.FileName,
	":(exclude)" + fileOnly(initgen.ShimFileName),
}

// fileOnly is name as a pathspec matching a path of that name but nothing beneath a
// folder of it. Git matches a pathspec without a wildcard as the path itself or as a
// leading folder of a path, so :(exclude)release would take a folder named release out
// whole; it matches one with a wildcard against the whole path alone. name with its last
// character bracketed, a wildcard matching only that character, is that second kind: a
// file, a symlink or a submodule of the name matches, a folder's files never do, and a
// release that turns a folder named release into the shim still reads the folder going.
// It stays default magic, anchored where the selection anchors any exclusion: at the
// root, and at a releasable's folder with the folder's own glob characters escaped.
func fileOnly(name string) string {
	last := len(name) - 1
	return name[:last] + "[" + name[last:] + "]"
}

// versionFileExcludePathspec is the STRATEGY-AWARE decision for the configured
// version_file: whether it is excluded from the diff, and if so as which :(exclude)
// pathspec. The version_file is deliberately NOT blanket-excluded — the mode decides:
//
//   - versionFile == "" → ("", false): no version_file configured, nothing for this rule.
//   - versionFile set AND versionPattern == "" → PLAIN mode: the WHOLE file is the
//     version (e.g. release.txt), pure bookkeeping with no source signal, so EXCLUDE it:
//     (":(exclude)"+versionFile, true).
//   - versionFile set AND versionPattern != "" → EMBEDDED mode: the version line lives
//     inside a REAL source file (e.g. main.go) we WANT in notes, so do NOT exclude:
//     ("", false). The lone version-line bump is neutralised by the default prompt's
//     ignore-version-bumps rule (task 2-5), not by hiding real code.
//
// FORWARD-PATH NOTE: notes generate (Stage 4) runs BEFORE the version write (Stage 5),
// so the version file is inherently UNCHANGED at notes time on the forward path — the
// decision is therefore INERT in practice there (the pathspec is carried but excludes
// nothing). The rule exists so the regenerate path (Phase 5), which diffs a tag range
// that already contains the version write, inherits a CORRECT decision. The decision is
// computed and unit-tested here regardless of the path that consumes it.
func versionFileExcludePathspec(versionFile, versionPattern string) (pathspec string, exclude bool) {
	if versionFile == "" {
		return "", false
	}
	if versionPattern != "" {
		// Embedded mode: the version line is in real source we want in the notes.
		return "", false
	}
	// Plain mode: the whole file is the version — pure bookkeeping, exclude it.
	return ":(exclude)" + versionFile, true
}

// ExcludeConfig is the consolidated diff-exclusion input the Assembler layers on top
// of the built-in always-excludes. It bundles the configurable diff_exclude
// globs with the strategy-aware version_file decision so the constructor signature is
// STABLE across exclusion tiers — the same struct feeds the forward path here and the
// regenerate path (Phase 5), which inherits the identical version_file rule. The final
// exclusion set is the UNION of the tiers (built-in + globs + strategy version_file);
// duplicate :(exclude) entries (e.g. a version_file also listed in Globs) are harmless,
// git tolerates them, so there is deliberately no de-dup.
type ExcludeConfig struct {
	// Globs are the extra project-artifact pathspec globs (config's shared and [release]
	// diff_exclude lists), excluded in order ON TOP OF the built-ins. nil/empty adds no
	// glob entries.
	Globs []string
	// VersionFile is the configured version_file path (config's version_file). Empty
	// means tag-only (no projection) — nothing for the strategy rule.
	VersionFile string
	// VersionPattern is the configured version_pattern (config's version_pattern). Empty
	// with a set VersionFile selects PLAIN mode (exclude the file); non-empty selects
	// EMBEDDED mode (do NOT exclude — real source we want in the notes).
	VersionPattern string
}

// Assembler builds the release diff context through the CommandRunner seam. It
// holds the rename pass its reads of a releasable share, so it is not safe for concurrent
// use; no notes read runs concurrently.
type Assembler struct {
	runner     runner.CommandRunner
	releasable gitrepo.Releasable
	exclude    ExcludeConfig
	renames    *renamePass
}

// NewAssembler builds an Assembler over r reading releasable with the consolidated
// ExcludeConfig. The runner is injected for the same seam-testability reason as the
// sibling engine packages. Every diff, Change Map and commit-text read runs at
// releasable's repo root, through the paths the selection reads: for a repo released
// whole git reads their `-- .` and `:(exclude)` pathspecs cwd-relative, and for a
// releasable they are root-anchored. exclude carries the diff_exclude globs and the
// version_file strategy inputs, all relative to releasable's folder and excluded ON TOP
// OF the built-in always-excludes. A zero ExcludeConfig (no globs, no version_file)
// excludes the built-ins alone.
func NewAssembler(r runner.CommandRunner, releasable gitrepo.Releasable, exclude ExcludeConfig) *Assembler {
	return &Assembler{runner: r, releasable: releasable, exclude: exclude, renames: &renamePass{runner: r, releasable: releasable}}
}

// Exclude adds globs to those a leaves out of every later diff, Change Map and commit
// text.
func (a *Assembler) Exclude(globs ...string) {
	a.exclude.Globs = slices.Concat(a.exclude.Globs, globs)
}

// excludePathspecs returns the ordered :(exclude) pathspec arguments shared by the
// diff and Change Map git calls — the UNION of the exclusion tiers, in the root's form,
// which the selection anchors at a releasable's folder. git
// interprets each glob as a pathspec pattern, so a glob matching nothing is harmless
// and a force-added tracked file matching a glob is
// excluded by git like any other path. A version_file ALSO listed in Globs is excluded
// by the glob tier regardless of mode; the resulting duplicate (in plain mode) is
// harmless and not de-duplicated.
func (a *Assembler) excludePathspecs() []string {
	return slices.Concat(builtinExcludePathspecs, a.globExcludes(), a.versionFileExclude())
}

// globExcludes is the diff_exclude tier alone, the configured globs and the Exclude
// answers, as :(exclude) pathspecs in the root's form.
func (a *Assembler) globExcludes() []string {
	pathspecs := make([]string, len(a.exclude.Globs))
	for i, glob := range a.exclude.Globs {
		pathspecs[i] = excludeMagic + glob
	}
	return pathspecs
}

// versionFileExclude is the strategy-aware version_file tier: its :(exclude) pathspec in
// plain mode, else none.
func (a *Assembler) versionFileExclude() []string {
	if pathspec, exclude := versionFileExcludePathspec(a.exclude.VersionFile, a.exclude.VersionPattern); exclude {
		return []string{pathspec}
	}
	return nil
}

// forwardRange is the forward path's diff base in git range form: `{lastTag}..HEAD`.
// The forward AssembleDiff / BuildChangeMap wrappers build it and delegate to the
// shared arbitrary-range path, so the forward argv stays byte-identical while the
// regenerate fresh source (Phase 5) feeds its own `vX-1..vX` range to the same path.
func forwardRange(lastTag string) string {
	return lastTag + "..HEAD"
}

// AssembleDiff returns the release diff for lastTag..HEAD with the built-in
// always-excludes and the configured diff_exclude globs excluded, as git's raw
// post-exclusion stdout, ready for downstream layering (the Change Map preamble and the max_prompt_bytes size check
// are applied by later layers, not here).
//
// The diff is produced by
// `git diff --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff {lastTag}..HEAD -- . {excludePathspecs}`.
// The pinned prefixes override any diff.noprefix, diff.mnemonicPrefix or custom
// diff.srcPrefix/diff.dstPrefix in the operator's git config, so every file header
// takes the "a/P b/P" form the chunker's headerPath reads. --no-color and
// --no-ext-diff stop color config (e.g. color.diff=always) and a configured external
// diff tool (diff.external) from rewriting the "diff --git a/P b/P" headers the
// chunker and the exclusion check read.
// It runs at the repo root, so `-- .` covers the whole tree and git reads every
// :(exclude) glob root-relative; a releasable's diff reads its folder followed through
// renames, the globs anchored at the folder (selection). GIT performs every exclusion
// via the :(exclude) pathspecs. The returned text is git's stdout verbatim — whatever
// git emits flows through unfiltered. A consequence: a gitignored-but-force-added file
// is tracked, so git includes it in this commit-to-commit diff unless a configured
// glob excludes it; that path-based (never commit-based) behaviour is git's and is NOT
// special-cased.
//
// A normal EMPTY diff (e.g. the only change was CHANGELOG.md, .mint.toml or the release
// shim, now excluded) is NOT an error — the empty string is returned for the degenerate path downstream.
// A missing git binary is surfaced as a condition matching runner.ErrCommandNotFound
// (via errors.Is); any other non-zero git exit is surfaced as a wrapped error so an
// unexpected failure is never mistaken for an empty diff.
//
// AssembleDiff is the FORWARD-PATH wrapper: it builds `{lastTag}..HEAD` and delegates
// to AssembleRange so the exclusion machinery is shared with the regenerate path.
func (a *Assembler) AssembleDiff(ctx context.Context, lastTag string) (string, error) {
	return a.AssembleRange(ctx, forwardRange(lastTag))
}

// AssembleRange is AssembleDiff over an ARBITRARY git range — the regenerate fresh
// source (Phase 5) feeds it `{PreviousTag}..{Tag}` (5-3's DiffRange) instead of the
// forward `{lastTag}..HEAD`. Everything else is IDENTICAL: the range is diffed via
// `git diff --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff {range} -- . {excludePathspecs}` —
// the same pinned prefixes and --no-color/--no-ext-diff flags, and the SAME exclusion
// tiers: the built-in always-excludes, the configured diff_exclude globs, and the
// strategy-aware version_file decision — so the regenerate diff reproduces the forward
// path's source view.
//
// Exclusion is PATH-based (the :(exclude) pathspecs), NOT commit-based: a range that
// carries mint's release-bookkeeping commit is diffed in full and the bookkeeping
// PATHS (CHANGELOG.md + plain-mode version_file), .mint.toml and the release shim are dropped by the pathspecs — the
// commit is never subtracted as a commit. The returned text is git's stdout verbatim;
// an empty post-exclusion diff is NOT an error. A missing git binary matches
// runner.ErrCommandNotFound via errors.Is; any other non-zero exit is wrapped.
func (a *Assembler) AssembleRange(ctx context.Context, diffRange string) (string, error) {
	read, err := a.selection().read(ctx, diffRange)
	if err != nil {
		return "", fmt.Errorf("assembling release diff for %s: %w", diffRange, err)
	}
	args := append([]string{"diff", "--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--no-ext-diff"}, read...)
	res, err := a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", args...)
	if err != nil {
		return "", fmt.Errorf("assembling release diff for %s: %w", diffRange, err)
	}

	return res.Stdout, nil
}

// selection is what a's reads of a range read: its releasable less its exclusions as they
// stand, Exclude answers included.
func (a *Assembler) selection() selection {
	return selection{releasable: a.releasable, excludes: a.excludePathspecs(), renames: a.renames}
}

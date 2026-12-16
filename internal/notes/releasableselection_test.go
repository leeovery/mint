package notes_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/runner"
)

// A releasable's notes read its folder followed through renames: a whole-repo rename pass
// finds each rename across the folder's edge, and its outside side joins the folder's
// pathspec unless the exclusions leave out its inside side.

const releasableRoot = "/repo"

// renamePassArgs is the whole-repo rename pass a releasable's read of diffRange starts
// with.
func renamePassArgs(diffRange string) []string {
	return []string{"diff", "-M", "--name-status", "-z", diffRange}
}

// nulFields is fields as `git diff --name-status -z` writes them.
func nulFields(fields ...string) string {
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, "\x00") + "\x00"
}

// releasableReadTail is what every read of diffRange in releasable dir ends with, given the
// outside paths followed and the exclusions as anchored at the folder.
func releasableReadTail(diffRange, dir string, outside, excludes []string) []string {
	tail := []string{"-M", diffRange, "--", ":(top,literal)" + dir}
	for _, path := range outside {
		tail = append(tail, ":(top,literal)"+path)
	}
	return append(tail, excludes...)
}

// diffReadArgs is the notes diff's argv ending with tail.
func diffReadArgs(tail []string) []string {
	return slices.Concat([]string{"diff", "--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--no-ext-diff"}, tail)
}

// builtinReleasableExcludes are the built-in exclusions anchored at apps/v1: the changelog
// and the config literal, as neither holds a wildcard, and the release shim in default
// magic, its bracketed last character a wildcard matching only itself.
var builtinReleasableExcludes = []string{":(top,exclude,literal)apps/v1/CHANGELOG.md", ":(top,exclude,literal)apps/v1/.mint.toml", ":(top,exclude)apps/v1/releas[e]"}

func TestAssembleRange_InAReleasable_FollowsTheRenamesThatCrossTheFoldersEdge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		globs []string
		// excludes are the globs as anchored at the folder.
		excludes []string
		pass     string
		outside  []string
	}{
		{
			name:    "a rename into the releasable keeps both sides",
			pass:    nulFields("R100", "Ferry/App.swift", "apps/v1/Ferry/App.swift"),
			outside: []string{"Ferry/App.swift"},
		},
		{
			name:    "a rename out of the releasable keeps both sides",
			pass:    nulFields("R100", "apps/v1/notes.txt", "docs/notes.txt"),
			outside: []string{"docs/notes.txt"},
		},
		{
			name: "an unrelated change outside the releasable is dropped",
			pass: nulFields("M", "pipeline/run.py", "A", "design/logo.fig", "D", "old.sh"),
		},
		{
			name: "a rename that never touches the releasable is dropped",
			pass: nulFields("R090", "pipeline/a.py", "pipeline/b.py"),
		},
		{
			name: "a rename inside the releasable needs no other side",
			pass: nulFields("R100", "apps/v1/a.swift", "apps/v1/b.swift"),
		},
		{
			name:    "a folder sharing the releasable's name as a prefix is outside it",
			pass:    nulFields("R100", "apps/v10/a.swift", "apps/v1/a.swift"),
			outside: []string{"apps/v10/a.swift"},
		},
		{
			name: "the root changelog moving to the releasable's stays out, both sides",
			pass: nulFields("R100", "CHANGELOG.md", "apps/v1/CHANGELOG.md"),
		},
		{
			name: "the root config moving to the releasable's stays out, both sides",
			pass: nulFields("R100", ".mint.toml", "apps/v1/.mint.toml"),
		},
		{
			name: "the root release shim moving to the releasable's stays out, both sides",
			pass: nulFields("R100", "release", "apps/v1/release"),
		},
		{
			name:    "a folder named release moving into the releasable keeps both sides",
			pass:    nulFields("R100", "tools/release/build.sh", "apps/v1/release/build.sh"),
			outside: []string{"tools/release/build.sh"},
		},
		{
			name:     "an excluded side inside the releasable drops a rename out of it",
			globs:    []string{"scratch/"},
			excludes: []string{":(top,exclude,literal)apps/v1/scratch/"},
			pass:     nulFields("R100", "apps/v1/scratch/n.txt", "attic/n.txt"),
		},
		{
			name: "every change is read in step, whatever its number of paths",
			pass: nulFields(
				"M", "apps/v1/a.swift",
				"R100", "x/y.swift", "apps/v1/y.swift",
				"D", "z.swift",
				"C075", "apps/v1/b.swift", "c/b.swift",
				"R100", "apps/v1/q.swift", "w/q.swift",
				"A", "apps/v1/new.swift",
			),
			outside: []string{"x/y.swift", "w/q.swift"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			const diffRange = "apps/v1/v0.3.3..HEAD"
			r := runner.NewFakeRunner()
			r.SeedCall("git", renamePassArgs(diffRange), runner.ScriptedCall{Result: runner.Result{Stdout: tt.pass}})
			r.Seed("git", runner.Result{}, nil)
			releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}

			if _, err := notes.NewAssembler(r, releasable, notes.ExcludeConfig{Globs: tt.globs}).AssembleRange(t.Context(), diffRange); err != nil {
				t.Fatalf("AssembleRange returned unexpected error: %v", err)
			}

			assertReads(t, r, [][]string{
				renamePassArgs(diffRange),
				diffReadArgs(releasableReadTail(diffRange, "apps/v1", tt.outside, slices.Concat(builtinReleasableExcludes, tt.excludes))),
			})
		})
	}
}

func TestAssembleRange_InAReleasable_MatchesAGlobAsAtTheRoot_StarCrossingFolders(t *testing.T) {
	t.Parallel()

	// At the root `*.md` leaves out docs/x.md, * crossing "/"; in a releasable the same
	// glob leaves out apps/v1/docs/x.md, so a rename bringing it in is not followed.
	tests := []struct {
		name    string
		glob    string
		outside []string
	}{
		{name: "*.md leaves out a markdown file in a subfolder", glob: "*.md"},
		{name: "*.txt leaves it in", glob: "*.txt", outside: []string{"docs/x.md"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			const diffRange = "v1.0.0..v1.1.0"
			r := runner.NewFakeRunner()
			r.SeedCall("git", renamePassArgs(diffRange), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields("R100", "docs/x.md", "apps/v1/docs/x.md")}})
			r.Seed("git", runner.Result{}, nil)
			releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}

			if _, err := notes.NewAssembler(r, releasable, notes.ExcludeConfig{Globs: []string{tt.glob}}).AssembleRange(t.Context(), diffRange); err != nil {
				t.Fatalf("AssembleRange returned unexpected error: %v", err)
			}

			excludes := append(slices.Clone(builtinReleasableExcludes), ":(top,exclude)apps/v1/"+tt.glob)
			assertReads(t, r, [][]string{
				renamePassArgs(diffRange),
				diffReadArgs(releasableReadTail(diffRange, "apps/v1", tt.outside, excludes)),
			})
		})
	}
}

func TestAssembleRange_InAReleasable_CleansEachSpecBeforeAnchoringIt(t *testing.T) {
	t.Parallel()

	// git cleans a spec at the root but not under top, so a releasable's spec is cleaned
	// before it is anchored, a trailing "/" kept and "." the folder itself: the
	// renames followed are judged by the spec git matches.
	tests := []struct {
		name     string
		glob     string
		anchored string
		outside  []string
	}{
		{name: "a leading ./ goes", glob: "./vendor", anchored: ":(top,exclude,literal)apps/v1/vendor", outside: []string{"notes/a.txt"}},
		{name: "a doubled / is one", glob: "docs//sub", anchored: ":(top,exclude,literal)apps/v1/docs/sub", outside: []string{"lib/x.go"}},
		{name: "a trailing / stays", glob: "vendor/", anchored: ":(top,exclude,literal)apps/v1/vendor/", outside: []string{"notes/a.txt"}},
		{name: ". is the folder itself", glob: ".", anchored: ":(top,exclude,literal)apps/v1"},
		{name: "a wildcard spec is cleaned too", glob: "./*.go", anchored: ":(top,exclude)apps/v1/*.go", outside: []string{"notes/a.txt"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			const diffRange = "v1.0.0..HEAD"
			r := runner.NewFakeRunner()
			r.SeedCall("git", renamePassArgs(diffRange), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(
				"R100", "lib/x.go", "apps/v1/vendor/x.go",
				"R100", "notes/a.txt", "apps/v1/docs/sub/a.txt",
			)}})
			r.Seed("git", runner.Result{}, nil)
			releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}

			if _, err := notes.NewAssembler(r, releasable, notes.ExcludeConfig{Globs: []string{tt.glob}}).AssembleRange(t.Context(), diffRange); err != nil {
				t.Fatalf("AssembleRange returned unexpected error: %v", err)
			}

			assertReads(t, r, [][]string{
				renamePassArgs(diffRange),
				diffReadArgs(releasableReadTail(diffRange, "apps/v1", tt.outside, append(slices.Clone(builtinReleasableExcludes), tt.anchored))),
			})
		})
	}
}

func TestAssembleRange_AtTheRoot_KeepsEachSpecAsWritten(t *testing.T) {
	t.Parallel()

	// git cleans a spec at the root itself, so the root's are given as configured.
	const diffRange = "v1.0.0..HEAD"
	r := runner.NewFakeRunner()
	r.Seed("git", runner.Result{}, nil)

	if _, err := notes.NewAssembler(r, gitrepo.Releasable{Root: releasableRoot}, notes.ExcludeConfig{Globs: []string{"./vendor", "docs//sub", "vendor/"}}).AssembleRange(t.Context(), diffRange); err != nil {
		t.Fatalf("AssembleRange returned unexpected error: %v", err)
	}

	assertReads(t, r, [][]string{diffReadArgs([]string{
		diffRange, "--", ".",
		":(exclude)CHANGELOG.md", ":(exclude).mint.toml", ":(exclude)releas[e]", ":(exclude)./vendor", ":(exclude)docs//sub", ":(exclude)vendor/",
	})})
}

func TestNotesReads_InAFolderWithAGlobCharacter_AnchorEachExclusionAsGitMatchesIt(t *testing.T) {
	t.Parallel()

	// After one rename pass, the diff and the Change Map's two reads each read the
	// folder literally, the followed rename beside it, and every exclusion anchored at
	// the folder: the built-ins, the configured globs, then the plain-mode version file,
	// all relative to the folder. A spec with no wildcard is literal, so build/ still
	// takes in the folder's contents and the rename into it is not followed; one with a
	// wildcard keeps default magic, the folder's glob characters escaped. Every read
	// runs at the repo root.
	const diffRange = "apps/v[1]/v0.3.3..apps/v[1]/v0.3.4"
	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs(diffRange), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(
		"R100", "Ferry/App.swift", "apps/v[1]/Ferry/App.swift",
		"R100", "notes/plan.md", "apps/v[1]/docs/plan.md",
		"R100", "tmp/app.o", "apps/v[1]/build/app.o",
	)}})
	r.Seed("git", runner.Result{}, nil)
	releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v[1]"}
	a := notes.NewAssembler(r, releasable, notes.ExcludeConfig{Globs: []string{"*.md", "build/"}, VersionFile: "release.txt"})

	if _, err := a.AssembleRange(t.Context(), diffRange); err != nil {
		t.Fatalf("AssembleRange returned unexpected error: %v", err)
	}
	if _, err := a.BuildChangeMapForRange(t.Context(), diffRange, config.DefaultMaxPromptBytes); err != nil {
		t.Fatalf("BuildChangeMapForRange returned unexpected error: %v", err)
	}

	tail := []string{
		"-M", diffRange, "--",
		":(top,literal)apps/v[1]",
		":(top,literal)Ferry/App.swift",
		":(top,exclude,literal)apps/v[1]/CHANGELOG.md",
		":(top,exclude,literal)apps/v[1]/.mint.toml", `:(top,exclude)apps/v\[1]/releas[e]`,
		`:(top,exclude)apps/v\[1]/*.md`,
		":(top,exclude,literal)apps/v[1]/build/",
		":(top,exclude,literal)apps/v[1]/release.txt",
	}
	assertReads(t, r, [][]string{
		renamePassArgs(diffRange),
		diffReadArgs(tail),
		slices.Concat([]string{"diff", "--name-status"}, tail),
		slices.Concat([]string{"diff", "--numstat"}, tail),
	})
}

func TestAssembleRange_InAReleasable_AnExcludeAnswerJoinsTheNextRead(t *testing.T) {
	t.Parallel()

	// An Exclude answer at the check is a glob relative to the releasable: the next read
	// anchors it at the folder and stops following the rename it now leaves out, from
	// the renames the first read's pass found.
	const diffRange = "v1.0.0..HEAD"
	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs(diffRange), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields("R100", "specs/a.md", "apps/v1/specs/a.md")}})
	r.Seed("git", runner.Result{}, nil)
	a := notes.NewAssembler(r, gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}, notes.ExcludeConfig{})

	if _, err := a.AssembleDiff(t.Context(), "v1.0.0"); err != nil {
		t.Fatalf("AssembleDiff returned unexpected error: %v", err)
	}
	a.Exclude("specs/")
	if _, err := a.AssembleDiff(t.Context(), "v1.0.0"); err != nil {
		t.Fatalf("AssembleDiff returned unexpected error: %v", err)
	}

	assertReads(t, r, [][]string{
		renamePassArgs(diffRange),
		diffReadArgs(releasableReadTail(diffRange, "apps/v1", []string{"specs/a.md"}, builtinReleasableExcludes)),
		diffReadArgs(releasableReadTail(diffRange, "apps/v1", nil, append(slices.Clone(builtinReleasableExcludes), ":(top,exclude,literal)apps/v1/specs/"))),
	})
}

func TestNotesReads_InAReleasable_ShareOneRenamePassPerRange(t *testing.T) {
	t.Parallel()

	// The diff, the Change Map's two reads and the commit subjects over one range share
	// its pass; another range has a pass of its own.
	const forward, released = "v1.0.0..HEAD", "v0.9.0..v1.0.0"
	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs(forward), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields("R100", "Ferry/a.swift", "apps/v1/a.swift")}})
	r.SeedCall("git", renamePassArgs(released), runner.ScriptedCall{})
	r.Seed("git", runner.Result{}, nil)
	a := notes.NewAssembler(r, gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}, notes.ExcludeConfig{})

	if _, err := a.AssembleDiff(t.Context(), "v1.0.0"); err != nil {
		t.Fatalf("AssembleDiff returned unexpected error: %v", err)
	}
	if _, err := a.BuildChangeMap(t.Context(), "v1.0.0", config.DefaultMaxPromptBytes); err != nil {
		t.Fatalf("BuildChangeMap returned unexpected error: %v", err)
	}
	if _, err := notes.NoAIBody(t.Context(), a, "v1.0.0"); err != nil {
		t.Fatalf("NoAIBody returned unexpected error: %v", err)
	}
	if _, err := a.AssembleRange(t.Context(), released); err != nil {
		t.Fatalf("AssembleRange returned unexpected error: %v", err)
	}

	tail := releasableReadTail(forward, "apps/v1", []string{"Ferry/a.swift"}, builtinReleasableExcludes)
	assertReads(t, r, [][]string{
		renamePassArgs(forward),
		diffReadArgs(tail),
		slices.Concat([]string{"diff", "--name-status"}, tail),
		slices.Concat([]string{"diff", "--numstat"}, tail),
		{"log", "--format=%s", forward, "--", ":(top,literal)apps/v1", ":(top,literal)Ferry/a.swift"},
		renamePassArgs(released),
		diffReadArgs(releasableReadTail(released, "apps/v1", nil, builtinReleasableExcludes)),
	})
}

func TestAssembleRange_InAReleasable_AFailedRenamePassFailsTheRead(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs("v1.0.0..HEAD"), runner.ScriptedCall{Result: runner.Result{ExitCode: 128, Stderr: "fatal: bad revision"}, Err: errors.New("exit status 128")})
	a := notes.NewAssembler(r, gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}, notes.ExcludeConfig{})

	_, err := a.AssembleDiff(t.Context(), "v1.0.0")
	if err == nil {
		t.Fatal("AssembleDiff returned no error, want the rename pass's")
	}
	if got := len(r.Invocations()); got != 1 {
		t.Errorf("git calls = %d, want 1: no diff is read without the pass", got)
	}
}

// assertReads fails unless r ran exactly want, in order, each a git call at the repo
// root.
func assertReads(t *testing.T, r *runner.FakeRunner, want [][]string) {
	t.Helper()
	invs := r.Invocations()
	if len(invs) != len(want) {
		t.Fatalf("calls = %d, want %d: %v", len(invs), len(want), invs)
	}
	for i, inv := range invs {
		if inv.Name != "git" || !slices.Equal(inv.Args, want[i]) {
			t.Errorf("call %d = %s %q, want git %q", i, inv.Name, inv.Args, want[i])
		}
		if inv.Dir != releasableRoot {
			t.Errorf("call %d ran in %q, want the repo root %q", i, inv.Dir, releasableRoot)
		}
	}
}

package notes_test

import (
	"fmt"
	"slices"
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/runner"
)

func TestBuildChangeMap_InAReleasable_GroupsByTheReleasablesOwnFolders(t *testing.T) {
	t.Parallel()

	// Every path in the releasable is grouped relative to its folder, so the areas, new
	// packages and top-level entries are the releasable's own rather than one apps/ area; a
	// rename into the releasable from outside it names both its sides from the repo root.
	// The rename's churn, in git's numstat rename notation, counts at its new path.
	nameStatus := "A\tapps/v1/Widget/w.swift\n" +
		"A\tapps/v1/Widget/x.swift\n" +
		"M\tapps/v1/Sources/a.swift\n" +
		"R100\tFerry/c.swift\tapps/v1/Sources/c.swift\n" +
		"A\tapps/v1/README.md\n" +
		"D\tapps/v1/Old/gone.swift\n"
	numstat := "10\t2\tapps/v1/Sources/a.swift\n" +
		"5\t0\tapps/v1/Widget/w.swift\n" +
		"3\t0\tapps/v1/Widget/x.swift\n" +
		"3\t0\tapps/v1/README.md\n" +
		"4\t1\t{Ferry => apps/v1/Sources}/c.swift\n"
	r := runner.NewFakeRunner()
	r.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: nulFields("R100", "Ferry/c.swift", "apps/v1/Sources/c.swift")}},
		runner.ScriptedCall{Result: runner.Result{Stdout: nameStatus}},
		runner.ScriptedCall{Result: runner.Result{Stdout: numstat}},
	)
	releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}

	got, err := notes.NewAssembler(r, releasable, notes.ExcludeConfig{}).BuildChangeMap(t.Context(), "apps/v1/v0.3.3", config.DefaultMaxPromptBytes)
	if err != nil {
		t.Fatalf("BuildChangeMap returned unexpected error: %v", err)
	}

	want := "Structural novelty:\n" +
		"  New package/dir: Widget/\n" +
		"  Renamed: Ferry/c.swift -> apps/v1/Sources/c.swift\n" +
		"  Removed: Old/gone.swift\n" +
		"Churn by area (largest first):\n" +
		"  Sources/: 17 lines\n" +
		"  Widget/: 8 lines\n" +
		"  README.md: 3 lines\n" +
		"Notable files:\n" +
		"  New top-level: README.md\n" +
		"  Largest file: Sources/a.swift (12 lines)"
	if got != want {
		t.Errorf("change map =\n%s\nwant\n%s", got, want)
	}
}

func TestBuildChangeMap_InAReleasable_NamesARenameAcrossItsEdgeFromTheRoot(t *testing.T) {
	t.Parallel()

	// Ferry's move: Ferry/ into apps/v1/ under its own name, so each file made relative
	// to the releasable reads the same as where it came from. A rename across the edge
	// names both its sides from the repo root, either way across; one wholly inside the
	// releasable stays relative to its folder.
	nameStatus := "R100\tFerry/f1.swift\tapps/v1/Ferry/f1.swift\n" +
		"R100\tapps/v1/Notes/n.md\tNotes/n.md\n" +
		"R100\tapps/v1/a.swift\tapps/v1/b.swift\n"
	r := runner.NewFakeRunner()
	r.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(
			"R100", "Ferry/f1.swift", "apps/v1/Ferry/f1.swift",
			"R100", "apps/v1/Notes/n.md", "Notes/n.md",
			"R100", "apps/v1/a.swift", "apps/v1/b.swift",
		)}},
		runner.ScriptedCall{Result: runner.Result{Stdout: nameStatus}},
		runner.ScriptedCall{Result: runner.Result{Stdout: ""}},
	)
	releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}

	got, err := notes.NewAssembler(r, releasable, notes.ExcludeConfig{}).BuildChangeMap(t.Context(), "apps/v1/v0.3.3", config.DefaultMaxPromptBytes)
	if err != nil {
		t.Fatalf("BuildChangeMap returned unexpected error: %v", err)
	}

	want := "Structural novelty:\n" +
		"  Renamed: Ferry/f1.swift -> apps/v1/Ferry/f1.swift\n" +
		"  Renamed: apps/v1/Notes/n.md -> Notes/n.md\n" +
		"  Renamed: a.swift -> b.swift"
	if got != want {
		t.Errorf("change map =\n%s\nwant\n%s", got, want)
	}
}

// moves is n renames, from fromFormat to toFormat each given the file's index.
func moves(n int, fromFormat, toFormat string) [][2]string {
	out := make([][2]string, 0, n)
	for i := range n {
		out = append(out, [2]string{fmt.Sprintf(fromFormat, i), fmt.Sprintf(toFormat, i)})
	}
	return out
}

func TestBuildChangeMap_InAReleasable_CondensesAMoveAcrossItsEdgeByBothFolders(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		moves [][2]string
		want  string
	}{
		{
			// Ferry's move: 40 files from the root's Ferry/ into apps/v1/Ferry/, and 3 out
			// of apps/v1/Docs/ to the root's Docs/, each summed up between the two folders
			// named from the root, apart from the 3 renames within apps/v1/Ferry/, which
			// keep their own run under Ferry/.
			name: "Ferry's move",
			moves: slices.Concat(
				moves(40, "Ferry/f%02d.swift", "apps/v1/Ferry/f%02d.swift"),
				moves(3, "apps/v1/Docs/d%d.md", "Docs/d%d.md"),
				moves(3, "apps/v1/Ferry/old%d.swift", "apps/v1/Ferry/new%d.swift"),
			),
			want: "Structural novelty:\n" +
				"  Moved in: 40 files from Ferry/ to apps/v1/Ferry/\n" +
				"  Moved out: 3 files from apps/v1/Docs/ to Docs/\n" +
				"  Renamed: 3 files under Ferry/",
		},
		{
			// A sibling's folder is named down to where its path leaves the releasable's,
			// never by the apps/ the two share.
			name: "a sibling's move",
			moves: slices.Concat(
				moves(40, "apps/v2/Shared/s%02d.swift", "apps/v1/Shared/s%02d.swift"),
				moves(3, "apps/v1/Lib/l%d.swift", "apps/v3/Lib/l%d.swift"),
			),
			want: "Structural novelty:\n" +
				"  Moved in: 40 files from apps/v2/ to apps/v1/Shared/\n" +
				"  Moved out: 3 files from apps/v1/Lib/ to apps/v3/",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var nameStatus string
			var pass []string
			for _, m := range tc.moves {
				nameStatus += "R100\t" + m[0] + "\t" + m[1] + "\n"
				pass = append(pass, "R100", m[0], m[1])
			}
			r := runner.NewFakeRunner()
			r.SeedSequence("git",
				runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(pass...)}},
				runner.ScriptedCall{Result: runner.Result{Stdout: nameStatus}},
				runner.ScriptedCall{Result: runner.Result{Stdout: ""}},
			)
			releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}

			got, err := notes.NewAssembler(r, releasable, notes.ExcludeConfig{}).BuildChangeMap(t.Context(), "apps/v1/v0.3.3", 600)
			if err != nil {
				t.Fatalf("BuildChangeMap returned unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("change map =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

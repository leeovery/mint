package notes_test

import (
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/runner"
)

func TestBuildChangeMap_InAPart_GroupsByThePartsOwnFolders(t *testing.T) {
	t.Parallel()

	// Every path in the part is grouped relative to its folder, so the areas, new
	// packages and top-level entries are the part's own rather than one apps/ area; a
	// rename's source outside the part keeps its full path. The rename's churn, in
	// git's numstat rename notation, counts at its new path.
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
	part := gitrepo.Part{Root: partRoot, Dir: "apps/v1"}

	got, err := notes.NewAssembler(r, part, notes.ExcludeConfig{}).BuildChangeMap(t.Context(), "apps/v1/v0.3.3", config.DefaultMaxPromptBytes)
	if err != nil {
		t.Fatalf("BuildChangeMap returned unexpected error: %v", err)
	}

	want := "Structural novelty:\n" +
		"  New package/dir: Widget/\n" +
		"  Renamed: Ferry/c.swift -> Sources/c.swift\n" +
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

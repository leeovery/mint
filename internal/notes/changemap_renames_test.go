package notes_test

import (
	"strings"
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
)

func TestBuildChangeMap_CountsARenamesChurnAtItsNewPath(t *testing.T) {
	t.Parallel()

	// Without -z git's numstat prints a rename in one field, the releasable the two paths
	// share outside braces around what differs; the churn counts at the new path, as
	// name-status keys the rename.
	tests := []struct {
		name       string
		nameStatus string
		numstat    string
		newPath    string
		area       string
	}{
		{
			name:       "a move into a folder",
			nameStatus: "R100\tFerry/f1.swift\tapps/v1/Ferry/f1.swift",
			numstat:    "4\t1\t{Ferry => apps/v1/Ferry}/f1.swift",
			newPath:    "apps/v1/Ferry/f1.swift",
			area:       "apps/",
		},
		{
			name:       "a folder added in front",
			nameStatus: "R100\tutil.go\tlib/util.go",
			numstat:    "4\t1\t{ => lib}/util.go",
			newPath:    "lib/util.go",
			area:       "lib/",
		},
		{
			name:       "a folder taken out of the middle",
			nameStatus: "R100\tsrc/old/b.go\tsrc/b.go",
			numstat:    "4\t1\tsrc/{old => }/b.go",
			newPath:    "src/b.go",
			area:       "src/",
		},
		{
			name:       "nothing shared",
			nameStatus: "R100\tdocs/a.md\tguide/a.md",
			numstat:    "4\t1\tdocs/a.md => guide/a.md",
			newPath:    "guide/a.md",
			area:       "guide/",
		},
		{
			name:       "a brace in the shared releasable",
			nameStatus: "R100\tx{y/a/c.go\tx{y/b/c.go",
			numstat:    "4\t1\tx{y/{a => b}/c.go",
			newPath:    "x{y/b/c.go",
			area:       "x{y/",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := seedChangeMapGit(t, tt.nameStatus+"\n", tt.numstat+"\n")

			got, err := notes.NewAssembler(r, gitrepo.Releasable{Root: "/repo"}, notes.ExcludeConfig{}).BuildChangeMap(t.Context(), "v1.0.0", config.DefaultMaxPromptBytes)
			if err != nil {
				t.Fatalf("BuildChangeMap returned unexpected error: %v", err)
			}
			for _, want := range []string{
				"Churn by area (largest first):\n  " + tt.area + ": 5 lines\n",
				"Largest file: " + tt.newPath + " (5 lines)",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("change map =\n%s\nwant it to hold %q", got, want)
				}
			}
		})
	}
}

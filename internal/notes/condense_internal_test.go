package notes

import (
	"fmt"
	"slices"
	"testing"
)

// Runs tied on size, kind and folder rank by the folder a move went to, so two moves
// in from one folder, or out to two, collapse in the same order every run.
func TestRankRuns_TiedMovesRankByTheFolderTheyWentTo(t *testing.T) {
	t.Parallel()

	runs := []runKey{
		{kind: "Moved out", folder: "apps/v1/Docs", to: "Guides"},
		{kind: "Moved in", folder: "Ferry", to: "apps/v1/B"},
		{kind: "Moved out", folder: "apps/v1/Docs", to: "Docs"},
		{kind: "Moved in", folder: "Ferry", to: "apps/v1/A"},
	}
	var lines []foldLine
	for _, run := range runs {
		for i := range 2 {
			text := fmt.Sprintf("Renamed: %s/a-long-file-name-%d.swift -> %s/a-long-file-name-%d.swift", run.folder, i, run.to, i)
			lines = append(lines, foldLine{text: text, run: run})
		}
	}
	want := []runKey{
		{kind: "Moved in", folder: "Ferry", to: "apps/v1/A"},
		{kind: "Moved in", folder: "Ferry", to: "apps/v1/B"},
		{kind: "Moved out", folder: "apps/v1/Docs", to: "Docs"},
		{kind: "Moved out", folder: "apps/v1/Docs", to: "Guides"},
	}

	for range 200 {
		var got []runKey
		for _, run := range rankRuns(lines, summarizeNoveltyRun) {
			got = append(got, run.key)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("rankRuns order = %+v, want %+v", got, want)
		}
	}
}

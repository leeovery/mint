package notes_test

import (
	"fmt"
	"slices"
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
)

// A part's exclusion check lists, asks about and matches each changed path by its side
// inside the part, relative to its folder, as the part's keep list and the globs its
// answers record are written.

func TestExclusionCheck_InAPart_ListsEachPathByItsSideInsideThePart(t *testing.T) {
	t.Parallel()

	source := modifiedFileDiff("apps/v1/Sources/export.swift", "+func export() {}\n")
	movedIn := renamedFileDiff("Legacy/old.swift", "apps/v1/Sources/old.swift")
	movedOut := renamedFileDiff("apps/v1/scratch/n.txt", "attic/n.txt")
	movedWithin := renamedFileDiff("apps/v1/a.swift", "apps/v1/b.swift")
	outside := modifiedFileDiff("pipeline/run.py", "+run()\n")
	tr := &recordingTransport{body: "none"}

	check := notes.NewExclusionCheck(tr, nil, nil).ForPart(gitrepo.Part{Root: partRoot, Dir: "apps/v1"})
	if _, err := check.Check(t.Context(), source+movedIn+movedOut+movedWithin+outside, config.DefaultMaxPromptBytes); err != nil {
		t.Fatalf("Check returned unexpected error: %v", err)
	}

	want := checkPrompt(
		fmt.Sprintf("- Sources/export.swift (modified, %d B)", len(source)),
		fmt.Sprintf("- Sources/old.swift (renamed from Legacy/old.swift to apps/v1/Sources/old.swift, %d B)", len(movedIn)),
		fmt.Sprintf("- b.swift (renamed from a.swift, %d B)", len(movedWithin)),
		fmt.Sprintf("- scratch/n.txt (renamed from apps/v1/scratch/n.txt to attic/n.txt, %d B)", len(movedOut)),
	)
	if got := tr.lastPrompt(t); got != want {
		t.Errorf("check prompt =\n%s\nwant\n%s", got, want)
	}
}

func TestExclusionCheck_InAPart_MatchesItsKeepListAndSuggestionsRelativeToTheFolder(t *testing.T) {
	t.Parallel()

	// The keep list's docs/api/ covers apps/v1/docs/api/; the AI's docs/design/
	// suggestion is matched, paused on and answered as the part-relative glob, and
	// what it would take out is named relative to the folder too.
	design := addedFileDiff("apps/v1/docs/design/export.md", "+# Export design\n")
	api := addedFileDiff("apps/v1/docs/api/export.md", "+# Export API\n")
	source := modifiedFileDiff("apps/v1/Sources/export.swift", "+func export() {}\n")
	pauses := &recordedPauses{answer: notes.AnswerExclude}
	tr := &recordingTransport{body: "docs/design/: design documents\napps/v1/Sources/: the part's path from the root\n"}

	check := notes.NewExclusionCheck(tr, []string{"docs/api/"}, nil).WithPauses(pauses).ForPart(gitrepo.Part{Root: partRoot, Dir: "apps/v1"})
	excluded, err := check.Check(t.Context(), design+api+source, config.DefaultMaxPromptBytes)
	if err != nil {
		t.Fatalf("Check returned unexpected error: %v", err)
	}

	if want := []string{"docs/design/"}; !slices.Equal(excluded, want) {
		t.Errorf("excluded = %q, want %q: only a glob relative to the part matches its paths", excluded, want)
	}
	if len(pauses.matches) != 1 {
		t.Fatalf("pauses = %d, want 1", len(pauses.matches))
	}
	if got, want := pauses.matches[0].Paths, []string{"docs/design/export.md"}; !slices.Equal(got, want) {
		t.Errorf("paths the suggestion matches = %q, want %q", got, want)
	}
	wantPrompt := checkPrompt(
		fmt.Sprintf("- Sources/export.swift (modified, %d B)", len(source)),
		fmt.Sprintf("- docs/design/export.md (added, %d B)", len(design)),
	)
	if got := tr.lastPrompt(t); got != wantPrompt {
		t.Errorf("check prompt =\n%s\nwant\n%s", got, wantPrompt)
	}
}

func TestExclusionCheck_InAPart_SpellsOutAMoveIntoItUnderItsOwnName(t *testing.T) {
	t.Parallel()

	// Ferry's move: Ferry/f1.swift into apps/v1/ under its own name. Its listed path,
	// relative to the part as the globs that match it are, reads the same as where it
	// came from, so its change names both sides from the repo root.
	movedIn := renamedFileDiff("Ferry/f1.swift", "apps/v1/Ferry/f1.swift")
	tr := &recordingTransport{body: "none"}

	check := notes.NewExclusionCheck(tr, nil, nil).ForPart(gitrepo.Part{Root: partRoot, Dir: "apps/v1"})
	if _, err := check.Check(t.Context(), movedIn, config.DefaultMaxPromptBytes); err != nil {
		t.Fatalf("Check returned unexpected error: %v", err)
	}

	want := checkPrompt(fmt.Sprintf("- Ferry/f1.swift (renamed from Ferry/f1.swift to apps/v1/Ferry/f1.swift, %d B)", len(movedIn)))
	if got := tr.lastPrompt(t); got != want {
		t.Errorf("check prompt =\n%s\nwant\n%s", got, want)
	}
}

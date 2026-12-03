package notes_test

import (
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
)

// A part's [release].prompt and the file form of its [release].context are read from
// its folder; a context whose path climbs out of the folder is read as the literal
// string, as a context naming no file always is.

func TestResolveInstructions_InAPart_ReadTheFilesInItsFolder(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, root, "prompt.md", "the root's prompt")
	writeFile(t, root, "apps/v1/prompt.md", "the part's prompt")
	writeFile(t, root, "context.md", "the root's context")
	writeFile(t, root, "apps/v1/context.md", "the part's context")
	part := gitrepo.Part{Root: root, Dir: "apps/v1"}

	prompt, err := notes.ResolveInstructionsForPart(part, config.Release{Prompt: "prompt.md"})
	if err != nil {
		t.Fatalf("ResolveInstructionsForPart returned unexpected error: %v", err)
	}
	if prompt != "the part's prompt" {
		t.Errorf("prompt = %q, want the part's prompt file", prompt)
	}

	withContext, err := notes.ResolveInstructionsForPart(part, config.Release{Context: "context.md"})
	if err != nil {
		t.Fatalf("ResolveInstructionsForPart returned unexpected error: %v", err)
	}
	if !strings.HasPrefix(withContext, notes.DefaultPrompt) || !strings.HasSuffix(withContext, "\n\nthe part's context") {
		t.Errorf("instructions = %q, want the default prompt with the part's context file", withContext)
	}
}

func TestResolveInstructions_AContextClimbingOutOfThePart_IsTheLiteralString(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, root, "apps/shared.md", "a file the part doesn't own")
	writeFile(t, root, "apps/v1/.keep", "")

	tests := []struct {
		name    string
		context string
	}{
		{name: "a path climbing to a sibling", context: "../shared.md"},
		{name: "a path climbing through the folder", context: "docs/../../shared.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := notes.ResolveInstructionsForPart(gitrepo.Part{Root: root, Dir: "apps/v1"}, config.Release{Context: tt.context})
			if err != nil {
				t.Fatalf("ResolveInstructionsForPart returned unexpected error: %v", err)
			}
			if !strings.HasSuffix(got, "\n\n"+tt.context) || strings.Contains(got, "a file the part doesn't own") {
				t.Errorf("instructions = %q, want %q injected as a literal string", got, tt.context)
			}
		})
	}
}

func TestResolveInstructions_ForARepoReleasedWhole_StillReadsAClimbingContextFile(t *testing.T) {
	t.Parallel()

	// The climb rule is a part's alone: a repo released whole reads the file a
	// climbing context names, as it always has.
	parent := t.TempDir()
	writeFile(t, parent, "shared.md", "the shared context")
	root := filepath.Join(parent, "repo")
	writeFile(t, root, ".keep", "")

	got, err := notes.ResolveInstructionsForPart(gitrepo.Part{Root: root}, config.Release{Context: "../shared.md"})
	if err != nil {
		t.Fatalf("ResolveInstructionsForPart returned unexpected error: %v", err)
	}
	if !strings.HasSuffix(got, "\n\nthe shared context") {
		t.Errorf("instructions = %q, want the climbing context file read", got)
	}
}

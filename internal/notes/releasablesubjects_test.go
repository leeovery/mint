package notes_test

import (
	"context"
	"testing"

	"mint/internal/ai"
	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/runner"
)

// A releasable's commit subjects are those of the commits that touch what its diff reads:
// the log takes the folder and the outside side of each rename the diff follows as
// root-anchored literal pathspecs, with no exclusions, and runs at the repo root.

func TestCommitSubjects_InAReleasable_ListTheCommitsThatTouchWhatItsDiffReads(t *testing.T) {
	t.Parallel()

	// The edit to Ferry/App.swift before it moved into the folder is in the diff, so the
	// log reads Ferry/App.swift too. docs/x.md moving in is left out by *.md, so its
	// old path is not read; nor is the exclusion itself, as a whole repo's log has none.
	releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v[1]"}
	exclude := notes.ExcludeConfig{Globs: []string{"*.md"}}
	tests := []struct {
		name     string
		revRange string
		list     func(context.Context, *notes.Assembler) (string, error)
	}{
		{
			name:     "--no-ai since the last tag",
			revRange: "apps/v[1]/v0.3.3..HEAD",
			list: func(ctx context.Context, a *notes.Assembler) (string, error) {
				return notes.NoAIBody(ctx, a, "apps/v[1]/v0.3.3")
			},
		},
		{
			name:     "on_notes_failure fallback since the last tag",
			revRange: "apps/v[1]/v0.3.3..HEAD",
			list: func(ctx context.Context, a *notes.Assembler) (string, error) {
				return notes.ResolveFailure(ctx, a, ai.ErrGenerationFailed, "apps/v[1]/v0.3.3", config.Release{OnNotesFailure: "fallback"})
			},
		},
		{
			name:     "a released version's own range",
			revRange: "apps/v[1]/v0.3.3..apps/v[1]/v0.3.4",
			list: func(ctx context.Context, a *notes.Assembler) (string, error) {
				return notes.VersionNoAIBody(ctx, a, "apps/v[1]/v0.3.3..apps/v[1]/v0.3.4", "apps/v[1]/v0.3.4")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.SeedCall("git", renamePassArgs(tt.revRange), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(
				"R100", "Ferry/App.swift", "apps/v[1]/Ferry/App.swift",
				"R100", "docs/x.md", "apps/v[1]/docs/x.md",
			)}})
			r.Seed("git", runner.Result{Stdout: "Move Ferry into the app\nEdit the app\n"}, nil)

			body, err := tt.list(t.Context(), notes.NewAssembler(r, releasable, exclude))
			if err != nil {
				t.Fatalf("listing the subjects returned unexpected error: %v", err)
			}
			if body != "Move Ferry into the app\nEdit the app\n" {
				t.Errorf("body = %q, want the releasable's subjects", body)
			}
			assertReads(t, r, [][]string{
				renamePassArgs(tt.revRange),
				{"log", "--format=%s", tt.revRange, "--", ":(top,literal)apps/v[1]", ":(top,literal)Ferry/App.swift"},
			})
		})
	}
}

func TestSelectBody_NoAIInAReleasable_ListsTheReleasablesCommitSubjectsFromTheDiffsPass(t *testing.T) {
	t.Parallel()

	// The Selector built for a releasable reads the releasable's diff and, under --no-ai,
	// the releasable's commit subjects, through the one rename pass the diff ran.
	const diffRange = "apps/v1/v0.3.3..HEAD"
	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs(diffRange), runner.ScriptedCall{})
	r.SeedCall("git", diffReadArgs(releasableReadTail(diffRange, "apps/v1", nil, builtinReleasableExcludes)),
		runner.ScriptedCall{Result: runner.Result{Stdout: modifiedFileDiff("apps/v1/a.swift", "+a\n")}})
	r.Seed("git", runner.Result{Stdout: "Add the widget\n"}, nil)
	releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}
	assembler := notes.NewAssembler(r, releasable, notes.ExcludeConfig{})
	selector := notes.NewSelector(notes.NewGenerator(assembler, &recordingTransport{}, releasable), assembler, releasable)

	body, kind, err := selector.SelectBody(t.Context(), notes.SelectState{LastTag: "apps/v1/v0.3.3", NoAI: true}, config.Config{MaxPromptBytes: config.DefaultMaxPromptBytes})
	if err != nil {
		t.Fatalf("SelectBody returned unexpected error: %v", err)
	}
	if kind != notes.KindNoAI || body != "Add the widget\n" {
		t.Errorf("body, kind = %q, %v, want the releasable's subjects under --no-ai", body, kind)
	}
	assertReads(t, r, [][]string{
		renamePassArgs(diffRange),
		diffReadArgs(releasableReadTail(diffRange, "apps/v1", nil, builtinReleasableExcludes)),
		{"log", "--format=%s", diffRange, "--", ":(top,literal)apps/v1"},
	})
}

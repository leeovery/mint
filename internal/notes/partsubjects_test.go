package notes_test

import (
	"context"
	"slices"
	"testing"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/runner"
)

// A part's commit subjects are those of the commits that touch its folder: the log
// takes the folder as a root-anchored literal pathspec and runs at the repo root.

func TestCommitSubjects_InAPart_ListOnlyTheCommitsThatTouchItsFolder(t *testing.T) {
	t.Parallel()

	part := gitrepo.Part{Root: partRoot, Dir: "apps/v[1]"}
	tests := []struct {
		name     string
		revRange string
		list     func(context.Context, runner.CommandRunner) (string, error)
	}{
		{
			name:     "--no-ai since the last tag",
			revRange: "apps/v[1]/v0.3.3..HEAD",
			list: func(ctx context.Context, r runner.CommandRunner) (string, error) {
				return notes.NoAIBodyForPart(ctx, r, part, "apps/v[1]/v0.3.3")
			},
		},
		{
			name:     "a released version's own range",
			revRange: "apps/v[1]/v0.3.3..apps/v[1]/v0.3.4",
			list: func(ctx context.Context, r runner.CommandRunner) (string, error) {
				return notes.VersionNoAIBodyForPart(ctx, r, part, "apps/v[1]/v0.3.3..apps/v[1]/v0.3.4", "apps/v[1]/v0.3.4")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.Seed("git", runner.Result{Stdout: "Add the widget\n"}, nil)

			body, err := tt.list(t.Context(), r)
			if err != nil {
				t.Fatalf("listing the subjects returned unexpected error: %v", err)
			}
			if body != "Add the widget\n" {
				t.Errorf("body = %q, want the part's subjects", body)
			}
			assertReads(t, r, [][]string{{"log", "--format=%s", tt.revRange, "--", ":(top,literal)apps/v[1]"}})
		})
	}
}

func TestSelectBody_NoAIInAPart_ListsThePartsCommitSubjects(t *testing.T) {
	t.Parallel()

	// The Selector built for a part reads the part's diff and, under --no-ai, the
	// part's commit subjects.
	const diffRange = "apps/v1/v0.3.3..HEAD"
	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs(diffRange), runner.ScriptedCall{})
	r.SeedCall("git", diffReadArgs(partReadTail(diffRange, "apps/v1", nil, builtinPartExcludes)),
		runner.ScriptedCall{Result: runner.Result{Stdout: modifiedFileDiff("apps/v1/a.swift", "+a\n")}})
	r.Seed("git", runner.Result{Stdout: "Add the widget\n"}, nil)
	part := gitrepo.Part{Root: partRoot, Dir: "apps/v1"}
	assembler := notes.NewAssemblerForPart(r, part, notes.ExcludeConfig{})
	selector := notes.NewSelectorForPart(notes.NewGeneratorForPart(assembler, &recordingTransport{}, part), assembler, r, part)

	body, kind, err := selector.SelectBody(t.Context(), notes.SelectState{LastTag: "apps/v1/v0.3.3", NoAI: true}, config.Config{MaxPromptBytes: config.DefaultMaxPromptBytes})
	if err != nil {
		t.Fatalf("SelectBody returned unexpected error: %v", err)
	}
	if kind != notes.KindNoAI || body != "Add the widget\n" {
		t.Errorf("body, kind = %q, %v, want the part's subjects under --no-ai", body, kind)
	}
	invs := r.Invocations()
	if got, want := invs[len(invs)-1].Args, []string{"log", "--format=%s", diffRange, "--", ":(top,literal)apps/v1"}; !slices.Equal(got, want) {
		t.Errorf("subjects read = %q, want %q", got, want)
	}
}

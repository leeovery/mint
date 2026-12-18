package notes_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/record"
	"mint/internal/runner"
)

// Each suggestion the exclusion check shows names the commits over the range the notes
// read that changed what its glob matches: read through the glob as a positive
// pathspec at the repo root, mint's own commits left out, oldest first, the first three
// named and the rest counted.

// commitsRead is the argv of the read of the commits behind a suggestion of pathspec
// over v1.0.0..HEAD.
func commitsRead(pathspec string) []string {
	return []string{"log", "--reverse", "--format=%s", "v1.0.0..HEAD", "--", pathspec}
}

// changedByRun runs a selector over releasable, its notes diff diff, whose check suggests
// answer and pauses on each suggestion, keeping it, git answering the commits read of
// pathspec with read and every other read but those scripted with nothing. It returns
// what each pause was shown and the git runner.
func changedByRun(t *testing.T, releasable gitrepo.Releasable, diff, answer, pathspec string, read runner.ScriptedCall, scripted ...runner.ScriptedCall) ([]notes.Matches, *runner.FakeRunner) {
	t.Helper()
	r := runner.NewFakeRunner()
	r.SeedCall("git", commitsRead(pathspec), read)
	r.SeedSequence("git", append(scripted, runner.ScriptedCall{Result: runner.Result{Stdout: diff}})...)
	r.SeedFallback("git", runner.Result{}, nil)
	tr := transportFunc(func(_ context.Context, prompt string) (string, error) {
		if strings.HasPrefix(prompt, checkPromptOpening) {
			return answer, nil
		}
		return "## notes\n", nil
	})
	pauses := &recordedPauses{answer: notes.AnswerKeep}
	assembler := notes.NewAssembler(r, releasable, notes.ExcludeConfig{})
	check := notes.NewExclusionCheck(tr, nil, nil).WithPauses(pauses).ForReleasable(releasable)
	sel := notes.NewSelector(notes.NewGenerator(assembler, tr, releasable), assembler, releasable).WithExclusionCheck(check)

	if _, _, err := sel.SelectBody(t.Context(), notes.SelectState{LastTag: "v1.0.0"}, normalCfg()); err != nil {
		t.Fatalf("SelectBody returned unexpected error: %v", err)
	}
	return pauses.matches, r
}

// subjectLines is subjects as git log --format=%s lists them, newest last as --reverse
// has it.
func subjectLines(subjects ...string) runner.ScriptedCall {
	return runner.ScriptedCall{Result: runner.Result{Stdout: strings.Join(subjects, "\n") + "\n"}}
}

func TestSelector_ExclusionCheck_NamesTheCommitsBehindASuggestion_ReadThroughItsGlobAtTheRoot(t *testing.T) {
	t.Parallel()

	root := gitrepo.Releasable{Root: "/repo"}
	diff := modifiedFileDiff("src/a.go", "+a\n") + addedFileDiff(".github/workflows/build.yml", "+on: workflow_call\n")
	matches, r := changedByRun(t, root, diff, ".github/workflows/: CI workflow configuration\n", ".github/workflows/",
		subjectLines("Label builds with Fabric's own annotations (#9)", "Pin the runner image"))

	want := []notes.Commits{{Subjects: []string{"Label builds with Fabric's own annotations (#9)", "Pin the runner image"}}}
	if got := commitsOf(matches); !reflect.DeepEqual(got, want) {
		t.Errorf("commits shown = %+v, want %+v", got, want)
	}
	assertCommitsReadAtRoot(t, r, ".github/workflows/")
}

func TestSelector_ExclusionCheck_InAReleasable_ReadsTheCommitsThroughItsGlobAnchoredAtTheFolder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, glob, pathspec string
	}{
		{name: "a folder", glob: "docs/design/", pathspec: ":(top,literal)apps/v1/docs/design/"},
		{name: "a wildcard, default magic", glob: "*.md", pathspec: ":(top)apps/v1/*.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}
			diff := modifiedFileDiff("apps/v1/Sources/export.swift", "+func export() {}\n") +
				addedFileDiff("apps/v1/docs/design/export.md", "+# Export design\n")
			renames := runner.ScriptedCall{} // the rename pass: none
			matches, r := changedByRun(t, releasable, diff, tc.glob+": design documents\n", tc.pathspec,
				subjectLines("Sketch the export design"), renames)

			want := []notes.Commits{{Subjects: []string{"Sketch the export design"}}}
			if got := commitsOf(matches); !reflect.DeepEqual(got, want) {
				t.Errorf("commits shown = %+v, want %+v", got, want)
			}
			assertCommitsReadAtRoot(t, r, tc.pathspec)
		})
	}
}

func TestSelector_ExclusionCheck_LeavesMintsOwnCommitsOutOfThoseItNames(t *testing.T) {
	t.Parallel()

	diff := addedFileDiff("docs/design/export.md", "+# Export design\n")
	matches, _ := changedByRun(t, gitrepo.Releasable{Root: "/repo"}, diff, "docs/design/: design documents\n", "docs/design/",
		subjectLines(
			"Sketch the export design",
			record.AnswersSubject("v1.0.1"),
			record.PreTagArtifactsSubject("v1.0.1"),
			record.RegenerateNotesSubject("v1.0.0"),
			"Add the retry diagram",
		))

	want := []notes.Commits{{Subjects: []string{"Sketch the export design", "Add the retry diagram"}}}
	if got := commitsOf(matches); !reflect.DeepEqual(got, want) {
		t.Errorf("commits shown = %+v, want %+v", got, want)
	}
}

func TestSelector_ExclusionCheck_NamesTheFirstThreeCommitsOldestFirstAndCountsTheRest(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		subjects []string
		want     notes.Commits
	}{
		{name: "three", subjects: []string{"one", "two", "three"}, want: notes.Commits{Subjects: []string{"one", "two", "three"}}},
		{name: "four", subjects: []string{"one", "two", "three", "four"}, want: notes.Commits{Subjects: []string{"one", "two", "three"}, More: 1}},
		{name: "six", subjects: []string{"one", "two", "three", "four", "five", "six"}, want: notes.Commits{Subjects: []string{"one", "two", "three"}, More: 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			diff := addedFileDiff("docs/design/export.md", "+# Export design\n")
			matches, _ := changedByRun(t, gitrepo.Releasable{Root: "/repo"}, diff, "docs/design/: design documents\n", "docs/design/",
				subjectLines(tc.subjects...))

			if got := commitsOf(matches); !reflect.DeepEqual(got, []notes.Commits{tc.want}) {
				t.Errorf("commits shown = %+v, want %+v", got, []notes.Commits{tc.want})
			}
		})
	}
}

func TestSelector_ExclusionCheck_AFailedCommitsReadShowsNoneAndTheCheckCarriesOn(t *testing.T) {
	t.Parallel()

	diff := addedFileDiff("docs/design/export.md", "+# Export design\n") + addedFileDiff("test/fixtures/a.json", "+{}\n")
	failed := runner.ScriptedCall{Result: runner.Result{Stderr: "fatal: bad revision"}, Err: errors.New("exit status 128")}
	matches, _ := changedByRun(t, gitrepo.Releasable{Root: "/repo"}, diff,
		"docs/design/: design documents\ntest/fixtures/: test data\n", "docs/design/", failed)

	if len(matches) != 2 {
		t.Fatalf("pauses = %d, want both suggestions asked about after the failed read", len(matches))
	}
	if got := matches[0].Commits; !reflect.DeepEqual(got, notes.Commits{}) {
		t.Errorf("commits shown after a failed read = %+v, want none", got)
	}
}

func commitsOf(matches []notes.Matches) []notes.Commits {
	commits := make([]notes.Commits, len(matches))
	for i, m := range matches {
		commits[i] = m.Commits
	}
	return commits
}

// assertCommitsReadAtRoot fails unless git read the commits through pathspec once, at
// the repo root.
func assertCommitsReadAtRoot(t *testing.T, r *runner.FakeRunner, pathspec string) {
	t.Helper()
	want := commitsRead(pathspec)
	reads := slices.DeleteFunc(r.Invocations(), func(inv runner.Invocation) bool { return !slices.Equal(inv.Args, want) })
	if len(reads) != 1 || reads[0].Dir != "/repo" {
		t.Errorf("commits reads = %+v, want one of git %q at /repo", reads, want)
	}
}

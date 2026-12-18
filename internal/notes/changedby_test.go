package notes_test

import (
	"context"
	"errors"
	"fmt"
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
// read that changed what its glob matches of what the notes still read: read through
// the glob as a positive pathspec, then the notes' exclusions and the run's Exclude
// answers so far, at the repo root, mint's own commits left out, oldest first, the
// first three named and the rest counted.

// rootExclusions are the built-in exclusions a repo released whole's reads carry.
var rootExclusions = []string{":(exclude)CHANGELOG.md", ":(exclude).mint.toml", ":(exclude)releas[e]"}

// releasableExclusions are the built-in exclusions apps/v1's reads carry.
var releasableExclusions = []string{
	":(top,exclude,literal)apps/v1/CHANGELOG.md", ":(top,exclude,literal)apps/v1/.mint.toml", ":(top,exclude)apps/v1/releas[e]",
}

// commitsRead is the argv of the read of the commits behind a suggestion over
// v1.0.0..HEAD through pathspecs.
func commitsRead(pathspecs ...string) []string {
	return append([]string{"log", "--reverse", "--format=%s", "v1.0.0..HEAD", "--"}, pathspecs...)
}

// changedBy is a selector run whose check pauses on each suggestion its answer makes.
type changedBy struct {
	releasable gitrepo.Releasable
	// diff is the notes diff the check reads.
	diff   string
	answer string
	// excludes are the diff_exclude globs the run loads.
	excludes []string
	// answers are the pauses' answers in turn, keep past them.
	answers []notes.Answer
	// reads answers the commits reads, each argv with its outcome.
	reads map[string]runner.ScriptedCall
	// scripted are git's reads ahead of the diff.
	scripted []runner.ScriptedCall
	// reports has the check report each suggestion, as an unattended run's does, in
	// place of pausing on it.
	reports bool
}

// run runs the selector, git answering each read the run scripts and every other with
// nothing, and returns what each pause or report was shown, the git runner and
// SelectBody's error.
func (c changedBy) run(t *testing.T) ([]notes.Matches, *runner.FakeRunner, error) {
	t.Helper()
	r := runner.NewFakeRunner()
	for argv, call := range c.reads {
		r.SeedCall("git", strings.Split(argv, "\x00"), call)
	}
	r.SeedSequence("git", append(slices.Clone(c.scripted), runner.ScriptedCall{Result: runner.Result{Stdout: c.diff}})...)
	r.SeedFallback("git", runner.Result{}, nil)
	tr := transportFunc(func(_ context.Context, prompt string) (string, error) {
		if strings.HasPrefix(prompt, checkPromptOpening) {
			return c.answer, nil
		}
		return "## notes\n", nil
	})
	pauses := &recordedPauses{answers: c.answers, answer: notes.AnswerKeep}
	var reported []notes.Matches
	assembler := notes.NewAssembler(r, c.releasable, notes.ExcludeConfig{Globs: c.excludes})
	check := notes.NewExclusionCheck(tr, nil, nil).ForReleasable(c.releasable)
	if c.reports {
		check = check.WithReport(func(_ notes.Suggestion, m notes.Matches) { reported = append(reported, m) })
	} else {
		check = check.WithPauses(pauses)
	}
	sel := notes.NewSelector(notes.NewGenerator(assembler, tr, c.releasable), assembler, c.releasable).WithExclusionCheck(check)

	_, _, err := sel.SelectBody(t.Context(), notes.SelectState{LastTag: "v1.0.0"}, normalCfg())
	if c.reports {
		return reported, r, err
	}
	return pauses.matches, r, err
}

// shown runs the selector, failing on its error, and returns what each pause was shown
// and the git runner.
func (c changedBy) shown(t *testing.T) ([]notes.Matches, *runner.FakeRunner) {
	t.Helper()
	matches, r, err := c.run(t)
	if err != nil {
		t.Fatalf("SelectBody returned unexpected error: %v", err)
	}
	return matches, r
}

// readOf keys the read of argv for changedBy's reads.
func readOf(argv []string) string {
	return strings.Join(argv, "\x00")
}

// subjectLines is subjects as git log --format=%s lists them, newest last as --reverse
// has it.
func subjectLines(subjects ...string) runner.ScriptedCall {
	return runner.ScriptedCall{Result: runner.Result{Stdout: strings.Join(subjects, "\n") + "\n"}}
}

var designDoc = addedFileDiff("docs/design/export.md", "+# Export design\n")

func TestSelector_ExclusionCheck_NamesTheCommitsBehindASuggestion_ReadThroughItsGlobAtTheRoot(t *testing.T) {
	t.Parallel()

	read := commitsRead(append([]string{":(top).github/workflows/"}, rootExclusions...)...)
	matches, r := changedBy{
		releasable: gitrepo.Releasable{Root: "/repo"},
		diff:       modifiedFileDiff("src/a.go", "+a\n") + addedFileDiff(".github/workflows/build.yml", "+on: workflow_call\n"),
		answer:     ".github/workflows/: CI workflow configuration\n",
		reads:      map[string]runner.ScriptedCall{readOf(read): subjectLines("Label builds with Fabric's own annotations (#9)", "Pin the runner image")},
	}.shown(t)

	want := []notes.Commits{{Subjects: []string{"Label builds with Fabric's own annotations (#9)", "Pin the runner image"}}}
	if got := commitsOf(matches); !reflect.DeepEqual(got, want) {
		t.Errorf("commits shown = %+v, want %+v", got, want)
	}
	assertCommitsReadAtRoot(t, r, "/repo", read)
}

// The read leaves out what the notes leave out, so the commits named are those of the
// files counted beside them: the built-ins, the loaded diff_exclude globs and this run's
// earlier Exclude answers, each in the root's form, and a glob opening with ":" under
// :(top), read as its exclusion reads it.
func TestSelector_ExclusionCheck_ReadsTheCommitsWithoutWhatTheNotesLeaveOut(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		excludes []string
		answer   string
		answers  []notes.Answer
		// read is the second suggestion's read where the answer has two, else the first's.
		read []string
	}{
		{
			name:   "a built-in inside the glob",
			answer: "*.md: documentation\n",
			read:   commitsRead(append([]string{":(top)*.md"}, rootExclusions...)...),
		},
		{
			name:     "a loaded exclusion inside the glob",
			excludes: []string{"docs/design/"},
			answer:   "docs/: documentation\n",
			read:     commitsRead(append(append([]string{":(top)docs/"}, rootExclusions...), ":(exclude)docs/design/")...),
		},
		{
			name:    "an earlier answer inside the glob",
			answer:  "docs/design/: design documents\ndocs/: documentation\n",
			answers: []notes.Answer{notes.AnswerExclude},
			read:    commitsRead(append(append([]string{":(top)docs/"}, rootExclusions...), ":(exclude)docs/design/")...),
		},
		{
			name:   "a glob opening with a colon",
			answer: ":notes.md: scratch\n",
			read:   commitsRead(append([]string{":(top):notes.md"}, rootExclusions...)...),
		},
		{
			name:   "a folder from ./",
			answer: "./docs: documentation\n",
			read:   commitsRead(append([]string{":(top)docs"}, rootExclusions...)...),
		},
		{
			name:   "a wildcard under a folder from ./",
			answer: "./docs/**: documentation\n",
			read:   commitsRead(append([]string{":(top)docs/**"}, rootExclusions...)...),
		},
		{
			name:   "a wildcard from ./",
			answer: "./*.md: documentation\n",
			read:   commitsRead(append([]string{":(top)*.md"}, rootExclusions...)...),
		},
		{
			name:   "a ./ segment inside the glob",
			answer: "docs/./guide.md: documentation\n",
			read:   commitsRead(append([]string{":(top)docs/guide.md"}, rootExclusions...)...),
		},
		{
			name:   "the top of the repo",
			answer: ".: everything\n",
			read:   commitsRead(append([]string{":(top)"}, rootExclusions...)...),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			diff := designDoc + addedFileDiff("docs/guide.md", "+# Guide\n") + addedFileDiff(":notes.md", "+scratch\n")
			matches, r := changedBy{
				releasable: gitrepo.Releasable{Root: "/repo"},
				diff:       diff, answer: tc.answer, excludes: tc.excludes, answers: tc.answers,
				reads: map[string]runner.ScriptedCall{readOf(tc.read): subjectLines("Write the guide")},
			}.shown(t)

			if got := matches[len(matches)-1].Commits; !reflect.DeepEqual(got, notes.Commits{Subjects: []string{"Write the guide"}}) {
				t.Errorf("commits shown = %+v, want those of the read through %q", got, tc.read)
			}
			assertCommitsReadAtRoot(t, r, "/repo", tc.read)
		})
	}
}

func TestSelector_ExclusionCheck_InAReleasable_ReadsTheCommitsThroughItsGlobAnchoredAtTheFolder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, glob string
		excludes   []string
		answers    []notes.Answer
		// answer is the check's, the glob alone where it is empty.
		answer string
		// read is the last suggestion's.
		read []string
	}{
		{
			name: "a folder", glob: "docs/design/",
			read: commitsRead(append([]string{":(top,literal)apps/v1/docs/design/"}, releasableExclusions...)...),
		},
		{
			name: "a wildcard, default magic", glob: "*.md",
			read: commitsRead(append([]string{":(top)apps/v1/*.md"}, releasableExclusions...)...),
		},
		{
			name: "a loaded exclusion inside the glob", glob: "docs/", excludes: []string{"docs/design/"},
			read: commitsRead(append(append([]string{":(top,literal)apps/v1/docs/"}, releasableExclusions...), ":(top,exclude,literal)apps/v1/docs/design/")...),
		},
		{
			name: "an earlier answer inside the glob", glob: "docs/",
			answer:  "docs/design/: design documents\ndocs/: documentation\n",
			answers: []notes.Answer{notes.AnswerExclude},
			read:    commitsRead(append(append([]string{":(top,literal)apps/v1/docs/"}, releasableExclusions...), ":(top,exclude,literal)apps/v1/docs/design/")...),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}
			answer := tc.answer
			if answer == "" {
				answer = tc.glob + ": documentation\n"
			}
			matches, r := changedBy{
				releasable: releasable,
				diff: modifiedFileDiff("apps/v1/Sources/export.swift", "+func export() {}\n") +
					addedFileDiff("apps/v1/docs/guide.md", "+# Guide\n") +
					addedFileDiff("apps/v1/docs/design/export.md", "+# Export design\n"),
				answer:   answer,
				excludes: tc.excludes,
				answers:  tc.answers,
				reads:    map[string]runner.ScriptedCall{readOf(tc.read): subjectLines("Sketch the export design")},
				scripted: []runner.ScriptedCall{{}}, // the rename pass: none
			}.shown(t)

			want := notes.Commits{Subjects: []string{"Sketch the export design"}}
			if got := matches[len(matches)-1].Commits; !reflect.DeepEqual(got, want) {
				t.Errorf("commits shown = %+v, want %+v", got, want)
			}
			assertCommitsReadAtRoot(t, r, releasableRoot, tc.read)
		})
	}
}

// designRead is the read of the commits behind a docs/design/ suggestion at the root.
var designRead = commitsRead(append([]string{":(top)docs/design/"}, rootExclusions...)...)

func TestSelector_ExclusionCheck_LeavesMintsOwnCommitsOutOfThoseItNames(t *testing.T) {
	t.Parallel()

	matches, _ := changedBy{
		releasable: gitrepo.Releasable{Root: "/repo"},
		diff:       designDoc,
		answer:     "docs/design/: design documents\n",
		reads: map[string]runner.ScriptedCall{readOf(designRead): subjectLines(
			"Sketch the export design",
			record.AnswersSubject("v1.0.1"),
			record.PreTagArtifactsSubject("v1.0.1"),
			record.RegenerateNotesSubject("v1.0.0"),
			"Add the retry diagram",
		)},
	}.shown(t)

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

			matches, _ := changedBy{
				releasable: gitrepo.Releasable{Root: "/repo"},
				diff:       designDoc,
				answer:     "docs/design/: design documents\n",
				reads:      map[string]runner.ScriptedCall{readOf(designRead): subjectLines(tc.subjects...)},
			}.shown(t)

			if got := commitsOf(matches); !reflect.DeepEqual(got, []notes.Commits{tc.want}) {
				t.Errorf("commits shown = %+v, want %+v", got, []notes.Commits{tc.want})
			}
		})
	}
}

func TestSelector_ExclusionCheck_AFailedCommitsReadShowsNoneAndTheCheckCarriesOn(t *testing.T) {
	t.Parallel()

	failed := runner.ScriptedCall{Result: runner.Result{Stderr: "fatal: bad revision"}, Err: errors.New("exit status 128")}
	matches, _ := changedBy{
		releasable: gitrepo.Releasable{Root: "/repo"},
		diff:       designDoc + addedFileDiff("test/fixtures/a.json", "+{}\n"),
		answer:     "docs/design/: design documents\ntest/fixtures/: test data\n",
		reads:      map[string]runner.ScriptedCall{readOf(designRead): failed},
	}.shown(t)

	if len(matches) != 2 {
		t.Fatalf("pauses = %d, want both suggestions asked about after the failed read", len(matches))
	}
	if got := matches[0].Commits; !reflect.DeepEqual(got, notes.Commits{}) {
		t.Errorf("commits shown after a failed read = %+v, want none", got)
	}
}

// A Ctrl-C during the read ends the check as a cancel does: the pause it was read for is
// never drawn, so nothing waits on a key.
func TestSelector_ExclusionCheck_ACancelDuringTheCommitsReadEndsTheCheckBeforeItsPause(t *testing.T) {
	t.Parallel()

	interrupted := runner.ScriptedCall{Err: fmt.Errorf("git log: %w", context.Canceled)}
	matches, r, err := changedBy{
		releasable: gitrepo.Releasable{Root: "/repo"},
		diff:       designDoc,
		answer:     "docs/design/: design documents\n",
		reads:      map[string]runner.ScriptedCall{readOf(designRead): interrupted},
	}.run(t)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("SelectBody returned %v, want the cancel", err)
	}
	if len(matches) != 0 {
		t.Errorf("pauses = %d, want none after the cancel", len(matches))
	}
	if slices.ContainsFunc(r.Invocations(), func(inv runner.Invocation) bool { return inv.Name != "git" }) {
		t.Errorf("a call followed the cancel: %v", r.Invocations())
	}
}

func commitsOf(matches []notes.Matches) []notes.Commits {
	commits := make([]notes.Commits, len(matches))
	for i, m := range matches {
		commits[i] = m.Commits
	}
	return commits
}

// assertCommitsReadAtRoot fails unless git read the commits with argv want once, at
// root.
func assertCommitsReadAtRoot(t *testing.T, r *runner.FakeRunner, root string, want []string) {
	t.Helper()
	reads := slices.DeleteFunc(r.Invocations(), func(inv runner.Invocation) bool { return !slices.Equal(inv.Args, want) })
	if len(reads) != 1 || reads[0].Dir != root {
		t.Errorf("commits reads = %+v, want one of git %q at %s", reads, want, root)
	}
}

// On an unattended run a Ctrl-C during a read ends the check as a cancel does: the
// suggestions before it are reported, none after it is, and no notes call is made.
func TestSelector_ExclusionCheck_Unattended_ACancelDuringTheCommitsReadEndsTheReports(t *testing.T) {
	t.Parallel()

	interrupted := runner.ScriptedCall{Err: fmt.Errorf("git log: %w", context.Canceled)}
	fixturesRead := commitsRead(append([]string{":(top)test/fixtures/"}, rootExclusions...)...)
	reported, r, err := changedBy{
		releasable: gitrepo.Releasable{Root: "/repo"},
		diff:       designDoc + addedFileDiff("test/fixtures/a.json", "+{}\n") + addedFileDiff("tmp/scratch.txt", "+x\n"),
		answer:     "docs/design/: design documents\ntest/fixtures/: test data\ntmp/: scratch files\n",
		reads: map[string]runner.ScriptedCall{
			readOf(designRead):   subjectLines("Sketch the export design"),
			readOf(fixturesRead): interrupted,
		},
		reports: true,
	}.run(t)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("SelectBody returned %v, want the cancel", err)
	}
	want := []notes.Commits{{Subjects: []string{"Sketch the export design"}}}
	if got := commitsOf(reported); !reflect.DeepEqual(got, want) {
		t.Errorf("reported = %+v, want only the suggestion before the cancel", got)
	}
	tmpRead := commitsRead(append([]string{":(top)tmp/"}, rootExclusions...)...)
	if slices.ContainsFunc(r.Invocations(), func(inv runner.Invocation) bool { return inv.Name != "git" || slices.Equal(inv.Args, tmpRead) }) {
		t.Errorf("a call followed the cancel: %v", r.Invocations())
	}
}

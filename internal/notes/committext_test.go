package notes_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/runner"
)

// The commit-text framings are spelled out, not read from the package: the exact
// wording is the contract.
const (
	commitTextFramingRest = " They say what each change was for, which the diff can't always show: " +
		"why a fix was needed, that an update closes a security hole, that a change to documentation or help brings it in line with what the code already did. " +
		"The diff is what shipped: leave out anything a message describes that the diff doesn't bear out, such as a change a later commit undid."
	commitMessagesFraming = "Commit messages for this release, oldest first, as their authors wrote them." + commitTextFramingRest
	commitSubjectsFraming = "Commit subjects for this release, oldest first, as their authors wrote them." + commitTextFramingRest
)

// wantCommitTextArgs is the git log argv the commit text of a repo released whole reads
// over revRange: the diff's own pathspec, `.` less the built-in exclusions, then
// excludes.
func wantCommitTextArgs(revRange string, excludes ...string) []string {
	return slices.Concat([]string{"log", "--full-history", "--reverse", "-z", "--format=%H%n%P%n%B", revRange}, wholeRepoPathspecs(excludes...))
}

// wantMergesArgs is the git log argv the commit text of a repo released whole reads
// the merges worth keeping with over revRange, where its first read lists a merge.
func wantMergesArgs(revRange string, excludes ...string) []string {
	return slices.Concat([]string{"log", "--first-parent", "--merges", "--format=%H", revRange}, wholeRepoPathspecs(excludes...))
}

// wholeRepoPathspecs is a repo released whole's notes pathspec: `-- .` less the
// built-in exclusions, then excludes.
func wholeRepoPathspecs(excludes ...string) []string {
	return slices.Concat([]string{"--", ".", ":(exclude)CHANGELOG.md", ":(exclude).mint.toml", ":(exclude)releas[e]"}, excludes)
}

// gitLog is messages, oldest first, as `git log --reverse -z --format=%H%n%P%n%B`
// writes them for commits of one parent each: the hash, the parent, the message with
// the newline git ends it with, then a NUL.
func gitLog(messages ...string) string {
	commits := make([]logCommit, len(messages))
	for i, m := range messages {
		commits[i] = logCommit{hash: fmt.Sprintf("c%d", i), parents: fmt.Sprintf("p%d", i), message: m}
	}
	return gitLogOf(commits...)
}

// logCommit is one commit as the commit text's first read lists it; parents holds a
// space between a merge's two.
type logCommit struct {
	hash, parents, message string
}

// gitLogOf is commits, oldest first, as `git log --reverse -z --format=%H%n%P%n%B`
// writes them.
func gitLogOf(commits ...logCommit) string {
	var b strings.Builder
	for _, c := range commits {
		b.WriteString(c.hash + "\n" + c.parents + "\n" + c.message + "\n\x00")
	}
	return b.String()
}

// wantCommitText is the section over whole messages: the framing, a blank line, then
// each message with a line holding only --- between one and the next.
func wantCommitText(messages ...string) string {
	return commitMessagesFraming + "\n\n" + strings.Join(messages, "\n---\n")
}

// commitText reads the forward commit text over log in a repo released whole.
func commitText(t *testing.T, log string, maxPromptBytes int) (string, *runner.FakeRunner) {
	t.Helper()
	r := runner.NewFakeRunner()
	r.Seed("git", runner.Result{Stdout: log}, nil)
	got, err := notes.NewAssembler(r, gitrepo.Releasable{Root: "/repo"}, notes.ExcludeConfig{}).CommitText(t.Context(), "v1.0.0", maxPromptBytes)
	if err != nil {
		t.Fatalf("CommitText returned unexpected error: %v", err)
	}
	return got, r
}

func TestCommitText_WholeRepo_ReadsEveryCommitsWholeMessageOldestFirst(t *testing.T) {
	t.Parallel()

	const fix = "fix: stop the run hanging\n\nThe run waited on a closed pipe.\n\nFixes #12."
	const bump = "chore: bump go to 1.27.5\n\nCloses CVE-2026-0001."
	got, r := commitText(t, gitLog(fix, bump), 1_000_000)

	if want := wantCommitText(fix, bump); got != want {
		t.Errorf("commit text:\n got: %q\nwant: %q", got, want)
	}
	invs := r.Invocations()
	if len(invs) != 1 {
		t.Fatalf("git calls = %d, want the one log", len(invs))
	}
	if !slices.Equal(invs[0].Args, wantCommitTextArgs("v1.0.0..HEAD")) || invs[0].Dir != "/repo" {
		t.Errorf("log = %q in %q, want %q at the repo root", invs[0].Args, invs[0].Dir, wantCommitTextArgs("v1.0.0..HEAD"))
	}
}

// The commit text reads the commits through the pathspec the diff reads, so a commit
// touching only excluded paths drops out: the built-ins, the diff_exclude globs, a plain
// version file, and an exclusion check's answer given after the Assembler was built.
// The subject list keeps its own read, every commit since the tag.
func TestCommitText_WholeRepo_ReadsThroughTheDiffsExclusions(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.Seed("git", runner.Result{Stdout: gitLog("feat: add export")}, nil)
	a := notes.NewAssembler(r, gitrepo.Releasable{Root: "/repo"}, notes.ExcludeConfig{Globs: []string{".ledger/", "*.lock"}, VersionFile: "release.txt"})
	a.Exclude("docs/design/")

	if _, err := a.CommitText(t.Context(), "v1.0.0", 1_000_000); err != nil {
		t.Fatalf("CommitText returned unexpected error: %v", err)
	}
	if _, err := a.AssembleDiff(t.Context(), "v1.0.0"); err != nil {
		t.Fatalf("AssembleDiff returned unexpected error: %v", err)
	}
	if _, err := notes.NoAIBody(t.Context(), a, "v1.0.0"); err != nil {
		t.Fatalf("NoAIBody returned unexpected error: %v", err)
	}

	excludes := []string{":(exclude).ledger/", ":(exclude)*.lock", ":(exclude)docs/design/", ":(exclude)release.txt"}
	invs := r.Invocations()
	if len(invs) != 3 {
		t.Fatalf("git calls = %d, want the commit text's log, the diff and the subjects' log", len(invs))
	}
	wantLog := wantCommitTextArgs("v1.0.0..HEAD", excludes...)
	if !slices.Equal(invs[0].Args, wantLog) || invs[0].Dir != "/repo" {
		t.Errorf("commit text's log = %q in %q, want %q at the repo root", invs[0].Args, invs[0].Dir, wantLog)
	}
	// Past their options, five each, both read the same range through the same pathspec.
	if got, want := invs[0].Args[5:], invs[1].Args[5:]; !slices.Equal(got, want) {
		t.Errorf("commit text's log reads %q, the diff %q: want the same range and pathspec", got, want)
	}
	if want := []string{"log", "--format=%s", "v1.0.0..HEAD"}; !slices.Equal(invs[2].Args, want) || invs[2].Dir != "" {
		t.Errorf("subjects' log = %q in %q, want %q from where mint runs, as before", invs[2].Args, invs[2].Dir, want)
	}
}

// mergedLog is a range holding two merges, oldest first: m1, a pull request's merge
// that brought in c0, and m3, the merge of a branch whose commit x9 touched only
// excluded paths, so --full-history lists m3 but not x9.
var mergedLog = gitLogOf(
	logCommit{hash: "c0", parents: "b0", message: "feat: add export"},
	logCommit{hash: "m1", parents: "b0 c0", message: "Merge pull request #3 from acme/export\n\nAdd export"},
	logCommit{hash: "c2", parents: "m1", message: "fix: stop the run hanging"},
	logCommit{hash: "m3", parents: "c2 x9", message: "Merge branch 'record'"},
)

// A merge is kept only where the first-parent read lists it, every other commit kept,
// in the first read's order.
func TestCommitText_WholeRepo_KeepsAMergeOnlyWhereItBroughtInWhatTheDiffReads(t *testing.T) {
	t.Parallel()

	const revRange = "v1.0.0..HEAD"
	r := runner.NewFakeRunner()
	r.SeedCall("git", wantCommitTextArgs(revRange, ":(exclude).ledger/"), runner.ScriptedCall{Result: runner.Result{Stdout: mergedLog}})
	r.SeedCall("git", wantMergesArgs(revRange, ":(exclude).ledger/"), runner.ScriptedCall{Result: runner.Result{Stdout: "m1\n"}})

	got, err := notes.NewAssembler(r, gitrepo.Releasable{Root: "/repo"}, notes.ExcludeConfig{Globs: []string{".ledger/"}}).CommitText(t.Context(), "v1.0.0", 1_000_000)
	if err != nil {
		t.Fatalf("CommitText returned unexpected error: %v", err)
	}

	if want := wantCommitText("feat: add export", "Merge pull request #3 from acme/export\n\nAdd export", "fix: stop the run hanging"); got != want {
		t.Errorf("commit text:\n got: %q\nwant: %q", got, want)
	}
	assertReads(t, r, [][]string{wantCommitTextArgs(revRange, ":(exclude).ledger/"), wantMergesArgs(revRange, ":(exclude).ledger/")})
	for _, inv := range r.Invocations() {
		if inv.Dir != "/repo" {
			t.Errorf("%q ran in %q, want the repo root", inv.Args, inv.Dir)
		}
	}
}

// Each record's parents line tells a merge, two parents or more, from the rest, and a
// merge stands only where the first-parent read lists it.
func TestCommitText_ReadsEachRecordsParentsAndKeepsOnlyListedMerges(t *testing.T) {
	t.Parallel()

	const revRange = "v1.0.0..HEAD"
	tests := []struct {
		name   string
		log    string
		merges string
		want   string
		reads  [][]string
	}{
		{
			name:  "a root commit's empty parents line is no merge",
			log:   gitLogOf(logCommit{hash: "r0", parents: "", message: "feat: the first cut"}),
			want:  wantCommitText("feat: the first cut"),
			reads: [][]string{wantCommitTextArgs(revRange)},
		},
		{
			name:   "an octopus merge the first-parent read lists is kept",
			log:    gitLogOf(logCommit{hash: "m0", parents: "b0 c0 d0", message: "Merge branches 'a', 'b' and 'c'"}),
			merges: "m0\n",
			want:   wantCommitText("Merge branches 'a', 'b' and 'c'"),
			reads:  [][]string{wantCommitTextArgs(revRange), wantMergesArgs(revRange)},
		},
		{
			name:   "a listed merge with an empty message is dropped",
			log:    gitLogOf(logCommit{hash: "c0", parents: "b0", message: "feat: add export"}, logCommit{hash: "m1", parents: "c0 x1", message: ""}),
			merges: "m1\n",
			want:   wantCommitText("feat: add export"),
			reads:  [][]string{wantCommitTextArgs(revRange), wantMergesArgs(revRange)},
		},
		{
			name:   "a merge the first-parent read doesn't list is dropped",
			log:    gitLogOf(logCommit{hash: "c0", parents: "b0", message: "feat: add export"}, logCommit{hash: "m1", parents: "c0 x1", message: "Merge branch 'main' into export"}),
			merges: "",
			want:   wantCommitText("feat: add export"),
			reads:  [][]string{wantCommitTextArgs(revRange), wantMergesArgs(revRange)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.SeedCall("git", wantCommitTextArgs(revRange), runner.ScriptedCall{Result: runner.Result{Stdout: tt.log}})
			r.SeedCall("git", wantMergesArgs(revRange), runner.ScriptedCall{Result: runner.Result{Stdout: tt.merges}})
			got, err := notes.NewAssembler(r, gitrepo.Releasable{Root: "/repo"}, notes.ExcludeConfig{}).CommitText(t.Context(), "v1.0.0", 1_000_000)
			if err != nil {
				t.Fatalf("CommitText returned unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("commit text:\n got: %q\nwant: %q", got, tt.want)
			}
			assertReads(t, r, tt.reads)
		})
	}
}

// A failing read fails the commit text naming which, never reading as no commit or no
// merge worth keeping.
func TestCommitText_AFailingReadFailsItNamingTheRead(t *testing.T) {
	t.Parallel()

	const revRange = "v1.0.0..HEAD"
	errGit := errors.New("git exited 128")
	merged := runner.ScriptedCall{Result: runner.Result{Stdout: gitLogOf(logCommit{hash: "m0", parents: "b0 c0", message: "Merge pull request #3"})}}
	tests := []struct {
		name    string
		commits runner.ScriptedCall
		merges  runner.ScriptedCall
		want    string
	}{
		{
			name:    "the commits' read",
			commits: runner.ScriptedCall{Err: errGit},
			want:    "reading the commit messages for v1.0.0..HEAD: git exited 128",
		},
		{
			name:    "the merges' read",
			commits: merged,
			merges:  runner.ScriptedCall{Err: errGit},
			want:    "reading the merges for v1.0.0..HEAD: git exited 128",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.SeedCall("git", wantCommitTextArgs(revRange), tt.commits)
			r.SeedCall("git", wantMergesArgs(revRange), tt.merges)
			got, err := notes.NewAssembler(r, gitrepo.Releasable{Root: "/repo"}, notes.ExcludeConfig{}).CommitText(t.Context(), "v1.0.0", 1_000_000)
			if !errors.Is(err, errGit) || err.Error() != tt.want {
				t.Fatalf("CommitText = %q, %v; want the error %q wrapping git's", got, err, tt.want)
			}
		})
	}
}

func TestCommitText_InAReleasable_ReadsTheCommitsThatTouchWhatItsDiffReads(t *testing.T) {
	t.Parallel()

	// As the diff does: the folder and the outside side of each rename it follows,
	// root-anchored and literal, then the exclusions anchored at the folder, at the repo
	// root. The rename whose inside side *.md leaves out isn't followed. Its merges are
	// kept as a whole repo's are.
	releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v[1]"}
	const revRange = "apps/v[1]/v0.3.3..HEAD"
	pathspecs := []string{"--", ":(top,literal)apps/v[1]", ":(top,literal)Ferry/App.swift",
		":(top,exclude,literal)apps/v[1]/CHANGELOG.md", ":(top,exclude,literal)apps/v[1]/.mint.toml", `:(top,exclude)apps/v\[1]/releas[e]`, `:(top,exclude)apps/v\[1]/*.md`}
	commitsRead := slices.Concat([]string{"log", "--full-history", "--reverse", "-z", "--format=%H%n%P%n%B", revRange}, pathspecs)
	mergesRead := slices.Concat([]string{"log", "--first-parent", "--merges", "--format=%H", revRange}, pathspecs)
	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs(revRange), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(
		"R100", "Ferry/App.swift", "apps/v[1]/Ferry/App.swift",
		"R100", "docs/x.md", "apps/v[1]/docs/x.md",
	)}})
	r.SeedCall("git", commitsRead, runner.ScriptedCall{Result: runner.Result{Stdout: mergedLog}})
	r.SeedCall("git", mergesRead, runner.ScriptedCall{Result: runner.Result{Stdout: "m1\n"}})

	a := notes.NewAssembler(r, releasable, notes.ExcludeConfig{Globs: []string{"*.md"}})
	got, err := a.CommitText(t.Context(), "apps/v[1]/v0.3.3", 1_000_000)
	if err != nil {
		t.Fatalf("CommitText returned unexpected error: %v", err)
	}

	if want := wantCommitText("feat: add export", "Merge pull request #3 from acme/export\n\nAdd export", "fix: stop the run hanging"); got != want {
		t.Errorf("commit text:\n got: %q\nwant: %q", got, want)
	}
	assertReads(t, r, [][]string{renamePassArgs(revRange), commitsRead, mergesRead})
	for _, inv := range r.Invocations()[1:] {
		if inv.Dir != releasableRoot {
			t.Errorf("%q ran in %q, want the repo root %q", inv.Args, inv.Dir, releasableRoot)
		}
	}
}

func TestCommitText_LeavesOutMintsOwnCommits(t *testing.T) {
	t.Parallel()

	const answers = "chore(release): release-notes path answers for v1.3.0"
	const artifacts = "chore(release): pre-tag artifacts for v1.3.0"
	const regenerated = "docs(changelog): regenerate notes for v1.2.0"
	const regeneratedAll = "docs(changelog): regenerate release notes"
	const feat = "feat: add export\n\nExports to CSV."
	tests := []struct {
		name     string
		log      string
		revRange string
		tag      string
		want     string
	}{
		{
			name:     "the answers and pre_tag artifacts commits of a real run since the last tag",
			log:      gitLog(feat, answers, artifacts),
			revRange: "v1.2.0..HEAD",
			want:     wantCommitText(feat),
		},
		{
			name:     "a regenerate's changelog commits, one version's and --all's",
			log:      gitLog(regenerated, feat, regeneratedAll),
			revRange: "v1.2.0..HEAD",
			want:     wantCommitText(feat),
		},
		{
			name:     "a released version's bookkeeping commit at its tip, under any commit_prefix",
			log:      gitLog(artifacts, feat, answers, "🚀 Release v1.3.0"),
			revRange: "v1.2.0..v1.3.0",
			tag:      "v1.3.0",
			want:     wantCommitText(feat),
		},
		{
			name:     "a commit naming another release is no bookkeeping commit of this one",
			log:      gitLog(feat, "docs: notes for 🌿 Release v1.2.0"),
			revRange: "v1.2.0..v1.3.0",
			tag:      "v1.3.0",
			want:     wantCommitText(feat, "docs: notes for 🌿 Release v1.2.0"),
		},
		{
			name:     "the bookkeeping subject only at the tip",
			log:      gitLog("🌿 Release v1.3.0", feat),
			revRange: "v1.2.0..v1.3.0",
			tag:      "v1.3.0",
			want:     wantCommitText("🌿 Release v1.3.0", feat),
		},
		{
			name:     "mint's prefixes only at the start of a subject",
			log:      gitLog("revert: "+answers, "revert: "+regenerated),
			revRange: "v1.2.0..HEAD",
			want:     wantCommitText("revert: "+answers, "revert: "+regenerated),
		},
		{
			name:     "nothing but mint's own commits",
			log:      gitLog(answers, artifacts, regenerated),
			revRange: "v1.2.0..HEAD",
			want:     "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.Seed("git", runner.Result{Stdout: tt.log}, nil)
			got, err := notes.NewAssembler(r, gitrepo.Releasable{Root: "/repo"}, notes.ExcludeConfig{}).
				CommitTextForRange(t.Context(), tt.revRange, tt.tag, 1_000_000)
			if err != nil {
				t.Fatalf("CommitTextForRange returned unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("commit text:\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}

func TestCommitText_KeepsEachMessageAsWritten(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		log  string
		want string
	}{
		{
			name: "trailing newlines trimmed, inner blank lines and indentation kept",
			log:  "c1\np1\nfeat: add export\n\n  - CSV\n\n\x00",
			want: wantCommitText("feat: add export\n\n  - CSV"),
		},
		{
			name: "an empty message dropped",
			log:  "c1\np1\n\x00c2\np2\nfix: handle empty input\n\x00c3\np3\n\x00",
			want: wantCommitText("fix: handle empty input"),
		},
		{
			name: "no commits, no section",
			log:  "",
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got, _ := commitText(t, tt.log, 1_000_000); got != tt.want {
				t.Errorf("commit text:\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}

// The section takes at most a quarter of max_prompt_bytes: the whole messages where
// they fit, else the subjects alone, else nothing.
func TestCommitText_TakesAtMostAQuarterOfTheCap(t *testing.T) {
	t.Parallel()

	const first = "feat: add export\n\nExports every table to CSV, one file per table."
	const second = "fix: stop the run\nhanging on a closed pipe\n\nThe run waited forever."
	whole := wantCommitText(first, second)
	// git's %s: the first paragraph, its lines joined by a space.
	subjects := commitSubjectsFraming + "\n\nfeat: add export\nfix: stop the run hanging on a closed pipe"
	tests := []struct {
		name           string
		maxPromptBytes int
		want           string
	}{
		{name: "whole messages exactly a quarter", maxPromptBytes: 4 * len(whole), want: whole},
		{name: "whole messages a byte over, subjects alone", maxPromptBytes: 4*len(whole) - 1, want: subjects},
		{name: "subjects alone exactly a quarter", maxPromptBytes: 4 * len(subjects), want: subjects},
		{name: "subjects a byte over, nothing", maxPromptBytes: 4*len(subjects) - 1, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got, _ := commitText(t, gitLog(first, second), tt.maxPromptBytes); got != tt.want {
				t.Errorf("commit text at a cap of %d:\n got: %q\nwant: %q", tt.maxPromptBytes, got, tt.want)
			}
		})
	}
}

// The framing reaches a full [release].prompt override's calls, so it names nothing of
// the default format.
func TestCommitTextFraming_IsFormatNeutral(t *testing.T) {
	t.Parallel()

	for _, framing := range []string{commitMessagesFraming, commitSubjectsFraming} {
		lower := strings.ToLower(framing)
		for _, defaultOnly := range []string{"headline", "maintenance", "section", "bullet", "format", "users meet", "unsure", "in doubt", "added", "fixed", "security section"} {
			if strings.Contains(lower, defaultOnly) {
				t.Errorf("commit-text framing carries %q, which belongs to the governing format:\n%s", defaultOnly, framing)
			}
		}
	}
}

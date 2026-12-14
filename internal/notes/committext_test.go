package notes_test

import (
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
	return slices.Concat([]string{"log", "--reverse", "-z", "--format=%B", revRange, "--", ".", ":(exclude)CHANGELOG.md", ":(exclude).mint.toml"}, excludes)
}

// gitLog is messages, oldest first, as `git log --reverse -z --format=%B` writes them:
// each with the newline git ends a message with, then a NUL.
func gitLog(messages ...string) string {
	var b strings.Builder
	for _, m := range messages {
		b.WriteString(m + "\n\x00")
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
	// Past their options, the log's four and the diff's five, both read the same range
	// through the same pathspec.
	if got, want := invs[0].Args[4:], invs[1].Args[5:]; !slices.Equal(got, want) {
		t.Errorf("commit text's log reads %q, the diff %q: want the same range and pathspec", got, want)
	}
	if want := []string{"log", "--format=%s", "v1.0.0..HEAD"}; !slices.Equal(invs[2].Args, want) || invs[2].Dir != "" {
		t.Errorf("subjects' log = %q in %q, want %q from where mint runs, as before", invs[2].Args, invs[2].Dir, want)
	}
}

func TestCommitText_InAReleasable_ReadsTheCommitsThatTouchWhatItsDiffReads(t *testing.T) {
	t.Parallel()

	// As the diff does: the folder and the outside side of each rename it follows,
	// root-anchored and literal, then the exclusions anchored at the folder, at the repo
	// root. The rename whose inside side *.md leaves out isn't followed.
	releasable := gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v[1]"}
	const revRange = "apps/v[1]/v0.3.3..HEAD"
	r := runner.NewFakeRunner()
	r.SeedCall("git", renamePassArgs(revRange), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(
		"R100", "Ferry/App.swift", "apps/v[1]/Ferry/App.swift",
		"R100", "docs/x.md", "apps/v[1]/docs/x.md",
	)}})
	r.Seed("git", runner.Result{Stdout: gitLog("Move Ferry into the app", "Edit the app")}, nil)

	a := notes.NewAssembler(r, releasable, notes.ExcludeConfig{Globs: []string{"*.md"}})
	got, err := a.CommitText(t.Context(), "apps/v[1]/v0.3.3", 1_000_000)
	if err != nil {
		t.Fatalf("CommitText returned unexpected error: %v", err)
	}

	if want := wantCommitText("Move Ferry into the app", "Edit the app"); got != want {
		t.Errorf("commit text:\n got: %q\nwant: %q", got, want)
	}
	assertReads(t, r, [][]string{
		renamePassArgs(revRange),
		{"log", "--reverse", "-z", "--format=%B", revRange, "--", ":(top,literal)apps/v[1]", ":(top,literal)Ferry/App.swift",
			":(top,exclude,literal)apps/v[1]/CHANGELOG.md", ":(top,exclude,literal)apps/v[1]/.mint.toml", `:(top,exclude)apps/v\[1]/*.md`},
	})
	if dir := r.Invocations()[1].Dir; dir != releasableRoot {
		t.Errorf("log ran in %q, want the repo root %q", dir, releasableRoot)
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
			log:  "feat: add export\n\n  - CSV\n\n\x00",
			want: wantCommitText("feat: add export\n\n  - CSV"),
		},
		{
			name: "an empty message dropped",
			log:  "\x00fix: handle empty input\n\x00\x00",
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

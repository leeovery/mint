package notes

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"mint/internal/record"
)

// commitTextFramingRest follows the framing's first sentence, which names what the
// section holds. The framing reaches a full [release].prompt override's calls too, so
// it stays format-neutral: it names no headline, no maintenance line and no section.
const commitTextFramingRest = " They say what each change was for, which the diff can't always show: " +
	"why a fix was needed, that an update closes a security hole, that a change to documentation or help brings it in line with what the code already did. " +
	"The diff is what shipped: leave out anything a message describes that the diff doesn't bear out, such as a change a later commit undid."

const (
	commitMessagesFraming = "Commit messages for this release, oldest first, as their authors wrote them." + commitTextFramingRest
	commitSubjectsFraming = "Commit subjects for this release, oldest first, as their authors wrote them." + commitTextFramingRest
)

// commitMessageSeparator is the line between one commit's message and the next.
const commitMessageSeparator = "\n---\n"

// CommitText is the commit-text section every AI notes call of one generation over
// lastTag..HEAD carries: CommitTextForRange over the forward range, which holds no
// bookkeeping commit.
func (a *Assembler) CommitText(ctx context.Context, lastTag string, maxPromptBytes int) (string, error) {
	return a.CommitTextForRange(ctx, forwardRange(lastTag), "", maxPromptBytes)
}

// CommitTextForRange is the commit-text section every AI notes call of one generation
// over revRange carries: the whole messages of the commits that bring in what the
// notes' diff reads, read through its own pathspecs, exclusions included, oldest first,
// under their framing, as the account of what each change was for (commitMessages).
// The section takes at most a quarter of maxPromptBytes: past it the subjects alone,
// and past that nothing, "" (no section). tag is the version a released range ends at,
// whose bookkeeping commit is left out, "" for none.
func (a *Assembler) CommitTextForRange(ctx context.Context, revRange, tag string, maxPromptBytes int) (string, error) {
	messages, err := commitMessages(ctx, a, revRange, tag)
	if err != nil {
		return "", err
	}
	return commitTextSection(messages, maxPromptBytes), nil
}

// commitTextSection is the section over messages that fits a quarter of
// maxPromptBytes, the whole messages before the subjects alone, or "" where neither
// fits or there is no message.
func commitTextSection(messages []string, maxPromptBytes int) string {
	if len(messages) == 0 {
		return ""
	}
	room := maxPromptBytes / 4
	if whole := commitMessagesFraming + "\n\n" + strings.Join(messages, commitMessageSeparator); len(whole) <= room {
		return whole
	}
	subjects := make([]string, len(messages))
	for i, message := range messages {
		subjects[i] = commitSubject(message)
	}
	if alone := commitSubjectsFraming + "\n\n" + strings.Join(subjects, "\n"); len(alone) <= room {
		return alone
	}
	return ""
}

// commitMessages reads the whole messages of the commits over revRange that bring in
// what a's diff reads, oldest first, each as written less the trailing newlines git
// adds, an empty one dropped. Both reads go through the diff's own pathspecs (readLog),
// so a commit touching only excluded paths is left out.
//
// The first read lists every commit with --full-history, as git's default history
// simplification keeps or drops a merge by whether the branch it merged into had moved,
// not by what it brought in. A merge is kept only where it lies on the range's
// first-parent line and differs from its first parent under the pathspecs, what
// --first-parent --merges lists (keptMerges): a pull request's merge into the released
// branch is read, while the merge of a branch that touched only excluded paths, a
// back-merge of main into a pull request's branch and a pull request merged into a
// feature branch are not.
//
// Mint's own commits are left out too: tag's bookkeeping commit at the range's tip, and
// every answers, pre_tag artifacts and regenerate changelog commit. They say how
// releases are made, and a dry run makes none of a release's, so leaving them out keeps
// a dry run's text identical to the real run's, which the notes cache and
// --from-preview rely on.
func commitMessages(ctx context.Context, a *Assembler, revRange, tag string) ([]string, error) {
	res, err := a.readLog(ctx, revRange, "--full-history", "--reverse", "-z", "--format=%H%n%P%n%B")
	if err != nil {
		return nil, fmt.Errorf("reading the commit messages for %s: %w", revRange, err)
	}
	commits := parseCommitRecords(res.Stdout)
	kept, err := keptMerges(ctx, a, revRange, commits)
	if err != nil {
		return nil, err
	}
	var messages []string
	for i, c := range commits {
		subject := commitSubject(c.message)
		tip := i == len(commits)-1
		if c.message == "" || (c.merge && !kept[c.hash]) || mintsOwn(subject) || (tip && isBookkeeping(subject, tag)) {
			continue
		}
		messages = append(messages, c.message)
	}
	return messages, nil
}

// keptMerges is the set of merges among commits that lie on revRange's first-parent
// line and differ from their first parent under a's pathspecs: the merges
// `git log --first-parent --merges` lists over revRange. A merge off that line is never
// in it. It reads nothing where commits hold no merge.
func keptMerges(ctx context.Context, a *Assembler, revRange string, commits []commitRecord) (map[string]bool, error) {
	if !slices.ContainsFunc(commits, func(c commitRecord) bool { return c.merge }) {
		return nil, nil
	}
	res, err := a.readLog(ctx, revRange, "--first-parent", "--merges", "--format=%H")
	if err != nil {
		return nil, fmt.Errorf("reading the merges for %s: %w", revRange, err)
	}
	kept := map[string]bool{}
	for _, hash := range strings.Fields(res.Stdout) {
		kept[hash] = true
	}
	return kept, nil
}

// commitRecord is one commit as the commit text's first read lists it.
type commitRecord struct {
	hash    string
	merge   bool
	message string
}

// parseCommitRecords reads `git log -z --format=%H%n%P%n%B` output: per NUL-terminated
// record the hash, the parents on one line split by spaces, then the message, its
// trailing newlines trimmed.
func parseCommitRecords(out string) []commitRecord {
	var commits []commitRecord
	for _, raw := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		hash, rest, _ := strings.Cut(raw, "\n")
		parents, message, _ := strings.Cut(rest, "\n")
		commits = append(commits, commitRecord{
			hash:    hash,
			merge:   len(strings.Fields(parents)) > 1,
			message: strings.TrimRight(message, "\n"),
		})
	}
	return commits
}

// commitSubject is message's subject as git's %s reads it: its first paragraph, its
// lines joined by spaces.
func commitSubject(message string) string {
	paragraph, _, _ := strings.Cut(message, "\n\n")
	return strings.ReplaceAll(paragraph, "\n", " ")
}

// mintsOwn reports whether subject is one of the commits mint makes other than a
// release's bookkeeping commit: a release's answers and pre_tag artifacts commits, and a
// regenerate's changelog commit.
func mintsOwn(subject string) bool {
	return record.IsAnswersSubject(subject) || record.IsPreTagArtifactsSubject(subject) || record.IsRegenerateSubject(subject)
}

// isBookkeeping reports whether subject is tag's bookkeeping commit's, under any
// commit_prefix, as withoutBookkeepingCommit recognises it; never for no tag.
func isBookkeeping(subject, tag string) bool {
	return tag != "" && strings.HasSuffix(subject, record.BookkeepingSubject("", tag))
}

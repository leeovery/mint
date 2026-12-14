package notes

import (
	"context"
	"fmt"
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
// over revRange carries: the whole messages of the commits that touch what the notes'
// diff reads, through its own pathspecs, exclusions included, oldest first, under their framing, as the account of what each change was for. Mint's own
// commits are left out (commitMessages). The section takes at most a quarter of
// maxPromptBytes: past it the subjects alone, and past that nothing, "" (no section).
// tag is the version a released range ends at, whose bookkeeping commit is left out,
// "" for none.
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

// commitMessages reads the whole messages of the commits over revRange that touch what
// a's diff reads, through the diff's own pathspecs (readLog), so a commit touching only
// excluded paths is left out, oldest first, each as written less the trailing newlines
// git adds, an empty one dropped. Mint's own commits are left out too: tag's bookkeeping commit at the range's tip,
// and every answers, pre_tag artifacts and regenerate changelog commit. They say how
// releases are made, and a dry run makes none of a release's, so leaving them out keeps
// a dry run's text identical to the real run's, which the notes cache and
// --from-preview rely on.
func commitMessages(ctx context.Context, a *Assembler, revRange, tag string) ([]string, error) {
	res, err := a.readLog(ctx, revRange, "--reverse", "-z", "--format=%B")
	if err != nil {
		return nil, fmt.Errorf("reading the commit messages for %s: %w", revRange, err)
	}
	records := strings.Split(strings.TrimSuffix(res.Stdout, "\x00"), "\x00")
	var messages []string
	for i, raw := range records {
		message := strings.TrimRight(raw, "\n")
		subject := commitSubject(message)
		tip := i == len(records)-1
		if message == "" || mintsOwn(subject) || (tip && isBookkeeping(subject, tag)) {
			continue
		}
		messages = append(messages, message)
	}
	return messages, nil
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

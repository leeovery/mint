package notes

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// shownCommits is how many commit subjects a suggestion names before it counts the
// rest.
const shownCommits = 3

// Commits are the commits over a release's range that changed what a suggestion's glob
// matches, mint's own left out, oldest first: the subjects of the first shownCommits of
// them, and how many more there are. The zero value is none, as where the read failed.
type Commits struct {
	Subjects []string
	More     int
}

// commitsChanging is the commits over revRange that changed what glob, a suggestion's,
// matches of the paths the notes read: read through the glob as a positive pathspec built
// as its exclusion is, then the notes' own exclusions and excluded, the globs this run
// has answered Exclude so far (selection.matchingOnly), so the commits named are those of
// the files counted beside them. Never a literal per matched path, as a folder glob can
// match more paths than an argv holds; at the repo root. Mint's own commits are left out,
// as the commit text leaves them out. It is shown beside the suggestion and nothing else
// reads it, so a failed read is no commits, but a cancel is returned, so the pause it
// was read for is never drawn.
func (a *Assembler) commitsChanging(ctx context.Context, revRange, glob string, excluded []string) (Commits, error) {
	args := slices.Concat([]string{"log", "--reverse", "--format=%s", revRange, "--"}, a.selection().matchingOnly(glob, excluded))
	res, err := a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", args...)
	switch {
	case errors.Is(err, context.Canceled):
		return Commits{}, err
	case err != nil:
		return Commits{}, nil
	}
	var subjects []string
	for _, subject := range strings.Split(res.Stdout, "\n") {
		if subject != "" && !mintsOwn(subject) {
			subjects = append(subjects, subject)
		}
	}
	return capCommits(subjects), nil
}

// capCommits is subjects, oldest first, as a suggestion names them: the first
// shownCommits, and a count of the rest.
func capCommits(subjects []string) Commits {
	if len(subjects) <= shownCommits {
		return Commits{Subjects: subjects}
	}
	return Commits{Subjects: subjects[:shownCommits], More: len(subjects) - shownCommits}
}

package notes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"mint/internal/ai"
	"mint/internal/config"
	"mint/internal/record"
	"mint/internal/runner"
)

// rangeSubjects lists the commit subjects over revRange of the commits a's notes read,
// git's stdout verbatim: every commit for a repo released whole, and for a releasable those
// that touch its folder or the outside sides of the renames it follows, so an edit made
// before a file moved into the releasable is listed as the diff shows it. The exclusions
// don't apply: a commit is listed for touching the folder, whatever it touched there.
//
// The list is the body of the routes that write the notes without the AI: --no-ai, the
// on_notes_failure fallback and the notes floor's subject list. What the AI reads is
// the whole messages of the commits the diff's own pathspecs read (CommitText), so a
// commit touching only excluded paths is in this list but not in the commit text.
func rangeSubjects(ctx context.Context, a *Assembler, revRange string) (string, error) {
	res, err := a.subjectsLog(ctx, revRange, "--format=%s")
	if err != nil {
		return "", fmt.Errorf("building commit-subject fallback for %s: %w", revRange, err)
	}
	return res.Stdout, nil
}

// subjectsLog runs git log over revRange with options, of the commits the subject list
// holds. A whole repo's has no pathspec; a releasable's is limited to the selection's
// paths with no exclusions, root-anchored and run at the repo root as every read with a
// pathspec is.
func (a *Assembler) subjectsLog(ctx context.Context, revRange string, options ...string) (runner.Result, error) {
	args := slices.Concat([]string{"log"}, options, []string{revRange})
	if a.releasable.IsRoot() {
		return a.runner.Run(ctx, "git", args...)
	}
	paths, err := a.selection().paths(ctx, revRange)
	if err != nil {
		return runner.Result{}, err
	}
	return a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", slices.Concat(args, []string{"--"}, paths)...)
}

// readLog runs git log over revRange with options through the pathspecs the notes' diff
// reads, exclusions and Exclude answers included, at the repo root: the commits that
// touch anything the diff reads.
func (a *Assembler) readLog(ctx context.Context, revRange string, options ...string) (runner.Result, error) {
	pathspecs, err := a.selection().pathspecs(ctx, revRange)
	if err != nil {
		return runner.Result{}, err
	}
	args := slices.Concat([]string{"log"}, options, []string{revRange, "--"}, pathspecs)
	return a.runner.RunInDir(ctx, a.releasable.Root, nil, "git", args...)
}

// ResolveFailure routes a NORMAL-PATH notes failure to a body or an abort error,
// driven by rel.OnNotesFailure. It implements the spec's `on_notes_failure` policy
// (default abort / opt-in fallback) as a MODE-ONLY knob (typed "abort | fallback"):
//
//   - "" or "abort" → ABORT mode (the default). Return ("", abortErr) where abortErr
//     NAMES the cause (mapping the known sentinels to readable text) and wraps the
//     original failure with %w so errors.Is(abortErr, <cause>) still holds. It returns
//     NO body and runs NO git (no fallback record is built when aborting).
//   - "fallback" → FALLBACK mode. The body comes from the SHARED resolveFallbackBody
//     selector: the commit-subject list since the last tag of the commits a's notes
//     read, else (no subject left) the maintenance-release body. Return (body, nil).
//   - any OTHER value → ABORT. Load already rejects such values; aborting keeps an
//     unvalidated Release from tagging on a misconfigured value.
//
// A cancellation (context.Canceled) is not a notes failure: it is returned unchanged
// in either mode, so an interrupted run never ships a fallback body.
//
// VARIED CAUSES all route the SAME way: abort names whichever cause; fallback produces
// the body regardless of cause. The cause only changes the abort message's named text,
// never the routing.
//
// CONTRACT — NORMAL PATH ONLY: ResolveFailure is invoked solely when the generator
// surfaces a typed failure. Every non-AI branch of the notes precedence returns before
// the AI is called, so none reaches here; this function does not itself implement that
// precedence.
func ResolveFailure(ctx context.Context, a *Assembler, failure error, lastTag string, rel config.Release) (string, error) {
	if errors.Is(failure, context.Canceled) {
		return "", failure
	}
	if rel.OnNotesFailure == "fallback" {
		return resolveFallbackBody(ctx, a, lastTag)
	}
	return "", abortError(failure)
}

// Not for a released version's own range: VersionNoAIBody drops its bookkeeping commit.
func resolveFallbackBody(ctx context.Context, a *Assembler, lastTag string) (string, error) {
	body, err := rangeSubjects(ctx, a, forwardRange(lastTag))
	if err != nil {
		return "", err
	}
	return subjectBody(body), nil
}

// VersionNoAIBody is the commit-subject list over a released version's own revRange,
// of the commits a's notes read, leaving out the version's bookkeeping commit as its
// forward release's list never held it, or the maintenance-release body when no
// subject is left. The bookkeeping commit is the one tag sits on when its subject ends
// in " Release {tag}", under any commit_prefix the version was released with.
func VersionNoAIBody(ctx context.Context, a *Assembler, revRange, tag string) (string, error) {
	body, err := rangeSubjects(ctx, a, revRange)
	if err != nil {
		return "", err
	}
	return subjectBody(withoutBookkeepingCommit(body, tag)), nil
}

// withoutBookkeepingCommit drops the first subject when it is tag's bookkeeping
// commit. git log lists a range's tip first, so the first subject is the commit the
// tag sits on.
func withoutBookkeepingCommit(subjects, tag string) string {
	first, rest, _ := strings.Cut(subjects, "\n")
	if isBookkeeping(first, tag) {
		return rest
	}
	return subjects
}

// Answers commits are left out: they record how releases are made, not what a
// release holds.
func subjectBody(subjects string) string {
	body := withoutAnswersCommits(subjects)
	if strings.TrimSpace(body) == "" {
		return StubBody()
	}
	return body
}

func withoutAnswersCommits(subjects string) string {
	var kept strings.Builder
	for _, line := range strings.SplitAfter(subjects, "\n") {
		if !record.IsAnswersSubject(line) {
			kept.WriteString(line)
		}
	}
	return kept.String()
}

// abortError builds the abort-mode error: a readable cause phrase derived from the
// failure, wrapping the original failure with %w so the original sentinel stays
// matchable via errors.Is. An unmapped cause falls back to the failure's own message.
func abortError(failure error) error {
	return fmt.Errorf("notes generation failed (%s): %w", causeText(failure), failure)
}

// Cause is a known notes-failure cause; its zero value is none.
type Cause int

const (
	CauseNoRoomForDiff Cause = iota + 1
	CauseMergeTooLarge
	CauseTooLargeForModel
	CauseTimeout
	CauseCommandMissing
	CauseGenerationFailed
)

// ClassifyFailure sorts a notes/AI failure into its Cause, matched through the %w
// chain. Order matters: a size sentinel may wrap the call's own ai.ErrGenerationFailed,
// and its size cause wins. It returns (cause, true) for a known notes failure and
// (0, false) for any other error.
func ClassifyFailure(failure error) (Cause, bool) {
	switch {
	case errors.Is(failure, ErrNoRoomForDiff):
		return CauseNoRoomForDiff, true
	case errors.Is(failure, ErrMergeTooLarge):
		return CauseMergeTooLarge, true
	case errors.Is(failure, ErrTooLargeForModel):
		return CauseTooLargeForModel, true
	case errors.Is(failure, ai.ErrTimeout):
		return CauseTimeout, true
	case errors.Is(failure, ai.ErrCommandMissing):
		return CauseCommandMissing, true
	case errors.Is(failure, ai.ErrGenerationFailed):
		return CauseGenerationFailed, true
	}
	return 0, false
}

// CauseText derives the concise display phrase for a notes/AI failure from its
// ClassifyFailure cause. Of the size causes only a too-large-for-the-model takes a
// location. A generation failure reads by whether its captured output holds any text,
// and one that belongs to one call of a chunked run ends with that call's place in it.
// It returns (phrase, true) for a known notes failure and ("", false) for any other
// error.
func CauseText(failure error) (string, bool) {
	cause, known := ClassifyFailure(failure)
	if !known {
		return "", false
	}
	var phrase string
	switch cause {
	case CauseNoRoomForDiff:
		return ErrNoRoomForDiff.Error(), true
	case CauseMergeTooLarge:
		return ErrMergeTooLarge.Error(), true
	case CauseTooLargeForModel:
		phrase = ErrTooLargeForModel.Error()
	case CauseTimeout:
		phrase = "AI timed out"
	case CauseCommandMissing:
		phrase = "AI tool not installed"
	case CauseGenerationFailed:
		phrase = generationFailurePhrase(failure)
	}
	var call *callError
	if errors.As(failure, &call) {
		phrase += " (" + call.location + ")"
	}
	return phrase, true
}

func generationFailurePhrase(failure error) string {
	var genErr *ai.GenerationError
	if errors.As(failure, &genErr) && genErr.Output() != "" {
		return "AI call failed"
	}
	return "AI returned empty notes"
}

// causeText maps a known notes-failure sentinel to a readable cause phrase for the
// abort message. It delegates to the exported CauseText so the two cannot drift; an
// unknown cause falls back to the failure's own message so the abort error is always
// informative (preserving abortError's byte-identical output for unmapped causes).
func causeText(failure error) string {
	if phrase, known := CauseText(failure); known {
		return phrase
	}
	return failure.Error()
}

package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter"
)

// notesStage narrates the blocking notes stage. As the notes.Progress of the
// generation it runs around, it relays a chunked run's advance to the presenter, and
// names the part count on the completion line only once a merge has written the
// body; any other body completes as "Generated release notes".
type notesStage struct {
	p     presenter.Presenter
	stage *blockingStage
	// checking is when the exclusion check's call started.
	checking time.Time
	// checkSettled reports that the check's node was filled: its call ended, it
	// failed, or the keep list left it nothing to call about.
	checkSettled bool
	parts        int
	halved       bool
	// checkTime is the time the check's call took, and checkFinished whether it
	// finished with an answer, not cancelled or unusable.
	checkTime     time.Duration
	checkFinished bool
	// largestCall is the biggest prompt of the run's succeeded calls carrying diff.
	largestCall int
	// fallbackCause is the failure the commit-subject list ships in place of, or nil.
	fallbackCause error
	// suggestions are what the exclusion check reported on an unattended run.
	suggestions []presenter.ExclusionSuggestion
	// previews is an attended dry run's check, which shows each suggestion's question
	// where a real run asks it, each saying it isn't asked.
	previews bool
	// aiWrote reports that the AI wrote the notes the stage settled with on this run:
	// not reused from the cache, nor any other path's body.
	aiWrote bool
	// rewritten is the time the `r`s at the review spent writing the notes again.
	rewritten time.Duration
}

var (
	_ notes.Progress       = (*notesStage)(nil)
	_ notes.CheckNarration = (*notesStage)(nil)
)

const notesStageText = "generating release notes…"

func startNotesStage(p presenter.Presenter, now func() time.Time) *notesStage {
	return startNotesStep(p, now, stepOf{name: stageNotes, key: stageNotes})
}

// startNotesStep is startNotesStage for notes that are step: a regenerate --all
// version's, on that version's node.
func startNotesStep(p presenter.Presenter, now func() time.Time, step stepOf) *notesStage {
	return &notesStage{p: p, stage: startStep(p, now, step, notesStageText, now())}
}

// stepped is success as the notes stage's own: on a node that goes on past the notes,
// its row names them, as the node's name is another's.
func (s *notesStage) stepped(success presenter.StageSuccess) presenter.StageSuccess {
	if s.stage.step.ongoing {
		success.Row = stageNotes + " " + success.Detail
	}
	return success
}

// Checking narrates the exclusion check's call starting and times it, so Checked can
// narrate its end with the call's elapsed; the pauses after it are not timed.
func (s *notesStage) Checking() {
	s.checking = s.stage.now()
	s.p.NotesChecking(presenter.NotesCheck{Key: stageCheck})
}

// Checked narrates the check's call ending with what it found: nothing to leave out,
// or how many suggestions the run goes on to ask about, preview or, not asked, report,
// each pause's answer hanging under it as it comes. An unusable call's warning, next, ends
// the check in place of a success; a cancelled one states nothing.
func (s *notesStage) Checked(result notes.CheckResult) {
	s.checkSettled = true
	check := presenter.NotesCheck{Key: stageCheck, Elapsed: s.stage.now().Sub(s.checking)}
	switch {
	case result.Outcome == notes.CheckClear:
		check.Detail = "nothing to leave out"
	case result.Outcome == notes.CheckUnusable:
		check.Failed = true
	case result.Flagged > 0:
		check.Detail = flaggedDetail(result, s.previews)
	}
	// A call that answered finished, whatever its answer flagged once the keep list had
	// its say; a cancelled or unusable one did not.
	s.checkTime = check.Elapsed
	s.checkFinished = result.Outcome == notes.CheckClear || result.Outcome == notes.CheckAnswered
	s.p.NotesChecked(check)
}

// flaggedDetail is how many suggestions the check flagged, and whether they go
// unasked, which a preview's questions say for themselves.
func flaggedDetail(result notes.CheckResult, previews bool) string {
	detail := fmt.Sprintf("%d flagged", result.Flagged)
	if !result.Asked && !previews {
		detail += ", not asked"
	}
	return detail
}

// CheckDone starts the notes running again, timed from now: the check ran inside
// them, and its call and the answers to its questions are no part of their time.
func (s *notesStage) CheckDone() {
	s.stage.restart(notesStageText)
}

// AllKept settles the check's node quietly: the keep list covers every changed path.
func (s *notesStage) AllKept() {
	s.skipCheck("every changed path is on the keep list")
}

// settleUncheckedCheck settles the check's node quietly when the release planned it
// and its notes resolved without it, so no planned node is left hollow. Every way out
// of a check that ran settles it, and the keep list covering every path settles it
// too, so what is left is a diff with no source changes, which the check never sees.
func (s *notesStage) settleUncheckedCheck(planned bool) {
	if planned && !s.checkSettled {
		s.skipCheck("no source changes to check")
	}
}

func (s *notesStage) skipCheck(why string) {
	s.checkSettled = true
	s.p.StageSucceeded(presenter.Settled(stageCheck, "skipped: "+why))
}

// failure is the StageFailed payload for the notes stage failing on cause, timed.
func (s *notesStage) failure(cause error) presenter.StageFailure {
	return s.stage.failure(cause)
}

func (s *notesStage) CheckFailed(output string) {
	s.checkSettled = true
	s.p.SuspendSpinner()
	s.p.Warn(presenter.Warning{
		Key:     stageCheck,
		Label:   "notes",
		Message: "couldn't check for files that don't belong in the notes",
		Output:  output,
	})
	s.p.ResumeSpinner()
}

func (s *notesStage) PartsDone(promptBytes, parts, done int) {
	s.p.NotesProgress(presenter.NotesProgress{PromptBytes: promptBytes, Parts: parts, Done: done})
}

func (s *notesStage) Halved(part, parts int) {
	s.halved = true
	s.p.NotesHalving(presenter.NotesHalving{Part: part, Parts: parts})
}

func (s *notesStage) Merging(parts int) {
	s.p.NotesMerging(presenter.NotesMerge{Parts: parts})
}

func (s *notesStage) Merged(parts int) {
	s.parts = parts
}

func (s *notesStage) CallSucceeded(promptBytes int) {
	s.largestCall = max(s.largestCall, promptBytes)
}

func (s *notesStage) fellBack(failure error) {
	s.fallbackCause = failure
}

func (s *notesStage) suggested(suggestion notes.Suggestion, m notes.Matches) {
	s.suggestions = append(s.suggestions, presenter.ExclusionSuggestion{
		Glob:    suggestion.Glob,
		Reason:  suggestion.Reason,
		Matches: describeMatches(m),
	})
}

// showSuggestions prints the suggestions an unattended run's check reported, each with the
// [release].diff_exclude line that would exclude it in releasable's .mint.toml:
// releaseExclude, the key as loaded, with its glob appended. A releasable's file is named
// in plain's line too, so it is never taken for the root's.
func (s *notesStage) showSuggestions(releasable gitrepo.Releasable, releaseExclude []string) {
	if len(s.suggestions) == 0 {
		return
	}
	shown := slices.Clone(s.suggestions)
	for i := range shown {
		shown[i].Line = diffExcludeLine(releaseExclude, shown[i].Glob)
	}
	s.p.ExclusionSuggestions(presenter.ExclusionSuggestions{
		Stage:       "notes",
		Table:       releaseTable,
		File:        releasable.RepoPath(config.FileName),
		NameFile:    !releasable.IsRoot(),
		Suggestions: shown,
	})
}

// diffExcludeLine is the diff_exclude key holding entries with glob appended.
func diffExcludeLine(entries []string, glob string) string {
	return config.ListLine("diff_exclude", append(slices.Clip(entries), glob))
}

// warnFallback names both commands for saved chunk notes, the release again being the
// run's own and the regenerate on its releasable: when it prints, whether this release
// will go out is not yet known. Call it only once the stage has ended.
func (s *notesStage) warnFallback(again rerun, version string) {
	s.warnFallbackReleasing(func(saved string) string {
		regenerate := notesFileCommand("mint release regenerate "+version+again.releasable, saved)
		return "once this release is out, put them on it with " + regenerate +
			", or if the run ends before the push, release them with " + notesFileCommand(again.command, saved)
	})
}

// warnDryRunFallback names only the --notes-file release for saved chunk notes, the
// run's own again: a dry run never puts the version out. Call it only once the stage
// has ended.
func (s *notesStage) warnDryRunFallback(again rerun) {
	s.warnFallbackReleasing(func(saved string) string {
		return "release them with " + notesFileCommand(again.command, saved)
	})
}

func (s *notesStage) warnFallbackReleasing(release func(saved string) string) {
	if s.fallbackCause == nil {
		return
	}
	message := failureMessage(s.fallbackCause) + "; falling back to the commit-subject list"
	if saved := notes.SavedChunkNotesPath(s.fallbackCause); saved != "" {
		message += "; part notes saved to " + saved + " — " + release(saved)
	}
	s.p.Warn(presenter.Warning{Label: "notes", Message: message, Output: notesFailureOutput(s.fallbackCause)})
}

// lowerCap is the cap to suggest: the largest succeeded call carrying diff when a
// halved run's merge wrote its notes, else 0.
func (s *notesStage) lowerCap() int {
	return suggestedCap(s.halved, s.parts, s.largestCall)
}

func suggestedCap(halved bool, mergedParts, largestCall int) int {
	if !halved || mergedParts == 0 {
		return 0
	}
	return largestCall
}

// regenStage is the notes.Progress of the `r` generations at a run's review gate. Each
// r runs the notes stage again: Quiet while it makes one call, or one merge call over
// the part notes it re-merges, for which plain has never had a line; one that becomes a
// chunked run opens its own notes line at its first update and narrates as the run's
// notes stage does. An r's succeeded calls fold into the run's notes stage, so the cap
// suggested after an r is the largest succeeded call of the whole run.
type regenStage struct {
	run    *notesStage
	halved bool
	parts  int
	// hint is handed the cap to suggest once an r's notes are shown, 0 for none.
	hint func(lowerCap int)
	// quiet is the r now generating, as the Quiet notes stage it starts as.
	quiet *blockingStage
	// stage is the notes line the r now generating opened, nil while it has none.
	stage *blockingStage
}

var _ notes.Progress = (*regenStage)(nil)

func (s *notesStage) regens(hint func(lowerCap int)) *regenStage {
	return &regenStage{run: s, hint: hint}
}

// review is the review gate's `r` over regenerator, narrated as one of these r's,
// with k saving the part notes of one that fails.
func (r *regenStage) review(regenerator Regenerator, k *chunkNotesKeeper) reviewRegen {
	return reviewRegen{regenerator: r.narrating(regenerator), shown: r.shown, keep: k.keepRegen, key: r.run.stage.step.key}
}

// narrating wraps regenerator so the notes line an r opens closes once its notes are
// written, before they are shown. A nil regenerator stays nil.
func (r *regenStage) narrating(regenerator Regenerator) Regenerator {
	if regenerator == nil {
		return nil
	}
	return regeneratorFunc(func(ctx context.Context, oneTimeContext string) (string, error) {
		r.quiet, r.stage = startQuietStep(r.run.p, r.run.stage.now, r.run.stage.step, notesStageText), nil
		body, err := regenerator.Regenerate(ctx, oneTimeContext)
		if err == nil {
			r.done()
		}
		return body, err
	})
}

// done narrates the r's notes written: on the notes line it opened, or Quiet where it
// opened none, as the one call that wrote them or the merge of the saved part notes
// it re-merged. Its time adds to the notes' rewritten.
func (r *regenStage) done() {
	stage, success := r.quiet, notesCompletion(0)
	switch {
	case r.stage != nil:
		stage, success = r.stage, mergedCompletion(r.parts)
	case r.parts > 0:
		success = presenter.StageSuccess{Detail: fmt.Sprintf("merged from %d parts", r.parts)}
	}
	stage.succeeded(r.run.stepped(success))
	r.run.rewritten += stage.worked
}

// chunked opens the r's notes line, timed from the r's start, unless it is open.
func (r *regenStage) chunked() {
	if r.stage == nil {
		r.stage = startStep(r.run.p, r.quiet.now, r.run.stage.step, notesStageText, r.quiet.started)
	}
}

func (r *regenStage) PartsDone(promptBytes, parts, done int) {
	r.chunked()
	r.run.p.NotesProgress(presenter.NotesProgress{PromptBytes: promptBytes, Parts: parts, Done: done})
}

func (r *regenStage) Halved(part, parts int) {
	r.halved = true
	r.chunked()
	r.run.p.NotesHalving(presenter.NotesHalving{Part: part, Parts: parts})
}

func (r *regenStage) Merging(parts int) {
	r.run.p.NotesMerging(presenter.NotesMerge{Parts: parts})
}

func (r *regenStage) Merged(parts int) {
	r.parts = parts
}

func (r *regenStage) CallSucceeded(promptBytes int) {
	r.run.CallSucceeded(promptBytes)
}

// shown hands hint the cap to suggest for the r whose notes were just shown, then
// forgets that r's halving, so the next r is judged on its own.
func (r *regenStage) shown() {
	lowerCap := suggestedCap(r.halved, r.parts, r.run.largestCall)
	r.halved, r.parts = false, 0
	r.hint(lowerCap)
}

// batchLowerCap gathers the one lower-the-cap hint of a batch from its versions' notes
// stages: the largest succeeded call carrying diff in any version, suggested once any
// version's notes were written after halving.
type batchLowerCap struct {
	largestCall int
	halved      bool
}

// tried folds in the calls of a version's generation, whether or not its notes were
// written.
func (b *batchLowerCap) tried(s *notesStage) {
	b.largestCall = max(b.largestCall, s.largestCall)
}

// written folds in a version whose notes were written.
func (b *batchLowerCap) written(s *notesStage) {
	b.tried(s)
	b.halved = b.halved || s.lowerCap() != 0
}

// regenWritten folds in an `r` whose notes were written, lowerCap being the cap it
// suggests; its calls fold in through its version's notes stage.
func (b *batchLowerCap) regenWritten(lowerCap int) {
	b.halved = b.halved || lowerCap != 0
}

func (b *batchLowerCap) lowerCap() int {
	if !b.halved {
		return 0
	}
	return b.largestCall
}

// hintLowerCap writes bytes exact, never rounded: a rounded value can sit above the
// largest call the model accepted. It names releasable's .mint.toml where inConfig does.
func hintLowerCap(p presenter.Presenter, bytes int, releasable gitrepo.Releasable) {
	if bytes == 0 {
		return
	}
	p.Warn(presenter.Warning{
		Label:   "max_prompt_bytes",
		Message: "set higher than this model accepts; set max_prompt_bytes = " + strconv.Itoa(bytes) + inConfig(releasable) + ", the largest call that succeeded",
	})
}

// read narrates the stage's success, the notes read from where row says, or, row
// empty, written: the rail's row, after the notes' own name on a node that is
// another's; plain keeps the detail it has always had. Call it only once the
// generation has returned.
func (s *notesStage) read(row string) {
	success := s.stepped(notesCompletion(s.parts))
	if row != "" {
		success.Row = row
		if s.stage.step.ongoing {
			success.Row = stageNotes + " " + row
		}
	}
	s.stage.succeeded(success)
}

// doneFrom narrates the stage's success where its body came from the source kind
// names: the rail's row names a source nothing generated, notesFile's name for a
// supplied body; plain keeps the detail it has always had.
func (s *notesStage) doneFrom(kind notes.Kind, notesFile string) {
	success := notesCompletion(s.parts)
	success.Row = notesSource(kind, notesFile)
	s.stage.succeeded(success)
}

// notesSource names where a body nothing generated came from, "" for one the AI wrote.
func notesSource(kind notes.Kind, notesFile string) string {
	switch kind {
	case notes.KindSupplied:
		return "read from " + filepath.Base(notesFile)
	case notes.KindNoAI, notes.KindFallback:
		return "the commit-subject list"
	case notes.KindFirstRelease:
		return "the first release's default"
	case notes.KindDegenerate:
		return "the stub for a release with no source changes"
	}
	return ""
}

// notesCompletion is the success of a notes stage whose body was written in one call,
// or, by a merge, from parts.
func notesCompletion(parts int) presenter.StageSuccess {
	if parts == 0 {
		return presenter.StageSuccess{Detail: "generated"}
	}
	return mergedCompletion(parts)
}

// mergedCompletion is the success of a notes stage whose merge wrote the body from
// parts.
func mergedCompletion(parts int) presenter.StageSuccess {
	return presenter.StageSuccess{Detail: fmt.Sprintf("generated in %d parts, merged", parts)}
}

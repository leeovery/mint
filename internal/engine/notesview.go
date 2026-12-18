package engine

import (
	"context"

	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter"
	"mint/internal/version"
)

// leftOutShown is how many of the paths the exclusions left out the line names, the
// rest counted after them.
const leftOutShown = 3

// leftOutRead reads the paths a release's exclusions left out of the diff its notes
// read, as notes.Assembler's LeftOut does.
type leftOutRead func(ctx context.Context) ([]string, error)

// notesView is how a run shows a body of notes before it ships: under its version, and
// with what mint points out about the body under it (presenter.Notes). It points out and
// nothing more: the body, the version and the run go on as they are.
//
// Each body shown is read afresh, an edited or regenerated one included: a maintenance
// line has the paths the exclusions left out named under it, and a body listing a
// breaking change the version the change calls for, where the run's version falls short
// of it. A review answered unasked, under -y, takes the body off the rail as it is
// answered, so there the breaking change goes out as a warning on the notes node instead,
// which plain prints in the line's place; a dry run under -y keeps its body on the rail,
// the line under it.
type notesView struct {
	version string
	// unasked is a review that takes its answer without asking, a real run's under -y.
	unasked bool
	// shortOf is what a breaking change calls for, where the run's version falls short
	// of it; nil where it falls short of nothing.
	shortOf *presenter.Breaking
	// leftOut reads the paths the exclusions left out, nil where the body was not
	// written from the diff. It is read once, the first time a maintenance line shows,
	// as the paths are the same for every body: read holds whether it has been, and
	// paths what it found, none where the read failed, which only loses the line.
	leftOut leftOutRead
	read    bool
	paths   []string
	// shown is the breaking line the last body shown carried, nil where it carried none.
	shown *presenter.Breaking
}

// show shows body for review, and where the review is answered unasked warns of a
// breaking change it lists that the run's version falls short of.
func (v *notesView) show(ctx context.Context, p presenter.Presenter, body string) {
	n := presenter.Notes{Version: v.version, Body: body, LeftOut: v.leftOutOf(ctx, body)}
	breaking := v.breaking(body)
	if !v.unasked {
		n.Breaking = breaking
	}
	v.shown = n.Breaking
	p.ShowNotes(n)
	if v.unasked && breaking != nil {
		p.Warn(presenter.Warning{Key: stageNotes, Label: stageNotes, Message: breaking.Text()})
	}
}

// breaking is what a breaking change body lists calls for, where the run's version falls
// short of it, else nil.
func (v *notesView) breaking(body string) *presenter.Breaking {
	if v.shortOf == nil || !notes.ListsBreaking(body) {
		return nil
	}
	return v.shortOf
}

// leftOutOf is the paths the exclusions left out where body is a maintenance line written
// from the diff, at most leftOutShown named and the rest counted, else nil.
func (v *notesView) leftOutOf(ctx context.Context, body string) *presenter.LeftOut {
	if v.leftOut == nil || !notes.IsMaintenanceLine(body) {
		return nil
	}
	if !v.read {
		v.read = true
		if paths, err := v.leftOut(ctx); err == nil {
			v.paths = paths
		}
	}
	if len(v.paths) == 0 {
		return nil
	}
	shown := min(len(v.paths), leftOutShown)
	return &presenter.LeftOut{Paths: v.paths[:shown], More: len(v.paths) - shown}
}

// releaseNotesView is the view of a release's notes of kind, shown under versionKey, its
// review unasked under -y but for a dry run's: the breaking line where the step from
// current, the last tag's version, to next falls short, a first release having no step;
// the left-out line where the diff wrote the notes, its paths read over the release's
// range by assembler, whose exclusions hold the run's Exclude answers.
func releaseNotesView(deps ReleaseDeps, opts ReleaseOptions, assembler *notes.Assembler, state notes.SelectState, kind notes.Kind, current, next version.SemVer, prefix, versionKey string) *notesView {
	view := &notesView{version: versionKey, unasked: deps.Yes && !opts.DryRun}
	if !state.FirstRelease {
		view.shortOf = breakingShortOf(current, next, prefix)
	}
	if writtenFromDiff(kind) {
		view.leftOut = func(ctx context.Context) ([]string, error) { return assembler.LeftOut(ctx, state.LastTag) }
	}
	return view
}

// writtenFromDiff reports whether notes of kind were written from the diff: the empty
// diff's maintenance line, or the AI's notes, fresh or reused.
func writtenFromDiff(kind notes.Kind) bool {
	return kind == notes.KindDegenerate || kind == notes.KindNormalAI
}

// breakingShortOf is what a breaking change released after prev calls for, as the version
// node shows a version under prefix, where the step to next falls short of it; nil where
// it falls short of nothing.
func breakingShortOf(prev, next version.SemVer, prefix string) *presenter.Breaking {
	calls, short := version.BreakingCallsFor(prev, next)
	if !short {
		return nil
	}
	return &presenter.Breaking{Version: calls.String(prefix), Major: calls.Major > 0}
}

// tagsShortOf is breakingShortOf for the step from the version tagged prevTag to the one
// tagged tag, under prefix; nil for an oldest release, with no tag before it.
func tagsShortOf(prevTag, tag, prefix string) *presenter.Breaking {
	if prevTag == "" {
		return nil
	}
	prev, err := version.ParseSemVer(prevTag, prefix)
	if err != nil {
		return nil
	}
	next, err := version.ParseSemVer(tag, prefix)
	if err != nil {
		return nil
	}
	return breakingShortOf(prev, next, prefix)
}

// breakingMove is the release run again, as the run's command with only its version flag
// replaced by the one that cuts what the breaking change b, shown at the review it
// aborted, calls for: -M for a major, -m below 1.0.0 for a minor. Unlike the floor's
// moves, which bring notes of their own, it keeps where the run's notes came from:
// --notes-file, as given, and --no-ai. --from-preview goes, as the preview was of the
// version the move replaces.
func breakingMove(b presenter.Breaking, opts ReleaseOptions, releasable gitrepo.Releasable) presenter.NextMoves {
	step, flag := "minor", " -m"
	if b.Major {
		step, flag = "major", " -M"
	}
	command := releaseRerunPicking(flag, opts, releasable).command
	switch {
	case opts.NotesFileSet:
		command = notesFileCommand(command, opts.NotesFile)
	case opts.NoAI:
		command += " --no-ai"
	}
	return presenter.NextMoves{Stage: stageReview, Moves: []presenter.NextMove{{
		Lead:     "Release it as a " + step + ":",
		Command:  command,
		Sentence: "release it as a " + step + " with " + command,
	}}}
}

package engine

import (
	"context"

	"mint/internal/presenter"
	"mint/internal/runclose"
)

// waitingPresenter is a presenter whose questions are timed as waits the stage
// leaves out of its time, and whose untimed failures on that stage carry its time, as
// every failure of a --all version's node does: input closed at its question is one.
type waitingPresenter struct {
	presenter.Presenter
	stage *blockingStage
}

func (p waitingPresenter) StageFailed(f presenter.StageFailure) {
	if f.Key == p.stage.step.key && f.Elapsed == 0 {
		f.Elapsed = p.stage.elapsed()
	}
	p.Presenter.StageFailed(f)
}

// waitingEditor is an editor whose edits are timed as waits.
type waitingEditor struct {
	Editor
	waits *runclose.Waits
}

func (e waitingEditor) Edit(ctx context.Context, current string) (body string, err error) {
	e.waits.Timed(func() { body, err = e.Editor.Edit(ctx, current) })
	return body, err
}

// awaiting is deps whose questions and editor are timed as waits the stage s leaves
// out of its time, for the questions asked while it goes on: a --all version's
// review, which its node goes on past to write the release, and the cached notes a
// release's notes stage asks about. A failure on s it narrates untimed is timed by s.
func (s *blockingStage) awaiting(deps ReleaseDeps) ReleaseDeps {
	if s.waits == nil {
		s.waits = runclose.NewWaits(s.now)
	}
	deps.Presenter = waitingPresenter{Presenter: runclose.Asking(deps.Presenter, s.waits), stage: s}
	return deps.awaitingEditor(s.waits)
}

// awaitingEditor is deps whose editor's sessions are timed as waits, a nil editor
// staying nil.
func (d ReleaseDeps) awaitingEditor(waits *runclose.Waits) ReleaseDeps {
	if d.Editor != nil {
		d.Editor = waitingEditor{Editor: d.Editor, waits: waits}
	}
	return d
}

// beginRun is deps with their run begun, timed by their clock, its questions, typed
// lines and editor sessions timed as waits the run leaves out of its time.
func (d ReleaseDeps) beginRun() ReleaseDeps {
	d.run = runclose.Begin(d.Presenter, d.clock())
	d.Presenter = runclose.Asking(d.Presenter, d.run.Waits())
	return d.awaitingEditor(d.run.Waits())
}

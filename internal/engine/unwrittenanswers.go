package engine

import (
	"context"
	"errors"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/presenter"
)

// stageAnswers is the node the question about unwritten answers settles to, which no
// plan lays out.
const stageAnswers = "answers"

// unwrittenAnswers is the exclusion check's answers, and the [release] entries
// matching no file, that a release whose branch takes no pushes (push_branch = false)
// left unwritten in its releasable's .mint.toml: they shaped that release's notes
// alone. add and drop are the edit EditReleaseGlobs would make, loaded the [release]
// lists as the run read them, and shown them as the run shows them, but for their keys,
// which are read from the file as it stands when they are shown (keys). A zero value
// holds none.
type unwrittenAnswers struct {
	releasable gitrepo.Releasable
	add, drop  config.ReleaseGlobs
	loaded     config.ReleaseGlobs
	shown      presenter.UnwrittenAnswers
}

// hold keeps held as the answers the run left unwritten. A nil u, outside a release,
// keeps nothing.
func (u *unwrittenAnswers) hold(held unwrittenAnswers) {
	if u != nil {
		*u = held
	}
}

// held reports whether the run left answers unwritten: answers, or entries to drop.
func (u *unwrittenAnswers) held() bool {
	return u != nil && (u.shown.Answered || len(u.shown.Dropped) > 0)
}

// settle ends a release that left answers unwritten, once its run is over, landed,
// failed or declined, and before its close. An attended run asks whether to write
// them, Enter writing: a yes writes them (write), and a no, input closed at the
// question included, leaves them to the person, their keys shown under next. An
// interrupted run is asked nothing and shows the keys. Whatever comes of it, the run's
// outcome stands: the release has already ended.
func (u *unwrittenAnswers) settle(ctx context.Context, deps ReleaseDeps, opts ReleaseOptions) {
	if !u.held() {
		return
	}
	p := deps.Presenter
	// No unattended run reaches here today, as the check records answers only where it
	// asks at a terminal; this guards the question from ever being put to one.
	if ctx.Err() != nil || !deps.asksAtTerminal(opts) {
		u.show(p, u.shown)
		return
	}
	asked := u.shown
	asked.Node = stageAnswers
	if choice, err := p.Prompt(presenter.WriteAnswersGate(asked)); err != nil || choice != presenter.ChoiceYes {
		u.show(p, asked)
		return
	}
	u.write(ctx, deps, asked)
}

// write writes the answers to the releasable's .mint.toml as a release whose branch
// takes pushes would, the dead [release] entries dropped, and stages and commits
// nothing, so the branch is untouched. A .mint.toml changed while the run went on is
// never written over: the keys are shown, saying so. A cancel before the write shows
// the keys as an interrupted run does, as a cancel is no failure; a guard or a write
// that fails warns, its error verbatim, and shows the keys.
func (u *unwrittenAnswers) write(ctx context.Context, deps ReleaseDeps, asked presenter.UnwrittenAnswers) {
	p := deps.Presenter
	err := refuseUserChanges(ctx, deps.Mutator, u.releasable.Root, asked.File)
	var changed *userChangeError
	switch {
	case errors.As(err, &changed):
		asked.Changed = true
		u.show(p, asked)
		return
	case ctx.Err() != nil:
		u.show(p, u.shown)
		return
	}
	var output string
	if err != nil {
		output = gitOutput(err)
	} else if err = config.EditReleaseGlobs(u.releasable.Abs(), u.add, u.drop); err != nil {
		output = err.Error()
	}
	if err != nil {
		p.Warn(presenter.Warning{
			Key:     stageAnswers,
			Label:   stageAnswers,
			Message: "could not write the answers to " + asked.File,
			Output:  output,
		})
		u.show(p, u.shown)
		return
	}
	p.StageSucceeded(presenter.StageSuccess{Name: stageAnswers, Key: stageAnswers, Detail: "written to " + asked.File + ", uncommitted"})
}

// show shows shown, its keys as the edit would leave the file as it stands now.
func (u *unwrittenAnswers) show(p presenter.Presenter, shown presenter.UnwrittenAnswers) {
	shown.Keys, shown.Unloaded = u.keys()
	p.ExclusionAnswersUnwritten(shown)
}

// keys is each [release] list the edit changes, whole, as it would leave the
// releasable's .mint.toml as it stands now, so an edit the person made while the run
// went on is in it, the held dead entries dropped where they are still there. Where
// the file no longer loads, they are as the run read it, and unloaded says so.
func (u *unwrittenAnswers) keys() (keys []string, unloaded bool) {
	have := u.loaded
	cfg, err := config.LoadReleasable(u.releasable.Root, u.releasable.Dir)
	if err == nil {
		have = config.ReleaseGlobs{DiffExclude: cfg.Release.DiffExclude, DiffKeep: cfg.Release.DiffKeep}
	}
	return config.EditedReleaseLines(have, u.add, u.drop), err != nil
}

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
// alone. add and drop are the edit EditReleaseGlobs would make, and shown is them as
// the run shows them. A zero value holds none.
type unwrittenAnswers struct {
	releasable gitrepo.Releasable
	add, drop  config.ReleaseGlobs
	shown      presenter.UnwrittenAnswers
}

// hold keeps held as the answers the run left unwritten. A nil u, outside a release,
// keeps nothing.
func (u *unwrittenAnswers) hold(held unwrittenAnswers) {
	if u != nil {
		*u = held
	}
}

// settle ends a release that left answers unwritten, once its run is over, landed,
// failed or declined, and before its close. An attended run asks whether to write
// them, Enter writing: a yes writes them (write), and a no, input closed at the
// question included, leaves them to the person, their keys shown under next. A run
// interrupted, or unattended, is asked nothing and shows the keys. Whatever comes of
// it, the run's outcome stands: the release has already ended.
func (u *unwrittenAnswers) settle(ctx context.Context, deps ReleaseDeps, opts ReleaseOptions) {
	if u == nil || len(u.shown.Keys) == 0 {
		return
	}
	p := deps.Presenter
	if ctx.Err() != nil || !deps.asksAtTerminal(opts) {
		p.ExclusionAnswersUnwritten(u.shown)
		return
	}
	asked := u.shown
	asked.Node = stageAnswers
	if choice, err := p.Prompt(presenter.WriteAnswersGate(asked)); err != nil || choice != presenter.ChoiceYes {
		p.ExclusionAnswersUnwritten(asked)
		return
	}
	u.write(ctx, deps, asked)
}

// write writes the answers to the releasable's .mint.toml as a release whose branch
// takes pushes would, the dead [release] entries dropped, and stages and commits
// nothing, so the branch is untouched and the person lands the change their own way.
// A .mint.toml changed while the run went on is never written over: the keys are
// shown, saying so. A guard or a write that fails warns, its error verbatim, and shows
// the keys.
func (u *unwrittenAnswers) write(ctx context.Context, deps ReleaseDeps, asked presenter.UnwrittenAnswers) {
	p := deps.Presenter
	err := refuseUserChanges(ctx, deps.Mutator, u.releasable.Root, asked.File)
	var changed *userChangeError
	if errors.As(err, &changed) {
		asked.Changed = true
		p.ExclusionAnswersUnwritten(asked)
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
		asked.Node = ""
		p.ExclusionAnswersUnwritten(asked)
		return
	}
	p.StageSucceeded(presenter.StageSuccess{Name: stageAnswers, Key: stageAnswers, Detail: "written to " + asked.File + ", uncommitted"})
}

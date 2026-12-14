package engine

import (
	"context"
	"errors"
	"fmt"

	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
)

// previewRefusal is why a --from-preview release won't ship the preview, in words an
// agent can pass on: there is none, or what changed since it.
type previewRefusal string

func (r previewRefusal) Error() string { return string(r) }

// The refusals a preview's check can give besides another version and a record that
// can't be read, which name what they found.
const (
	errNoPreview           previewRefusal = "no preview exists for this repo"
	errLastReleaseChanged  previewRefusal = "the last release changed since the preview"
	errCodeChanged         previewRefusal = "the code, or what the notes leave out of it, changed since the preview"
	errInstructionsChanged previewRefusal = "the notes prompt or context changed since the preview"
	errCommitTextChanged   previewRefusal = "a commit message changed since the preview"
	errCommitsChanged      previewRefusal = "the commits changed since the preview"
	errOlderPreview        previewRefusal = "the preview came from an older mint, which kept no record of the commit messages: run the dry run again"
)

// errNoPreviewStore is a --from-preview release where mint has no cache directory: no
// dry run could have kept a preview, so previewing again is no way on.
var errNoPreviewStore = errors.New("mint has no cache directory, so no dry run can keep a preview to release from")

// bindPreview is the preview record a --from-preview run ships, or nil for any other
// run. A preview that doesn't match the release fails preflight naming why, with the
// move to preview again, and returns an exit-1 *AbortError; so do a tree it can't read
// and a run with no cache directory, without the move.
func bindPreview(ctx context.Context, deps ReleaseDeps, releasable gitrepo.Releasable, cfg config.Config, state notes.SelectState, versionKey string, opts ReleaseOptions) (*notescache.Preview, error) {
	if !opts.FromPreview {
		return nil, nil
	}
	p := deps.Presenter
	preview, err := matchPreview(ctx, deps, releasable, cfg, state, versionKey)
	var refusal previewRefusal
	switch {
	case errors.As(err, &refusal):
		surfaceStageFailure(p, stagePreflight, err)
		p.NextMoves(previewAgainMoves(releaseRerun(opts, releasable)))
		return nil, abort(err)
	case err != nil:
		return nil, surface(p, stagePreflight, err)
	}
	return &preview, nil
}

// matchPreview reads releasable's own preview and checks it against the release of
// versionKey over the tree as it stands: the version, whether this is still a first
// release, and then what the preview's kind came from in releasable (checkInputs). A
// previewRefusal says why it doesn't match; any other error is a read of the tree that
// failed, or no cache directory to read the preview from.
func matchPreview(ctx context.Context, deps ReleaseDeps, releasable gitrepo.Releasable, cfg config.Config, state notes.SelectState, versionKey string) (notescache.Preview, error) {
	if deps.NoteCache == nil {
		return notescache.Preview{}, errNoPreviewStore
	}
	preview, found, err := deps.NoteCache.ReadPreview(releasable)
	switch {
	case err != nil:
		return notescache.Preview{}, previewRefusal("the preview can't be read: " + err.Error())
	case !found:
		return notescache.Preview{}, errNoPreview
	case preview.Version != versionKey:
		prefix := cfg.Release.TagPrefix
		return notescache.Preview{}, previewRefusal(fmt.Sprintf("the preview was for %s, and this release is %s", prefix+preview.Version, prefix+versionKey))
	case (preview.Kind == notes.KindFirstRelease) != state.FirstRelease:
		return notescache.Preview{}, errLastReleaseChanged
	}
	if err := checkInputs(ctx, deps, releasable, cfg, state.LastTag, preview); err != nil {
		return notescache.Preview{}, err
	}
	return preview, nil
}

// checkInputs reads, without writing anything, each input preview's kind came from
// since lastTag, and refuses the first that changed: the diff for every kind but a
// first release's, the prompt and context and the commit text for the AI's notes and
// the fallback, and the commit subjects for --no-ai's and the fallback's, which an
// amended message changes though the diff doesn't. Each is read in releasable, as the
// notes read it, the diff, the commit text and the subjects through one Assembler
// sharing its rename pass. A preview whose kind reads the commit text but that kept no
// hash of it, as an older mint wrote it, is refused before anything is read.
func checkInputs(ctx context.Context, deps ReleaseDeps, releasable gitrepo.Releasable, cfg config.Config, lastTag string, preview notescache.Preview) error {
	if preview.ReadsCommitText() && !preview.KeptCommitText() {
		return errOlderPreview
	}
	assembler := notes.NewAssembler(deps.Runner, releasable, notesExcludeConfig(cfg))
	if preview.ReadsDiff() {
		diff, err := assembler.AssembleDiff(ctx, lastTag)
		if err != nil {
			return err
		}
		if !preview.SameDiff(diff) {
			return errCodeChanged
		}
	}
	if preview.ReadsInstructions() {
		instructions, err := notes.ResolveInstructions(releasable, cfg.Release)
		if err != nil {
			return fmt.Errorf("resolving notes instructions: %w", err)
		}
		if !preview.SameInstructions(instructions) {
			return errInstructionsChanged
		}
	}
	if preview.ReadsCommitText() {
		commitText, err := assembler.CommitText(ctx, lastTag, cfg.MaxPromptBytes)
		if err != nil {
			return err
		}
		if !preview.SameCommitText(commitText) {
			return errCommitTextChanged
		}
	}
	if preview.ReadsCommits() {
		subjects, err := notes.NoAIBody(ctx, assembler, lastTag)
		if err != nil {
			return err
		}
		if subjects != preview.Body {
			return errCommitsChanged
		}
	}
	return nil
}

// previewAgainMoves is the way on from a refused --from-preview: preview again, the
// release's own flags with --dry-run, to show the notes before releasing them.
func previewAgainMoves(again rerun) presenter.NextMoves {
	command := again.command + " --dry-run"
	return presenter.NextMoves{Stage: stagePreflight, Moves: []presenter.NextMove{{
		Lead:     "Preview the release again, and show its notes before releasing:",
		Command:  command,
		Sentence: "preview the release again with " + command + ", and show its notes before releasing",
	}}}
}

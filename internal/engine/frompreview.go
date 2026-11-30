package engine

import (
	"context"
	"errors"
	"fmt"

	"mint/internal/config"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/runner"
)

// errNoPreview is a --from-preview release finding no preview of the repo's to ship.
var errNoPreview = errors.New("no preview exists for this repo")

// bindPreview is the notes the last dry run showed for this release, which a
// --from-preview run ships, or nil for any other run. It keys the tree as the dry run
// did and looks the notes up. A miss fails preflight naming what changed since the
// preview, with the move to preview again, and returns an exit-1 *AbortError; so does
// a tree it can't key, the run having nothing to bind.
func bindPreview(ctx context.Context, deps ReleaseDeps, root string, cfg config.Config, state notes.SelectState, versionKey string, opts ReleaseOptions) (*notescache.Entry, error) {
	if !opts.FromPreview {
		return nil, nil
	}
	p := deps.Presenter
	in, err := previewInputs(ctx, deps.Runner, root, cfg, state, versionKey)
	if err != nil {
		return nil, surface(p, stagePreflight, err)
	}
	entry, err := lookUpPreview(deps.NoteCache, root, in, cfg.Release.TagPrefix)
	if err != nil {
		surfaceStageFailure(p, stagePreflight, err)
		p.NextMoves(previewAgainMoves(releaseRerun(opts)))
		return nil, abort(err)
	}
	return &entry, nil
}

// previewInputs are the inputs a dry run of versionKey over root's tree as it stands
// keyed the notes it showed on.
func previewInputs(ctx context.Context, r runner.CommandRunner, root string, cfg config.Config, state notes.SelectState, versionKey string) (notescache.Inputs, error) {
	assembler := notes.NewAssembler(r, root, notesExcludeConfig(cfg))
	keyed, err := notes.KeyInputs(ctx, assembler, root, state, cfg.Release)
	if err != nil {
		return notescache.Inputs{}, err
	}
	return notescache.Inputs{Diff: keyed.Diff, Version: versionKey, Instructions: keyed.Instructions}, nil
}

// lookUpPreview is the entry keyed on in, whatever its kind, or the error naming why
// none is, its versions named with tagPrefix. An entry that can't be read is no
// preview, as is a run with no cache.
func lookUpPreview(cache NoteCacheReader, root string, in notescache.Inputs, tagPrefix string) (notescache.Entry, error) {
	if cache == nil {
		return notescache.Entry{}, errNoPreview
	}
	if entry, found, err := cache.Lookup(root, in.Key()); err == nil && found {
		return entry, nil
	}
	miss, newest := cache.Explain(root, in)
	return notescache.Entry{}, previewMiss(miss, tagPrefix+newest.Version, tagPrefix+in.Version)
}

// previewMiss is the refusal for miss, in words an agent can pass on: previewed is
// the version the newest preview was of, releasing the run's.
func previewMiss(miss notescache.Miss, previewed, releasing string) error {
	switch miss {
	case notescache.MissNoEntry:
		return errNoPreview
	case notescache.MissVersion:
		return fmt.Errorf("the preview was for %s, and this release is %s", previewed, releasing)
	case notescache.MissDiff:
		return errors.New("the code changed since the preview")
	case notescache.MissInstructions:
		return errors.New("the notes prompt or context changed since the preview")
	}
	return errors.New("the preview doesn't match this release")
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

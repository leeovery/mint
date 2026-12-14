package engine

import (
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
)

// previewKeeper is a dry run's hold on its releasable's preview record: it clears the
// record as the run starts, where the clear succeeds, and records the notes the run
// shows. It is nil for a real run, which never touches the record.
type previewKeeper struct {
	// store is nil where mint has no cache directory, so no preview can be kept.
	store PreviewRecord
	// releasable is the releasable released, whose record it is.
	releasable gitrepo.Releasable
	// supplied is a --notes-file dry run's, which keeps no preview, cache or not.
	supplied bool
	// clearErr is why the last preview couldn't be cleared, so may still stand.
	clearErr error
}

// startPreview clears releasable's preview as soon as a dry run has located the
// releasable, before any later step can fail, the releasable's checks included, so where
// the clear succeeds a dry run that fails, or shows a --notes-file body, leaves none
// behind; supplied says it shows one. Another releasable's preview is never touched. It
// returns nil for a real run. What it couldn't do it warns of once the run has started
// (warnUnkept), as a warning can't draw before the run's header.
//
// Accepted: a failed clear followed by a failure before the header (the releasable's
// checks, the config, the branch, the version) never warns, and leaves the older preview.
// It fails safe, as --from-preview still checks that preview against every input it came
// from.
func startPreview(deps ReleaseDeps, releasable gitrepo.Releasable, dryRun, supplied bool) *previewKeeper {
	if !dryRun {
		return nil
	}
	k := &previewKeeper{releasable: releasable, supplied: supplied}
	if deps.NoteCache != nil {
		k.store = deps.NoteCache
		k.clearErr = k.store.ClearPreview(releasable)
	}
	return k
}

// warnUnkept warns where the dry run can keep no preview, mint having no cache
// directory, unless it shows a --notes-file body, which keeps none anyway; or where it
// couldn't clear the last one.
func (k *previewKeeper) warnUnkept(p presenter.Presenter) {
	switch {
	case k == nil:
	case k.store == nil && !k.supplied:
		warnPreview(p, "mint has no cache directory, so this preview can't be kept for --from-preview", nil)
	case k.clearErr != nil:
		warnPreview(p, "could not clear the last preview", k.clearErr)
	}
}

// record records preview, the notes the dry run shows, hashing from, the inputs they
// came from, so --from-preview can ship them. A failed write only warns, saying what
// --from-preview finds instead: none where the clear succeeded, else the last preview.
func (k *previewKeeper) record(p presenter.Presenter, preview notescache.Preview, from notes.CacheInputs) {
	if k == nil || k.store == nil {
		return
	}
	err := k.store.WritePreview(k.releasable, preview, from.Diff, from.Instructions, from.CommitText)
	switch {
	case err == nil:
	case k.clearErr == nil:
		warnPreview(p, "could not record the preview, so --from-preview has none to ship", err)
	default:
		warnPreview(p, "could not record the preview, so --from-preview may still find the last one", err)
	}
}

// warnPreview emits the warn-only notice, message, with cause's words where there is
// one, when a dry run can't keep its preview: the dry run changed nothing, so it still
// finishes.
func warnPreview(p presenter.Presenter, message string, cause error) {
	w := presenter.Warning{Label: dryRunLabel, Message: message}
	if cause != nil {
		w.Output = cause.Error()
	}
	p.Warn(w)
}

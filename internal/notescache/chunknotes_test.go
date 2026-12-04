package notescache_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mint/internal/gitrepo"
	"mint/internal/notescache"
)

// appRepo is a repo released whole.
var appRepo = gitrepo.Releasable{Root: "/Users/lee/Code/app"}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

func TestChunkNotes_Save_WritesTheTagsFileUnderTheRepoPathWithSeparatorsAsDashes(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	const saved = "- part one notes\n\n- part two notes"

	path, err := notescache.NewChunkNotes(base).Save(appRepo, "v1.4.0", saved)
	if err != nil {
		t.Fatalf("Save returned unexpected error: %v", err)
	}

	if want := filepath.Join(base, "-Users-lee-Code-app", "v1.4.0.md"); path != want {
		t.Errorf("Save path = %q, want %q", path, want)
	}
	if got := readFile(t, path); got != saved {
		t.Errorf("saved file = %q, want the notes byte for byte %q", got, saved)
	}
}

// A releasable's chunk notes are filed under the releasable's own name, never its repo's
// nor a sibling repo's named for it.
func TestChunkNotes_Save_AReleasablesFileIsUnderTheReleasablesOwnName(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	store := notescache.NewChunkNotes(base)
	releasable := gitrepo.Releasable{Root: appRepo.Root, Dir: "pipeline"}

	path, err := store.Save(releasable, "pipeline/v1.4.0", "- the releasable's notes")
	if err != nil {
		t.Fatalf("Save returned unexpected error: %v", err)
	}
	if want := filepath.Join(base, releasable.Scope(), "pipeline", "v1.4.0.md"); path != want {
		t.Errorf("Save path = %q, want %q", path, want)
	}
	for _, other := range []gitrepo.Releasable{appRepo, {Root: "/Users/lee/Code/app-pipeline"}} {
		if _, err := os.Stat(filepath.Join(base, other.Scope())); !os.IsNotExist(err) {
			t.Errorf("%+v's chunk notes folder: %v, want none", other, err)
		}
	}
}

func TestChunkNotes_Save_ALaterSaveForTheSameTagOverwritesTheFile(t *testing.T) {
	t.Parallel()

	store := notescache.NewChunkNotes(t.TempDir())
	if _, err := store.Save(appRepo, "v1.4.0", "- the earlier run's notes\n- and more of them"); err != nil {
		t.Fatalf("first Save returned unexpected error: %v", err)
	}

	path, err := store.Save(appRepo, "v1.4.0", "- the later run's notes")
	if err != nil {
		t.Fatalf("second Save returned unexpected error: %v", err)
	}

	if got := readFile(t, path); got != "- the later run's notes" {
		t.Errorf("saved file = %q, want only the later run's notes", got)
	}
}

func TestChunkNotes_Save_SavedFileOutlivesTheNoteCachePrune(t *testing.T) {
	t.Parallel()

	userCache := t.TempDir()
	path, err := notescache.NewChunkNotes(filepath.Join(userCache, "mint", "chunk-notes")).Save(appRepo, "v1.4.0", "- saved notes")
	if err != nil {
		t.Fatalf("Save returned unexpected error: %v", err)
	}
	cache := notescache.NewStore(filepath.Join(userCache, "mint", "cache"), func() time.Time { return fixedClock })
	if err := cache.Write(appRepo, "keep", "previewed body", nil); err != nil {
		t.Fatalf("cache Write returned unexpected error: %v", err)
	}

	cache.Prune(appRepo, "keep")

	if got := readFile(t, path); got != "- saved notes" {
		t.Errorf("saved file after the cache prune = %q, want it untouched", got)
	}
}

func TestUserChunkNotes_Save_WritesUnderTheUserCacheDirsMintChunkNotes(t *testing.T) {
	t.Parallel()

	userCache := t.TempDir()
	store := notescache.NewUserChunkNotes(func() (string, error) { return userCache, nil })

	path, err := store.Save(appRepo, "v1.4.0", "- saved notes")
	if err != nil {
		t.Fatalf("Save returned unexpected error: %v", err)
	}

	if want := filepath.Join(userCache, "mint", "chunk-notes", "-Users-lee-Code-app", "v1.4.0.md"); path != want {
		t.Errorf("Save path = %q, want %q", path, want)
	}
	if got := readFile(t, path); got != "- saved notes" {
		t.Errorf("saved file = %q, want the notes byte for byte", got)
	}
}

func TestUserChunkNotes_Save_AnUnresolvableUserCacheDirReturnsItsErrorVerbatim(t *testing.T) {
	t.Parallel()

	unresolved := errors.New("neither $XDG_CACHE_HOME nor $HOME are defined")
	store := notescache.NewUserChunkNotes(func() (string, error) { return "", unresolved })

	path, err := store.Save(appRepo, "v1.4.0", "- saved notes")

	if path != "" || err == nil || err.Error() != unresolved.Error() {
		t.Errorf("Save = (%q, %v), want no path and the resolution error %q verbatim", path, err, unresolved)
	}
}

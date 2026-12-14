package notescache_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mint/internal/gitrepo"
	"mint/internal/notescache"
)

// fixedClock is the deterministic write time the store tests inject so the
// stamp recorded with each entry is exactly assertable.
var fixedClock = time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)

// keyInputs is a representative set of the four cache-key components: the
// post-diff_exclude diff fed to the AI, the commit text its calls carried, the computed
// next version, and the resolved prompt/context instructions.
func keyInputs() (diff, commitText, version, instructions string) {
	return "diff --git a/auth.go b/auth.go\n+package auth\n", "Commit messages for this release…\n\nfeat: add auth", "1.2.4", "DEFAULT PROMPT + context"
}

// TestKey_Deterministic proves the key is a stable function of its four inputs:
// the same (diff, commit text, version, instructions) always hashes to the same key.
func TestKey_Deterministic(t *testing.T) {
	t.Parallel()

	diff, commitText, version, instructions := keyInputs()
	first := notescache.Key(diff, commitText, version, instructions)
	second := notescache.Key(diff, commitText, version, instructions)
	if first != second {
		t.Errorf("Key is not deterministic: %q != %q", first, second)
	}
	if first == "" {
		t.Errorf("Key returned empty string")
	}
}

// TestKey_ChangesWithEachInput proves the key changes when ANY of the four
// inputs changes — the post-diff_exclude diff, the commit text, the computed version,
// or the resolved prompt/context. Each variant must differ from the baseline AND from
// every other variant (so no two distinct inputs collide on the same key).
func TestKey_ChangesWithEachInput(t *testing.T) {
	t.Parallel()

	diff, commitText, version, instructions := keyInputs()
	base := notescache.Key(diff, commitText, version, instructions)

	tests := []struct {
		name string
		key  string
	}{
		{name: "diff changed", key: notescache.Key(diff+"\n+more", commitText, version, instructions)},
		{name: "commit message reworded", key: notescache.Key(diff, commitText+" (closes a security hole)", version, instructions)},
		{name: "version changed", key: notescache.Key(diff, commitText, "1.3.0", instructions)},
		{name: "instructions changed", key: notescache.Key(diff, commitText, version, instructions+" extra context")},
	}

	seen := map[string]string{base: "baseline"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.key == base {
				t.Errorf("key did not change when %s", tt.name)
			}
			if prior, ok := seen[tt.key]; ok {
				t.Errorf("key for %q collides with %q", tt.name, prior)
			}
			seen[tt.key] = tt.name
		})
	}
}

// TestKey_InvariantToFieldBoundaries proves the canonical concatenation is
// unambiguous: shifting bytes across the field boundary produces a DIFFERENT key
// (no naive concatenation collision where "ab"+"c" and "a"+"bc" hash alike).
func TestKey_InvariantToFieldBoundaries(t *testing.T) {
	t.Parallel()

	a := notescache.Key("ab", "c", "d", "e")
	b := notescache.Key("a", "bc", "d", "e")
	if a == b {
		t.Errorf("ambiguous concatenation: distinct field splits hashed to the same key %q", a)
	}
}

// TestStore_Write_PersistsBodyAndStamp proves a write stores BOTH the note
// body and the write time under the computed key, recoverable
// from the on-disk entry. The write time is the injected clock, so it is
// deterministic.
func TestStore_Write_PersistsBodyAndStamp(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repo := gitrepo.Releasable{Root: t.TempDir()}
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	diff, commitText, version, instructions := keyInputs()
	key := notescache.Key(diff, commitText, version, instructions)
	const body = "TL;DR: cached preview body.\n"

	if err := store.Write(repo, key, body, nil); err != nil {
		t.Fatalf("Write returned unexpected error: %v", err)
	}

	entry := readEntry(t, cacheRoot, repo, key)
	if entry.Body != body {
		t.Errorf("entry Body = %q, want %q", entry.Body, body)
	}
	if !entry.WrittenAt.Equal(fixedClock) {
		t.Errorf("entry WrittenAt = %v, want the injected write time %v", entry.WrittenAt, fixedClock)
	}
}

// TestStore_Write_RepoScoped proves the cache is repo-scoped: two repos writing
// the SAME key land in DIFFERENT cache files, so previews never collide across
// repos.
func TestStore_Write_RepoScoped(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	repoA := gitrepo.Releasable{Root: t.TempDir()}
	repoB := gitrepo.Releasable{Root: t.TempDir()}
	diff, commitText, version, instructions := keyInputs()
	key := notescache.Key(diff, commitText, version, instructions)

	if err := store.Write(repoA, key, "body A", nil); err != nil {
		t.Fatalf("Write repoA: %v", err)
	}
	if err := store.Write(repoB, key, "body B", nil); err != nil {
		t.Fatalf("Write repoB: %v", err)
	}

	pathA := store.EntryPath(repoA, key)
	pathB := store.EntryPath(repoB, key)
	if pathA == pathB {
		t.Fatalf("repo-scoped entry paths collided: %q", pathA)
	}
	if got := readEntry(t, cacheRoot, repoA, key); got.Body != "body A" {
		t.Errorf("repoA entry Body = %q, want %q", got.Body, "body A")
	}
	if got := readEntry(t, cacheRoot, repoB, key); got.Body != "body B" {
		t.Errorf("repoB entry Body = %q, want %q", got.Body, "body B")
	}
}

// TestStore_Lookup_ReturnsTheEntry proves a Lookup of a just-written key returns
// the entry and found=true; the body and the write time
// round-trip through the read.
func TestStore_Lookup_ReturnsTheEntry(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repo := gitrepo.Releasable{Root: t.TempDir()}
	writeStore := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	diff, commitText, version, instructions := keyInputs()
	key := notescache.Key(diff, commitText, version, instructions)
	const body = "TL;DR: cached preview body.\n"
	if err := writeStore.Write(repo, key, body, nil); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// The reading store reads half an hour after the write.
	readStore := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock.Add(30 * time.Minute) })
	entry, found, err := readStore.Lookup(repo, key)
	if err != nil {
		t.Fatalf("Lookup returned unexpected error: %v", err)
	}
	if !found {
		t.Fatalf("Lookup found=false for a just-written entry")
	}
	if entry.Body != body {
		t.Errorf("Lookup Body = %q, want %q", entry.Body, body)
	}
	if !entry.WrittenAt.Equal(fixedClock) {
		t.Errorf("Lookup WrittenAt = %v, want %v", entry.WrittenAt, fixedClock)
	}
}

// TestStore_Lookup_AbsentKeyNotFound proves a Lookup of a never-written key returns
// found=false with no error — a clean cache miss the reuse side treats as "regenerate".
func TestStore_Lookup_AbsentKeyNotFound(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repo := gitrepo.Releasable{Root: t.TempDir()}
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	_, found, err := store.Lookup(repo, notescache.Key("never", "", "written", "key"))
	if err != nil {
		t.Fatalf("Lookup of an absent key returned an error: %v", err)
	}
	if found {
		t.Errorf("Lookup found=true for an absent key")
	}
}

// TestStore_Lookup_AnEntryNeverExpires proves an entry is found however long after its
// write it is read: the key already says whether anything that shapes the notes
// changed.
func TestStore_Lookup_AnEntryNeverExpires(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repo := gitrepo.Releasable{Root: t.TempDir()}
	writeStore := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	diff, commitText, version, instructions := keyInputs()
	key := notescache.Key(diff, commitText, version, instructions)
	if err := writeStore.Write(repo, key, "old body", nil); err != nil {
		t.Fatalf("Write: %v", err)
	}

	for _, age := range []time.Duration{time.Hour + time.Minute, 400 * 24 * time.Hour} {
		readStore := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock.Add(age) })
		entry, found, err := readStore.Lookup(repo, key)
		if err != nil {
			t.Fatalf("Lookup %v after the write returned unexpected error: %v", age, err)
		}
		if !found || entry.Body != "old body" {
			t.Errorf("Lookup %v after the write = (%q, found %v), want the entry", age, entry.Body, found)
		}
	}
}

// TestStore_Lookup_CorruptEntry proves the chosen READ contract (option a): a present
// but undecodable entry (corrupt JSON — e.g. a partial file left by a killed dry-run
// process) is NOT silently swallowed as a miss. Lookup returns a non-nil decode error
// AND found=false, so the engine caller can DISTINGUISH a corrupt read from a clean
// miss and warn before regenerating. The store stays honest about the read failure;
// the degrade-to-regeneration decision lives at the engine seam, matching the
// warn-only WRITE side.
func TestStore_Lookup_CorruptEntry(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repo := gitrepo.Releasable{Root: t.TempDir()}
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	diff, commitText, version, instructions := keyInputs()
	key := notescache.Key(diff, commitText, version, instructions)

	// Pre-write a corrupt (undecodable) entry at the key's path, as a killed write or a
	// filesystem glitch might leave behind. EntryPath gives the exact location Lookup
	// reads; the directory must exist first.
	entryPath := store.EntryPath(repo, key)
	if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
		t.Fatalf("creating cache dir: %v", err)
	}
	if err := os.WriteFile(entryPath, []byte("{not valid json"), 0o644); err != nil {
		t.Fatalf("writing corrupt entry: %v", err)
	}

	entry, found, err := store.Lookup(repo, key)
	if err == nil {
		t.Fatalf("Lookup of a corrupt entry returned nil error; a decode failure must surface")
	}
	if found {
		t.Errorf("Lookup found=true for a corrupt entry; a corrupt read is never a live match")
	}
	if entry != (notescache.Entry{}) {
		t.Errorf("Lookup returned a non-zero entry %+v for a corrupt read; want the zero Entry", entry)
	}
}

// readEntry decodes the on-disk cache entry for (repo, key) under cacheRoot,
// failing the test if it is missing or malformed.
func readEntry(t *testing.T, cacheRoot string, repo gitrepo.Releasable, key string) notescache.Entry {
	t.Helper()
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })
	data, err := os.ReadFile(store.EntryPath(repo, key))
	if err != nil {
		t.Fatalf("reading cache entry: %v", err)
	}
	var entry notescache.Entry
	if err := json.Unmarshal(data, &entry); err != nil {
		t.Fatalf("decoding cache entry: %v", err)
	}
	return entry
}

// TestStore_Prune proves prune bounds the cache to the kept entry: it deletes every
// other entry, leaves the kept one intact, never touches the .gitignore guard, and is
// a no-op on an unwritten cache dir.
func TestStore_Prune(t *testing.T) {
	t.Parallel()

	repo := gitrepo.Releasable{Root: t.TempDir()}
	store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })

	// No-op on an untouched store (the cache dir does not exist yet).
	store.Prune(repo, notescache.Key("d", "", "1.0.0", "p"))

	keepKey := notescache.Key("keep-diff", "", "1.0.0", "prompt")
	staleA := notescache.Key("stale-A", "", "1.0.0", "prompt")
	staleB := notescache.Key("stale-B", "", "0.9.0", "prompt")
	for _, k := range []string{keepKey, staleA, staleB} {
		if err := store.Write(repo, k, "body-"+k, nil); err != nil {
			t.Fatalf("Write(%s): %v", k, err)
		}
	}

	store.Prune(repo, keepKey)

	// The cache lives under the store's base (not in the repo), per project; derive the
	// dir from EntryPath so the test never hardcodes the layout.
	cacheDir := filepath.Dir(store.EntryPath(repo, keepKey))
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("reading cache dir: %v", err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if len(got) != 1 || got[0] != keepKey+".json" {
		t.Errorf("after prune cache entries = %v, want only %q", got, keepKey+".json")
	}

	// The kept entry is still readable after the prune.
	if _, found, err := store.Lookup(repo, keepKey); err != nil || !found {
		t.Errorf("kept entry not readable after prune (found=%v, err=%v)", found, err)
	}
}

// A releasable's prune keeps to its own entries: a sibling repo named for it, or another
// releasable whose folder reads the same with its slash a dash, keeps every entry it wrote.
func TestStore_Prune_AReleasablesPruneLeavesEveryOtherReleasablesEntries(t *testing.T) {
	t.Parallel()

	store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
	root := filepath.FromSlash("/code/app")
	pruned := gitrepo.Releasable{Root: root, Dir: "apps/v1"}
	others := []gitrepo.Releasable{
		{Root: root},
		{Root: root, Dir: "apps-v1"},
		{Root: filepath.FromSlash("/code/app-apps/v1")},
	}
	for _, releasable := range append([]gitrepo.Releasable{pruned}, others...) {
		if err := store.Write(releasable, "stale", "body", nil); err != nil {
			t.Fatalf("Write %+v: %v", releasable, err)
		}
	}

	store.Prune(pruned, "current")

	if _, found, _ := store.Lookup(pruned, "stale"); found {
		t.Errorf("the pruned releasable's stale entry stayed, want it pruned")
	}
	for _, other := range others {
		if _, found, err := store.Lookup(other, "stale"); err != nil || !found {
			t.Errorf("%+v's entry after another releasable's prune: found %v, err %v; want it kept", other, found, err)
		}
	}
}

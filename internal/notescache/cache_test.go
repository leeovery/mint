package notescache_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mint/internal/notes"
	"mint/internal/notescache"
)

// fixedClock is the deterministic write time the store tests inject so the stamp
// recorded with each entry is exactly assertable.
var fixedClock = time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)

// keyInputs is a representative set of the three cache-key components: the
// post-diff_exclude diff fed to the AI, the computed next version, and the
// resolved prompt/context instructions.
func keyInputs() (diff, version, instructions string) {
	return "diff --git a/auth.go b/auth.go\n+package auth\n", "1.2.4", "DEFAULT PROMPT + context"
}

// inputs is keyInputs as an Inputs.
func inputs() notescache.Inputs {
	diff, version, instructions := keyInputs()
	return notescache.Inputs{Diff: diff, Version: version, Instructions: instructions}
}

// aiEntry is an entry of the AI's notes with body.
func aiEntry(body string) notescache.Entry {
	return notescache.Entry{Body: body, Kind: notes.KindNormalAI}
}

// TestKey_Deterministic proves the key is a stable function of its three inputs:
// the same (diff, version, instructions) always hashes to the same key.
func TestKey_Deterministic(t *testing.T) {
	t.Parallel()

	diff, version, instructions := keyInputs()
	first := notescache.Key(diff, version, instructions)
	second := notescache.Key(diff, version, instructions)
	if first != second {
		t.Errorf("Key is not deterministic: %q != %q", first, second)
	}
	if first == "" {
		t.Errorf("Key returned empty string")
	}
	if got := inputs().Key(); got != first {
		t.Errorf("Inputs.Key = %q, want Key of its fields %q", got, first)
	}
}

// TestKey_ChangesWithEachInput proves the key changes when ANY of the three
// inputs changes — the post-diff_exclude diff, the computed version, or the
// resolved prompt/context. Each variant must differ from the baseline AND from
// every other variant (so no two distinct inputs collide on the same key).
func TestKey_ChangesWithEachInput(t *testing.T) {
	t.Parallel()

	diff, version, instructions := keyInputs()
	base := notescache.Key(diff, version, instructions)

	tests := []struct {
		name string
		key  string
	}{
		{name: "diff changed", key: notescache.Key(diff+"\n+more", version, instructions)},
		{name: "version changed", key: notescache.Key(diff, "1.3.0", instructions)},
		{name: "instructions changed", key: notescache.Key(diff, version, instructions+" extra context")},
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

	a := notescache.Key("ab", "c", "d")
	b := notescache.Key("a", "bc", "d")
	if a == b {
		t.Errorf("ambiguous concatenation: distinct field splits hashed to the same key %q", a)
	}
}

// TestStore_Write_PersistsTheEntryWithWhatItWasKeyedOn proves a write stores the note
// body, its kind, the version it was keyed on and the write time under the key of its
// inputs, recoverable from the on-disk entry.
func TestStore_Write_PersistsTheEntryWithWhatItWasKeyedOn(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repoRoot := t.TempDir()
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })
	const body = "TL;DR: cached preview body.\n"

	if err := store.Write(repoRoot, inputs(), notescache.Entry{Body: body, Kind: notes.KindNoAI}); err != nil {
		t.Fatalf("Write returned unexpected error: %v", err)
	}

	entry := readEntry(t, cacheRoot, repoRoot, inputs().Key())
	if entry.Body != body {
		t.Errorf("entry Body = %q, want %q", entry.Body, body)
	}
	if entry.Kind != notes.KindNoAI {
		t.Errorf("entry Kind = %v, want KindNoAI", entry.Kind)
	}
	if entry.Version != inputs().Version {
		t.Errorf("entry Version = %q, want %q", entry.Version, inputs().Version)
	}
	if !entry.WrittenAt.Equal(fixedClock) {
		t.Errorf("entry WrittenAt = %v, want the injected write time %v", entry.WrittenAt, fixedClock)
	}
}

// TestStore_Write_RecordsEveryKindARunShows proves each kind a run can show round-trips
// through an entry, and a kind no run caches is refused.
func TestStore_Write_RecordsEveryKindARunShows(t *testing.T) {
	t.Parallel()

	for _, kind := range []notes.Kind{notes.KindNormalAI, notes.KindFallback, notes.KindNoAI, notes.KindDegenerate, notes.KindFirstRelease} {
		repoRoot := t.TempDir()
		store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
		if err := store.Write(repoRoot, inputs(), notescache.Entry{Body: "body", Kind: kind}); err != nil {
			t.Fatalf("Write of kind %v returned unexpected error: %v", kind, err)
		}
		entry, found, err := store.Lookup(repoRoot, inputs().Key())
		if err != nil || !found || entry.Kind != kind {
			t.Errorf("Lookup = (%v, found %v, err %v), want an entry of kind %v", entry.Kind, found, err, kind)
		}
	}
	for _, kind := range []notes.Kind{notes.KindSupplied, notes.KindFloor} {
		store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
		if err := store.Write(t.TempDir(), inputs(), notescache.Entry{Body: "body", Kind: kind}); err == nil {
			t.Errorf("Write of kind %v returned no error, want it refused", kind)
		}
	}
}

// TestStore_Lookup_AnEntryWithNoKindReadsAsTheAIs proves an entry written before kinds
// were recorded, when only the AI's notes were cached, reads as the AI's.
func TestStore_Lookup_AnEntryWithNoKindReadsAsTheAIs(t *testing.T) {
	t.Parallel()

	repoRoot := t.TempDir()
	store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
	writeRaw(t, store, repoRoot, inputs().Key(), `{"body":"old body","written_at":"2026-06-11T12:00:00Z"}`)

	entry, found, err := store.Lookup(repoRoot, inputs().Key())
	if err != nil || !found {
		t.Fatalf("Lookup = (found %v, err %v), want the old entry", found, err)
	}
	if entry.Kind != notes.KindNormalAI || entry.Body != "old body" {
		t.Errorf("entry = (%v, %q), want the old body as KindNormalAI", entry.Kind, entry.Body)
	}
}

// TestStore_Write_RepoScoped proves the cache is repo-scoped: two repos writing
// the SAME key land in DIFFERENT cache files, so previews never collide across
// repos.
func TestStore_Write_RepoScoped(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	repoA := t.TempDir()
	repoB := t.TempDir()
	key := inputs().Key()

	if err := store.Write(repoA, inputs(), aiEntry("body A")); err != nil {
		t.Fatalf("Write repoA: %v", err)
	}
	if err := store.Write(repoB, inputs(), aiEntry("body B")); err != nil {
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

// TestStore_Lookup_ReturnsAnEntryHoweverOld proves a Lookup of a written key returns
// the entry and found=true whenever it is read: an entry never expires, as its key
// already says whether anything that shapes the notes changed.
func TestStore_Lookup_ReturnsAnEntryHoweverOld(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repoRoot := t.TempDir()
	writeStore := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })
	const body = "TL;DR: cached preview body.\n"
	if err := writeStore.Write(repoRoot, inputs(), aiEntry(body)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	for _, age := range []time.Duration{0, time.Hour + time.Minute, 400 * 24 * time.Hour} {
		readStore := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock.Add(age) })
		entry, found, err := readStore.Lookup(repoRoot, inputs().Key())
		if err != nil {
			t.Fatalf("Lookup %v after the write returned unexpected error: %v", age, err)
		}
		if !found || entry.Body != body || !entry.WrittenAt.Equal(fixedClock) {
			t.Errorf("Lookup %v after the write = (%q, %v, found %v), want the entry written at %v", age, entry.Body, entry.WrittenAt, found, fixedClock)
		}
	}
}

// TestStore_Lookup_AbsentKeyNotFound proves a Lookup of a never-written key returns
// found=false with no error — a clean cache miss the reuse side treats as "regenerate".
func TestStore_Lookup_AbsentKeyNotFound(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repoRoot := t.TempDir()
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })

	_, found, err := store.Lookup(repoRoot, notescache.Key("never", "written", "key"))
	if err != nil {
		t.Fatalf("Lookup of an absent key returned an error: %v", err)
	}
	if found {
		t.Errorf("Lookup found=true for an absent key")
	}
}

// TestStore_Lookup_CorruptEntry proves the chosen READ contract (option a): a present
// but undecodable entry (corrupt JSON — e.g. a partial file left by a killed dry-run
// process) is NOT silently swallowed as a miss. Lookup returns a non-nil decode error
// AND found=false, so the engine caller can DISTINGUISH a corrupt read from a clean
// miss. The store stays honest about the read failure; the degrade-to-regeneration
// decision lives at the engine seam, matching the warn-only WRITE side.
func TestStore_Lookup_CorruptEntry(t *testing.T) {
	t.Parallel()

	cacheRoot := t.TempDir()
	repoRoot := t.TempDir()
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })
	key := inputs().Key()
	writeRaw(t, store, repoRoot, key, "{not valid json")

	entry, found, err := store.Lookup(repoRoot, key)
	if err == nil {
		t.Fatalf("Lookup of a corrupt entry returned nil error; a decode failure must surface")
	}
	if found {
		t.Errorf("Lookup found=true for a corrupt entry; a corrupt read is never a match")
	}
	if entry != (notescache.Entry{}) {
		t.Errorf("Lookup returned a non-zero entry %+v for a corrupt read; want the zero Entry", entry)
	}
}

// TestStore_Explain_NamesWhatChangedSinceTheNewestEntry proves Explain measures the
// inputs a lookup missed on against the newest entry: no entry, then the version,
// then the diff, then the instructions, and an entry that recorded none of them.
func TestStore_Explain_NamesWhatChangedSinceTheNewestEntry(t *testing.T) {
	t.Parallel()

	diff, version, instructions := keyInputs()
	for _, tc := range []struct {
		name   string
		lookup notescache.Inputs
		raw    string
		want   notescache.Miss
	}{
		{name: "no entry", lookup: inputs(), want: notescache.MissNoEntry},
		{name: "another version", lookup: notescache.Inputs{Diff: diff + "+more\n", Version: "1.3.0", Instructions: instructions + "!"}, want: notescache.MissVersion},
		{name: "another diff", lookup: notescache.Inputs{Diff: diff + "+more\n", Version: version, Instructions: instructions + "!"}, want: notescache.MissDiff},
		{name: "other instructions", lookup: notescache.Inputs{Diff: diff, Version: version, Instructions: instructions + "!"}, want: notescache.MissInstructions},
		{name: "an entry that recorded none", lookup: inputs(), raw: `{"body":"old","written_at":"2026-06-11T12:00:00Z"}`, want: notescache.MissUnrecorded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repoRoot := t.TempDir()
			store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
			switch {
			case tc.raw != "":
				writeRaw(t, store, repoRoot, "old", tc.raw)
			case tc.want != notescache.MissNoEntry:
				if err := store.Write(repoRoot, inputs(), aiEntry("previewed")); err != nil {
					t.Fatalf("Write: %v", err)
				}
			}

			miss, newest := store.Explain(repoRoot, tc.lookup)
			if miss != tc.want {
				t.Errorf("Explain = %v, want %v", miss, tc.want)
			}
			if tc.want == notescache.MissVersion && newest.Version != version {
				t.Errorf("Explain's entry is for version %q, want %q", newest.Version, version)
			}
		})
	}
}

// TestStore_Explain_ReadsTheNewestEntry proves that where entries a prune left behind
// remain, Explain measures against the one written last, skipping any it can't read.
func TestStore_Explain_ReadsTheNewestEntry(t *testing.T) {
	t.Parallel()

	repoRoot := t.TempDir()
	cacheRoot := t.TempDir()
	diff, _, instructions := keyInputs()
	older := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })
	newer := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock.Add(time.Minute) })
	if err := newer.Write(repoRoot, notescache.Inputs{Diff: diff, Version: "1.3.0", Instructions: instructions}, aiEntry("newer")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := older.Write(repoRoot, inputs(), aiEntry("older")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	writeRaw(t, older, repoRoot, "corrupt", "{not valid json")

	miss, newest := older.Explain(repoRoot, notescache.Inputs{Diff: diff, Version: "1.3.0", Instructions: instructions + "!"})
	if miss != notescache.MissInstructions || newest.Body != "newer" {
		t.Errorf("Explain = (%v, %q), want MissInstructions against the newer entry", miss, newest.Body)
	}
}

// writeRaw writes doc as the entry under key for repoRoot, as an older mint or a
// killed write might have left it.
func writeRaw(t *testing.T, store *notescache.Store, repoRoot, key, doc string) {
	t.Helper()
	path := store.EntryPath(repoRoot, key)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating cache dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatalf("writing raw entry: %v", err)
	}
}

// readEntry decodes the on-disk cache entry for (repoRoot, key) under cacheRoot,
// failing the test if it is missing or malformed.
func readEntry(t *testing.T, cacheRoot, repoRoot, key string) notescache.Entry {
	t.Helper()
	store := notescache.NewStore(cacheRoot, func() time.Time { return fixedClock })
	data, err := os.ReadFile(store.EntryPath(repoRoot, key))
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
// other entry, leaves the kept one intact, and is a no-op on an unwritten cache dir.
func TestStore_Prune(t *testing.T) {
	t.Parallel()

	repoRoot := t.TempDir()
	store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })

	// No-op on an untouched store (the cache dir does not exist yet).
	store.Prune(repoRoot, notescache.Key("d", "1.0.0", "p"))

	keep := notescache.Inputs{Diff: "keep-diff", Version: "1.0.0", Instructions: "prompt"}
	staleA := notescache.Inputs{Diff: "stale-A", Version: "1.0.0", Instructions: "prompt"}
	staleB := notescache.Inputs{Diff: "stale-B", Version: "0.9.0", Instructions: "prompt"}
	for _, in := range []notescache.Inputs{keep, staleA, staleB} {
		if err := store.Write(repoRoot, in, aiEntry("body-"+in.Diff)); err != nil {
			t.Fatalf("Write(%s): %v", in.Diff, err)
		}
	}

	store.Prune(repoRoot, keep.Key())

	// The cache lives under the store's base (not in the repo), per project; derive the
	// dir from EntryPath so the test never hardcodes the layout.
	cacheDir := filepath.Dir(store.EntryPath(repoRoot, keep.Key()))
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("reading cache dir: %v", err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if len(got) != 1 || got[0] != keep.Key()+".json" {
		t.Errorf("after prune cache entries = %v, want only %q", got, keep.Key()+".json")
	}

	// The kept entry is still readable after the prune.
	if _, found, err := store.Lookup(repoRoot, keep.Key()); err != nil || !found {
		t.Errorf("kept entry not readable after prune (found=%v, err=%v)", found, err)
	}
}

// Package notescache is mint's notes cache, which holds two things per releasable (a repo
// released whole being one releasable).
//
// The REUSE CACHE holds the AI's notes: Write persists the notes the AI wrote on a dry
// or real run, and Lookup lets a later real run for the same inputs reuse the exact
// bytes, so a real run that follows a dry run can offer what was previewed. Its KEY is a hash
// of (the post-diff_exclude diff fed to the AI + the commit text its calls carried + the
// computed next version + the resolved prompt/[release].context) — deliberately NOT the
// HEAD sha, because a pre_tag hook can move HEAD between the dry run and the real run
// without changing what would ship (the commit text leaves mint's own commits out). Each entry stores the note body, with what its merge was composed
// from when a chunked run wrote it, and its write time. An entry never expires: the
// key already says whether anything that shapes the notes changed, and Prune keeps one
// entry per releasable.
//
// The PREVIEW RECORD (preview.go) holds what the last dry run showed, whatever wrote
// it, for --from-preview to ship. Only dry runs write or clear it.
//
// Both are RELEASABLE-SCOPED (namespaced by the releasable's Scope, so previews never
// collide across repos or across the releasables of one) and live under the user's cache
// directory (os.UserCacheDir) in a per-releasable sub-directory — so no project is ever
// polluted with an in-repo cache dir.
//
// ChunkNotes keeps a failed chunked run's finished chunk notes under the same
// per-releasable naming, in a base directory of its own.
package notescache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mint/internal/fsutil"
	"mint/internal/notes"
)

// entryFileExt is the on-disk extension for a cache entry's JSON document.
const entryFileExt = ".json"

// Entry is a single cached note: the generated body, what its merge was composed from
// when a chunked run wrote it, and its write time.
type Entry struct {
	// Body is the generated AI note body, stored verbatim so a reusing run gets the
	// exact bytes that were previewed.
	Body string `json:"body"`
	// Merge is nil unless a chunked run wrote Body.
	Merge *notes.MergeInputs `json:"merge,omitempty"`
	// WrittenAt is the write time: the store's injected clock, never time.Now()
	// directly, so the stamp is deterministic in tests.
	WrittenAt time.Time `json:"written_at"`
}

// Key computes the cache key from the four canonical inputs: the
// post-diff_exclude diff (the filtered diff fed to the AI, NOT the HEAD sha), the
// commit text the AI's calls carried (after the filter and the size rule), the
// computed next version, and the resolved prompt/context (the [release].prompt
// override contents OR the default prompt plus the injected [release].context).
//
// It hashes a LENGTH-PREFIXED concatenation of the four fields so the boundaries
// are unambiguous — shifting bytes across a field boundary (e.g. "ab"+"c" vs
// "a"+"bc") yields a different key, never a collision. The result is the hex
// SHA-256 digest, safe to use as a filename.
func Key(diff, commitText, version, instructions string) string {
	h := sha256.New()
	for _, field := range []string{diff, commitText, version, instructions} {
		// Length-prefix each field so the concatenation is injective: a change in
		// where one field ends and the next begins always changes the digest.
		h.Write([]byte(strconv.Itoa(len(field))))
		h.Write([]byte{0})
		h.Write([]byte(field))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Releasable is whose notes the store and ChunkNotes keep: a releasable of a repo, or a
// repo released whole, by its Scope, a name of one path component no other releasable or
// repo has (that of gitrepo.Releasable, which the engine passes). An alias of the bare
// interface, not a type of its own, so a seam may name it or the stage times' Releasable
// alike.
type Releasable = interface{ Scope() string }

// Store reads and writes note cache entries under a base directory, namespaced into a
// per-releasable sub-directory and stamped with an injected clock. The base is the user
// cache dir in production and a t.TempDir() in tests, so entries never live inside a
// repo.
type Store struct {
	// base is the cache root the entries live under: production passes the user cache
	// dir ({UserCacheDir}/mint/cache); tests pass a t.TempDir(). Entries live under
	// {base}/<per-releasable sub-dir>, so the cache is never inside any repo.
	base string
	// now supplies the write stamp; injected so tests get a deterministic time.
	now func() time.Time
}

// NewStore builds a Store rooted at base (the user cache dir in production, a
// t.TempDir() in tests): entries are namespaced by a per-releasable sub-directory so
// caches never collide across repos or releasables and never live inside a repo. now
// supplies the write stamp.
func NewStore(base string, now func() time.Time) *Store {
	return &Store{base: base, now: now}
}

// Write persists body, with merge, nil for notes a single pass wrote, under key for
// releasable, stamping the entry with the store's clock. It creates the releasable's cache
// directory as needed, then writes the JSON entry atomically.
func (s *Store) Write(releasable Releasable, key, body string, merge *notes.MergeInputs) error {
	dir := s.cacheDir(releasable)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating note cache dir %q: %w", dir, err)
	}

	entry := Entry{Body: body, Merge: merge, WrittenAt: s.now()}
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("encoding note cache entry: %w", err)
	}
	if err := writeFileAtomic(s.EntryPath(releasable, key), data); err != nil {
		return fmt.Errorf("writing note cache entry: %w", err)
	}
	return nil
}

// Lookup reads the cache entry for (releasable, key) and reports whether one exists,
// however old — the reuse side of the cache (task 4-8). An absent entry yields
// (Entry{}, false, nil) so the real run regenerates. A genuine read/decode error (a
// corrupt entry, a permissions failure) propagates so the caller can decide — it is
// NOT swallowed as a miss.
func (s *Store) Lookup(releasable Releasable, key string) (Entry, bool, error) {
	data, err := os.ReadFile(s.EntryPath(releasable, key))
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, false, nil // a clean miss: regenerate.
		}
		return Entry{}, false, fmt.Errorf("reading note cache entry: %w", err)
	}

	var entry Entry
	if err := json.Unmarshal(data, &entry); err != nil {
		return Entry{}, false, fmt.Errorf("decoding note cache entry: %w", err)
	}
	return entry, true, nil
}

// EntryPath returns the absolute path of the cache entry file for (releasable, key).
// It is exported so the reuse side (task 4-8) and tests can locate an entry by its
// computed key.
func (s *Store) EntryPath(releasable Releasable, key string) string {
	return filepath.Join(s.cacheDir(releasable), key+entryFileExt)
}

// cacheDir resolves the releasable's cache directory: {base}/<the releasable's Scope>, a
// readable, filesystem-safe name no other repo or releasable shares.
func (s *Store) cacheDir(releasable Releasable) string {
	return filepath.Join(s.base, releasable.Scope())
}

// Prune deletes every cache entry for releasable EXCEPT keepKey's, bounding the
// releasable's cache to the current diff's note so stale entries (older diffs and
// versions) never accumulate, and never touching another releasable's. It is best-effort
// HOUSEKEEPING: a directory it cannot read is a no-op, and a file it cannot delete is
// left in place (a leftover entry is harmless — reuse is only an optimization). It
// removes ONLY this package's own ".json" entries, so the preview record, which isn't
// one, is never pruned.
func (s *Store) Prune(releasable Releasable, keepKey string) {
	dir := s.cacheDir(releasable)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	keep := keepKey + entryFileExt
	for _, e := range entries {
		if e.IsDir() || e.Name() == keep || !strings.HasSuffix(e.Name(), entryFileExt) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

// entryPerm is the on-disk mode for a cache entry: 0o600, owner-only.
const entryPerm = 0o600

// writeFileAtomic writes data to path crash-safely (temp file + rename) so a crash
// mid-write never leaves a partial entry that a later reuse might read as valid. It
// delegates the shared idiom to fsutil.WriteFile; the caller (Write) wraps the
// returned error with the note-cache context, so it is returned as-is here.
func writeFileAtomic(path string, data []byte) error {
	return fsutil.WriteFile(path, data, entryPerm)
}

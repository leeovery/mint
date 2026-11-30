// Package notescache is mint's notes cache: Write persists the notes a run showed and
// Lookup lets a later run for the same inputs reuse the exact bytes, so a real run
// that follows a dry run ships what was previewed.
//
// The cache KEY is a hash of (the post-diff_exclude diff + the computed next version +
// the resolved prompt/[release].context) — deliberately NOT the HEAD sha, because a
// pre_tag hook can move HEAD between the dry run and the real run without changing what
// would ship. Each entry stores the note body verbatim, the notes path that wrote it
// (its kind), with what its merge was composed from when a chunked run wrote it, and
// the version and a SHA-256 of the diff and of the instructions it was keyed on, so a
// lookup that misses can say which of them changed (Explain). An entry never expires:
// the key already says whether anything that shapes the notes changed, and Prune keeps
// the cache to one entry per repo. The cache is REPO-SCOPED (entries are namespaced by
// the resolved repo root, so previews never collide across repos) and lives under the
// user's cache directory (os.UserCacheDir) in a per-project sub-directory — so no
// project is ever polluted with an in-repo cache dir.
//
// ChunkNotes keeps a failed chunked run's finished chunk notes under the same per-project
// naming, in a base directory of its own.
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

// Entry is a single cached note: the body, the notes path that wrote it, what its merge
// was composed from when a chunked run wrote it, the version it was keyed on, and its
// write time.
type Entry struct {
	// Body is the note body, stored verbatim so a reusing run gets the exact bytes that
	// were previewed.
	Body string
	// Merge is nil unless a chunked run wrote Body.
	Merge *notes.MergeInputs
	// Kind is the notes path that wrote Body. An entry written before kinds were
	// recorded, when only the AI's notes were cached, reads as notes.KindNormalAI.
	Kind notes.Kind
	// Version is the version the entry was keyed on, empty for an entry written before
	// entries recorded what they were keyed on.
	Version string
	// diffSum and instructionsSum are the SHA-256 of the diff and the instructions the
	// entry was keyed on, empty where Version is.
	diffSum, instructionsSum string
	// WrittenAt is the store's injected clock at the write, never time.Now() directly,
	// so the stamp is deterministic in tests. Explain finds the newest entry by it.
	WrittenAt time.Time
}

// entryJSON is an Entry on disk.
type entryJSON struct {
	Body            string             `json:"body"`
	Merge           *notes.MergeInputs `json:"merge,omitempty"`
	Kind            string             `json:"kind,omitempty"`
	Version         string             `json:"version,omitempty"`
	DiffSum         string             `json:"diff_sha256,omitempty"`
	InstructionsSum string             `json:"instructions_sha256,omitempty"`
	WrittenAt       time.Time          `json:"written_at"`
}

// kindNames are the kinds an entry may hold, by the names they are stored under: every
// body a run can show that the operator didn't write.
var kindNames = map[notes.Kind]string{
	notes.KindNormalAI:     "ai",
	notes.KindFallback:     "fallback",
	notes.KindNoAI:         "no-ai",
	notes.KindDegenerate:   "empty-diff",
	notes.KindFirstRelease: "first-release",
}

// MarshalJSON encodes e with its kind by name, refusing a kind no run caches.
func (e Entry) MarshalJSON() ([]byte, error) {
	kind, ok := kindNames[e.Kind]
	if !ok {
		return nil, fmt.Errorf("notes of kind %d are never cached", e.Kind)
	}
	return json.Marshal(entryJSON{
		Body: e.Body, Merge: e.Merge, Kind: kind, Version: e.Version,
		DiffSum: e.diffSum, InstructionsSum: e.instructionsSum, WrittenAt: e.WrittenAt,
	})
}

// UnmarshalJSON decodes an entry, one with no kind recorded as the AI's.
func (e *Entry) UnmarshalJSON(data []byte) error {
	var doc entryJSON
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	kind, err := kindNamed(doc.Kind)
	if err != nil {
		return err
	}
	*e = Entry{
		Body: doc.Body, Merge: doc.Merge, Kind: kind, Version: doc.Version,
		diffSum: doc.DiffSum, instructionsSum: doc.InstructionsSum, WrittenAt: doc.WrittenAt,
	}
	return nil
}

// kindNamed is the kind stored as name, the AI's for none.
func kindNamed(name string) (notes.Kind, error) {
	if name == "" {
		return notes.KindNormalAI, nil
	}
	for kind, n := range kindNames {
		if n == name {
			return kind, nil
		}
	}
	return 0, fmt.Errorf("unknown notes kind %q", name)
}

// Inputs are what an entry is keyed on: the diff, the version and the instructions.
type Inputs struct {
	Diff, Version, Instructions string
}

// Key is the cache key of in.
func (in Inputs) Key() string {
	return Key(in.Diff, in.Version, in.Instructions)
}

// Key computes the cache key from the three canonical inputs: the
// post-diff_exclude diff (the filtered diff fed to the AI, NOT the HEAD sha), the
// computed next version, and the resolved prompt/context (the [release].prompt
// override contents OR the default prompt plus the injected [release].context).
//
// It hashes a LENGTH-PREFIXED concatenation of the three fields so the boundaries
// are unambiguous — shifting bytes across a field boundary (e.g. "ab"+"c" vs
// "a"+"bc") yields a different key, never a collision. The result is the hex
// SHA-256 digest, safe to use as a filename.
func Key(diff, version, instructions string) string {
	h := sha256.New()
	for _, field := range []string{diff, version, instructions} {
		// Length-prefix each field so the concatenation is injective: a change in
		// where one field ends and the next begins always changes the digest.
		h.Write([]byte(strconv.Itoa(len(field))))
		h.Write([]byte{0})
		h.Write([]byte(field))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// sum is the hex SHA-256 of field.
func sum(field string) string {
	digest := sha256.Sum256([]byte(field))
	return hex.EncodeToString(digest[:])
}

// Store reads and writes note cache entries under a base directory, namespaced into a
// per-project sub-directory and stamped with an injected clock. The base is the user
// cache dir in production and a t.TempDir() in tests, so entries never live inside a
// repo.
type Store struct {
	// base is the cache root the entries live under: production passes the user cache
	// dir ({UserCacheDir}/mint/cache); tests pass a t.TempDir(). Entries live under
	// {base}/<repo-scoped sub-dir>, so the cache is never inside any repo.
	base string
	// now supplies the write stamp; injected so tests get a deterministic time.
	now func() time.Time
}

// NewStore builds a Store rooted at base (the user cache dir in production, a
// t.TempDir() in tests): entries are namespaced by a per-project sub-directory so
// caches never collide across repos and never live inside a repo. now supplies the
// write stamp.
func NewStore(base string, now func() time.Time) *Store {
	return &Store{base: base, now: now}
}

// Write persists entry for repoRoot under the key of in, recording the version and a
// hash of the diff and of the instructions in holds, and stamping the entry with the
// store's clock. It creates the repo-scoped cache directory as needed, then writes the
// JSON entry atomically. An entry of a kind no run caches (a supplied body, one chosen
// at the notes floor) is refused.
func (s *Store) Write(repoRoot string, in Inputs, entry Entry) error {
	dir := s.cacheDir(repoRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating note cache dir %q: %w", dir, err)
	}

	entry.Version, entry.diffSum, entry.instructionsSum = in.Version, sum(in.Diff), sum(in.Instructions)
	entry.WrittenAt = s.now()
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("encoding note cache entry: %w", err)
	}
	if err := writeFileAtomic(s.EntryPath(repoRoot, in.Key()), data); err != nil {
		return fmt.Errorf("writing note cache entry: %w", err)
	}
	return nil
}

// Lookup reads the cache entry for (repoRoot, key) and reports whether one exists,
// however old: an absent entry yields (Entry{}, false, nil). A genuine read/decode
// error (a corrupt entry, a permissions failure) propagates so the caller can decide —
// it is NOT swallowed as a miss.
func (s *Store) Lookup(repoRoot, key string) (Entry, bool, error) {
	entry, err := readEntry(s.EntryPath(repoRoot, key))
	if os.IsNotExist(err) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, err
	}
	return entry, true, nil
}

// Miss is why no entry of a repo's is keyed on the inputs a lookup was keyed on.
type Miss int

const (
	// MissNoEntry: the repo has no entry that can be read.
	MissNoEntry Miss = iota
	// MissVersion: the newest entry was keyed on another version.
	MissVersion
	// MissDiff: the newest entry was keyed on this version and another diff.
	MissDiff
	// MissInstructions: the newest entry was keyed on this version and diff, and other
	// instructions.
	MissInstructions
	// MissUnrecorded: the newest entry was written before entries recorded what they
	// were keyed on, so what changed can't be told.
	MissUnrecorded
)

// Explain says why no entry of repoRoot's is keyed on in, measured against the newest
// entry it can read, which it returns too: the version first, then the diff, then the
// instructions. A newest entry matching all three, where the lookup missed, is one that
// can't be read under its own key, and reads as MissUnrecorded.
func (s *Store) Explain(repoRoot string, in Inputs) (Miss, Entry) {
	newest, found := s.newest(repoRoot)
	switch {
	case !found:
		return MissNoEntry, Entry{}
	case newest.Version == "":
		return MissUnrecorded, newest
	case newest.Version != in.Version:
		return MissVersion, newest
	case newest.diffSum != sum(in.Diff):
		return MissDiff, newest
	case newest.instructionsSum != sum(in.Instructions):
		return MissInstructions, newest
	}
	return MissUnrecorded, newest
}

// newest is the most recently written entry of repoRoot's that can be read, found
// false where there is none.
func (s *Store) newest(repoRoot string) (Entry, bool) {
	dir := s.cacheDir(repoRoot)
	files, err := os.ReadDir(dir)
	if err != nil {
		return Entry{}, false
	}
	var newest Entry
	found := false
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), entryFileExt) {
			continue
		}
		entry, err := readEntry(filepath.Join(dir, f.Name()))
		if err == nil && (!found || entry.WrittenAt.After(newest.WrittenAt)) {
			newest, found = entry, true
		}
	}
	return newest, found
}

// readEntry reads and decodes the entry at path; a missing file's error satisfies
// os.IsNotExist.
func readEntry(path string) (Entry, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Entry{}, err
	}
	if err != nil {
		return Entry{}, fmt.Errorf("reading note cache entry: %w", err)
	}
	var entry Entry
	if err := json.Unmarshal(data, &entry); err != nil {
		return Entry{}, fmt.Errorf("decoding note cache entry: %w", err)
	}
	return entry, nil
}

// EntryPath returns the absolute path of the cache entry file for (repoRoot, key).
// It is exported so tests can locate an entry by its computed key.
func (s *Store) EntryPath(repoRoot, key string) string {
	return filepath.Join(s.cacheDir(repoRoot), key+entryFileExt)
}

// cacheDir resolves the per-project cache directory: {base}/<repoScope>, where
// repoScope is the repo path munged to a readable, filesystem-safe name so distinct
// repos never share a dir.
func (s *Store) cacheDir(repoRoot string) string {
	return filepath.Join(s.base, repoScope(repoRoot))
}

// Prune deletes every cache entry for repoRoot EXCEPT keepKey's, bounding the
// per-project cache to the current diff's note so stale entries (older diffs and
// versions) never accumulate. It is best-effort HOUSEKEEPING: a directory it cannot
// read is a no-op, and a file it cannot delete is left in place (a leftover entry is
// harmless: a lookup reads only its own key, and Explain only the newest entry). It
// removes ONLY this package's own ".json" entries.
func (s *Store) Prune(repoRoot, keepKey string) {
	dir := s.cacheDir(repoRoot)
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

// repoScope derives the per-project sub-directory name under the cache base from the
// repo's absolute path — a readable munge (path separators → dashes, like Claude's
// session-transcript directories) so a human browsing the cache can tell which project
// a directory belongs to. e.g. /Users/lee/Code/mint → -Users-lee-Code-mint. (Two paths
// that differ only by a literal dash vs a separator would collide.)
func repoScope(repoRoot string) string {
	return strings.ReplaceAll(filepath.Clean(repoRoot), string(filepath.Separator), "-")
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

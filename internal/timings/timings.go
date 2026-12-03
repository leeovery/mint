// Package timings is mint's per-releasable history of how long its work takes (a repo
// released whole being one releasable), which the rail reads to show how long a stage
// usually runs. Each series is a plain string key the caller chooses (a stage key, or
// the run's rest); the package knows nothing of stages or hooks.
//
// A series keeps its last maxSamples samples, in milliseconds, oldest dropped first,
// with the fingerprint they were taken under (for a hook, its configured command): a
// sample under a different fingerprint starts the series afresh, so a changed hook
// never borrows its old times. The typical is the median.
//
// The history is best effort throughout: a missing, unreadable, corrupt or
// other-version file reads as empty history, which the next save overwrites. Timings
// never fail a run, so Load returns no error and a caller ignores Save's.
//
// Files live under the user's cache directory, one per releasable named by its Scope,
// outside the notes cache's per-releasable directories, whose pruning deletes every .json
// there but its own.
package timings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"mint/internal/fsutil"
)

// maxSamples is how many samples a series keeps.
const maxSamples = 10

// fileVersion tags the file's shape so a later change can tell old files apart; a
// file of any other version reads as empty history.
const fileVersion = 1

// filePerm is the on-disk mode of a history file: owner-only.
const filePerm = 0o600

// History is one repo's timing history, held through a pointer: Load returns one and
// the engine passes that pointer to whatever adds to it, so every Add lands in the
// history Save writes. A zero History (new(History)) is empty history, ready for Add.
type History struct {
	series map[string]series
}

type series struct {
	Fingerprint string  `json:"fingerprint"`
	SamplesMS   []int64 `json:"samples_ms"`
}

type document struct {
	Version int               `json:"version"`
	Series  map[string]series `json:"series"`
}

// Typical is the median of the series' samples (an even count takes the mean of the
// two middle ones), and false where the series has none under fingerprint.
func (h *History) Typical(name, fingerprint string) (time.Duration, bool) {
	s, ok := h.series[name]
	if !ok || s.Fingerprint != fingerprint || len(s.SamplesMS) == 0 {
		return 0, false
	}
	sorted := slices.Sorted(slices.Values(s.SamplesMS))
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return time.Duration(sorted[mid]) * time.Millisecond, true
	}
	return time.Duration(sorted[mid-1]+sorted[mid]) * time.Millisecond / 2, true
}

// Add records d as the series' newest sample, dropping the oldest beyond maxSamples.
// A fingerprint other than the series' stored one replaces the series, its old
// samples dropped.
func (h *History) Add(name, fingerprint string, d time.Duration) {
	if h.series == nil {
		h.series = map[string]series{}
	}
	s := h.series[name]
	if s.Fingerprint != fingerprint {
		s = series{Fingerprint: fingerprint}
	}
	samples := append(slices.Clone(s.SamplesMS), d.Milliseconds())
	s.SamplesMS = newest(samples)
	h.series[name] = s
}

// Store reads and writes history files under a base directory: production passes
// {UserCacheDir}/mint/timings, tests a t.TempDir().
type Store struct {
	base string
}

// Releasable is whose history the store keeps: a releasable of a repo, or a repo released
// whole, by its Scope, a name of one path component no other releasable or repo has (that
// of gitrepo.Releasable, which the engine passes). An alias of the bare interface, not a
// type of its own, so a seam may name it or the notes cache's Releasable alike.
type Releasable = interface{ Scope() string }

// NewStore builds a Store rooted at base.
func NewStore(base string) *Store {
	return &Store{base: base}
}

// Load reads releasable's history, never nil. A file that is missing, unreadable,
// corrupt or of another version is empty history.
func (s *Store) Load(releasable Releasable) *History {
	data, err := os.ReadFile(s.path(releasable))
	if err != nil {
		return new(History)
	}
	var doc document
	if json.Unmarshal(data, &doc) != nil || doc.Version != fileVersion {
		return new(History)
	}
	for name, ser := range doc.Series {
		doc.Series[name] = sanitised(ser)
	}
	return &History{series: doc.Series}
}

// sanitised holds a series read from a file, which a hand edit may have broken, to
// what Add keeps: no negative samples, and only the newest maxSamples.
func sanitised(s series) series {
	kept := slices.DeleteFunc(s.SamplesMS, func(ms int64) bool { return ms < 0 })
	s.SamplesMS = newest(kept)
	return s
}

// newest is the last maxSamples of samples, oldest first.
func newest(samples []int64) []int64 {
	return samples[max(0, len(samples)-maxSamples):]
}

// Save writes h as releasable's history atomically, creating the base directory as
// needed.
func (s *Store) Save(releasable Releasable, h *History) error {
	if err := os.MkdirAll(s.base, 0o755); err != nil {
		return fmt.Errorf("creating timings dir %q: %w", s.base, err)
	}
	data, err := json.Marshal(document{Version: fileVersion, Series: h.series})
	if err != nil {
		return fmt.Errorf("encoding timings: %w", err)
	}
	if err := fsutil.WriteFile(s.path(releasable), data, filePerm); err != nil {
		return fmt.Errorf("writing timings: %w", err)
	}
	return nil
}

func (s *Store) path(releasable Releasable) string {
	return filepath.Join(s.base, releasable.Scope()+".json")
}

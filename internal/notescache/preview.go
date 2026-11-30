package notescache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mint/internal/notes"
)

// previewFile names a repo's preview record in its cache directory. It has no ".json"
// extension, so Prune, which removes reuse entries by theirs, never touches it.
const previewFile = "preview.record"

// Preview is what the last dry run of a repo showed: the notes, the path that wrote
// them, what their merge was composed from when a chunked run wrote them, the version
// they were for, and a SHA-256 of each input they came from. --from-preview ships its
// body once the inputs its kind came from still match.
type Preview struct {
	// Body is the notes exactly as the dry run showed them.
	Body string
	// Kind is the notes path that wrote Body: never a supplied body, as a dry run of
	// one clears the record.
	Kind notes.Kind
	// Merge is nil unless a chunked run wrote Body.
	Merge *notes.MergeInputs
	// Version is the bare version the dry run previewed.
	Version string
	// diffSum and instructionsSum are the SHA-256 of the diff and the instructions
	// Body came from, empty where its kind reads neither.
	diffSum, instructionsSum string
	// WrittenAt is the store's injected clock at the write.
	WrittenAt time.Time
}

// ReadsDiff reports whether p's notes came from the diff: every kind but a first
// release's, whose body is fixed.
func (p Preview) ReadsDiff() bool {
	return p.Kind != notes.KindFirstRelease
}

// ReadsInstructions reports whether p's notes came from the resolved prompt/context:
// the AI's, and the fallback the AI's failure shipped.
func (p Preview) ReadsInstructions() bool {
	return p.Kind == notes.KindNormalAI || p.Kind == notes.KindFallback
}

// ReadsCommits reports whether p's notes are the commit-subject list, which an amended
// commit message changes though the diff doesn't: --no-ai's and the fallback's.
func (p Preview) ReadsCommits() bool {
	return p.Kind == notes.KindNoAI || p.Kind == notes.KindFallback
}

// SameDiff reports whether diff is the diff p's notes came from.
func (p Preview) SameDiff(diff string) bool {
	return p.diffSum == sum(diff)
}

// SameInstructions reports whether instructions are those p's notes came from.
func (p Preview) SameInstructions(instructions string) bool {
	return p.instructionsSum == sum(instructions)
}

// previewJSON is a Preview on disk.
type previewJSON struct {
	Body            string             `json:"body"`
	Kind            string             `json:"kind"`
	Merge           *notes.MergeInputs `json:"merge,omitempty"`
	Version         string             `json:"version"`
	DiffSum         string             `json:"diff_sha256,omitempty"`
	InstructionsSum string             `json:"instructions_sha256,omitempty"`
	WrittenAt       time.Time          `json:"written_at"`
}

// previewKinds are the kinds a preview may hold, by the names they are stored under.
var previewKinds = map[notes.Kind]string{
	notes.KindNormalAI:     "ai",
	notes.KindFallback:     "fallback",
	notes.KindNoAI:         "no-ai",
	notes.KindDegenerate:   "empty-diff",
	notes.KindFirstRelease: "first-release",
}

// MarshalJSON encodes p with its kind by name, refusing a kind no dry run records.
func (p Preview) MarshalJSON() ([]byte, error) {
	kind, ok := previewKinds[p.Kind]
	if !ok {
		return nil, fmt.Errorf("notes of kind %d are never recorded as a preview", p.Kind)
	}
	return json.Marshal(previewJSON{
		Body: p.Body, Kind: kind, Merge: p.Merge, Version: p.Version,
		DiffSum: p.diffSum, InstructionsSum: p.instructionsSum, WrittenAt: p.WrittenAt,
	})
}

// UnmarshalJSON decodes a preview, refusing one whose kind it doesn't know.
func (p *Preview) UnmarshalJSON(data []byte) error {
	var doc previewJSON
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	for kind, name := range previewKinds {
		if name == doc.Kind {
			*p = Preview{
				Body: doc.Body, Kind: kind, Merge: doc.Merge, Version: doc.Version,
				diffSum: doc.DiffSum, instructionsSum: doc.InstructionsSum, WrittenAt: doc.WrittenAt,
			}
			return nil
		}
	}
	return fmt.Errorf("unknown notes kind %q", doc.Kind)
}

// WritePreview records p as repoRoot's preview, in place of any before it, with the
// hash of diff and of instructions where its kind reads them, stamped with the store's
// clock.
func (s *Store) WritePreview(repoRoot string, p Preview, diff, instructions string) error {
	dir := s.cacheDir(repoRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating note cache dir %q: %w", dir, err)
	}
	p.diffSum, p.instructionsSum = "", ""
	if p.ReadsDiff() {
		p.diffSum = sum(diff)
	}
	if p.ReadsInstructions() {
		p.instructionsSum = sum(instructions)
	}
	p.WrittenAt = s.now()
	data, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encoding the preview: %w", err)
	}
	if err := writeFileAtomic(s.PreviewPath(repoRoot), data); err != nil {
		return fmt.Errorf("writing the preview: %w", err)
	}
	return nil
}

// ReadPreview reads repoRoot's preview, found false where there is none. A record that
// can't be read or decoded is an error, never no preview.
func (s *Store) ReadPreview(repoRoot string) (Preview, bool, error) {
	path := s.PreviewPath(repoRoot)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Preview{}, false, nil
	}
	if err != nil {
		return Preview{}, false, err
	}
	var p Preview
	if err := json.Unmarshal(data, &p); err != nil {
		return Preview{}, false, fmt.Errorf("decoding %s: %w", path, err)
	}
	return p, true, nil
}

// ClearPreview removes repoRoot's preview, where there is one.
func (s *Store) ClearPreview(repoRoot string) error {
	if err := os.Remove(s.PreviewPath(repoRoot)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// PreviewPath is the path of repoRoot's preview record, exported so tests can reach it.
func (s *Store) PreviewPath(repoRoot string) string {
	return filepath.Join(s.cacheDir(repoRoot), previewFile)
}

// sum is the hex SHA-256 of field.
func sum(field string) string {
	digest := sha256.Sum256([]byte(field))
	return hex.EncodeToString(digest[:])
}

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

// previewFile names a releasable's preview record in its cache directory. It has no ".json"
// extension, so Prune, which removes reuse entries by theirs, never touches it.
const previewFile = "preview.record"

// Preview is what the last dry run of a releasable showed: the notes, the path that wrote
// them, the version they were for, and a SHA-256 of each input they came from. No
// merge inputs are kept: a bound run offers no `r`. --from-preview ships its
// body once the inputs its kind came from still match.
type Preview struct {
	// Body is the notes exactly as the dry run showed them.
	Body string
	// Kind is the notes path that wrote Body: never a supplied body, as a dry run of
	// one clears the record.
	Kind notes.Kind
	// Version is the bare version the dry run previewed.
	Version string
	// diffSum, instructionsSum and commitTextSum are the SHA-256 of the diff, the
	// instructions and the commit text Body came from, each empty where its kind reads
	// none, and commitTextSum where an older mint, which kept none, wrote the record.
	diffSum, instructionsSum, commitTextSum string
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

// ReadsCommitText reports whether p's notes came from the commit text the AI's calls
// carry: the AI's, and the fallback the AI's failure shipped.
func (p Preview) ReadsCommitText() bool {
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

// KeptCommitText reports whether p holds the hash of the commit text its notes came
// from: false where its kind reads none, or an older mint, which kept none, wrote it.
func (p Preview) KeptCommitText() bool {
	return p.commitTextSum != ""
}

// SameCommitText reports whether commitText is the commit text p's notes came from.
func (p Preview) SameCommitText(commitText string) bool {
	return p.commitTextSum == sum(commitText)
}

// previewJSON is a Preview on disk.
type previewJSON struct {
	Body            string    `json:"body"`
	Kind            string    `json:"kind"`
	Version         string    `json:"version"`
	DiffSum         string    `json:"diff_sha256,omitempty"`
	InstructionsSum string    `json:"instructions_sha256,omitempty"`
	CommitTextSum   string    `json:"commit_text_sha256,omitempty"`
	WrittenAt       time.Time `json:"written_at"`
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
		Body: p.Body, Kind: kind, Version: p.Version,
		DiffSum: p.diffSum, InstructionsSum: p.instructionsSum, CommitTextSum: p.commitTextSum, WrittenAt: p.WrittenAt,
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
				Body: doc.Body, Kind: kind, Version: doc.Version,
				diffSum: doc.DiffSum, instructionsSum: doc.InstructionsSum, commitTextSum: doc.CommitTextSum, WrittenAt: doc.WrittenAt,
			}
			return nil
		}
	}
	return fmt.Errorf("unknown notes kind %q", doc.Kind)
}

// WritePreview records p as releasable's preview, in place of any before it, with the
// hash of diff, of instructions and of commitText where its kind reads them, stamped
// with the store's clock.
func (s *Store) WritePreview(releasable Releasable, p Preview, diff, instructions, commitText string) error {
	dir := s.cacheDir(releasable)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating note cache dir %q: %w", dir, err)
	}
	p.diffSum, p.instructionsSum, p.commitTextSum = "", "", ""
	if p.ReadsDiff() {
		p.diffSum = sum(diff)
	}
	if p.ReadsInstructions() {
		p.instructionsSum = sum(instructions)
	}
	if p.ReadsCommitText() {
		p.commitTextSum = sum(commitText)
	}
	p.WrittenAt = s.now()
	data, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encoding the preview: %w", err)
	}
	if err := writeFileAtomic(s.PreviewPath(releasable), data); err != nil {
		return fmt.Errorf("writing the preview: %w", err)
	}
	return nil
}

// ReadPreview reads releasable's preview, found false where there is none. A record that
// can't be read or decoded is an error, never no preview.
func (s *Store) ReadPreview(releasable Releasable) (Preview, bool, error) {
	path := s.PreviewPath(releasable)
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

// ClearPreview removes releasable's preview, where there is one.
func (s *Store) ClearPreview(releasable Releasable) error {
	if err := os.Remove(s.PreviewPath(releasable)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// PreviewPath is the path of releasable's preview record, exported so tests can reach it.
func (s *Store) PreviewPath(releasable Releasable) string {
	return filepath.Join(s.cacheDir(releasable), previewFile)
}

// sum is the hex SHA-256 of field.
func sum(field string) string {
	digest := sha256.Sum256([]byte(field))
	return hex.EncodeToString(digest[:])
}

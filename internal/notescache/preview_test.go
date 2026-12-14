package notescache_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/notescache"
)

const (
	previewDiff         = "diff --git a/a.go b/a.go\n+x\n"
	previewInstructions = "the prompt"
	previewCommitText   = "Commit messages for this release…\n\nfix: close a hole"
)

func previewStore(t *testing.T) *notescache.Store {
	t.Helper()
	return notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
}

func readPreview(t *testing.T, store *notescache.Store, repo gitrepo.Releasable) notescache.Preview {
	t.Helper()
	p, found, err := store.ReadPreview(repo)
	if err != nil || !found {
		t.Fatalf("ReadPreview = (found %v, err %v), want the preview", found, err)
	}
	return p
}

func TestPreview_RoundTripsWhatTheDryRunShowed(t *testing.T) {
	t.Parallel()

	store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
	want := notescache.Preview{Body: "## Notes\n", Kind: notes.KindNormalAI, Version: "1.2.4"}
	if err := store.WritePreview(repo, want, previewDiff, previewInstructions, previewCommitText); err != nil {
		t.Fatalf("WritePreview: %v", err)
	}

	got := readPreview(t, store, repo)
	if got.Body != want.Body || got.Kind != want.Kind || got.Version != want.Version {
		t.Errorf("preview = %+v, want %+v", got, want)
	}
	if !got.WrittenAt.Equal(fixedClock) {
		t.Errorf("WrittenAt = %v, want the store's clock %v", got.WrittenAt, fixedClock)
	}
}

// Each kind keeps the hash of what it came from and nothing else: a first release
// none, the empty diff's stub and --no-ai's subjects the diff, the AI's notes and the
// fallback the diff, the instructions and the commit text.
func TestPreview_HashesWhatItsKindCameFrom(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		kind                                         notes.Kind
		diff, instructions, commitText, readsCommits bool
	}{
		{kind: notes.KindFirstRelease},
		{kind: notes.KindDegenerate, diff: true},
		{kind: notes.KindNoAI, diff: true, readsCommits: true},
		{kind: notes.KindNormalAI, diff: true, instructions: true, commitText: true},
		{kind: notes.KindFallback, diff: true, instructions: true, commitText: true, readsCommits: true},
	} {
		store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
		if err := store.WritePreview(repo, notescache.Preview{Body: "b", Kind: tc.kind, Version: "1.2.4"}, previewDiff, previewInstructions, previewCommitText); err != nil {
			t.Fatalf("WritePreview of kind %v: %v", tc.kind, err)
		}
		p := readPreview(t, store, repo)

		if p.ReadsDiff() != tc.diff || p.ReadsInstructions() != tc.instructions || p.ReadsCommitText() != tc.commitText || p.ReadsCommits() != tc.readsCommits {
			t.Errorf("kind %v reads (diff %v, instructions %v, commit text %v, commits %v), want (%v, %v, %v, %v)",
				tc.kind, p.ReadsDiff(), p.ReadsInstructions(), p.ReadsCommitText(), p.ReadsCommits(), tc.diff, tc.instructions, tc.commitText, tc.readsCommits)
		}
		if p.KeptCommitText() != tc.commitText {
			t.Errorf("kind %v kept a commit-text hash %v, want %v", tc.kind, p.KeptCommitText(), tc.commitText)
		}
		if tc.diff && (!p.SameDiff(previewDiff) || p.SameDiff(previewDiff+"y")) {
			t.Errorf("kind %v: SameDiff doesn't tell its diff from another", tc.kind)
		}
		if tc.instructions && (!p.SameInstructions(previewInstructions) || p.SameInstructions("another prompt")) {
			t.Errorf("kind %v: SameInstructions doesn't tell its instructions from others", tc.kind)
		}
		if tc.commitText && (!p.SameCommitText(previewCommitText) || p.SameCommitText(previewCommitText+" (reworded)")) {
			t.Errorf("kind %v: SameCommitText doesn't tell its commit text from another", tc.kind)
		}

		raw, err := os.ReadFile(store.PreviewPath(repo))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if _, has := doc["diff_sha256"]; has != tc.diff {
			t.Errorf("kind %v records a diff hash %v, want %v", tc.kind, has, tc.diff)
		}
		if _, has := doc["instructions_sha256"]; has != tc.instructions {
			t.Errorf("kind %v records an instructions hash %v, want %v", tc.kind, has, tc.instructions)
		}
		if _, has := doc["commit_text_sha256"]; has != tc.commitText {
			t.Errorf("kind %v records a commit-text hash %v, want %v", tc.kind, has, tc.commitText)
		}
	}
}

func TestPreview_ANewOneReplacesTheLast(t *testing.T) {
	t.Parallel()

	store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
	for _, body := range []string{"first", "second"} {
		if err := store.WritePreview(repo, notescache.Preview{Body: body, Kind: notes.KindNoAI, Version: "1.2.4"}, previewDiff, "", ""); err != nil {
			t.Fatalf("WritePreview: %v", err)
		}
	}

	if got := readPreview(t, store, repo); got.Body != "second" {
		t.Errorf("preview body = %q, want the second", got.Body)
	}
}

func TestPreview_ClearLeavesNone_AndClearingNoneIsNoError(t *testing.T) {
	t.Parallel()

	store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
	if err := store.ClearPreview(repo); err != nil {
		t.Fatalf("ClearPreview with no preview: %v", err)
	}
	if err := store.WritePreview(repo, notescache.Preview{Body: "b", Kind: notes.KindNormalAI, Version: "1.2.4"}, previewDiff, previewInstructions, previewCommitText); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearPreview(repo); err != nil {
		t.Fatalf("ClearPreview: %v", err)
	}

	if _, found, err := store.ReadPreview(repo); found || err != nil {
		t.Errorf("ReadPreview after a clear = (found %v, err %v), want none", found, err)
	}
}

// A record that can't be decoded, or names a kind mint doesn't know, is an error,
// never no preview.
func TestPreview_ARecordThatCantBeReadIsAnError(t *testing.T) {
	t.Parallel()

	for _, doc := range []string{"{not json", `{"body":"b","kind":"supplied","version":"1.2.4"}`} {
		store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
		path := store.PreviewPath(repo)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, found, err := store.ReadPreview(repo); err == nil || found {
			t.Errorf("ReadPreview of %q = (found %v, err %v), want an error", doc, found, err)
		}
	}
}

func TestPreview_ASuppliedBodyIsNeverRecorded(t *testing.T) {
	t.Parallel()

	store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
	if err := store.WritePreview(repo, notescache.Preview{Body: "b", Kind: notes.KindSupplied, Version: "1.2.4"}, "", "", ""); err == nil {
		t.Fatal("WritePreview of a supplied body returned no error")
	}
	if _, found, _ := store.ReadPreview(repo); found {
		t.Error("a supplied body was recorded as the preview")
	}
}

// Pruning the reuse cache keeps the preview record beside the entry it keeps.
func TestPreview_PruneNeverRemovesIt(t *testing.T) {
	t.Parallel()

	store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
	if err := store.WritePreview(repo, notescache.Preview{Body: "b", Kind: notes.KindNoAI, Version: "1.2.4"}, previewDiff, "", ""); err != nil {
		t.Fatal(err)
	}
	store.Prune(repo, notescache.Key("other", "", "1.2.4", ""))

	if got := readPreview(t, store, repo); got.Body != "b" {
		t.Errorf("preview body after a prune = %q, want it kept", got.Body)
	}
}

// A record an older mint wrote, before the AI's calls carried commit text, holds no
// commit-text hash, which KeptCommitText tells apart, so --from-preview can refuse it.
func TestPreview_AnOlderMintsRecordKeptNoCommitText(t *testing.T) {
	t.Parallel()

	store, repo := previewStore(t), gitrepo.Releasable{Root: t.TempDir()}
	path := store.PreviewPath(repo)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	const older = `{"body":"b","kind":"ai","version":"1.2.4","diff_sha256":"d","instructions_sha256":"i","written_at":"2026-06-11T12:00:00Z"}`
	if err := os.WriteFile(path, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}

	p := readPreview(t, store, repo)
	if !p.ReadsCommitText() || p.KeptCommitText() {
		t.Errorf("older AI preview reads commit text %v, kept it %v; want read but not kept", p.ReadsCommitText(), p.KeptCommitText())
	}
	if p.SameCommitText("") {
		t.Error("an older preview matched an empty commit text")
	}
}

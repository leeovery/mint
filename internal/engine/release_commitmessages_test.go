package engine_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// commitMessagesSection is what the notes calls carry of messages, oldest first: the
// framing, then each message with a line holding only --- between one and the next.
func commitMessagesSection(messages ...string) string {
	return "Commit messages for this release, oldest first, as their authors wrote them. " +
		"They say what each change was for, which the diff can't always show: " +
		"why a fix was needed, that an update closes a security hole, that a change to documentation or help brings it in line with what the code already did. " +
		"The diff is what shipped: leave out anything a message describes that the diff doesn't bear out, such as a change a later commit undid.\n\n" +
		strings.Join(messages, "\n---\n")
}

// promptRecordingAI answers the exclusion check that nothing is to be left out and
// every notes call with body, keeping each notes call's prompt.
type promptRecordingAI struct {
	body    string
	mu      sync.Mutex
	prompts []string
}

func (a *promptRecordingAI) Generate(_ context.Context, prompt string) (string, error) {
	if isCheckPrompt(prompt) {
		return "none", nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prompts = append(a.prompts, prompt)
	return a.body, nil
}

// A real run's notes call carries the messages of the commits since the last tag, its
// pre_tag artifacts and answers commits left out, so it reads as the dry run's did.
func TestRelease_TheNotesCallCarriesTheCommitMessagesLessMintsOwnCommits(t *testing.T) {
	t.Parallel()

	const feat = "feat: add login\n\nLogin with SSO."
	const bump = "chore: bump go to 1.27.5\n\nCloses CVE-2026-0001."
	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	seedCommitMessages(f, priorTag+"..HEAD", feat, bump,
		"chore(release): pre-tag artifacts for "+nextTag,
		"chore(release): release-notes path answers for "+nextTag)
	seedNormalAINotes(f)
	seedRecordTagPush(f, root)
	f.Seed("gh", runner.Result{}, nil)
	tr := &promptRecordingAI{body: aiBody}
	deps := newDeps(&presentertest.RecordingPresenter{}, f)
	deps.Transport = tr

	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if len(tr.prompts) != 1 {
		t.Fatalf("notes calls = %d, want one", len(tr.prompts))
	}
	section := "\n\n" + commitMessagesSection(feat, bump) + "\n\n" + priorTagDiff
	if !strings.Contains(tr.prompts[0], section) {
		t.Errorf("the notes call does not carry the commit messages, less mint's own, just before the diff:\n%s", tr.prompts[0][max(0, len(tr.prompts[0])-1500):])
	}
	if strings.Contains(tr.prompts[0], "chore(release)") {
		t.Errorf("the notes call carries one of mint's own commits")
	}
}

// The notes a dry run cached are offered to the real run only while the commit
// messages read as they did: a reworded message writes fresh notes.
func TestRelease_CachedNotesAreOfferedOnlyForTheSameCommitMessages(t *testing.T) {
	t.Parallel()

	previewed := []string{"feat: add login", "chore: bump go"}
	tests := []struct {
		name     string
		messages []string
		reused   bool
	}{
		{name: "the same messages", messages: previewed, reused: true},
		{name: "a message reworded", messages: []string{"feat: add login", "chore: bump go to close a security hole"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, "")
			repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreviewReading(repo.root, previewed...))
			rec := &presentertest.RecordingPresenter{}
			tr := &previewAI{body: otherBody}

			f, err := repo.run(t, priorTagNormalAIOptions(), rec, tr, realRunClock, func(f *runner.FakeRunner) {
				seedPriorTagReadGates(f, repo.root, "main")
				if tc.reused {
					f.SeedSequence("git", ScriptedOut(priorTagDiff))
				} else {
					seedNormalAINotes(f)
				}
				seedCommitMessages(f, priorTag+"..HEAD", tc.messages...)
				seedRecordTagPush(f, repo.root)
				f.Seed("gh", runner.Result{}, nil)
			})
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			if asked := slices.Contains(gateQuestions(rec), reuseQuestion); asked != tc.reused {
				t.Errorf("cached notes offered = %v, want %v", asked, tc.reused)
			}
			want := otherBody
			if tc.reused {
				want = previewBody
			}
			if got := tagAnnotationBody(t, f, nextTag); got != want {
				t.Errorf("tag annotation body = %q, want %q", got, want)
			}
		})
	}
}

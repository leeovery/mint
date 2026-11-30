package engine_test

// This file holds the --from-preview tests: a release that ships exactly the notes the
// last dry run showed, or refuses before changing anything. Each ship test runs the
// real dry run first, then the real run over the same cache, its AI counting every
// call so a bound run can prove it made none.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mint/internal/ai"
	"mint/internal/engine"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/record"
	"mint/internal/runner"
	"mint/internal/version"
)

const (
	previewBody = "## ✨ Added\n- The previewed notes, shipped byte for byte   \n"
	// otherDiff is a diff the code changed to after the preview.
	otherDiff = "diff --git a/auth/logout.go b/auth/logout.go\n@@ -0,0 +1 @@\n+package auth\n"
	// previewHooksConfig configures the two hooks a refused run must never reach.
	previewHooksConfig = "[release.hooks]\npreflight = \"make lint\"\npre_tag = \"build.sh\"\n"
)

// previewAI answers the exclusion check that nothing is to be left out, a failure's
// classification OTHER, and every notes call with body, or with err where it is set.
// It counts every call it is handed.
type previewAI struct {
	body  string
	err   error
	mu    sync.Mutex
	calls int
}

func (a *previewAI) Generate(_ context.Context, prompt string) (string, error) {
	a.mu.Lock()
	a.calls++
	a.mu.Unlock()
	switch {
	case isCheckPrompt(prompt):
		return "none", nil
	case isClassifyPrompt(prompt):
		return "OTHER", nil
	}
	return a.body, a.err
}

func (a *previewAI) made() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

// previewRepo is one repo whose dry runs and releases share a notes cache.
type previewRepo struct {
	root, cacheBase string
}

// newPreviewRepo is pigeon, under config.
func newPreviewRepo(t *testing.T, config string) previewRepo {
	t.Helper()
	repo := previewRepo{root: filepath.Join(t.TempDir(), "pigeon"), cacheBase: t.TempDir()}
	if err := os.Mkdir(repo.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		writeConfig(t, repo.root, config)
	}
	return repo
}

func (repo previewRepo) deps(rec *presentertest.RecordingPresenter, f *runner.FakeRunner, tr *previewAI, now time.Time) engine.ReleaseDeps {
	deps := newDeps(rec, f)
	deps.Transport = tr
	deps.NoteCache = notescache.NewStore(repo.cacheBase, func() time.Time { return now })
	return deps
}

// preview runs a dry run with opts, its git scripted by seed and its notes written by
// tr, and returns the notes it showed.
func (repo previewRepo) preview(t *testing.T, opts engine.ReleaseOptions, tr *previewAI, seed func(*runner.FakeRunner)) string {
	t.Helper()
	f := runner.NewFakeRunner()
	seed(f)
	rec := &presentertest.RecordingPresenter{}
	opts.DryRun = true
	if err := engine.Release(t.Context(), repo.deps(rec, f, tr, cacheWriteClock), opts); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}
	return lastNotesBody(t, rec)
}

// release runs --from-preview with opts at now, its git scripted by seed, answering
// rec's questions; its AI writes notes nobody previewed, should it be asked.
func (repo previewRepo) release(t *testing.T, opts engine.ReleaseOptions, rec *presentertest.RecordingPresenter, now time.Time, seed func(*runner.FakeRunner)) (*runner.FakeRunner, *previewAI, error) {
	t.Helper()
	f := runner.NewFakeRunner()
	seed(f)
	tr := &previewAI{body: "notes nobody previewed\n"}
	opts.FromPreview = true
	return f, tr, engine.Release(t.Context(), repo.deps(rec, f, tr, now), opts)
}

// seedBinding scripts a --from-preview run's git to the starting commit's capture:
// the read gates over tags, every one passing, then bind, the reads that key the tree
// before any hook, then the capture.
func seedBinding(f *runner.FakeRunner, root, tags string, bind ...runner.ScriptedCall) {
	seedTrees(f, priorTagTree...)
	seedProvider(f)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(tags),          // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(""),            // status --porcelain (clean)
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/<tag> (absent)
		ScriptedOut("0\t1"),        // rev-list left-right count (ahead only)
		ScriptedOut(""),            // ls-remote --tags (tag free remote)
	)
	f.SeedSequence("git", bind...)
	f.SeedSequence("git", ScriptedOut(startingSHA)) // rev-parse HEAD (capture the clean start)
}

// seedPriorTagBinding is seedBinding for a repo at priorTag whose tree diffs as diff.
func seedPriorTagBinding(f *runner.FakeRunner, root, diff string) {
	seedBinding(f, root, priorTag+"\n", ScriptedOut(diff))
}

// aiPreview scripts the dry run of the AI's notes over priorTagDiff.
func aiPreview(root string) func(*runner.FakeRunner) {
	return func(f *runner.FakeRunner) {
		seedPriorTagReadGates(f, root, "main")
		seedNormalAINotes(f)
	}
}

// diffReads counts the notes diffs the run assembled.
func diffReads(f *runner.FakeRunner) int {
	n := 0
	for _, inv := range invocationsNamed(f, "git") {
		if len(inv.Args) > 0 && inv.Args[0] == "diff" && slices.Contains(inv.Args, "--src-prefix=a/") {
			n++
		}
	}
	return n
}

func TestRelease_FromPreview_ShipsTheDryRunsNotesByteForByteWithNoAICall(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, "")
	if shown := repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root)); shown != previewBody {
		t.Fatalf("the dry run showed %q, want %q", shown, previewBody)
	}
	rec := &presentertest.RecordingPresenter{}

	f, tr, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, func(f *runner.FakeRunner) {
		seedPriorTagBinding(f, repo.root, priorTagDiff)
		seedRecordTagPush(f, repo.root)
	})
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := tr.made(); got != 0 {
		t.Errorf("AI calls = %d, want none: no notes and no exclusion check", got)
	}
	if got := countKind(rec, presentertest.KindNotesChecking); got != 0 {
		t.Errorf("exclusion checks = %d, want none", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
		t.Errorf("tag annotation body = %q, want the previewed notes %q", got, previewBody)
	}
	if got := changelogSectionBody(t, repo.root, "1.2.4"); got != previewBody {
		t.Errorf("CHANGELOG body = %q, want the previewed notes %q", got, previewBody)
	}
	if got := gateQuestions(rec); slices.Contains(got, reuseQuestion) {
		t.Errorf("gates asked %q, want no cached-notes question under --from-preview", got)
	}
	if got := notesSuccess(t, rec); got.Detail != "from the preview" {
		t.Errorf("notes success = %+v, want it to say the notes are from the preview", got)
	}
}

// The person approved notes for the code, not the build's output: a pre_tag hook that
// commits files changing the diff still ships the bound preview, and the run reads no
// diff after binding it.
func TestRelease_FromPreview_PreTagChangingTheDiff_StillShipsTheBoundPreview(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, preTagHookConfig)
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))

	f, tr, err := repo.release(t, priorTagNormalAIOptions(), &presentertest.RecordingPresenter{}, realRunClock, func(f *runner.FakeRunner) {
		seedPriorTagBinding(f, repo.root, priorTagDiff)
		f.Seed("sh", runner.Result{}, nil) // the pre_tag hook
		f.SeedSequence("git",
			ScriptedOut(" M src/gen.go\n"), // -C root status --porcelain (post-hook: dirty)
			ScriptedOut(""),                // -C root add -A
			ScriptedOut(""),                // -C root commit -m chore(release): pre-tag artifacts
		)
		seedRecordTagPush(f, repo.root)
	})
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if !invokedWith(f, "git", "-C", repo.root, "commit", "-m", pretagArtifactSubject(nextTag)) {
		t.Fatalf("the pre_tag hook's artifacts were not committed; got %v", commandLines(f.Invocations()))
	}
	if got := diffReads(f); got != 1 {
		t.Errorf("notes diffs read = %d, want only the one that bound the preview", got)
	}
	if got := tr.made(); got != 0 {
		t.Errorf("AI calls = %d, want none", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
		t.Errorf("tag annotation body = %q, want the previewed notes %q", got, previewBody)
	}
}

// Whatever a dry run showed is shippable: the commit subjects on_notes_failure falls
// back to, a --no-ai preview's subjects, and a first release's fixed body.
func TestRelease_FromPreview_ShipsEveryKindOfNotesADryRunShows(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		config  string
		opts    engine.ReleaseOptions
		ai      *previewAI
		preview func(root string) func(*runner.FakeRunner)
		release func(root string) func(*runner.FakeRunner)
		tag     string
		want    string
	}{
		{
			name:   "the fallback's commit subjects",
			config: fallbackConfig,
			opts:   priorTagNormalAIOptions(),
			ai:     &previewAI{err: &ai.GenerationError{Stdout: loginOutput, ExitCode: 1}},
			preview: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) {
					aiPreview(root)(f)
					f.SeedSequence("git", ScriptedOut(commitSubjects)) // log --format=%s
				}
			},
			release: releaseAsPreviewed,
			tag:     nextTag,
			want:    commitSubjects,
		},
		{
			name: "a --no-ai preview's commit subjects",
			opts: engine.ReleaseOptions{Bump: version.BumpPatch, Now: fixedClock, NoAI: true},
			ai:   &previewAI{body: "never"},
			preview: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) {
					seedPriorTagReadGates(f, root, "main")
					f.SeedSequence("git", ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)) // diff, log --format=%s
				}
			},
			release: releaseAsPreviewed,
			tag:     nextTag,
			want:    commitSubjects,
		},
		{
			name: "a first release's body",
			opts: priorTagNormalAIOptions(),
			ai:   &previewAI{body: "never"},
			preview: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) { seedDryRunFirstRelease(f, root, "main", "v0.0.1", false) }
			},
			release: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) {
					seedBinding(f, root, "")
					f.SeedSequence("git", firstReleaseTail()...)
				}
			},
			tag:  "v0.0.1",
			want: record.FirstReleaseBody,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, tc.config)
			if shown := repo.preview(t, tc.opts, tc.ai, tc.preview(repo.root)); shown != tc.want {
				t.Fatalf("the dry run showed %q, want %q", shown, tc.want)
			}
			opts := tc.opts
			opts.NoAI = false

			f, tr, err := repo.release(t, opts, &presentertest.RecordingPresenter{}, realRunClock, tc.release(repo.root))
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			if got := tagAnnotationBody(t, f, tc.tag); got != terminatedAnnotationBody(tc.want) {
				t.Errorf("tag annotation body = %q, want the previewed %q", got, tc.want)
			}
			if got := changelogSectionBody(t, repo.root, strings.TrimPrefix(tc.tag, "v")); got != tc.want {
				t.Errorf("CHANGELOG body = %q, want the previewed %q", got, tc.want)
			}
			if got := tr.made(); got != 0 {
				t.Errorf("AI calls = %d, want none", got)
			}
		})
	}
}

// releaseAsPreviewed scripts a --from-preview release of a repo at priorTag whose tree is
// as the preview saw it.
func releaseAsPreviewed(root string) func(*runner.FakeRunner) {
	return func(f *runner.FakeRunner) {
		seedPriorTagBinding(f, root, priorTagDiff)
		seedRecordTagPush(f, root)
	}
}

// An entry never expires: two days after the dry run its notes still ship.
func TestRelease_FromPreview_APreviewDaysOld_StillShips(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, "")
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))

	f, _, err := repo.release(t, priorTagNormalAIOptions(), &presentertest.RecordingPresenter{}, cacheWriteClock.Add(48*time.Hour), releaseAsPreviewed(repo.root))
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
		t.Errorf("tag annotation body = %q, want the previewed notes %q", got, previewBody)
	}
}

// An attended run still reviews the bound notes: it can accept, edit or decline them,
// but not have the AI write others nobody previewed.
func TestRelease_FromPreview_AttendedShowsTheReviewGateWithoutRegenerate(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		answer   presenter.Choice
		declined bool
	}{
		{name: "accepted", answer: presenter.ChoiceYes},
		{name: "declined", answer: presenter.ChoiceNo, declined: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, "")
			repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))
			rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes, tc.answer}}

			f, _, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, releaseAsPreviewed(repo.root))
			if declined := err != nil; declined != tc.declined {
				t.Fatalf("Release returned %v, want declined %v", err, tc.declined)
			}

			gates := promptGates(rec)
			if len(gates) != 2 {
				t.Fatalf("gates = %d (%q), want the version and the review", len(gates), gateQuestions(rec))
			}
			review := gates[1]
			if !review.Review || !review.Has(presenter.ChoiceEdit) || !review.Has(presenter.ChoiceNo) || review.Has(presenter.ChoiceRegen) {
				t.Errorf("review gate = %+v, want y/n/e with no r", review)
			}
			if got := lastNotesBody(t, rec); got != previewBody {
				t.Errorf("notes reviewed = %q, want the previewed notes %q", got, previewBody)
			}
			if tc.declined {
				assertNoMutation(t, f)
			}
		})
	}
}

// A preview that no longer matches is refused before anything changes: preflight fails
// saying what changed, with the move to preview again, and no hook, AI call, commit,
// tag or push runs.
func TestRelease_FromPreview_RefusesWhatChangedBeforeChangingAnything(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		config string
		cached string // the version the cache holds notes for, "" for none
		diff   string // the tree's diff at the release
		want   string
	}{
		{name: "no preview", diff: priorTagDiff, want: "no preview exists for this repo"},
		{name: "another version", cached: "1.3.0", diff: priorTagDiff, want: "the preview was for v1.3.0, and this release is v1.2.4"},
		{name: "the code changed", cached: "1.2.4", diff: otherDiff, want: "the code changed since the preview"},
		{
			name:   "the prompt changed",
			config: "[release]\ncontext = \"Lead with the auth package.\"\n",
			cached: "1.2.4",
			diff:   priorTagDiff,
			want:   "the notes prompt or context changed since the preview",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, tc.config+previewHooksConfig)
			if tc.cached != "" {
				seedCacheEntry(t, repo.cacheBase, repo.root, priorTagDiff, tc.cached, previewBody)
			}
			rec := &presentertest.RecordingPresenter{}

			f, tr, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, func(f *runner.FakeRunner) {
				seedPriorTagBinding(f, repo.root, tc.diff)
			})

			var abort *engine.AbortError
			if !errors.As(err, &abort) || abort.ExitCode != 1 {
				t.Fatalf("Release returned %v, want an exit-1 abort", err)
			}
			if got := onlyStageFailureEvent(t, rec); got.Name != "preflight" || got.Message != tc.want {
				t.Errorf("failure = (%q, %q), want preflight failing %q", got.Name, got.Message, tc.want)
			}
			wantMove := presenter.NextMoves{Stage: "preflight", Moves: []presenter.NextMove{{
				Lead:     "Preview the release again, and show its notes before releasing:",
				Command:  "mint release --dry-run",
				Sentence: "preview the release again with mint release --dry-run, and show its notes before releasing",
			}}}
			if got := nextMovesOf(rec); len(got) != 1 || !nextMovesEqual(got[0], wantMove) {
				t.Errorf("next moves = %+v, want %+v", got, wantMove)
			}
			assertNothingChanged(t, f)
			if got := tr.made(); got != 0 {
				t.Errorf("AI calls = %d, want none", got)
			}
		})
	}
}

func nextMovesOf(rec *presentertest.RecordingPresenter) []presenter.NextMoves {
	var moves []presenter.NextMoves
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindNextMoves {
			moves = append(moves, ev.NextMoves)
		}
	}
	return moves
}

// assertNothingChanged fails t where the run ran a hook or changed the repo: staged,
// committed, tagged, pushed, stashed or published.
func assertNothingChanged(t *testing.T, f *runner.FakeRunner) {
	t.Helper()
	assertNoMutation(t, f)
	if shInvoked(f) {
		t.Errorf("a hook ran: %v", commandLines(f.Invocations()))
	}
	for _, line := range commandLines(invocationsNamed(f, "git")) {
		if strings.Contains(line, " add ") || strings.Contains(line, " commit ") {
			t.Errorf("the run changed the repo: %q", line)
		}
	}
}

// previewed caches railNotes as a dry run of v1.3.0 over diff left them, in a cache
// the world's runs read.
func (w *railWorld) previewed(t *testing.T, diff string) {
	t.Helper()
	store := notescache.NewStore(t.TempDir(), func() time.Time { return railEpoch })
	if err := store.Write(w.root, cachedInputs(diff, "1.3.0"), notescache.Entry{Body: railNotes, Kind: notes.KindNormalAI}); err != nil {
		t.Fatalf("caching the preview: %v", err)
	}
	w.deps.NoteCache = store
}

// plainFromPreview runs --from-preview -y in plain over a tree whose diff is diff,
// after a dry run of the AI's notes over priorTagDiff, and returns its transcript.
func plainFromPreview(t *testing.T, diff string) (string, error) {
	t.Helper()
	repo := newPreviewRepo(t, "")
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))
	p, read := plainUnderYes(t)
	f := runner.NewFakeRunner()
	seedPriorTagBinding(f, repo.root, diff)
	seedRecordTagPush(f, repo.root)
	deps := repo.deps(nil, f, &previewAI{}, realRunClock)
	deps.Presenter, deps.Yes = p, true
	opts := priorTagNormalAIOptions()
	opts.FromPreview = true
	err := engine.Release(t.Context(), deps, opts)
	presenter.Close(p)
	return read(), err
}

// Plain says where the bound notes came from, and why a refused run stopped and how to
// go on, on its usual FAILED and NEXT lines.
func TestRelease_FromPreview_PlainTranscripts(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		diff    string
		aborted bool
		want    string
	}{
		{
			name: "bound",
			diff: priorTagDiff,
			want: "mint: releasing pigeon v1.2.4\n" +
				"version: v1.2.4 (-y)\n" +
				"preflight: tree clean, on main, v1.2.4 free, origin in sync, gh signed in\n" +
				"notes: running...\n" +
				"notes: from the preview (0.0s)\n" +
				"plan: commit bookkeeping; tag v1.2.4; publish v1.2.4\n" +
				"--- release notes v1.2.4 ---\n" +
				previewBody +
				"\n--- end notes ---\n" +
				"notes: accepted (-y)\n" +
				"record: CHANGELOG.md committed\n" +
				"push: running...\n" +
				"push: branch + v1.2.4 pushed atomically (0.0s)\n" +
				"publish: release published\n" +
				"done: pigeon v1.2.4\n" +
				"--- stderr ---\n",
		},
		{
			name:    "refused",
			diff:    otherDiff,
			aborted: true,
			want: "mint: releasing pigeon v1.2.4\n" +
				"version: v1.2.4 (-y)\n" +
				"preflight: FAILED - the code changed since the preview\n" +
				"preflight: NEXT - preview the release again with mint release --dry-run, and show its notes before releasing\n" +
				"--- stderr ---\n" +
				"preflight: FAILED - the code changed since the preview\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := plainFromPreview(t, tc.diff)
			if aborted := err != nil; aborted != tc.aborted {
				t.Fatalf("Release returned %v, want aborted %v", err, tc.aborted)
			}
			if got != tc.want {
				t.Errorf("transcript =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

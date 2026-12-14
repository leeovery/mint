package engine_test

// This file holds the --from-preview tests: a release that ships exactly the notes the
// last dry run showed, or refuses before changing anything. Each ship test runs the
// real dry run first, then the real run over the same cache, its AI counting every
// call so a bound run can prove it made none. The preview record a dry run leaves is
// apart from the reuse cache, which holds the AI's notes alone: a real run writes the
// cache, never the preview.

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
	"mint/internal/gitrepo"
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
	// otherBody is notes a real run wrote that nobody previewed.
	otherBody = "## ✨ Added\n- Notes a real run wrote\n"
	// otherDiff is a diff the code changed to after the preview.
	otherDiff = "diff --git a/auth/logout.go b/auth/logout.go\n@@ -0,0 +1 @@\n+package auth\n"
	// amendedSubjects are commitSubjects after a commit message was amended, the diff
	// unchanged.
	amendedSubjects = "feat: add the auth package, with login\nfix: keep the session on token refresh\n"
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

func (repo previewRepo) store(now time.Time) *notescache.Store {
	return notescache.NewStore(repo.cacheBase, func() time.Time { return now })
}

func (repo previewRepo) deps(rec *presentertest.RecordingPresenter, f *runner.FakeRunner, tr *previewAI, now time.Time) engine.ReleaseDeps {
	deps := newDeps(rec, f)
	deps.Transport = tr
	deps.NoteCache = repo.store(now)
	return deps
}

// run runs a release with opts at now, its git scripted by seed and its notes written
// by tr, answering rec's questions.
func (repo previewRepo) run(t *testing.T, opts engine.ReleaseOptions, rec *presentertest.RecordingPresenter, tr *previewAI, now time.Time, seed func(*runner.FakeRunner)) (*runner.FakeRunner, error) {
	t.Helper()
	f := runner.NewFakeRunner()
	seed(f)
	return f, engine.Release(t.Context(), repo.deps(rec, f, tr, now), opts)
}

// preview runs a dry run with opts, its git scripted by seed and its notes written by
// tr, and returns the notes it showed.
func (repo previewRepo) preview(t *testing.T, opts engine.ReleaseOptions, tr *previewAI, seed func(*runner.FakeRunner)) string {
	t.Helper()
	rec := &presentertest.RecordingPresenter{}
	opts.DryRun = true
	if _, err := repo.run(t, opts, rec, tr, cacheWriteClock, seed); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}
	return lastNotesBody(t, rec)
}

// release runs --from-preview with opts at now, its git scripted by seed, answering
// rec's questions; its AI writes notes nobody previewed, should it be asked.
func (repo previewRepo) release(t *testing.T, opts engine.ReleaseOptions, rec *presentertest.RecordingPresenter, now time.Time, seed func(*runner.FakeRunner)) (*runner.FakeRunner, *previewAI, error) {
	t.Helper()
	tr := &previewAI{body: "notes nobody previewed\n"}
	opts.FromPreview = true
	f, err := repo.run(t, opts, rec, tr, now, seed)
	return f, tr, err
}

// recorded is the repo's preview record, found false where there is none.
func (repo previewRepo) recorded(t *testing.T) (notescache.Preview, bool) {
	t.Helper()
	p, found, err := repo.store(cacheWriteClock).ReadPreview(gitrepo.Releasable{Root: repo.root})
	if err != nil {
		t.Fatalf("reading the preview record: %v", err)
	}
	return p, found
}

// seedBinding scripts a --from-preview run's git to the starting commit's capture: the
// reads up to the start station over tags, then bind, the reads that check the preview
// before the version question, then the read gates, every one passing, then the
// capture.
func seedBinding(f *runner.FakeRunner, root, tags string, bind ...runner.ScriptedCall) {
	seedTrees(f, priorTagTree...)
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(tags),          // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
	)
	f.SeedSequence("git", bind...)
	f.SeedSequence("git",
		ScriptedOut(""),          // fetch --tags
		ScriptedOut(""),          // status --porcelain (clean)
		ScriptedOut("main"),      // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),        // rev-parse -q --verify refs/tags/<tag> (absent)
		ScriptedOut("0\t1"),      // rev-list left-right count (ahead only)
		ScriptedOut(""),          // ls-remote --tags (tag free remote)
		ScriptedOut(startingSHA), // rev-parse HEAD (capture the clean start)
	)
}

// seedPriorTagBinding is seedBinding for a repo at priorTag, whose commits since it
// hold no message, as the dry runs these tests make read them.
func seedPriorTagBinding(f *runner.FakeRunner, root string, bind ...runner.ScriptedCall) {
	seedNoCommitMessages(f, priorTag+"..HEAD")
	seedBinding(f, root, priorTag+"\n", bind...)
}

// aiPreview scripts the dry run of the AI's notes over priorTagDiff.
func aiPreview(root string) func(*runner.FakeRunner) {
	return func(f *runner.FakeRunner) {
		seedPriorTagReadGates(f, root, "main")
		seedNormalAINotes(f)
	}
}

// aiPreviewReading is aiPreview over commits since priorTag whose messages are
// messages, oldest first.
func aiPreviewReading(root string, messages ...string) func(*runner.FakeRunner) {
	return func(f *runner.FakeRunner) {
		aiPreview(root)(f)
		seedCommitMessages(f, priorTag+"..HEAD", messages...)
	}
}

// noAIOptions are a patch release's under --no-ai.
func noAIOptions() engine.ReleaseOptions {
	return engine.ReleaseOptions{Bump: version.BumpPatch, Now: fixedClock, NoAI: true}
}

// noAIPreview scripts a dry run under --no-ai over priorTagDiff, the commits since
// priorTag subjects.
func noAIPreview(root, subjects string) func(*runner.FakeRunner) {
	return func(f *runner.FakeRunner) {
		seedPriorTagReadGates(f, root, "main")
		f.SeedSequence("git", ScriptedOut(priorTagDiff), ScriptedOut(subjects)) // diff, log --format=%s
	}
}

// fallbackPreview scripts a dry run whose AI fails over priorTagDiff, falling back to
// the commits since priorTag.
func fallbackPreview(root string) func(*runner.FakeRunner) {
	return func(f *runner.FakeRunner) {
		aiPreview(root)(f)
		f.SeedSequence("git", ScriptedOut(commitSubjects)) // log --format=%s
	}
}

// failingAI is an AI whose every notes call fails as a signed-out one does.
func failingAI() *previewAI {
	return &previewAI{err: &ai.GenerationError{Stdout: loginOutput, ExitCode: 1}}
}

// releaseAsPreviewed scripts a --from-preview release of a repo at priorTag, bind
// reading the tree as the preview saw it.
func releaseAsPreviewed(bind ...runner.ScriptedCall) func(root string) func(*runner.FakeRunner) {
	return func(root string) func(*runner.FakeRunner) {
		return func(f *runner.FakeRunner) {
			seedPriorTagBinding(f, root, bind...)
			seedRecordTagPush(f, root)
		}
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

	f, tr, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root))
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
		seedPriorTagBinding(f, repo.root, ScriptedOut(priorTagDiff))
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
// back to, a --no-ai preview's subjects, the empty diff's stub, and a first release's
// fixed body, each bound by reading what its kind came from.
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
			name:    "the fallback's commit subjects",
			config:  fallbackConfig,
			opts:    priorTagNormalAIOptions(),
			ai:      failingAI(),
			preview: fallbackPreview,
			release: releaseAsPreviewed(ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)),
			tag:     nextTag,
			want:    commitSubjects,
		},
		{
			name:    "a --no-ai preview's commit subjects",
			opts:    noAIOptions(),
			ai:      &previewAI{body: "never"},
			preview: func(root string) func(*runner.FakeRunner) { return noAIPreview(root, commitSubjects) },
			release: releaseAsPreviewed(ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)),
			tag:     nextTag,
			want:    commitSubjects,
		},
		{
			name: "the empty diff's stub",
			opts: priorTagNormalAIOptions(),
			ai:   &previewAI{body: "never"},
			preview: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) {
					seedPriorTagReadGates(f, root, "main")
					f.SeedSequence("git", ScriptedOut("")) // diff priorTag..HEAD (empty)
				}
			},
			release: releaseAsPreviewed(ScriptedOut("")),
			tag:     nextTag,
			want:    notes.StubBody(),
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

// A preview never expires: two days after the dry run its notes still ship.
func TestRelease_FromPreview_APreviewDaysOld_StillShips(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, "")
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))

	f, _, err := repo.release(t, priorTagNormalAIOptions(), &presentertest.RecordingPresenter{}, cacheWriteClock.Add(48*time.Hour), releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root))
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

			f, _, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root))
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

// previewAgain is the move a refused patch release offers.
const previewAgain = "mint release --dry-run"

// refusal runs --from-preview with opts over repo, bind reading the tree, and fails t
// unless preflight refuses it with want and the move to preview again with the
// command again, before the version question, any hook, AI call or change to the
// repo. It returns the run's git.
func (repo previewRepo) refusal(t *testing.T, opts engine.ReleaseOptions, again, want string, bind ...runner.ScriptedCall) *runner.FakeRunner {
	t.Helper()
	return repo.refusalReading(t, opts, again, want, nil, bind...)
}

// refusalReading is refusal over commits since priorTag whose messages are messages,
// oldest first.
func (repo previewRepo) refusalReading(t *testing.T, opts engine.ReleaseOptions, again, want string, messages []string, bind ...runner.ScriptedCall) *runner.FakeRunner {
	t.Helper()
	rec := &presentertest.RecordingPresenter{}
	f, tr, err := repo.release(t, opts, rec, realRunClock, func(f *runner.FakeRunner) {
		seedPriorTagBinding(f, repo.root, bind...)
		seedCommitMessages(f, priorTag+"..HEAD", messages...)
	})

	var abort *engine.AbortError
	if !errors.As(err, &abort) || abort.ExitCode != 1 {
		t.Fatalf("Release returned %v, want an exit-1 abort", err)
	}
	if got := onlyStageFailureEvent(t, rec); got.Name != "preflight" || got.Message != want {
		t.Errorf("failure = (%q, %q), want preflight failing %q", got.Name, got.Message, want)
	}
	wantMove := presenter.NextMoves{Stage: "preflight", Moves: []presenter.NextMove{{
		Lead:     "Preview the release again, and show its notes before releasing:",
		Command:  again,
		Sentence: "preview the release again with " + again + ", and show its notes before releasing",
	}}}
	if got := nextMovesOf(rec); len(got) != 1 || !nextMovesEqual(got[0], wantMove) {
		t.Errorf("next moves = %+v, want %+v", got, wantMove)
	}
	if got := promptGates(rec); len(got) != 0 {
		t.Errorf("gates = %q, want the refusal before the version question", gateQuestions(rec))
	}
	assertNothingChanged(t, f)
	if got := tr.made(); got != 0 {
		t.Errorf("AI calls = %d, want none", got)
	}
	return f
}

// A preview that no longer matches is refused before anything changes, naming what
// changed: the version for every kind, the code for every kind but a first release,
// the prompt and context and the commit messages for the AI's notes and the fallback,
// and the commit subjects for --no-ai's and the fallback's. A preview of the AI's
// notes an older mint made, which kept no record of the commit messages, is refused
// before anything is read.
func TestRelease_FromPreview_RefusesWhatChangedBeforeChangingAnything(t *testing.T) {
	t.Parallel()

	contextConfig := "[release]\ncontext = \"Lead with the auth package.\"\n"
	for _, tc := range []struct {
		name     string
		config   string
		preview  func(t *testing.T, repo previewRepo)
		bind     []runner.ScriptedCall // the tree's reads at the release
		messages []string              // the commit messages at the release
		want     string
		// readsNothing is a refusal made before the diff or the commit messages are
		// read, though both would read cleanly.
		readsNothing bool
	}{
		{
			name:    "no preview",
			preview: func(*testing.T, previewRepo) {},
			want:    "no preview exists for this repo",
		},
		{
			name: "another version",
			preview: func(t *testing.T, repo previewRepo) {
				minor := engine.ReleaseOptions{Bump: version.BumpMinor, Now: fixedClock}
				repo.preview(t, minor, &previewAI{body: previewBody}, aiPreview(repo.root))
			},
			want: "the preview was for v1.3.0, and this release is v1.2.4",
		},
		{
			name: "the code changed",
			preview: func(t *testing.T, repo previewRepo) {
				repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))
			},
			bind: []runner.ScriptedCall{ScriptedOut(otherDiff)},
			want: "the code, or what the notes leave out of it, changed since the preview",
		},
		{
			name: "the code changed under an empty diff's stub",
			preview: func(t *testing.T, repo previewRepo) {
				repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: "never"}, func(f *runner.FakeRunner) {
					seedPriorTagReadGates(f, repo.root, "main")
					f.SeedSequence("git", ScriptedOut(""))
				})
			},
			bind: []runner.ScriptedCall{ScriptedOut(priorTagDiff)},
			want: "the code, or what the notes leave out of it, changed since the preview",
		},
		{
			name: "the prompt changed",
			preview: func(t *testing.T, repo previewRepo) {
				repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))
				writeConfig(t, repo.root, contextConfig+previewHooksConfig)
			},
			bind: []runner.ScriptedCall{ScriptedOut(priorTagDiff)},
			want: "the notes prompt or context changed since the preview",
		},
		{
			name:   "the prompt changed under the fallback",
			config: fallbackConfig,
			preview: func(t *testing.T, repo previewRepo) {
				repo.preview(t, priorTagNormalAIOptions(), failingAI(), fallbackPreview(repo.root))
				writeConfig(t, repo.root, contextConfig+previewHooksConfig)
			},
			bind: []runner.ScriptedCall{ScriptedOut(priorTagDiff)},
			want: "the notes prompt or context changed since the preview",
		},
		{
			name: "a commit message reworded under the AI's notes",
			preview: func(t *testing.T, repo previewRepo) {
				repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreviewReading(repo.root, "feat: add login", "chore: bump go"))
			},
			bind:     []runner.ScriptedCall{ScriptedOut(priorTagDiff)},
			messages: []string{"feat: add login", "chore: bump go to close a security hole"},
			want:     "a commit message changed since the preview",
		},
		{
			name: "an older mint's preview of the AI's notes",
			preview: func(t *testing.T, repo previewRepo) {
				repo.recordAsAnOlderMint(t, `{"body":"b","kind":"ai","version":"1.2.4","diff_sha256":"d","instructions_sha256":"i","written_at":"2026-06-11T12:00:00Z"}`)
			},
			bind:         []runner.ScriptedCall{ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)},
			messages:     []string{"feat: add login"},
			want:         "the preview came from an older mint, which kept no record of the commit messages",
			readsNothing: true,
		},
		{
			name: "an older mint's preview of the fallback",
			preview: func(t *testing.T, repo previewRepo) {
				repo.recordAsAnOlderMint(t, `{"body":"b","kind":"fallback","version":"1.2.4","diff_sha256":"d","instructions_sha256":"i","written_at":"2026-06-11T12:00:00Z"}`)
			},
			bind:         []runner.ScriptedCall{ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)},
			messages:     []string{"feat: add login"},
			want:         "the preview came from an older mint, which kept no record of the commit messages",
			readsNothing: true,
		},
		{
			name: "a commit message amended under --no-ai",
			preview: func(t *testing.T, repo previewRepo) {
				repo.preview(t, noAIOptions(), &previewAI{body: "never"}, noAIPreview(repo.root, commitSubjects))
			},
			bind: []runner.ScriptedCall{ScriptedOut(priorTagDiff), ScriptedOut(amendedSubjects)},
			want: "the commits changed since the preview",
		},
		{
			name:   "a commit message amended under the fallback",
			config: fallbackConfig,
			preview: func(t *testing.T, repo previewRepo) {
				repo.preview(t, priorTagNormalAIOptions(), failingAI(), fallbackPreview(repo.root))
			},
			bind: []runner.ScriptedCall{ScriptedOut(priorTagDiff), ScriptedOut(amendedSubjects)},
			want: "the commits changed since the preview",
		},
		{
			// The first release previewed at v1.2.4 is now v1.2.3's patch release.
			name: "a first release's preview, now a tag exists",
			preview: func(t *testing.T, repo previewRepo) {
				first := engine.ReleaseOptions{SetVersion: "1.2.4", Now: fixedClock}
				repo.preview(t, first, &previewAI{body: "never"}, func(f *runner.FakeRunner) {
					seedDryRunFirstRelease(f, repo.root, "main", "v1.2.4", false)
				})
			},
			want: "the last release changed since the preview",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, tc.config+previewHooksConfig)
			tc.preview(t, repo)

			f := repo.refusalReading(t, priorTagNormalAIOptions(), previewAgain, tc.want, tc.messages, tc.bind...)
			if tc.readsNothing {
				for _, inv := range invocationsNamed(f, "git") {
					if slices.Contains(inv.Args, "diff") || slices.Contains(inv.Args, "log") {
						t.Errorf("the refusal read the tree first: %q", commandLine(inv))
					}
				}
			}
		})
	}
}

// recordAsAnOlderMint writes doc as the repo's preview record, as a mint before the
// commit-text hash wrote it.
func (repo previewRepo) recordAsAnOlderMint(t *testing.T, doc string) {
	t.Helper()
	path := repo.store(cacheWriteClock).PreviewPath(gitrepo.Releasable{Root: repo.root})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A preview whose commit messages still read as they did ships its notes.
func TestRelease_FromPreview_TheSameCommitMessages_ShipsThePreview(t *testing.T) {
	t.Parallel()

	messages := []string{"feat: add login", "chore: bump go to close a security hole"}
	repo := newPreviewRepo(t, "")
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreviewReading(repo.root, messages...))
	rec := &presentertest.RecordingPresenter{}

	f, tr, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, func(f *runner.FakeRunner) {
		releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root)(f)
		seedCommitMessages(f, priorTag+"..HEAD", messages...)
	})
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := tr.made(); got != 0 {
		t.Errorf("AI calls = %d, want none", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
		t.Errorf("tag annotation body = %q, want the previewed notes %q", got, previewBody)
	}
}

// --from-preview reads the commit messages as the dry run read them, through the
// notes diff's pathspec with the shared and [release] diff_exclude lists, so the same
// messages ship the preview.
func TestRelease_FromPreview_ReadsTheCommitMessagesThroughTheDryRunsPathspec(t *testing.T) {
	t.Parallel()

	messages := []string{"feat: add login", "chore: bump go to close a security hole"}
	excludes := []string{":(exclude)*.lock", ":(exclude).ledger/"}
	repo := newPreviewRepo(t, "diff_exclude = [\"*.lock\"]\n\n[release]\ndiff_exclude = [\".ledger/\"]\n")
	var dryRun *runner.FakeRunner
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, func(f *runner.FakeRunner) {
		dryRun = f
		aiPreview(repo.root)(f)
		seedCommitMessagesExcluding(f, priorTag+"..HEAD", excludes, messages...)
	})
	rec := &presentertest.RecordingPresenter{}

	f, tr, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, func(f *runner.FakeRunner) {
		releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root)(f)
		seedCommitMessagesExcluding(f, priorTag+"..HEAD", excludes, messages...)
	})
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := tr.made(); got != 0 {
		t.Errorf("AI calls = %d, want none", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
		t.Errorf("tag annotation body = %q, want the previewed notes %q", got, previewBody)
	}
	want := commitMessagesRead(priorTag+"..HEAD", excludes...)
	for name, run := range map[string]*runner.FakeRunner{"the dry run": dryRun, "--from-preview": f} {
		if got := commitMessagesReads(run); len(got) != 1 || !slices.Equal(got[0].Args, want) || got[0].Dir != repo.root {
			t.Errorf("%s's commit-message reads = %+v, want one of %q at %q", name, got, want, repo.root)
		}
	}
}

// A commit touching only excluded paths, made after the dry run, never reaches the
// commit messages --from-preview reads, so the preview still ships.
func TestRelease_FromPreview_ACommitTouchingOnlyExcludedPathsSinceThePreview_StillShips(t *testing.T) {
	t.Parallel()

	messages := []string{"feat: add login", "fix: keep the session on token refresh"}
	excludes := []string{":(exclude).ledger/"}
	repo := newPreviewRepo(t, "[release]\ndiff_exclude = [\".ledger/\"]\n")
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, func(f *runner.FakeRunner) {
		aiPreview(repo.root)(f)
		seedCommitMessagesExcluding(f, priorTag+"..HEAD", excludes, messages...)
	})
	rec := &presentertest.RecordingPresenter{}

	f, tr, err := repo.release(t, priorTagNormalAIOptions(), rec, realRunClock, func(f *runner.FakeRunner) {
		releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root)(f)
		// Through any pathspec but the notes', git lists the new commit too.
		f.SeedCallPrefix("git", []string{"log", "--full-history", "--reverse", "-z", "--format=%H%n%P%n%B", priorTag + "..HEAD", "--"},
			ScriptedOut("c0\np0\n"+messages[0]+"\n\x00c1\np1\n"+messages[1]+"\n\x00c2\np2\nRecord: the decision on exports\n\x00"))
		seedCommitMessagesExcluding(f, priorTag+"..HEAD", excludes, messages...)
	})
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := tr.made(); got != 0 {
		t.Errorf("AI calls = %d, want none", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
		t.Errorf("tag annotation body = %q, want the previewed notes %q", got, previewBody)
	}
}

// commitMessagesReads is every read of the commit messages the AI reads that f ran.
func commitMessagesReads(f *runner.FakeRunner) []runner.Invocation {
	var reads []runner.Invocation
	for _, inv := range invocationsNamed(f, "git") {
		if len(inv.Args) > 4 && slices.Equal(inv.Args[:5], []string{"log", "--full-history", "--reverse", "-z", "--format=%H%n%P%n%B"}) {
			reads = append(reads, inv)
		}
	}
	return reads
}

// A preview record that can't be read is refused saying so, never taken for no preview.
func TestRelease_FromPreview_UnreadablePreview_RefusesWithItsOwnReason(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, previewHooksConfig)
	path := repo.store(cacheWriteClock).PreviewPath(gitrepo.Releasable{Root: repo.root})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	repo.refusal(t, priorTagNormalAIOptions(), previewAgain, "the preview can't be read: decoding "+path+": invalid character 'n' looking for beginning of object key string")
}

// The preview is bound before the autostash: a refused run stashes nothing.
func TestRelease_FromPreview_RefusedWithAutoStash_StashesNothing(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, previewHooksConfig)
	opts := priorTagNormalAIOptions()
	opts.AutoStash = true

	f := repo.refusal(t, opts, "mint release --autostash --dry-run", "no preview exists for this repo")

	for _, inv := range invocationsNamed(f, "git") {
		if slices.Contains(inv.Args, "stash") {
			t.Errorf("a refused run touched the stash: %q", commandLine(inv))
		}
	}
}

// A real run writes the AI's notes to the reuse cache, never to the preview: notes a
// real run wrote and then declined are never shipped by --from-preview, which ships
// the dry run's, or refuses where no dry run showed any.
func TestRelease_FromPreview_NotesARealRunWroteAreNeverThePreview(t *testing.T) {
	t.Parallel()

	declineWriting := func(t *testing.T, repo previewRepo, choices ...presenter.Choice) {
		t.Helper()
		rec := &presentertest.RecordingPresenter{NextChoices: choices}
		_, err := repo.run(t, priorTagNormalAIOptions(), rec, &previewAI{body: otherBody}, realRunClock, func(f *runner.FakeRunner) {
			seedPriorTagReadGates(f, repo.root, "main")
			seedNormalAINotes(f)
		})
		var abort *engine.AbortError
		if !errors.As(err, &abort) || lastNotesBody(t, rec) != otherBody {
			t.Fatalf("the real run returned %v, want it declined at the review of %q", err, otherBody)
		}
		if entry := readCacheEntry(t, repo.cacheBase, repo.root, cachedKey(priorTagDiff, "1.2.4")); entry.Body != otherBody {
			t.Fatalf("reuse cache = %q, want the real run's notes %q", entry.Body, otherBody)
		}
	}

	t.Run("after a dry run, its notes ship", func(t *testing.T) {
		t.Parallel()

		repo := newPreviewRepo(t, "")
		repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))
		// Accept the version, regenerate past the cached notes, decline the AI's.
		declineWriting(t, repo, presenter.ChoiceYes, presenter.ChoiceRegen, presenter.ChoiceNo)

		f, _, err := repo.release(t, priorTagNormalAIOptions(), &presentertest.RecordingPresenter{}, realRunClock, releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root))
		if err != nil {
			t.Fatalf("Release returned unexpected error: %v", err)
		}
		if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
			t.Errorf("tag annotation body = %q, want the dry run's notes %q", got, previewBody)
		}
	})

	t.Run("with no dry run, it refuses", func(t *testing.T) {
		t.Parallel()

		repo := newPreviewRepo(t, "")
		declineWriting(t, repo, presenter.ChoiceYes, presenter.ChoiceNo)

		repo.refusal(t, priorTagNormalAIOptions(), previewAgain, "no preview exists for this repo")
	})
}

// A dry run clears the last preview once it has the repo's root: one that shows a
// --notes-file body, or fails before showing notes, even before its header, leaves
// none for --from-preview to ship.
func TestRelease_FromPreview_ADryRunShowingNoNotesOfMintsClearsThePreview(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		config string // the repo's config for the dry run alone, "" to keep it
		opts   func(t *testing.T) engine.ReleaseOptions
		seed   func(root string) func(*runner.FakeRunner)
		fails  bool
	}{
		{
			name:   "a config that won't load, before the header",
			config: "[release]\nno_such_key = true\n",
			opts:   func(*testing.T) engine.ReleaseOptions { return priorTagNormalAIOptions() },
			fails:  true,
			seed: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) {
					seedNoReleasables(f, root)
					f.SeedSequence("git", ScriptedOut(root)) // rev-parse --show-toplevel
				}
			},
		},
		{
			name: "a --notes-file body",
			opts: func(t *testing.T) engine.ReleaseOptions {
				return notesFileOptions(writeNotesFile(t, t.TempDir(), "NOTES.md", "## Hand-written\n"))
			},
			seed: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) { seedPriorTagReadGates(f, root, "main") }
			},
		},
		{
			name:  "a failure before the notes",
			opts:  func(*testing.T) engine.ReleaseOptions { return priorTagNormalAIOptions() },
			fails: true,
			seed: func(root string) func(*runner.FakeRunner) {
				return func(f *runner.FakeRunner) {
					seedNoReleasables(f, root)
					f.SeedSequence("git",
						ScriptedOut(root),          // rev-parse --show-toplevel
						ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
						ScriptedOut(priorTag+"\n"), // tag --list
						ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
						ScriptedOut(""),            // fetch --tags
						ScriptedOut(" M a.go\n"),   // status --porcelain (dirty)
					)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, previewHooksConfig)
			repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))
			opts := tc.opts(t)
			opts.DryRun = true
			if tc.config != "" {
				writeConfig(t, repo.root, tc.config)
			}

			rec := &presentertest.RecordingPresenter{}
			_, err := repo.run(t, opts, rec, &previewAI{body: "never"}, cacheWriteClock, tc.seed(repo.root))
			if failed := err != nil; failed != tc.fails {
				t.Fatalf("the dry run returned %v, want failed %v", err, tc.fails)
			}
			if tc.config != "" {
				if countKind(rec, presentertest.KindRunStarted) != 0 {
					t.Fatal("the dry run drew its header; this case is of a failure before it")
				}
				writeConfig(t, repo.root, previewHooksConfig)
			}

			repo.refusal(t, priorTagNormalAIOptions(), previewAgain, "no preview exists for this repo")
		})
	}
}

// A real run that ships notes the AI didn't write, --no-ai's or the fallback's, leaves
// both the preview and the reuse cache as the dry run left them.
func TestRelease_FromPreview_ARealRunShippingNotesNotTheAIs_LeavesPreviewAndCacheUntouched(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		config string
		opts   engine.ReleaseOptions
		ai     *previewAI
		notes  []runner.ScriptedCall
	}{
		{
			name:  "--no-ai",
			opts:  noAIOptions(),
			ai:    &previewAI{body: "never"},
			notes: []runner.ScriptedCall{ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)},
		},
		{
			name:   "the fallback",
			config: fallbackConfig,
			opts:   priorTagNormalAIOptions(),
			ai:     failingAI(),
			notes: []runner.ScriptedCall{
				ScriptedOut(priorTagDiff), ScriptedOut("A\tauth/login.go\n"), ScriptedOut("20\t0\tauth/login.go\n"),
				ScriptedOut(commitSubjects), // log --format=%s
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, tc.config)
			// The dry run previews the minor release, so nothing the patch release writes
			// shares its key.
			minor := engine.ReleaseOptions{Bump: version.BumpMinor, Now: fixedClock}
			repo.preview(t, minor, &previewAI{body: previewBody}, aiPreview(repo.root))

			f, err := repo.run(t, tc.opts, &presentertest.RecordingPresenter{}, tc.ai, realRunClock, func(f *runner.FakeRunner) {
				seedPriorTagReadGates(f, repo.root, "main")
				f.SeedSequence("git", tc.notes...)
				seedRecordTagPush(f, repo.root)
			})
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}
			if got := tagAnnotationBody(t, f, nextTag); got != commitSubjects {
				t.Fatalf("tag annotation body = %q, want the commit subjects %q", got, commitSubjects)
			}

			if entry := readCacheEntry(t, repo.cacheBase, repo.root, cachedKey(priorTagDiff, "1.3.0")); entry.Body != previewBody {
				t.Errorf("reuse cache = %q, want the dry run's AI notes %q", entry.Body, previewBody)
			}
			if p, found := repo.recorded(t); !found || p.Body != previewBody || p.Kind != notes.KindNormalAI || p.Version != "1.3.0" {
				t.Errorf("preview = (%+v, found %v), want the dry run's AI notes for 1.3.0", p, found)
			}
		})
	}
}

// A --no-ai dry run records its commit subjects as the preview and leaves the reuse
// cache alone, so a plain release still offers the AI's notes an earlier dry run wrote.
func TestRelease_FromPreview_ANoAIDryRun_LeavesTheAIsNotesForReuse(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, "")
	repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root))
	if shown := repo.preview(t, noAIOptions(), &previewAI{body: "never"}, noAIPreview(repo.root, commitSubjects)); shown != commitSubjects {
		t.Fatalf("the --no-ai dry run showed %q, want the commit subjects %q", shown, commitSubjects)
	}
	if p, found := repo.recorded(t); !found || p.Body != commitSubjects || p.Kind != notes.KindNoAI {
		t.Errorf("preview = (%+v, found %v), want the --no-ai dry run's commit subjects", p, found)
	}

	rec := &presentertest.RecordingPresenter{}
	f, err := repo.run(t, priorTagNormalAIOptions(), rec, &previewAI{body: otherBody}, realRunClock, func(f *runner.FakeRunner) {
		seedPriorTagReadGates(f, repo.root, "main")
		f.SeedSequence("git", ScriptedOut(priorTagDiff)) // diff priorTag..HEAD
		seedRecordTagPush(f, repo.root)
	})
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if !reuseConfirmPrompted(rec) {
		t.Errorf("no cached-notes question; the AI's notes must still be offered")
	}
	if got := tagAnnotationBody(t, f, nextTag); got != previewBody {
		t.Errorf("tag annotation body = %q, want the AI's cached notes %q", got, previewBody)
	}
}

// A chunked dry run's preview is its merged notes: --from-preview ships them with no
// chunk call and no merge.
func TestRelease_FromPreview_ShipsAChunkedPreviewsMergedNotesWithNoChunkOrMergeCall(t *testing.T) {
	t.Parallel()

	repo := newChunkedCacheRepo(t)
	diff := fourPartDiff("x")
	repo.dryRun(t, diff, &mergeTransport{label: "dry", firstMerge: fourPartMergeBody})
	f := runner.NewFakeRunner()
	seedPriorTagBinding(f, repo.root, ScriptedOut(diff))
	seedRecordTagPush(f, repo.root)
	tr := &mergeTransport{label: "nobody previewed", firstMerge: "merged notes nobody previewed\n"}
	opts := priorTagNormalAIOptions()
	opts.FromPreview = true

	if err := engine.Release(t.Context(), repo.deps(&presentertest.RecordingPresenter{}, f, tr, realRunClock), opts); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := tagAnnotationBody(t, f, nextTag); got != fourPartMergeBody {
		t.Errorf("tag annotation body = %q, want the dry run's merged notes %q", got, fourPartMergeBody)
	}
	if len(tr.prompts) != 0 || len(tr.merges) != 0 {
		t.Errorf("AI calls = %d, merges %d, want none", len(tr.prompts), len(tr.merges))
	}
}

// --set-version previews bind like any other: the same pinned version ships the
// preview, another is refused naming both, and the move to preview again keeps the
// flag.
func TestRelease_FromPreview_SetVersion(t *testing.T) {
	t.Parallel()

	pinned := func(v string) engine.ReleaseOptions {
		return engine.ReleaseOptions{SetVersion: v, Now: fixedClock}
	}

	t.Run("the same version ships", func(t *testing.T) {
		t.Parallel()

		repo := newPreviewRepo(t, "")
		repo.preview(t, pinned("2.0.0"), &previewAI{body: previewBody}, aiPreview(repo.root))

		f, _, err := repo.release(t, pinned("2.0.0"), &presentertest.RecordingPresenter{}, realRunClock, releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root))
		if err != nil {
			t.Fatalf("Release returned unexpected error: %v", err)
		}
		if got := tagAnnotationBody(t, f, "v2.0.0"); got != previewBody {
			t.Errorf("tag annotation body = %q, want the previewed notes %q", got, previewBody)
		}
	})

	t.Run("another version is refused", func(t *testing.T) {
		t.Parallel()

		repo := newPreviewRepo(t, previewHooksConfig)
		repo.preview(t, pinned("2.0.0"), &previewAI{body: previewBody}, aiPreview(repo.root))

		repo.refusal(t, pinned("2.1.0"), "mint release --set-version 2.1.0 --dry-run", "the preview was for v2.0.0, and this release is v2.1.0")
	})
}

// A dry run that fails or is interrupted at the AI call has already cleared the last
// preview: --from-preview then finds none.
func TestRelease_FromPreview_ADryRunFailingAtTheAICall_LeavesNoPreview(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		ai   *previewAI
	}{
		{name: "failed", ai: failingAI()},
		{name: "interrupted", ai: &previewAI{err: context.Canceled}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, previewHooksConfig)
			// The --no-ai preview gives the record a body this dry run's clear must remove.
			repo.preview(t, noAIOptions(), &previewAI{body: "never"}, noAIPreview(repo.root, commitSubjects))
			opts := priorTagNormalAIOptions()
			opts.DryRun = true

			if _, err := repo.run(t, opts, &presentertest.RecordingPresenter{}, tc.ai, cacheWriteClock, aiPreview(repo.root)); err == nil {
				t.Fatal("the dry run succeeded, want it to stop at the AI call")
			}

			repo.refusal(t, priorTagNormalAIOptions(), previewAgain, "no preview exists for this repo")
		})
	}
}

// failingPreviewStore is a notes cache whose preview record fails to clear, to write,
// or both, as the errors set say.
type failingPreviewStore struct {
	*notescache.Store
	clearErr, writeErr error
}

func (s failingPreviewStore) ClearPreview(releasable notescache.Releasable) error {
	if s.clearErr != nil {
		return s.clearErr
	}
	return s.Store.ClearPreview(releasable)
}

func (s failingPreviewStore) WritePreview(releasable notescache.Releasable, p notescache.Preview, diff, instructions, commitText string) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	return s.Store.WritePreview(releasable, p, diff, instructions, commitText)
}

// A dry run that can't keep its preview still finishes, warning what --from-preview
// will find: none where the clear worked, else perhaps the last one.
func TestRelease_FromPreview_ADryRunThatCantKeepItsPreview_WarnsWhatIsLeft(t *testing.T) {
	t.Parallel()

	errClear, errWrite := errors.New("clear refused"), errors.New("write refused")
	warn := func(message string, cause error) presenter.Warning {
		return presenter.Warning{Label: "dry-run", Message: message, Output: cause.Error()}
	}
	for _, tc := range []struct {
		name         string
		clear, write error
		want         []presenter.Warning
		left         string // the preview body the record holds after, "" for none
	}{
		{
			name:  "the write failed",
			write: errWrite,
			want:  []presenter.Warning{warn("could not record the preview, so --from-preview has none to ship", errWrite)},
		},
		{
			name:  "the clear and the write failed",
			clear: errClear,
			write: errWrite,
			want: []presenter.Warning{
				warn("could not clear the last preview", errClear),
				warn("could not record the preview, so --from-preview may still find the last one", errWrite),
			},
			left: commitSubjects,
		},
		{
			name:  "the clear failed",
			clear: errClear,
			want:  []presenter.Warning{warn("could not clear the last preview", errClear)},
			left:  previewBody,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreviewRepo(t, "")
			repo.preview(t, noAIOptions(), &previewAI{body: "never"}, noAIPreview(repo.root, commitSubjects))
			f := runner.NewFakeRunner()
			aiPreview(repo.root)(f)
			rec := &presentertest.RecordingPresenter{}
			deps := repo.deps(rec, f, &previewAI{body: previewBody}, cacheWriteClock)
			deps.NoteCache = failingPreviewStore{Store: repo.store(cacheWriteClock), clearErr: tc.clear, writeErr: tc.write}
			opts := priorTagNormalAIOptions()
			opts.DryRun = true

			if err := engine.Release(t.Context(), deps, opts); err != nil {
				t.Fatalf("dry-run Release returned unexpected error: %v", err)
			}

			if got := warnings(rec); !slices.Equal(got, tc.want) {
				t.Errorf("warnings = %+v, want %+v", got, tc.want)
			}
			assertWarnedAfterTheHeader(t, rec)
			left := ""
			if p, found := repo.recorded(t); found {
				left = p.Body
			}
			if left != tc.left {
				t.Errorf("preview left = %q, want %q", left, tc.left)
			}
		})
	}
}

// With no cache directory a dry run warns it can keep no preview, and --from-preview
// refuses saying why, with no move to preview again, as that keeps none either.
func TestRelease_FromPreview_NoCacheDirectory(t *testing.T) {
	t.Parallel()

	t.Run("a dry run warns", func(t *testing.T) {
		t.Parallel()

		repo := newPreviewRepo(t, "")
		f := runner.NewFakeRunner()
		aiPreview(repo.root)(f)
		rec := &presentertest.RecordingPresenter{}
		deps := repo.deps(rec, f, &previewAI{body: previewBody}, cacheWriteClock)
		deps.NoteCache = nil
		opts := priorTagNormalAIOptions()
		opts.DryRun = true

		if err := engine.Release(t.Context(), deps, opts); err != nil {
			t.Fatalf("dry-run Release returned unexpected error: %v", err)
		}
		want := []presenter.Warning{{Label: "dry-run", Message: "mint has no cache directory, so this preview can't be kept for --from-preview"}}
		if got := warnings(rec); !slices.Equal(got, want) {
			t.Errorf("warnings = %+v, want %+v", got, want)
		}
		assertWarnedAfterTheHeader(t, rec)
	})

	// A --notes-file dry run never keeps a preview, cache or not, so it has nothing to
	// warn of.
	t.Run("a --notes-file dry run doesn't warn", func(t *testing.T) {
		t.Parallel()

		repo := newPreviewRepo(t, "")
		f := runner.NewFakeRunner()
		seedPriorTagReadGates(f, repo.root, "main")
		rec := &presentertest.RecordingPresenter{}
		deps := repo.deps(rec, f, &previewAI{body: "never"}, cacheWriteClock)
		deps.NoteCache = nil
		opts := notesFileOptions(writeNotesFile(t, t.TempDir(), "NOTES.md", "## Hand-written\n"))
		opts.DryRun = true

		if err := engine.Release(t.Context(), deps, opts); err != nil {
			t.Fatalf("dry-run Release returned unexpected error: %v", err)
		}
		if got := warnings(rec); len(got) != 0 {
			t.Errorf("warnings = %+v, want none", got)
		}
	})

	t.Run("--from-preview refuses", func(t *testing.T) {
		t.Parallel()

		repo := newPreviewRepo(t, previewHooksConfig)
		f := runner.NewFakeRunner()
		seedPriorTagBinding(f, repo.root)
		rec := &presentertest.RecordingPresenter{}
		tr := &previewAI{body: "never"}
		deps := repo.deps(rec, f, tr, realRunClock)
		deps.NoteCache = nil
		opts := priorTagNormalAIOptions()
		opts.FromPreview = true

		err := engine.Release(t.Context(), deps, opts)

		var abort *engine.AbortError
		if !errors.As(err, &abort) || abort.ExitCode != 1 {
			t.Fatalf("Release returned %v, want an exit-1 abort", err)
		}
		want := "mint has no cache directory, so no dry run can keep a preview to release from"
		if got := onlyStageFailureEvent(t, rec); got.Name != "preflight" || got.Message != want {
			t.Errorf("failure = (%q, %q), want preflight failing %q", got.Name, got.Message, want)
		}
		if got := nextMovesOf(rec); len(got) != 0 {
			t.Errorf("next moves = %+v, want none", got)
		}
		assertNothingChanged(t, f)
		if got := tr.made(); got != 0 {
			t.Errorf("AI calls = %d, want none", got)
		}
	})
}

// latestBody is the notes the second of two dry runs over unchanged code writes.
const latestBody = "## ✨ Added\n- The second draw of notes for the same code\n"

// twoDryRuns runs two dry runs of the AI's notes over the same code, the first written
// as previewBody and the second as latestBody, and returns the repo and the second
// run's AI.
func twoDryRuns(t *testing.T) (previewRepo, *previewAI) {
	t.Helper()
	repo := newPreviewRepo(t, "")
	if shown := repo.preview(t, priorTagNormalAIOptions(), &previewAI{body: previewBody}, aiPreview(repo.root)); shown != previewBody {
		t.Fatalf("the first dry run showed %q, want %q", shown, previewBody)
	}
	second := &previewAI{body: latestBody}
	if shown := repo.preview(t, priorTagNormalAIOptions(), second, aiPreview(repo.root)); shown != latestBody {
		t.Fatalf("the second dry run showed %q, want the AI's new notes %q", shown, latestBody)
	}
	return repo, second
}

// A dry run never reuses cached notes: run again over unchanged code, it has the AI
// write the notes afresh, which is how to ask for new ones.
func TestRelease_TwoDryRunsInARow_EachHasTheAIWriteTheNotes(t *testing.T) {
	t.Parallel()

	_, second := twoDryRuns(t)

	if got := second.made(); got != 2 {
		t.Errorf("the second dry run's AI calls = %d, want the exclusion check and the notes", got)
	}
}

// The second dry run's notes take the first's place both in the cache and as the
// preview, so a real run is offered the latest, and --from-preview ships it.
func TestRelease_TheLatestDryRunsNotes_AreWhatARealRunAndFromPreviewGet(t *testing.T) {
	t.Parallel()

	t.Run("the cache and the preview hold them", func(t *testing.T) {
		t.Parallel()

		repo, _ := twoDryRuns(t)
		if entry := readCacheEntry(t, repo.cacheBase, repo.root, cachedKey(priorTagDiff, "1.2.4")); entry.Body != latestBody {
			t.Errorf("reuse cache = %q, want the second dry run's notes %q", entry.Body, latestBody)
		}
		if p, found := repo.recorded(t); !found || p.Body != latestBody {
			t.Errorf("preview = (%q, found %v), want the second dry run's notes", p.Body, found)
		}
	})

	t.Run("a real run is offered them", func(t *testing.T) {
		t.Parallel()

		repo, _ := twoDryRuns(t)
		rec := &presentertest.RecordingPresenter{}
		f, err := repo.run(t, priorTagNormalAIOptions(), rec, &previewAI{body: otherBody}, realRunClock, func(f *runner.FakeRunner) {
			seedPriorTagReadGates(f, repo.root, "main")
			f.SeedSequence("git", ScriptedOut(priorTagDiff)) // diff priorTag..HEAD
			seedRecordTagPush(f, repo.root)
		})
		if err != nil {
			t.Fatalf("Release returned unexpected error: %v", err)
		}
		if !reuseConfirmPrompted(rec) {
			t.Errorf("no cached-notes question; a real run must be offered the latest notes")
		}
		if got := tagAnnotationBody(t, f, nextTag); got != latestBody {
			t.Errorf("tag annotation body = %q, want the second dry run's notes %q", got, latestBody)
		}
	})

	t.Run("--from-preview ships them", func(t *testing.T) {
		t.Parallel()

		repo, _ := twoDryRuns(t)
		f, _, err := repo.release(t, priorTagNormalAIOptions(), &presentertest.RecordingPresenter{}, realRunClock, releaseAsPreviewed(ScriptedOut(priorTagDiff))(repo.root))
		if err != nil {
			t.Fatalf("Release returned unexpected error: %v", err)
		}
		if got := tagAnnotationBody(t, f, nextTag); got != latestBody {
			t.Errorf("tag annotation body = %q, want the second dry run's notes %q", got, latestBody)
		}
	})
}

// assertWarnedAfterTheHeader fails t unless the run's first warning comes after its
// header, where a warning can draw.
func assertWarnedAfterTheHeader(t *testing.T, rec *presentertest.RecordingPresenter) {
	t.Helper()
	header, warned := indexOfKind(rec, presentertest.KindRunStarted), indexOfKind(rec, presentertest.KindWarn)
	if header < 0 || warned < header {
		t.Errorf("first warning at event %d, header at %d; want the warning after the header", warned, header)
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

// previewed records railNotes as the preview a dry run of v1.3.0's AI notes over diff
// left, in a cache the world's runs read.
func (w *railWorld) previewed(t *testing.T, diff string) {
	t.Helper()
	store := notescache.NewStore(t.TempDir(), func() time.Time { return railEpoch })
	p := notescache.Preview{Body: railNotes, Kind: notes.KindNormalAI, Version: "1.3.0"}
	if err := store.WritePreview(gitrepo.Releasable{Root: w.root}, p, diff, notes.DefaultPrompt, ""); err != nil {
		t.Fatalf("recording the preview: %v", err)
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
	seedPriorTagBinding(f, repo.root, ScriptedOut(diff))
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
				"preflight: FAILED - the code, or what the notes leave out of it, changed since the preview\n" +
				"preflight: NEXT - preview the release again with mint release --dry-run, and show its notes before releasing\n" +
				"--- stderr ---\n" +
				"preflight: FAILED - the code, or what the notes leave out of it, changed since the preview\n",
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

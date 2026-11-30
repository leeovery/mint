package engine_test

// This file holds the Phase 4 REAL-RUN NOTE-CACHE REUSE tests (task 4-8): the read
// side of the dry-run cache. On the REAL run (not --dry-run), BEFORE invoking the AI,
// mint recomputes the cache key (the SAME post-diff_exclude diff + computed version +
// resolved prompt/context hash the dry run wrote under) and looks it up:
//
//   - a key MATCH of the AI's notes, however old, reuses the cached body and SKIPS the
//     AI call;
//   - a key MISS regenerates silently (the stale note is never shipped);
//   - a match of the commit subjects a --no-ai preview showed regenerates too: they are
//     never shipped as the AI's notes.
//
// Reuse is automatic (no flag). The reused-or-regenerated body flows through the
// notes-review gate identically. Tests pre-seed the cache with a 4-7 Write, drive the
// REAL notes path over the FakeRunner, and record the gate via the RecordingPresenter.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mint/internal/engine"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

// realRunClock is the deterministic real-run clock the reuse tests inject: the dry-run
// write stamps cacheWriteClock, and the real run follows it ten minutes on.
var realRunClock = cacheWriteClock.Add(10 * time.Minute)

// cachedReuseBody is the distinctive body a prior --dry-run is presumed to have
// previewed and written to the cache, so a reuse test can prove THIS body — not a
// freshly generated one — flows to the sinks and the gate.
const cachedReuseBody = "TL;DR: PREVIEWED note reused verbatim from the dry-run cache.\n"

// newDepsWithRealRunCache builds the dependency set with a note cache whose clock is
// now, so what the run writes is stamped apart from the entry the dry-run write clock
// stamped.
func newDepsWithRealRunCache(rec *presentertest.RecordingPresenter, f *runner.FakeRunner, cacheBase string, now func() time.Time) engine.ReleaseDeps {
	deps := newDeps(rec, f)
	deps.NoteCache = notescache.NewStore(cacheBase, now)
	return deps
}

// seedCacheEntry writes the AI's notes to the cache exactly as a prior --dry-run (4-7)
// would: under the canonical key (post-exclusion diff + bare version + DEFAULT prompt)
// stamped with the dry-run write clock. It is the PRE-SEED a reuse test relies on.
func seedCacheEntry(t *testing.T, cacheBase, root, diff, version, body string) {
	t.Helper()
	store := notescache.NewStore(cacheBase, func() time.Time { return cacheWriteClock })
	if err := store.Write(root, cachedInputs(diff, version), notescache.Entry{Body: body, Kind: notes.KindNormalAI}); err != nil {
		t.Fatalf("pre-seeding cache entry: %v", err)
	}
}

// seedRealRunReuseGit scripts the REAL-run git timeline for a prior-tag run that
// REUSES a cached note: the read gates, the single AssembleDiff degenerate-check diff
// (the ONLY notes git call on the reuse path — no Change Map name-status/numstat, since
// the notes call is skipped), then the record/tag/push mutation tail. `claude` answers only the
// exclusion check, so any notes call would error — proving reuse skipped it.
func seedRealRunReuseGit(f *runner.FakeRunner, root, diff string) {
	seedPriorTagReadGates(f, root, "main")
	f.SeedSequence("git", ScriptedOut(diff)) // diff priorTag..HEAD (degenerate-check assemble)
	seedClaudeAfterCheck(f)
	seedRecordTagPush(f, root)
}

// notesCallMade reports whether `claude` was called for the notes — the load-bearing
// reuse assertion (reuse must NOT invoke the AI for notes; the exclusion check runs
// before reuse).
func notesCallMade(f *runner.FakeRunner) bool {
	return len(notesInvocations(f, "claude")) > 0
}

// claudeInvoked reports whether the scripted `claude` AI command was ever called.
func claudeInvoked(f *runner.FakeRunner) bool {
	for _, inv := range f.Invocations() {
		if inv.Name == "claude" {
			return true
		}
	}
	return false
}

// TestRelease_RealRun_KeyMatch_ReusesCachedNote_NoAICall proves the load-bearing
// reuse: with a fresh cache entry under the run's key, the real run uses the CACHED
// body and NEVER calls the AI. `claude` is left unseeded, so any AI call would have
// failed the run; the clean success + the cached body reaching the tag annotation
// proves reuse skipped the AI.
func TestRelease_RealRun_KeyMatch_ReusesCachedNote_NoAICall(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	seedCacheEntry(t, cacheBase, root, priorTagDiff, "1.2.4", cachedReuseBody)

	f := runner.NewFakeRunner()
	seedRealRunReuseGit(f, root, priorTagDiff)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	// No notes call was made — reuse skipped it.
	if notesCallMade(f) {
		t.Errorf("the AI was invoked on a key match; reuse must skip the AI call")
	}
	// The CACHED body — not a freshly generated one — flowed to the tag annotation.
	if got := tagAnnotationBody(t, f, nextTag); got != cachedReuseBody {
		t.Errorf("tag annotation body = %q, want the reused cached body %q", got, cachedReuseBody)
	}
	if got := changelogSectionBody(t, root, "1.2.4"); got != cachedReuseBody {
		t.Errorf("CHANGELOG body = %q, want the reused cached body %q", got, cachedReuseBody)
	}
	// Reuse is now a choice: the reuse-confirm gate fired (version + reuse + notes = 3
	// prompts), and with no NextChoices it defaulted to "use cached" — skipping the AI.
	if got := countKind(rec, presentertest.KindPrompt); got != 3 {
		t.Errorf("Prompt count = %d, want 3 (version, reuse-confirm, notes review)", got)
	}
	if !reuseConfirmPrompted(rec) {
		t.Errorf("no reuse-confirm prompt recorded; a cache match must offer use/regenerate")
	}
}

// reuseConfirmPrompted reports whether the real-run reuse-confirm gate was offered —
// the y/r gate (it offers regenerate but NOT edit, which distinguishes it from the
// notes-review gate and the y/n version gate).
func reuseConfirmPrompted(rec *presentertest.RecordingPresenter) bool {
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindPrompt && ev.Prompt.Has(presenter.ChoiceRegen) && !ev.Prompt.Has(presenter.ChoiceEdit) {
			return true
		}
	}
	return false
}

// TestRelease_RealRun_KeyMiss_RegeneratesAndReports proves a key MISS (no entry for
// the run's key) regenerates via the AI and reports the EXACT spec message; the run
// proceeds with the FRESH body, never a stale cached one.
func TestRelease_RealRun_KeyMiss_RegeneratesSilently(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	// Seed an entry under a DIFFERENT diff so the run's key misses (a stale preview
	// from a prior tree state that no longer matches what would ship).
	const staleDiff = "diff --git a/old.go b/old.go\n@@ -0,0 +1 @@\n+package old\n"
	const staleBody = "STALE: this preview no longer matches the release.\n"
	seedCacheEntry(t, cacheBase, root, staleDiff, "1.2.4", staleBody)

	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	seedNormalAINotes(f) // a miss runs the full AI path: assemble + change map
	seedClaudeAfterCheck(f, ScriptedOut(aiBody))
	seedRecordTagPush(f, root)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	// The AI WAS invoked — the miss regenerated.
	if !claudeInvoked(f) {
		t.Errorf("the AI was not invoked on a key miss; a miss must regenerate")
	}
	// A miss is SILENT — no warn, no "diff changed" notice; the spinner is the only
	// narration. The FRESH body shipped — the stale cached note was NEVER shipped.
	if got := countKind(rec, presentertest.KindWarn); got != 0 {
		t.Errorf("a cache miss emitted %d warn(s); a miss must regenerate silently", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != aiBody {
		t.Errorf("tag annotation body = %q, want the freshly generated body %q", got, aiBody)
	}
	if got := tagAnnotationBody(t, f, nextTag); got == staleBody {
		t.Errorf("the stale cached body was shipped on a key miss")
	}
}

// seedCorruptCacheEntry pre-writes an UNDECODABLE entry at the run key's path, exactly
// where a 4-7 dry-run write would have landed — modelling a partial file from a killed
// process or a glitched write. The directory is created first so Lookup READS the
// corrupt bytes (rather than missing the file) and surfaces a decode error.
func seedCorruptCacheEntry(t *testing.T, cacheBase, root, diff, version string) {
	t.Helper()
	seedRawCacheEntry(t, cacheBase, root, cachedKey(diff, version), "{not valid json")
}

// seedRawCacheEntry writes doc as the entry under key for root, as an older mint or a
// killed write might have left it.
func seedRawCacheEntry(t *testing.T, cacheBase, root, key, doc string) {
	t.Helper()
	entryPath := notescache.NewStore(cacheBase, func() time.Time { return cacheWriteClock }).EntryPath(root, key)
	if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
		t.Fatalf("creating cache dir: %v", err)
	}
	if err := os.WriteFile(entryPath, []byte(doc), 0o644); err != nil {
		t.Fatalf("writing raw cache entry: %v", err)
	}
}

// kindlessEntry is an entry as mint wrote one before it recorded kinds: body and its
// write time alone.
func kindlessEntry(t *testing.T, body string) string {
	t.Helper()
	doc, err := json.Marshal(map[string]any{"body": body, "written_at": cacheWriteClock})
	if err != nil {
		t.Fatalf("encoding the old entry: %v", err)
	}
	return string(doc)
}

// TestRelease_RealRun_CorruptCacheEntry_RegeneratesAndDoesNotAbort proves the
// read-error degrade (refinement to 4-8): a CORRUPT cache entry under the run's key
// must NOT abort the release. Like the warn-only WRITE side, a read failure degrades to
// regeneration — the run warns with a DISTINCT message, regenerates via the AI, ships
// the FRESH body, and reaches RunFinished. A corrupt preview is never shipped.
func TestRelease_RealRun_CorruptCacheEntry_RegeneratesAndDoesNotAbort(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	// The entry under the EXACT run key is corrupt (undecodable), as a killed dry-run
	// write might leave it.
	seedCorruptCacheEntry(t, cacheBase, root, priorTagDiff, "1.2.4")

	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	seedNormalAINotes(f) // a corrupt read regenerates: the full AI path runs
	seedClaudeAfterCheck(f, ScriptedOut(aiBody))
	seedRecordTagPush(f, root)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	// (a) the release does NOT abort — it returns nil and reaches RunFinished.
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release aborted on a corrupt cache entry: %v; a read error must degrade to regeneration", err)
	}
	if got := countKind(rec, presentertest.KindRunFinished); got != 1 {
		t.Errorf("RunFinished count = %d, want 1; a corrupt read must not abort the run", got)
	}

	// (b) the AI WAS invoked — the corrupt read regenerated.
	if !claudeInvoked(f) {
		t.Errorf("the AI was not invoked on a corrupt cache entry; a read error must regenerate")
	}

	// (c) the FRESH body shipped — the corrupt/stale entry was never reused.
	if got := tagAnnotationBody(t, f, nextTag); got != aiBody {
		t.Errorf("tag annotation body = %q, want the freshly generated body %q (corrupt entry not reused)", got, aiBody)
	}

	// (d) a corrupt entry regenerates SILENTLY — like any other miss, no warn.
	if got := countKind(rec, presentertest.KindWarn); got != 0 {
		t.Errorf("a corrupt cache entry emitted %d warn(s); it must regenerate silently like any miss", got)
	}
}

// TestRelease_RealRun_EntryOlderThanAnHour_IsStillReused proves an entry never
// expires: the key already says whether anything that shapes the notes changed, so the
// AI's notes for this exact diff are reused however long after the dry run.
func TestRelease_RealRun_EntryOlderThanAnHour_IsStillReused(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	seedCacheEntry(t, cacheBase, root, priorTagDiff, "1.2.4", cachedReuseBody)

	f := runner.NewFakeRunner()
	seedRealRunReuseGit(f, root, priorTagDiff)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	later := func() time.Time { return cacheWriteClock.Add(time.Hour + time.Minute) }
	deps := newDepsWithRealRunCache(rec, f, cacheBase, later)
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if !reuseConfirmPrompted(rec) {
		t.Errorf("no cached-notes question for an entry over an hour old; an entry never expires")
	}
	if notesCallMade(f) {
		t.Errorf("the AI was invoked for an entry over an hour old; it must be reused")
	}
	if got := tagAnnotationBody(t, f, nextTag); got != cachedReuseBody {
		t.Errorf("tag annotation body = %q, want the reused cached body %q", got, cachedReuseBody)
	}
}

// TestRelease_RealRun_EntryWithNoKind_ReadsAsTheAIsAndIsReused proves an entry written
// before kinds were recorded, when only the AI's notes were cached, is offered as the
// AI's.
func TestRelease_RealRun_EntryWithNoKind_ReadsAsTheAIsAndIsReused(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	seedRawCacheEntry(t, cacheBase, root, cachedKey(priorTagDiff, "1.2.4"), kindlessEntry(t, cachedReuseBody))

	f := runner.NewFakeRunner()
	seedRealRunReuseGit(f, root, priorTagDiff)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock }), priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if !reuseConfirmPrompted(rec) || notesCallMade(f) {
		t.Errorf("an entry with no kind was not reused as the AI's (asked %v, AI called %v)", reuseConfirmPrompted(rec), notesCallMade(f))
	}
	if got := tagAnnotationBody(t, f, nextTag); got != cachedReuseBody {
		t.Errorf("tag annotation body = %q, want the old entry's body %q", got, cachedReuseBody)
	}
}

// TestRelease_RealRun_AfterANoAIDryRun_WritesTheAIsNotesAfresh proves a plain release
// after a --dry-run --no-ai never ships the commit subjects that preview showed as if
// they were the AI's notes: the cached-notes question isn't asked, the AI writes the
// notes, and they replace the entry.
func TestRelease_RealRun_AfterANoAIDryRun_WritesTheAIsNotesAfresh(t *testing.T) {
	t.Parallel()

	repo := newPreviewRepo(t, "")
	noAI := engine.ReleaseOptions{Bump: version.BumpPatch, Now: fixedClock, NoAI: true}
	shown := repo.preview(t, noAI, &previewAI{body: "never"}, func(f *runner.FakeRunner) {
		seedPriorTagReadGates(f, repo.root, "main")
		f.SeedSequence("git", ScriptedOut(priorTagDiff), ScriptedOut(commitSubjects)) // diff, log --format=%s
	})
	if shown != commitSubjects {
		t.Fatalf("the --no-ai dry run showed %q, want the commit subjects %q", shown, commitSubjects)
	}

	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, repo.root, "main")
	seedNormalAINotes(f)
	seedRecordTagPush(f, repo.root)
	rec := &presentertest.RecordingPresenter{}
	tr := &previewAI{body: aiBody}

	if err := engine.Release(t.Context(), repo.deps(rec, f, tr, realRunClock), priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if reuseConfirmPrompted(rec) {
		t.Errorf("the cached-notes question was asked over a --no-ai preview's commit subjects")
	}
	if got := tagAnnotationBody(t, f, nextTag); got != aiBody {
		t.Errorf("tag annotation body = %q, want the AI's notes %q", got, aiBody)
	}
	if entry := readCacheEntry(t, repo.cacheBase, repo.root, cachedKey(priorTagDiff, "1.2.4")); entry.Body != aiBody || entry.Kind != notes.KindNormalAI {
		t.Errorf("cache entry = (%q, %v), want the AI's notes in place of the subjects", entry.Body, entry.Kind)
	}
}

// TestRelease_RealRun_ReuseIsAutomatic_NoFlag proves reuse activates with NO flag:
// the plain default-bump options (no special flag) reuse the cached preview.
func TestRelease_RealRun_ReuseIsAutomatic_NoFlag(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	seedCacheEntry(t, cacheBase, root, priorTagDiff, "1.2.4", cachedReuseBody)

	f := runner.NewFakeRunner()
	seedRealRunReuseGit(f, root, priorTagDiff)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	// priorTagNormalAIOptions carries NO reuse flag — only the bump + clock.
	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if notesCallMade(f) {
		t.Errorf("the AI was invoked; reuse must activate automatically with no flag")
	}
	if got := tagAnnotationBody(t, f, nextTag); got != cachedReuseBody {
		t.Errorf("tag annotation body = %q, want the reused cached body %q", got, cachedReuseBody)
	}
}

// TestRelease_RealRun_ExcludedHookArtifact_StillReuses proves the hook-interaction
// correctness that FALLS OUT of the post-diff_exclude key: a pre_tag hook that changes
// ONLY an excluded artifact does NOT change the post-exclusion diff, so the dry-run
// (hook-skipped) preview and the real (post-hook) run share the SAME key → reuse holds.
// The cache is keyed by the post-exclusion diff, so the hook running (and committing an
// artifact) leaves the key unchanged and the cached note is reused.
func TestRelease_RealRun_ExcludedHookArtifact_StillReuses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// A pre_tag hook is configured AND an excluded glob covers its artifact, so the
	// hook's output never enters the post-exclusion diff.
	writeConfig(t, root, "diff_exclude = [\"dist/**\"]\n[release.hooks]\npre_tag = \"build.sh\"\n")
	cacheBase := t.TempDir()
	// The post-exclusion diff the dry run previewed and the real run computes are the
	// SAME (the hook touched only excluded dist/**), so the cache key matches.
	excludedDiff := priorTagDiff
	seedCacheEntry(t, cacheBase, root, excludedDiff, "1.2.4", cachedReuseBody)

	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	// The pre_tag hook runs (real run) and dirties an excluded path; mint commits it.
	f.Seed("sh", runner.Result{}, nil)                        // pre_tag hook
	f.SeedSequence("git", ScriptedOut(" M dist/bundle.js\n")) // status --porcelain (dirty)
	f.SeedSequence("git", ScriptedOut(""), ScriptedOut(""))   // add -A + commit (artifact)
	f.SeedSequence("git", ScriptedOut(excludedDiff))          // AssembleDiff (post-exclusion, unchanged)
	seedClaudeAfterCheck(f)
	seedRecordTagPush(f, root)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if notesCallMade(f) {
		t.Errorf("the AI was invoked despite an excluded-only hook artifact; the post-exclusion key should match and reuse")
	}
	if got := tagAnnotationBody(t, f, nextTag); got != cachedReuseBody {
		t.Errorf("tag annotation body = %q, want the reused cached body %q", got, cachedReuseBody)
	}
}

// TestRelease_RealRun_NonExcludedHookChange_Misses proves the inverse hook
// correctness: a pre_tag hook that changes a NON-excluded (real source) path makes the
// real post-hook diff DIFFER from the dry-run (hook-skipped) preview, so the key
// correctly MISSES and the real run regenerates. The dry-run cached note (under the
// pre-hook diff) is never reused.
func TestRelease_RealRun_NonExcludedHookChange_Misses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, "[release.hooks]\npre_tag = \"build.sh\"\n")
	cacheBase := t.TempDir()
	// The dry run previewed (and cached) under the PRE-hook diff.
	preHookDiff := priorTagDiff
	seedCacheEntry(t, cacheBase, root, preHookDiff, "1.2.4", cachedReuseBody)

	// The real run's hook changed a non-excluded source path, so the post-hook diff
	// differs — the run's key is computed over THIS diff and misses the cached entry.
	const postHookDiff = "diff --git a/src/gen.go b/src/gen.go\n@@ -0,0 +1 @@\n+package gen\n"

	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	f.Seed("sh", runner.Result{}, nil)                      // pre_tag hook
	f.SeedSequence("git", ScriptedOut(" M src/gen.go\n"))   // status --porcelain (dirty)
	f.SeedSequence("git", ScriptedOut(""), ScriptedOut("")) // add -A + commit (artifact)
	f.SeedSequence("git",
		ScriptedOut(postHookDiff),         // AssembleDiff (post-hook, CHANGED)
		ScriptedOut("A\tsrc/gen.go\n"),    // diff --name-status (change map, on the miss)
		ScriptedOut("5\t0\tsrc/gen.go\n"), // diff --numstat (change map, on the miss)
	)
	f.Seed("claude", runner.Result{Stdout: aiBody}, nil)
	seedRecordTagPush(f, root)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if !claudeInvoked(f) {
		t.Errorf("the AI was not invoked despite a non-excluded hook change; the key should miss and regenerate")
	}
	if got := tagAnnotationBody(t, f, nextTag); got != aiBody {
		t.Errorf("tag annotation body = %q, want the regenerated body %q (cached note not reused on a miss)", got, aiBody)
	}
}

// TestRelease_RealRun_ReusedNote_ShownAtGate proves gate orthogonality: an INTERACTIVE
// real run (no -y, modelled by scripting an explicit accept) still SHOWS the reused
// note at the notes-review gate — the cached body flows through ShowNotes + Prompt
// exactly as a freshly generated one would.
func TestRelease_RealRun_ReusedNote_ShownAtGate(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	seedCacheEntry(t, cacheBase, root, priorTagDiff, "1.2.4", cachedReuseBody)

	f := runner.NewFakeRunner()
	seedRealRunReuseGit(f, root, priorTagDiff)
	f.Seed("gh", runner.Result{}, nil)
	// An interactive run accepting at all three gates: version, reuse-confirm (use the
	// cached preview), then the notes review gate over the reused note.
	rec := &presentertest.RecordingPresenter{NextChoices: []presenter.Choice{presenter.ChoiceYes, presenter.ChoiceYes, presenter.ChoiceYes}}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	// Both gates fired (Prompt recorded): the version gate, then the notes review gate
	// over the REUSED note.
	if got := countKind(rec, presentertest.KindPrompt); got != 3 {
		t.Errorf("Prompt count = %d, want exactly 3 (version, reuse-confirm, notes review over a reused note)", got)
	}
	// The note shown at the gate is the REUSED cached body.
	if got := lastNotesBody(t, rec); got != cachedReuseBody {
		t.Errorf("ShowNotes body = %q, want the reused cached body %q", got, cachedReuseBody)
	}
	// It is the four-choice KindNormalAI gate — reuse preserves the AI Kind.
	gate := promptGate(t, rec)
	if !gate.Has(presenter.ChoiceRegen) {
		t.Errorf("the reused-note gate omitted r; a reused AI note keeps KindNormalAI's four-choice gate")
	}
}

// TestRelease_RealRun_ReuseUnderYes_SkipsGate proves -y still skips the gate on the
// REAL run with a reused note: with no scripted choices (the recorder returns the gate
// Default, modelling -y), the gate auto-accepts and the run proceeds to the sinks with
// the reused body. The gate stays orthogonal to reuse.
func TestRelease_RealRun_ReuseUnderYes_SkipsGate(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	seedCacheEntry(t, cacheBase, root, priorTagDiff, "1.2.4", cachedReuseBody)

	f := runner.NewFakeRunner()
	seedRealRunReuseGit(f, root, priorTagDiff)
	f.Seed("gh", runner.Result{}, nil)
	// No NextChoices: the recorder returns the gate Default (yes), modelling -y.
	rec := &presentertest.RecordingPresenter{}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if got := countKind(rec, presentertest.KindPrompt); got != 3 {
		t.Errorf("Prompt count = %d, want exactly 3 under -y (version + reuse-confirm + notes; the engine always calls Prompt; the presenter auto-accepts)", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != cachedReuseBody {
		t.Errorf("tag annotation body = %q, want the reused cached body %q under -y (reuse defaults to use-cached)", got, cachedReuseBody)
	}
}

// TestRelease_DryRun_KeyMatch_ReusesSilently proves a --dry-run with a cache hit reuses
// the cached body WITHOUT prompting and WITHOUT calling the AI: a dry run asks for
// nothing, so unlike the real run (which offers use/regenerate) it reuses silently. The
// degenerate diff is the only notes git call on the reuse path; `claude` is left
// unseeded so any AI call would fail the run, and no mutation runs.
func TestRelease_DryRun_KeyMatch_ReusesSilently(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	seedCacheEntry(t, cacheBase, root, priorTagDiff, "1.2.4", cachedReuseBody)

	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	f.SeedSequence("git", ScriptedOut(priorTagDiff)) // degenerate-check diff — the only notes git call on reuse
	// `claude` answers only the exclusion check: any notes call would error, proving
	// reuse skipped it.
	seedClaudeAfterCheck(f)
	rec := &presentertest.RecordingPresenter{}

	opts := priorTagNormalAIOptions()
	opts.DryRun = true
	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, opts); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	if notesCallMade(f) {
		t.Errorf("the AI was invoked on a dry-run key match; reuse must skip it")
	}
	if got := countKind(rec, presentertest.KindPrompt); got != 0 {
		t.Errorf("dry-run Prompt count = %d, want 0 (a dry run reuses silently, asking nothing)", got)
	}
	if got := lastNotesBody(t, rec); got != cachedReuseBody {
		t.Errorf("dry-run preview = %q, want the reused cached body %q", got, cachedReuseBody)
	}
	assertNoMutation(t, f)
}

// TestRelease_DryRun_PreviewsWithoutPrompting proves a --dry-run takes no action and so
// asks for NOTHING: it shows the version line, the plan, and the notes, writes the
// preview to the cache (the dry-run→real-run handoff), and stops at the write boundary
// WITHOUT firing a single gate — no version gate, no notes-review gate, no mutation.
func TestRelease_DryRun_PreviewsWithoutPrompting(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir()
	rec, f := runDryRunNormalAI(t, root, cacheBase, priorTagDiff, aiBody, dryRunOptions())

	if got := countKind(rec, presentertest.KindPrompt); got != 0 {
		t.Errorf("dry-run Prompt count = %d, want 0 (a dry run asks for nothing)", got)
	}
	if got := countKind(rec, presentertest.KindShowNotes); got != 1 {
		t.Errorf("dry-run ShowNotes count = %d, want 1 (the preview is shown)", got)
	}
	// It stopped before any mutation, and wrote the preview to the cache (the handoff).
	assertNoMutation(t, f)
	readCacheEntry(t, cacheBase, root, cachedKey(priorTagDiff, "1.2.4"))
}

// TestRelease_RealRun_NoPreviewEver_NoMissNotice proves the EVERYDAY plain release —
// cache wired but EMPTY, because no dry-run ever ran — emits NO miss notice: there is
// no preview to have diverged from, so "diff changed since dry-run preview" would
// mislead (observed live on a release that never had a -d). The notice is reserved
// for a store that actually HOLDS a preview that no longer matches (the KeyMiss test
// above). The run itself proceeds identically: the AI generates and the fresh body
// ships.
func TestRelease_RealRun_NoPreviewEver_NoMissNotice(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheBase := t.TempDir() // wired but EMPTY: no dry-run preview was ever written

	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	seedNormalAINotes(f)
	seedClaudeAfterCheck(f, ScriptedOut(aiBody))
	seedRecordTagPush(f, root)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	deps := newDepsWithRealRunCache(rec, f, cacheBase, func() time.Time { return realRunClock })
	if err := engine.Release(t.Context(), deps, priorTagNormalAIOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	if !claudeInvoked(f) {
		t.Errorf("the AI was not invoked; with no preview the run must generate normally")
	}
	if got := countKind(rec, presentertest.KindWarn); got != 0 {
		t.Errorf("an empty cache emitted %d warn(s); a first-time generate must be silent", got)
	}
	if got := tagAnnotationBody(t, f, nextTag); got != aiBody {
		t.Errorf("tag annotation body = %q, want the generated body %q", got, aiBody)
	}
}

package engine_test

// This file holds the Phase 4 DRY-RUN CORE tests (task 4-7a): under --dry-run the
// spine runs the read-only stages NORMALLY (preflight gates, version determination,
// notes generation/preview) and then SKIPS every mutation — no bookkeeping commit,
// no annotated tag, no atomic push, no provider release — while printing the full
// plan (the would-do commits + their subjects, the tag, and the publish target).
//
// The mutation-free guarantee is enforced by SEEDING NO mutation outcomes on the
// FakeRunner: the read path and the read-only provider detection are scripted, but
// the commit/tag/push git calls and every gh call are deliberately LEFT UNSEEDED,
// so any attempt to issue one fails the run (FakeRunner errors on an unseeded
// command). A clean nil return therefore proves no mutation was ever reached.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

// seedDryRunFirstRelease scripts a FakeRunner's git timeline for a no-tags
// first-release dry run: the read-only gates, the real path's but for the provider
// read and gh's sign-in, as a dry run publishes nothing. CRUCIALLY it seeds NO
// mutation tail (no add/commit, no tag, no push) — those calls are left unseeded so
// any attempt fails the run.
//
// skipCleanTree omits the `status --porcelain` (clean-tree) probe from the timeline —
// the single gate the DryRun && AutoStash combo bypasses (a dirty tree previews
// mutation-free without the gate ever running). Every other caller passes false so the
// probe is seeded in its normal slot, keeping ONE definition of the read-gate order.
func seedDryRunFirstRelease(f *runner.FakeRunner, root, releaseBranch, tag string, skipCleanTree bool) {
	seedNoReleasables(f, root)
	seq := []runner.ScriptedCall{
		ScriptedOut(root),                      // rev-parse --show-toplevel
		ScriptedOut("origin/" + releaseBranch), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),                        // tag --list (no tags)
		ScriptedHead(),                         // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),                        // fetch --tags
	}
	if !skipCleanTree {
		seq = append(seq, ScriptedOut("")) // status --porcelain (clean)
	}
	seq = append(seq,
		ScriptedOut(releaseBranch), // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/{tag} (absent)
		ScriptedOut("0\t1"),        // rev-list left-right count (ahead only)
		ScriptedOut(""),            // ls-remote --tags (tag free remote)
		ScriptedOut(startingSHA),   // rev-parse HEAD (capture the clean start)
	)
	f.SeedSequence("git", seq...)
}

// dryRunOptions is the default-bump, fixed-clock options with DryRun active — the
// real --dry-run run this task wires (read-only run, all mutations skipped).
func dryRunOptions() engine.ReleaseOptions {
	return engine.ReleaseOptions{Bump: version.BumpPatch, Now: fixedClock, DryRun: true}
}

// TestRelease_DryRun_NoMutation_FirstRelease proves the load-bearing guarantee: a
// --dry-run first release makes NO commit, NO tag, NO push, and NO provider release.
// Every mutating command is left UNSEEDED on the FakeRunner, so the clean nil return
// proves no mutation was ever issued (an attempt would have errored). The run still
// finishes successfully.
func TestRelease_DryRun_NoMutation_FirstRelease(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedDryRunFirstRelease(f, root, "main", "v0.0.1", false)
	// No mutation seeds: the bookkeeping add/commit, the tag, the push, and every gh
	// call are deliberately unseeded so any attempt fails the run.
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions()); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	assertNoMutation(t, f)
	// No bookkeeping commit (no `git -C root commit` and no staging add).
	if invokedWith(f, "git", pathsCommit(root, "🌿 Release v0.0.1")...) {
		t.Errorf("dry-run made the bookkeeping commit")
	}
	if invokedWith(f, "git", "-C", root, "add", "CHANGELOG.md") {
		t.Errorf("dry-run staged the changelog")
	}
	// Not a single gh command may have run (no auth gate, no release create), nor
	// the provider's detection.
	for _, inv := range f.Invocations() {
		if inv.Name == "gh" {
			t.Errorf("dry-run issued a gh command: %q", commandLine(inv))
		}
	}
	assertNoProviderRead(t, f)
	// The run still finishes successfully.
	fin, _ := rec.At(len(rec.Events) - 1)
	if fin.Kind != presentertest.KindRunFinished {
		t.Errorf("dry-run did not finish; last event = %v", fin.Kind)
	}
}

// TestRelease_DryRun_RunsReadOnlyPreflightAndComputesVersion proves the read-only
// stages run NORMALLY under --dry-run: the preflight gate chain reads happen (fetch,
// clean-tree, branch, tag-free, remote-sync) and the version is computed (the plan
// and notes carry the resolved v0.0.1).
func TestRelease_DryRun_RunsReadOnlyPreflightAndComputesVersion(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedDryRunFirstRelease(f, root, "main", "v0.0.1", false)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions()); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	// The read-only preflight gate reads must have happened.
	for _, want := range [][]string{
		{"fetch", "--tags"},
		{"status", "--porcelain"},
		{"rev-parse", "--abbrev-ref", "HEAD"},
		{"rev-parse", "-q", "--verify", "refs/tags/v0.0.1"},
		{"rev-list", "--left-right", "--count", "@{u}...HEAD"},
		{"ls-remote", "--tags", "origin", "refs/tags/v0.0.1"},
	} {
		if !invokedWith(f, "git", want...) {
			t.Errorf("dry-run did not run read-only preflight probe: git %v", want)
		}
	}
	// The version is computed: RunStarted carries the resolved bare version. It now
	// follows the read-only gate completions and the blocking notes stage, so locate it
	// by kind rather than a fixed index.
	start, _ := rec.At(indexOfKind(rec, presentertest.KindRunStarted))
	if start.RunStarted.Version != "0.0.1" {
		t.Errorf("RunStarted.Version = %q, want computed %q", start.RunStarted.Version, "0.0.1")
	}
}

// TestRelease_DryRun_PrintsFullPlan proves --dry-run prints the FULL plan via the
// Presenter: the commit it would make (with its real subject), the tag it would
// create, and the publish target. The dry-run plan is the LAST ShowPlan recorded
// (the gate-preview plan fires first; the would-do plan is layered on top).
func TestRelease_DryRun_PrintsFullPlan(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedDryRunFirstRelease(f, root, "main", "v0.0.1", false)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions()); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	plan := lastPlan(t, rec)
	wantSteps := map[string]string{
		"commit":  "bookkeeping",
		"tag":     "v0.0.1",
		"publish": "v0.0.1",
	}
	for _, step := range plan.Steps {
		want, ok := wantSteps[step.Verb]
		if !ok {
			continue
		}
		if step.Target != want {
			t.Errorf("plan step %q target = %q, want %q", step.Verb, step.Target, want)
		}
		delete(wantSteps, step.Verb)
	}
	for verb := range wantSteps {
		t.Errorf("dry-run plan missing step %q", verb)
	}
}

// TestRelease_DryRun_PlansTheCommitOnlyWhereOneCanBeMade proves the plan lists the
// bookkeeping commit only where the record can write a file: the changelog on, or a
// version file set. With neither, no commit is ever made, so the plan opens with the tag.
func TestRelease_DryRun_PlansTheCommitOnlyWhereOneCanBeMade(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		config string
		want   []string
	}{
		{name: "the default", config: "", want: []string{"commit bookkeeping", "tag v0.0.1", "publish v0.0.1"}},
		{name: "changelog off", config: "[release]\nchangelog = false\n", want: []string{"tag v0.0.1", "publish v0.0.1"}},
		{
			name:   "changelog off with a version file",
			config: "[release]\nchangelog = false\nversion_file = \"VERSION\"\n",
			want:   []string{"commit bookkeeping", "tag v0.0.1", "publish v0.0.1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if tt.config != "" {
				writeConfig(t, root, tt.config)
			}
			f := runner.NewFakeRunner()
			seedDryRunFirstRelease(f, root, "main", "v0.0.1", false)
			rec := &presentertest.RecordingPresenter{}

			if err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions()); err != nil {
				t.Fatalf("dry-run Release returned unexpected error: %v", err)
			}

			var got []string
			for _, step := range lastPlan(t, rec).Steps {
				got = append(got, step.Verb+" "+step.Target)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("plan steps = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRelease_DryRun_GeneratesNotesPreview proves the AI notes preview is generated
// under --dry-run: a prior-tag NORMAL-AI run assembles the diff, runs the AI, and
// the resulting body is PREVIEWED via ShowNotes — even though no mutation lands.
func TestRelease_DryRun_GeneratesNotesPreview(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	seedPriorTagReadGates(f, root, "main")
	seedNormalAINotes(f)
	f.Seed("claude", runner.Result{Stdout: aiBody}, nil)
	rec := &presentertest.RecordingPresenter{}

	opts := dryRunOptions()
	if err := engine.Release(t.Context(), newDeps(rec, f), opts); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	// The AI transport ran (the diff was assembled and handed to the AI).
	if !invokedWith(f, "claude", leanClaudeArgs...) {
		t.Errorf("dry-run did not run the AI notes path; got %v", commandLines(f.Invocations()))
	}
	// The generated body was previewed.
	if got := lastNotesBody(t, rec); got != aiBody {
		t.Errorf("dry-run notes preview body = %q, want AI body %q", got, aiBody)
	}
	// No mutation reached the wrapper.
	assertNoMutation(t, f)
}

// TestRelease_DryRun_PublishDisabled_NoPublishStep proves that under --dry-run with
// publish=false the plan carries NO publish step (publishing is disabled), and no gh
// command runs — consistent with the real publish=false run.
func TestRelease_DryRun_PublishDisabled_NoPublishStep(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, "[release]\npublish = false\n")

	f := runner.NewFakeRunner()
	// publish=false skips provider detection entirely, so no `remote get-url origin`:
	// seeded all the same, so it is assertNoProviderRead that catches one.
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(""),            // status --porcelain
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1
		ScriptedOut("0\t1"),        // rev-list left-right count
		ScriptedOut(""),            // ls-remote --tags
		ScriptedOut(startingSHA),   // rev-parse HEAD
	)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions()); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	plan := lastPlan(t, rec)
	for _, step := range plan.Steps {
		if step.Verb == "publish" {
			t.Errorf("dry-run plan includes a publish step despite publish=false: %+v", step)
		}
	}
	for _, inv := range f.Invocations() {
		if inv.Name == "gh" {
			t.Errorf("dry-run with publish=false issued a gh command: %q", commandLine(inv))
		}
	}
	assertNoProviderRead(t, f)
	assertNoMutation(t, f)
}

// TestRelease_DryRun_SkipsHooksAndReports re-confirms the 3-11 behaviour STILL HOLDS
// under the full dry-run: all three configured hooks are skipped (no `sh` runs) and
// each skip is reported, AND no mutation lands (the would-do mutations never reach
// the wrapper).
func TestRelease_DryRun_SkipsHooksAndReports(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, "[release.hooks]\npreflight = \"check.sh\"\npre_tag = \"build.sh\"\npost_release = \"notify.sh\"\n")

	f := runner.NewFakeRunner()
	seedDryRunFirstRelease(f, root, "main", "v0.0.1", false)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions()); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	if shInvoked(f) {
		t.Errorf("a hook ran under the full dry-run; no `sh -c …` must reach the runner: %v", commandLines(f.Invocations()))
	}
	warnWithMessage(t, rec, "skipping preflight hook")
	warnWithMessage(t, rec, "skipping pre_tag hook")
	warnWithMessage(t, rec, "skipping post_release hook")
	assertNoMutation(t, f)
}

// TestRelease_DryRun_RepoFilesUnchanged proves the byte-for-byte guarantee on the
// WORKING TREE (not just the git commands): under --dry-run the version-file
// projection and the changelog write are BOTH skipped, so the pre-existing version
// file keeps its exact bytes and NO CHANGELOG.md is created. (assertNoMutation covers
// the git/gh side; this covers the filesystem side.)
func TestRelease_DryRun_RepoFilesUnchanged(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, "[release]\nversion_file = \"release.txt\"\n")
	const beforeVersion = "0.0.0\n"
	seedFile(t, root, "release.txt", beforeVersion)

	f := runner.NewFakeRunner()
	seedDryRunFirstRelease(f, root, "main", "v0.0.1", false)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions()); err != nil {
		t.Fatalf("dry-run Release returned unexpected error: %v", err)
	}

	// The version file is byte-for-byte unchanged (no projection ran).
	if got := readFile(t, root, "release.txt"); got != beforeVersion {
		t.Errorf("version file changed under dry-run: got %q, want %q", got, beforeVersion)
	}
	// No changelog was written.
	if _, err := os.Stat(filepath.Join(root, "CHANGELOG.md")); !os.IsNotExist(err) {
		t.Errorf("dry-run wrote CHANGELOG.md; the working tree must be unchanged (stat err = %v)", err)
	}
	assertNoMutation(t, f)
}

// TestRelease_DryRun_NonAutostash_DirtyTreeStillAborts proves the clean-tree gate
// bypass is conditioned on DryRun && AutoStash, NEVER DryRun alone: a dirty-tree dry
// run WITHOUT --autostash still aborts at the clean-tree gate (the abort correctly tells
// the user the tree is dirty). The gate runs (the porcelain probe is issued and reads
// dirty), surfaces a StageFailed, and the run aborts non-zero with no mutation.
func TestRelease_DryRun_NonAutostash_DirtyTreeStillAborts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	f := runner.NewFakeRunner()
	// Resolve + fetch succeed; the clean-tree gate runs (not bypassed without --autostash)
	// and fails on the dirty porcelain.
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(" M file.go"),  // status --porcelain (DIRTY — gate fails)
	)
	rec := &presentertest.RecordingPresenter{}

	err := engine.Release(t.Context(), newDeps(rec, f), dryRunOptions())
	if err == nil {
		t.Fatalf("non-autostash dirty dry run returned nil error, want a clean-tree abort")
	}
	var abort *engine.AbortError
	if !errors.As(err, &abort) {
		t.Fatalf("err is not an *engine.AbortError: %v", err)
	}
	if !recorded(rec, presentertest.KindStageFailed) {
		t.Errorf("non-autostash dirty dry run did not surface a StageFailed")
	}
	// The clean-tree probe WAS issued — the gate is not bypassed for DryRun alone.
	if !invokedWith(f, "git", "status", "--porcelain") {
		t.Errorf("non-autostash dry run did not run the clean-tree probe; the gate must still run")
	}
	assertNoMutation(t, f)
}

// lastPlan returns the LAST recorded ShowPlan payload — the dry-run would-do plan,
// which is layered after the gate-preview plan — failing the test if none was
// recorded.
func lastPlan(t *testing.T, rec *presentertest.RecordingPresenter) presenter.Plan {
	t.Helper()
	var plan presenter.Plan
	found := false
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindShowPlan {
			plan = ev.ShowPlan
			found = true
		}
	}
	if !found {
		t.Fatalf("no ShowPlan event recorded; kinds = %v", rec.Kinds())
	}
	return plan
}

// lastNotesBody returns the body of the LAST recorded ShowNotes payload, failing
// the test if none was recorded.
func lastNotesBody(t *testing.T, rec *presentertest.RecordingPresenter) string {
	t.Helper()
	body := ""
	found := false
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindShowNotes {
			body = ev.ShowNotes.Body
			found = true
		}
	}
	if !found {
		t.Fatalf("no ShowNotes event recorded; kinds = %v", rec.Kinds())
	}
	return body
}

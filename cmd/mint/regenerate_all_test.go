package main

import (
	"slices"
	"strings"
	"testing"

	"mint/internal/config"
	"mint/internal/engine"
	"mint/internal/gitrepo"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/publish"
	"mint/internal/runner"
	"mint/internal/version"
)

// TestResolveBatchAxes_NoFlags_PromptsSourceThenTarget proves a bare `--all` run (no
// source flag, no --target, no -y) ASKS for the source THEN the target before the batch
// runs — the same interactive idiom the single-version path uses. It must NOT silently
// default to fresh+release.
func TestResolveBatchAxes_NoFlags_PromptsSourceThenTarget(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			switch g.Subject {
			case "source":
				return presenter.Choice("fresh"), nil
			case "target":
				return presenter.Choice("both"), nil
			default:
				return presenter.ChoiceYes, nil
			}
		},
	}

	req := regenerateRequest{Source: sourceFresh, SourceSet: false, Target: targetUnset, All: true}
	asked, given := regenerateRunAxes(req)
	source, target, err := engine.ResolveRegenerateAxes(rec, asked, given, true)
	if err != nil {
		t.Fatalf("ResolveRegenerateAxes returned unexpected error: %v", err)
	}
	if source != engine.RegenerateSourceFresh {
		t.Errorf("source = %v, want fresh", source)
	}
	if target != engine.RegenerateTargetBoth {
		t.Errorf("target = %v, want both", target)
	}
	if got, want := batchGateSubjects(rec), []string{"source", "target"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (a bare --all must ask source then target)", got, want)
	}
}

// TestResolveBatchAxes_ReuseAll_AsksTargetWhenUnset proves `--source tag --all` with no
// --target ASKS the target question (the axes are orthogonal — reuse no longer forces
// release), so a reuse batch can target the changelog. The reuse flag still skips the
// source question.
func TestResolveBatchAxes_ReuseAll_AsksTargetWhenUnset(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			if g.Subject == "target" {
				return presenter.Choice("changelog"), nil
			}
			return presenter.ChoiceYes, nil
		},
	}

	req := regenerateRequest{Source: sourceTag, SourceSet: true, Target: targetUnset, All: true}
	asked, given := regenerateRunAxes(req)
	source, target, err := engine.ResolveRegenerateAxes(rec, asked, given, true)
	if err != nil {
		t.Fatalf("ResolveRegenerateAxes returned unexpected error: %v", err)
	}
	if source != engine.RegenerateSourceTag {
		t.Errorf("source = %v, want tag", source)
	}
	if target != engine.RegenerateTargetChangelog {
		t.Errorf("target = %v, want changelog (reuse can target the changelog)", target)
	}
	if got, want := batchGateSubjects(rec), []string{"target"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (reuse skips source but still asks the target)", got, want)
	}
}

// TestResolveBatchAxes_SuppliedTarget_SkipsTargetPrompt proves a supplied --target (e.g.
// `--target both --all`, fresh source unset) skips the target prompt: only the source
// question fires.
func TestResolveBatchAxes_SuppliedTarget_SkipsTargetPrompt(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{
		PromptResult: func(g presenter.Gate) (presenter.Choice, error) {
			return presenter.Choice("fresh"), nil
		},
	}

	req := regenerateRequest{Source: sourceFresh, SourceSet: false, Target: targetBoth, All: true}
	asked, given := regenerateRunAxes(req)
	source, target, err := engine.ResolveRegenerateAxes(rec, asked, given, true)
	if err != nil {
		t.Fatalf("ResolveRegenerateAxes returned unexpected error: %v", err)
	}
	if source != engine.RegenerateSourceFresh {
		t.Errorf("source = %v, want fresh", source)
	}
	if target != engine.RegenerateTargetBoth {
		t.Errorf("target = %v, want both (supplied --target unchanged)", target)
	}
	if got, want := batchGateSubjects(rec), []string{"source"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (a supplied --target skips the target prompt)", got, want)
	}
}

// TestResolveBatchAxes_Yes_StillPromptsEveryAxis proves that under -y the resolver still
// calls Prompt at every applicable axis (the presenter models the skip+echo by returning
// the gate default), mirroring how the single-version path handles -y. The fresh -y +
// no --target combination is rejected earlier by validateRegenerateRequest, so here -y
// arrives with a supplied target; the source still prompts (auto-answered to fresh).
func TestResolveBatchAxes_Yes_StillPromptsEveryAxis(t *testing.T) {
	t.Parallel()

	// No PromptResult / NextChoices: each Prompt falls back to the gate default — exactly
	// how the recorder models the presenter-internal -y skip+echo.
	rec := &presentertest.RecordingPresenter{}

	req := regenerateRequest{Source: sourceFresh, SourceSet: false, Target: targetRelease, All: true, Yes: true}
	asked, given := regenerateRunAxes(req)
	source, target, err := engine.ResolveRegenerateAxes(rec, asked, given, true)
	if err != nil {
		t.Fatalf("ResolveRegenerateAxes returned unexpected error: %v", err)
	}
	if source != engine.RegenerateSourceFresh {
		t.Errorf("source = %v, want fresh (the source gate default)", source)
	}
	if target != engine.RegenerateTargetRelease {
		t.Errorf("target = %v, want release (supplied)", target)
	}
	if got, want := batchGateSubjects(rec), []string{"source"}; !slices.Equal(got, want) {
		t.Errorf("gate subjects = %v, want %v (-y still prompts the unset source axis)", got, want)
	}
}

// TestNewBatchBodyProducer_Reuse proves the batch body producer reads the tag
// annotation body verbatim for the reuse source — the per-version body the batch
// dispatches and collects — when no pre-read body is threaded (the single-version
// delegation), issuing exactly ONE read. The reuse read is git-only, so it is
// exercisable with the FakeRunner without an AI transport.
func TestNewBatchBodyProducer_Reuse(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	f.Seed("git", runner.Result{Stdout: "## reuse body\n"}, nil)

	produce := newBatchBodyProducer(f, config.Config{}, gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	body, err := produce(t.Context(), engine.RegenerateSourceTag, version.Resolution{Tag: "v1.0.0"}, "", engine.NotesSinks{})
	if err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}
	if body != "## reuse body\n" {
		t.Errorf("reuse body = %q, want the verbatim tag annotation body", body)
	}
	if got := len(f.Invocations()); got != 1 {
		t.Errorf("git invocations = %d, want exactly 1 annotation read", got)
	}
}

// TestNewBatchBodyProducer_Reuse_ConsumesPreReadBody proves the producer consumes the
// batch loop's pre-read annotation body for the reuse source WITHOUT reading the tag
// again — each tag is read once, by the loop's skip check.
func TestNewBatchBodyProducer_Reuse_ConsumesPreReadBody(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()

	produce := newBatchBodyProducer(f, config.Config{}, gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	body, err := produce(t.Context(), engine.RegenerateSourceTag, version.Resolution{Tag: "v1.0.0"}, "## pre-read body\n", engine.NotesSinks{})
	if err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}
	if body != "## pre-read body\n" {
		t.Errorf("reuse body = %q, want the threaded pre-read body verbatim", body)
	}
	if got := len(f.Invocations()); got != 0 {
		t.Errorf("git invocations = %d, want 0 (the pre-read body must not be re-read)", got)
	}
}

// TestNewBatchBodyProducer_Release proves the release source reads the EXISTING provider
// release body through the Publisher seam (gh release view), returning it verbatim — the
// provider-release sibling of the reuse read.
func TestNewBatchBodyProducer_Release(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	f.Seed("gh", runner.Result{Stdout: "## release body\n"}, nil)

	produce := newBatchBodyProducer(f, config.Config{}, gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	body, err := produce(t.Context(), engine.RegenerateSourceRelease, version.Resolution{Tag: "v1.0.0"}, "", engine.NotesSinks{})
	if err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}
	if body != "## release body\n" {
		t.Errorf("release body = %q, want the verbatim provider release body", body)
	}
	if got := len(f.Invocations()); got != 1 {
		t.Errorf("gh invocations = %d, want exactly 1 release read", got)
	}
}

// TestNewBatchBodyProducer_Release_ConsumesPreReadBody proves the producer consumes the
// batch loop's pre-read release body WITHOUT reading the release again — each release is
// read once, by the loop's skip check.
func TestNewBatchBodyProducer_Release_ConsumesPreReadBody(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()

	produce := newBatchBodyProducer(f, config.Config{}, gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	body, err := produce(t.Context(), engine.RegenerateSourceRelease, version.Resolution{Tag: "v1.0.0"}, "## pre-read release\n", engine.NotesSinks{})
	if err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}
	if body != "## pre-read release\n" {
		t.Errorf("release body = %q, want the threaded pre-read body verbatim", body)
	}
	if got := len(f.Invocations()); got != 0 {
		t.Errorf("gh invocations = %d, want 0 (the pre-read body must not be re-read)", got)
	}
}

// TestNewBatchBodyProducer_Fresh_OverCapVersionIsChunkedOverItsRange proves a fresh
// version under `--all` whose single-pass prompt is over max_prompt_bytes gets its
// notes from chunk calls and one merge over that version's own range, through the
// release-notes transport.
func TestNewBatchBodyProducer_Fresh_OverCapVersionIsChunkedOverItsRange(t *testing.T) {
	t.Parallel()

	var diff strings.Builder
	for _, path := range []string{"api/a.go", "core/b.go"} {
		diff.WriteString("diff --git a/" + path + " b/" + path + "\n@@ -1 +1,9 @@\n")
		diff.WriteString(strings.Repeat("+"+strings.Repeat("x", 63)+"\n", 156))
	}
	f := runner.NewFakeRunner()
	seedNoCommitMessages(f, "v1.0.0..v1.1.0")
	f.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: diff.String()}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "M\tapi/a.go\nM\tcore/b.go\n"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "156\t0\tapi/a.go\n156\t0\tcore/b.go\n"}},
	)
	const merged = "## merged notes for v1.1.0\n"
	f.SeedSequence("claude",
		runner.ScriptedCall{Result: runner.Result{Stdout: "- api notes"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "- core notes"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: merged}},
	)

	produce := newBatchBodyProducer(f, config.Config{MaxPromptBytes: twoPartCapBytes}, gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	body, err := produce(t.Context(), engine.RegenerateSourceFresh, version.Resolution{Tag: "v1.1.0", PreviousTag: "v1.0.0"}, "", engine.NotesSinks{})
	if err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}

	if body != merged {
		t.Errorf("fresh body = %q, want the merge output %q", body, merged)
	}
	var aiCalls int
	for _, inv := range f.Invocations() {
		if inv.Name == "claude" {
			aiCalls++
			if len(inv.Stdin) > twoPartCapBytes {
				t.Errorf("an AI call is %d bytes, over the %d-byte cap", len(inv.Stdin), twoPartCapBytes)
			}
		}
	}
	if aiCalls != 3 {
		t.Errorf("AI calls = %d, want two chunk calls and one merge", aiCalls)
	}
	if got := f.Invocations()[0].Args; !slices.Equal(got, []string{"diff", "--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--no-ext-diff", "v1.0.0..v1.1.0", "--", ".", ":(exclude)CHANGELOG.md", ":(exclude).mint.toml", ":(exclude)releas[e]"}) {
		t.Errorf("first git call = %v, want the version's own range diff", got)
	}
}

// TestNewBatchRegeneratorProducer_Reuse proves the batch regenerator producer returns
// NO regenerator for a reuse source: reuse runs the simple confirm (no review gate), so
// the `r` choice never applies.
func TestNewBatchRegeneratorProducer_Reuse(t *testing.T) {
	t.Parallel()

	produce := newBatchRegeneratorProducer(runner.NewFakeRunner(), config.Config{}, gitrepo.Releasable{Root: t.TempDir()})
	if got := produce(engine.RegenerateSourceTag, version.Resolution{Tag: "v1.0.0", PreviousTag: "v0.9.0"}, engine.RegenRun{}); got != nil {
		t.Errorf("reuse regenerator = %v, want nil (reuse has no review gate)", got)
	}
}

// TestNewBatchRegeneratorProducer_Release proves the batch regenerator producer returns
// NO regenerator for the release source: like reuse it runs the simple confirm, so the
// `r` choice never applies.
func TestNewBatchRegeneratorProducer_Release(t *testing.T) {
	t.Parallel()

	produce := newBatchRegeneratorProducer(runner.NewFakeRunner(), config.Config{}, gitrepo.Releasable{Root: t.TempDir()})
	if got := produce(engine.RegenerateSourceRelease, version.Resolution{Tag: "v1.0.0", PreviousTag: "v0.9.0"}, engine.RegenRun{}); got != nil {
		t.Errorf("release regenerator = %v, want nil (the release source has no review gate)", got)
	}
}

// TestNewBatchRegeneratorProducer_Fresh proves the batch regenerator producer returns a
// non-nil regenerator for a fresh source bound to that version's resolved range, so the
// per-version `r` choice re-runs the fresh AI path (never errRegeneratorUnavailable).
func TestNewBatchRegeneratorProducer_Fresh(t *testing.T) {
	t.Parallel()

	produce := newBatchRegeneratorProducer(runner.NewFakeRunner(), config.Config{MaxPromptBytes: config.DefaultMaxPromptBytes}, gitrepo.Releasable{Root: t.TempDir()})
	if got := produce(engine.RegenerateSourceFresh, version.Resolution{Tag: "v1.1.0", PreviousTag: "v1.0.0"}, engine.RegenRun{}); got == nil {
		t.Error("fresh regenerator = nil, want a non-nil per-version regenerator for the `r` choice")
	}
}

// batchGateSubjects returns the Subject of each recorded gate in order — the load-bearing
// way to assert the batch axis prompt sequence.
func batchGateSubjects(rec *presentertest.RecordingPresenter) []string {
	var subjects []string
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindPrompt {
			subjects = append(subjects, ev.Prompt.Subject)
		}
	}
	return subjects
}

// partsProgress counts the progress a chunked run reports.
type partsProgress struct {
	parts  []int
	merged int
}

func (p *partsProgress) PartsDone(_, parts, _ int) { p.parts = append(p.parts, parts) }
func (p *partsProgress) Halved(int, int)           {}
func (p *partsProgress) Merging(int)               { p.merged++ }
func (p *partsProgress) Merged(int)                {}
func (p *partsProgress) CallSucceeded(int)         {}

// seedOverCapFreshVersion scripts v1.1.0's two-file range diff, over twoPartCapBytes,
// with no commit messages, and its two chunk calls and merge.
func seedOverCapFreshVersion(f *runner.FakeRunner) {
	seedNoCommitMessages(f, "v1.0.0..v1.1.0")
	var diff strings.Builder
	for _, path := range []string{"api/a.go", "core/b.go"} {
		diff.WriteString("diff --git a/" + path + " b/" + path + "\n@@ -1 +1,9 @@\n")
		diff.WriteString(strings.Repeat("+"+strings.Repeat("x", 63)+"\n", 156))
	}
	f.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: diff.String()}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "M\tapi/a.go\nM\tcore/b.go\n"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "156\t0\tapi/a.go\n156\t0\tcore/b.go\n"}},
	)
	f.SeedSequence("claude",
		runner.ScriptedCall{Result: runner.Result{Stdout: "- api notes"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "- core notes"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "## merged\n"}},
	)
}

func assertTwoPartProgress(t *testing.T, progress *partsProgress) {
	t.Helper()
	if !slices.Equal(progress.parts, []int{2, 2, 2}) || progress.merged != 1 {
		t.Errorf("progress = %d reports over parts %v and %d merges, want the split and two parts of 2, then one merge", len(progress.parts), progress.parts, progress.merged)
	}
}

func TestNewBatchBodyProducer_Fresh_OverCapVersionReportsItsProgress(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	seedOverCapFreshVersion(f)
	progress := &partsProgress{}

	produce := newBatchBodyProducer(f, config.Config{MaxPromptBytes: twoPartCapBytes}, gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	if _, err := produce(t.Context(), engine.RegenerateSourceFresh, version.Resolution{Tag: "v1.1.0", PreviousTag: "v1.0.0"}, "", engine.NotesSinks{Progress: progress}); err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}

	assertTwoPartProgress(t, progress)
}

func TestNewRegenerateBodyProducer_Fresh_OverCapVersionReportsItsProgress(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	seedOverCapFreshVersion(f)
	progress := &partsProgress{}

	res := version.Resolution{Tag: "v1.1.0", PreviousTag: "v1.0.0"}
	produce := newRegenerateBodyProducer(f, config.Config{MaxPromptBytes: twoPartCapBytes}, gitrepo.Releasable{Root: t.TempDir()}, res, publish.NewGitHubPublisher(f))
	if _, err := produce(t.Context(), engine.RegenerateSourceFresh, engine.NotesSinks{Progress: progress}); err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}

	assertTwoPartProgress(t, progress)
}

// releaseDiffExcludeCfg sets a shared and a [release] diff_exclude list.
func releaseDiffExcludeCfg() config.Config {
	return config.Config{
		MaxPromptBytes: config.DefaultMaxPromptBytes,
		DiffExclude:    []string{"*.lock"},
		Release:        config.Release{DiffExclude: []string{"specs/"}},
	}
}

func seedFreshExportVersion(f *runner.FakeRunner) {
	seedNoCommitMessages(f, "v1.0.0..v1.1.0")
	f.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: "diff --git a/src/export.go b/src/export.go\n@@ -0,0 +1 @@\n+package src\n"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "A\tsrc/export.go\n"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "12\t0\tsrc/export.go\n"}},
	)
	f.Seed("claude", runner.Result{Stdout: "## notes\n"}, nil)
}

// assertFreshGitCallsExclude fails unless the version's notes diff, the commit
// messages' read and both Change Map git calls end with the shared and [release]
// exclusions.
func assertFreshGitCallsExclude(t *testing.T, f *runner.FakeRunner, diffRange string) {
	t.Helper()
	tail := []string{diffRange, "--", ".", ":(exclude)CHANGELOG.md", ":(exclude).mint.toml", ":(exclude)releas[e]", ":(exclude)*.lock", ":(exclude)specs/"}
	want := [][]string{
		append([]string{"diff", "--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--no-ext-diff"}, tail...),
		append([]string{"log", "--full-history", "--reverse", "-z", "--format=%H%n%P%n%B"}, tail...),
		append([]string{"diff", "--name-status"}, tail...),
		append([]string{"diff", "--numstat"}, tail...),
	}
	var got [][]string
	for _, inv := range f.Invocations() {
		if inv.Name == "git" {
			got = append(got, inv.Args)
		}
	}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("fresh git calls = %v, want %v", got, want)
	}
}

func TestNewBatchBodyProducer_Fresh_LeavesOutReleaseDiffExcludePaths(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	seedFreshExportVersion(f)

	produce := newBatchBodyProducer(f, releaseDiffExcludeCfg(), gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	if _, err := produce(t.Context(), engine.RegenerateSourceFresh, version.Resolution{Tag: "v1.1.0", PreviousTag: "v1.0.0"}, "", engine.NotesSinks{}); err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}

	assertFreshGitCallsExclude(t, f, "v1.0.0..v1.1.0")
}

func TestNewRegenerateBodyProducer_Fresh_LeavesOutReleaseDiffExcludePaths(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	seedFreshExportVersion(f)

	res := version.Resolution{Tag: "v1.1.0", PreviousTag: "v1.0.0"}
	produce := newRegenerateBodyProducer(f, releaseDiffExcludeCfg(), gitrepo.Releasable{Root: t.TempDir()}, res, publish.NewGitHubPublisher(f))
	if _, err := produce(t.Context(), engine.RegenerateSourceFresh, engine.NotesSinks{}); err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}

	assertFreshGitCallsExclude(t, f, "v1.0.0..v1.1.0")
}

func TestNewBatchBodyProducer_Fresh_LeavesOutMintConfig(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	seedFreshExportVersion(f)

	cfg := config.Config{MaxPromptBytes: config.DefaultMaxPromptBytes}
	produce := newBatchBodyProducer(f, cfg, gitrepo.Releasable{Root: t.TempDir()}, publish.NewGitHubPublisher(f))
	if _, err := produce(t.Context(), engine.RegenerateSourceFresh, version.Resolution{Tag: "v1.1.0", PreviousTag: "v1.0.0"}, "", engine.NotesSinks{}); err != nil {
		t.Fatalf("produce returned unexpected error: %v", err)
	}

	tail := []string{"v1.0.0..v1.1.0", "--", ".", ":(exclude)CHANGELOG.md", ":(exclude).mint.toml", ":(exclude)releas[e]"}
	want := [][]string{
		append([]string{"diff", "--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--no-ext-diff"}, tail...),
		append([]string{"log", "--full-history", "--reverse", "-z", "--format=%H%n%P%n%B"}, tail...),
		append([]string{"diff", "--name-status"}, tail...),
		append([]string{"diff", "--numstat"}, tail...),
	}
	var got [][]string
	for _, inv := range f.Invocations() {
		if inv.Name == "git" {
			got = append(got, inv.Args)
		}
	}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("fresh git calls = %v, want %v", got, want)
	}
}

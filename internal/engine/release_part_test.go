package engine_test

// This file pins a release of one part of a repo end to end: every check of the tree,
// the autostash and the pre_tag artifacts commit cover the part's folder alone, the
// notes file kept out beside it; the record stage writes and commits the part's own
// CHANGELOG.md and version file; the hooks run in the part's folder with MINT_PART
// naming it; a pre_tag hook that writes outside the part is warned of and left alone;
// an unwind puts back the part's files alone; and its preview is its own. A repo
// released whole makes none of these reads.

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mint/internal/engine"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// partHooksConfig is a part's .mint.toml with a plain version file and a hook at every
// point.
const partHooksConfig = "[release]\nversion_file = \"VERSION\"\n\n" +
	"[release.hooks]\npreflight = \"check.sh\"\npre_tag = \"build.sh\"\npost_release = \"notify.sh\"\n"

// The tag a first release of the part apps/v1 cuts, under its default prefix, and the
// subjects of the commits it makes.
const (
	partTag                = "apps/v1/v0.0.1"
	partArtifactsSubject   = "chore(release): pre-tag artifacts for " + partTag
	partBookkeepingSubject = "🌿 Release " + partTag
)

// otherPartsWork is the status outside apps/v1 as the run finds it: a change the user
// staged in another part, which no step of the part's release may touch.
const otherPartsWork = "M  pipeline/main.go\x00"

// partRelease is a first release of the part apps/v1 of the repo at root, keeping out
// notes, the notes file, as a path from the root ("" for none), its pre_tag hook doing
// what hook says.
type partRelease struct {
	root  string
	notes string
	hook  preTagHook
}

// preTagHook is what the part's pre_tag hook does as it runs: removes each path in
// removes, a path from the root; writes each file in writes with its contents; then
// cancels the run, where cancels is set; then fails with err, where it is set.
type preTagHook struct {
	removes []string
	writes  map[string]string
	cancels bool
	err     error
}

// hookRunner runs the part's hooks on the FakeRunner, recording each, the pre_tag hook
// doing what hook says.
type hookRunner struct {
	*runner.FakeRunner
	root   string
	hook   preTagHook
	cancel context.CancelFunc
}

func (h *hookRunner) RunInDir(ctx context.Context, dir string, env []string, name string, args ...string) (runner.Result, error) {
	res, err := h.FakeRunner.RunInDir(ctx, dir, env, name, args...)
	if name != "sh" || !slices.Contains(args, "build.sh") {
		return res, err
	}
	for _, path := range h.hook.removes {
		if err := os.RemoveAll(filepath.Join(h.root, filepath.FromSlash(path))); err != nil {
			return runner.Result{}, err
		}
	}
	for path, contents := range h.hook.writes {
		file := filepath.Join(h.root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return runner.Result{}, err
		}
		if err := os.WriteFile(file, []byte(contents), 0o644); err != nil {
			return runner.Result{}, err
		}
	}
	if h.hook.cancels {
		h.cancel()
	}
	if h.hook.err != nil {
		return runner.Result{ExitCode: 1, Stdout: "build failed\n"}, h.hook.err
	}
	return res, err
}

// cancelAwareRunner fails a read on a cancelled context, as a real command does.
type cancelAwareRunner struct{ *runner.FakeRunner }

func (c cancelAwareRunner) Run(ctx context.Context, name string, args ...string) (runner.Result, error) {
	if err := ctx.Err(); err != nil {
		return runner.Result{}, err
	}
	return c.FakeRunner.Run(ctx, name, args...)
}

func (r partRelease) git(args string) string { return "git -C " + r.root + " " + args }

// keepingOut is the notes file's exclusion after a part's pathspec, "" for none.
func (r partRelease) keepingOut() string {
	if r.notes == "" {
		return ""
	}
	return " " + excludePathspec(r.notes)
}

// inPart is the pathspec of a step that covers the part: its folder, less the notes
// file.
func (r partRelease) inPart() string { return " -- :(top,literal)apps/v1" + r.keepingOut() }

// outside is the pathspec of the read of the repo outside the part, less the notes
// file.
func (r partRelease) outside() string {
	return " -- :(top,literal,exclude)apps/v1" + r.keepingOut()
}

// committed is the read of the paths a commit of mint's changed, less the notes file.
func (r partRelease) committed() gitStep {
	if r.notes == "" {
		return gitStep{committedPathsRead(r.root), committedPaths}
	}
	return gitStep{committedPathsRead(r.root, r.notes), committedPaths}
}

// outsideRead is the read of the status outside the part, git answering status.
func (r partRelease) outsideRead(status string) gitStep {
	return r.outsideReadAnswered(ScriptedOut(status))
}

// outsideReadAnswered is the read of the status outside the part, git answering with
// answer.
func (r partRelease) outsideReadAnswered(answer runner.ScriptedCall) gitStep {
	return gitStep{r.git("--no-optional-locks status --porcelain -z --no-renames --untracked-files=all" + r.outside()), answer}
}

// artifacts is the artifacts commit of what the hook left in the part, bundle.js,
// naming that path alone, git answering the commit with outcome.
func (r partRelease) artifacts(outcome runner.ScriptedCall) []gitStep {
	steps := []gitStep{
		{r.git("status --porcelain" + r.inPart()), ScriptedOut(" M apps/v1/bundle.js\n")},
		{r.git("add -A" + r.inPart()), ScriptedOut("")},
		{r.git("diff --cached --name-only -z --no-renames" + r.inPart()), ScriptedOut("apps/v1/bundle.js\x00")},
		{headRead(r.root), headBeforeCommit},
		{r.git("commit -m "+partArtifactsSubject+" --pathspec-from-file=- --pathspec-file-nul") + piped("apps/v1/bundle.js"), outcome},
	}
	if outcome.Err != nil {
		return steps
	}
	return append(steps, gitStep{headRead(r.root), headAfterCommit}, r.committed())
}

// tagAndPush is the tag, git answering with outcome, then the push where it succeeds.
func (r partRelease) tagAndPush(outcome runner.ScriptedCall) []gitStep {
	steps := []gitStep{{"git tag -a --cleanup=verbatim " + partTag + " -F -", outcome}}
	if outcome.Err != nil {
		return steps
	}
	return append(steps, gitStep{"git push --atomic origin HEAD " + partTag, ScriptedOut("")})
}

// stashPop is the autostash's pop as the run ends.
var stashPop = gitStep{"git stash pop", ScriptedOut("")}

// releasedSteps are the steps of a release of the part that ends tagged and pushed,
// the outside reading before then after around its pre_tag hook.
func (r partRelease) releasedSteps(before, after string) []gitStep {
	return slices.Concat(
		r.gates(),
		r.preTag(before, after),
		r.recordChecks(),
		r.bookkeeping(ScriptedOut("")),
		r.tagAndPush(ScriptedOut("")),
		[]gitStep{stashPop},
	)
}

// undoneCommits is the unwind's reset of mint's commits to the starting commit, git
// first reading what the index stages, the other part's pipeline/main.go, and after
// the reset staging it again.
func (r partRelease) undoneCommits() []gitStep {
	return []gitStep{
		{indexRead(r.root), indexHolds("M.", "pipeline/main.go")},
		{"git write-tree", ScriptedOut(stagedTree + "\n")},
		{"git reset --keep " + startingSHA, ScriptedOut("")},
		{"git restore --source=" + stagedTree + " --staged --pathspec-from-file=- --pathspec-file-nul" + piped("pipeline/main.go"), ScriptedOut("")},
	}
}

// gates are the part's steps from the read of its notes file's ignore rule to the
// capture of the starting commit: an autostash of its folder, its folder's clean-tree
// check, and the repo-wide gates unchanged.
func (r partRelease) gates() []gitStep {
	var steps []gitStep
	if r.notes != "" {
		steps = append(steps, gitStep{r.git("ls-files -z --others --ignored --exclude-standard -- :(top,literal)" + r.notes), ScriptedOut("")})
	}
	return append(steps,
		gitStep{"git symbolic-ref --short refs/remotes/origin/HEAD", ScriptedOut("origin/main")},
		gitStep{"git tag --list", ScriptedOut("v0.9.0\npipeline/v0.2.0\n")},
		gitStep{"git rev-parse HEAD --abbrev-ref HEAD", ScriptedHead()},
		gitStep{"git stash push --include-untracked" + r.inPart(), ScriptedOut("Saved working directory and index state WIP on main\n")},
		gitStep{"git fetch --tags", ScriptedOut("")},
		gitStep{"git status --porcelain" + r.inPart(), ScriptedOut("")},
		gitStep{"git rev-parse --abbrev-ref HEAD", ScriptedOut("main")},
		gitStep{"git rev-parse -q --verify refs/tags/" + partTag, ScriptedNonZero()},
		gitStep{"git rev-list --left-right --count @{u}...HEAD", ScriptedOut("0\t1")},
		gitStep{"git ls-remote --tags origin refs/tags/" + partTag, ScriptedOut("")},
		gitStep{"git remote get-url origin", ScriptedOut(githubRemoteURL)},
		gitStep{"git rev-parse HEAD", ScriptedOut(startingSHA)},
	)
}

// preTag is the pre_tag hook's steps: the read outside the part before and after it,
// finding before then after, then the artifacts commit.
func (r partRelease) preTag(before, after string) []gitStep {
	return append([]gitStep{r.outsideRead(before), r.outsideRead(after)}, r.artifacts(ScriptedOut(""))...)
}

// recordChecks are the record stage's reads ahead of its writes: how git spells the
// part's version file, then whether the user changed it or the part's changelog.
func (r partRelease) recordChecks() []gitStep {
	return []gitStep{
		{spellingRead(r.root, "apps/v1/VERSION"), ScriptedOut("apps/v1/VERSION\x00")},
		{userChangesRead(r.root, "apps/v1/CHANGELOG.md", "apps/v1/VERSION"), unchangedFiles},
	}
}

// bookkeeping is the bookkeeping commit of the part's changelog and version file, git
// answering the commit with outcome.
func (r partRelease) bookkeeping(outcome runner.ScriptedCall) []gitStep {
	steps := []gitStep{
		{r.git("add apps/v1/CHANGELOG.md apps/v1/VERSION"), ScriptedOut("")},
		{headRead(r.root), headBeforeCommit},
		{r.git("commit -m "+partBookkeepingSubject+" --pathspec-from-file=- --pathspec-file-nul") + piped("apps/v1/CHANGELOG.md", "apps/v1/VERSION"), outcome},
	}
	if outcome.Err != nil {
		return steps
	}
	return append(steps, gitStep{headRead(r.root), headAfterCommit}, r.committed())
}

// newPartRelease is a repo whose part apps/v1 holds config and a VERSION, beside the
// part pipeline, with notes, the notes file, written in the part where one is given.
// Its pre_tag hook writes the part's bundle.js.
func newPartRelease(t *testing.T, config, notes string) partRelease {
	t.Helper()
	root := partRepo(t, map[string]string{"apps/v1": config, "pipeline": ""})
	writeFile(t, root, "apps/v1/VERSION", previousVersion)
	if notes != "" {
		writeFile(t, root, notes, "## Part notes\n")
	}
	return partRelease{root: root, notes: notes, hook: preTagHook{writes: map[string]string{"apps/v1/bundle.js": "built\n"}}}
}

// run releases the part, scripting steps after part resolution, the provider's read
// of origin among them, returning what it recorded, its runner and its error.
func (r partRelease) run(t *testing.T, steps []gitStep) (*presentertest.RecordingPresenter, *runner.FakeRunner, error) {
	t.Helper()
	f := runner.NewFakeRunner()
	seedPartReads(f, r.root, "apps/v1/", "apps/v1/.mint.toml", "pipeline/.mint.toml")
	f.SeedFallback("gh", runner.Result{}, nil)
	f.SeedSequence("git", scripted(steps)...)
	f.Seed("sh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}
	opts := patchOptions()
	if r.notes != "" {
		opts = inRepoNotesFileOptions(r.root, r.notes)
	}
	opts.AutoStash = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deps := newDeps(rec, f)
	deps.Runner = cancelAwareRunner{f}
	deps.Hooks = &hookRunner{FakeRunner: f, root: r.root, hook: r.hook, cancel: cancel}
	err := engine.Release(ctx, deps, opts)
	return rec, f, err
}

// assertGitSteps fails unless the git steps f recorded after part resolution are want,
// exactly and in order.
func assertGitSteps(t *testing.T, f *runner.FakeRunner, root string, want []string) {
	t.Helper()
	got := pathspecStepLines(f)
	if reads := rootReadLines(root); len(got) >= len(reads) && slices.Equal(got[:len(reads)], reads) {
		got = got[len(reads):]
	}
	if !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// pathspecStepLines are the git steps f recorded, each as stepLine writes it where it
// pipes pathspecs, each ended by a NUL, and as its command line where it pipes anything
// else, a tag's message.
func pathspecStepLines(f *runner.FakeRunner) []string {
	var lines []string
	for _, inv := range invocationsNamed(f, "git") {
		if !strings.Contains(inv.Stdin, "\x00") {
			inv.Stdin = ""
		}
		lines = append(lines, stepLine(inv))
	}
	return lines
}

// The hook writes the part's bundle.js alone, so the outside reads the same before and
// after it: no warning.
func TestRelease_InAPart_ScopesEveryTreeStepAndRecordsThePartsOwnFiles(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		notes string
	}{
		{name: "no notes file"},
		{name: "a notes file in the part", notes: "apps/v1/NOTES.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newPartRelease(t, partHooksConfig, tc.notes)
			steps := r.releasedSteps(otherPartsWork, otherPartsWork)

			rec, f, err := r.run(t, steps)
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			assertGitSteps(t, f, r.root, commandLinesOf(steps))
			assertFileUnchanged(t, filepath.Join(r.root, "apps", "v1", "VERSION"), "0.0.1\n")
			if _, err := os.Stat(filepath.Join(r.root, "apps", "v1", "CHANGELOG.md")); err != nil {
				t.Errorf("the part's CHANGELOG.md: %v, want it written", err)
			}
			if _, err := os.Stat(filepath.Join(r.root, "CHANGELOG.md")); !os.IsNotExist(err) {
				t.Errorf("a CHANGELOG.md at the repo root: %v, want none", err)
			}
			if got := warnings(rec); len(got) != 0 {
				t.Errorf("warnings = %+v, want none: the hook wrote only inside the part", got)
			}
			assertRunFinished(t, rec)
		})
	}
}

// Every hook runs in the part's folder, MINT_PART naming the folder from the repo
// root.
func TestRelease_InAPart_RunsEveryHookInThePartsFolder(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "")

	_, f, err := r.run(t, r.releasedSteps("", ""))
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	hooks := invocationsNamed(f, "sh")
	var ran []string
	for _, inv := range hooks {
		ran = append(ran, inv.Args[len(inv.Args)-1])
		if want := filepath.Join(r.root, "apps", "v1"); inv.Dir != want {
			t.Errorf("hook %q ran in %q, want the part's folder %q", inv.Args, inv.Dir, want)
		}
		if !slices.Contains(inv.Env, "MINT_PART=apps/v1") {
			t.Errorf("hook %q env = %v, want MINT_PART=apps/v1", inv.Args, inv.Env)
		}
	}
	if want := []string{"check.sh", "build.sh", "notify.sh"}; !slices.Equal(ran, want) {
		t.Errorf("hooks ran = %q, want %q", ran, want)
	}
}

// What changes outside the part while the pre_tag hook runs is warned of once, naming
// each file whose entry is new, gone, or changed on disk under the same status letters;
// a file it leaves as it was goes unnamed. Mint commits none of them: the artifacts
// commit names the part's paths alone.
func TestRelease_InAPart_ChangesOutsideWhileThePreTagHookRunsAreWarnedOfAndLeftAlone(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "")
	writeFile(t, r.root, "pipeline/main.go", "package main\n")
	writeFile(t, r.root, "shared/lib.go", "package shared\n")
	r.hook.writes["shared/lib.go"] = "package shared\n\nfunc Rebuilt() {}\n"
	r.hook.writes["dist/two"] = "two\n"
	before := otherPartsWork + " M shared/lib.go\x00 D shared/gone.go\x00?? dist/one\x00"
	after := otherPartsWork + " M shared/lib.go\x00?? dist/one\x00?? dist/two\x00"
	steps := r.releasedSteps(before, after)

	rec, f, err := r.run(t, steps)
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	want := []presenter.Warning{{
		Label:   "pre_tag",
		Message: "files outside apps/v1 changed while the pre_tag hook ran; mint left them as they are: dist/two, shared/gone.go, shared/lib.go",
	}}
	if got := warnings(rec); !slices.Equal(got, want) {
		t.Errorf("warnings = %+v, want %+v", got, want)
	}
	assertGitSteps(t, f, r.root, commandLinesOf(steps))
	assertRunFinished(t, rec)
}

// A path outside the part that Lstat can't read never blinds the watch: one under a
// folder now a file reads as missing, as a gone file does, and one it fails on
// otherwise keeps its letters; the warning still names each change.
func TestRelease_InAPart_APathThatCantBeStattedStillLeavesTheOutsideWatched(t *testing.T) {
	t.Parallel()

	replacesGen := preTagHook{removes: []string{"tools/gen"}, writes: map[string]string{"tools/gen": "a file now\n"}}
	for _, tc := range []struct {
		name          string
		setup         func(t *testing.T, root string)
		hook          preTagHook
		before, after string
		want          string
	}{
		{
			name:   "a folder the hook replaces with a file",
			setup:  func(t *testing.T, root string) { t.Helper(); writeFile(t, root, "tools/gen/x.go", "package gen\n") },
			hook:   replacesGen,
			before: otherPartsWork,
			after:  otherPartsWork + " D tools/gen/x.go\x00?? tools/gen\x00",
			want:   "tools/gen, tools/gen/x.go",
		},
		{
			name: "a file already gone whose folder the hook replaces with a file",
			setup: func(t *testing.T, root string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(root, "tools", "gen"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			hook:   replacesGen,
			before: otherPartsWork + " D tools/gen/x.go\x00",
			after:  otherPartsWork + " D tools/gen/x.go\x00?? tools/gen\x00",
			want:   "tools/gen",
		},
		{
			name: "a file in a folder mint can't search",
			setup: func(t *testing.T, root string) {
				t.Helper()
				writeFile(t, root, "locked/f", "f\n")
				locked := filepath.Join(root, "locked")
				if err := os.Chmod(locked, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
			},
			hook:   preTagHook{writes: map[string]string{"dist/two": "two\n"}},
			before: otherPartsWork + " M locked/f\x00",
			after:  otherPartsWork + " M locked/f\x00?? dist/two\x00",
			want:   "dist/two",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newPartRelease(t, partHooksConfig, "")
			writeFile(t, r.root, "pipeline/main.go", "package main\n")
			tc.setup(t, r.root)
			r.hook.removes = tc.hook.removes
			maps.Copy(r.hook.writes, tc.hook.writes)
			steps := r.releasedSteps(tc.before, tc.after)

			rec, f, err := r.run(t, steps)
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			want := []presenter.Warning{{
				Label:   "pre_tag",
				Message: "files outside apps/v1 changed while the pre_tag hook ran; mint left them as they are: " + tc.want,
			}}
			if got := warnings(rec); !slices.Equal(got, want) {
				t.Errorf("warnings = %+v, want %+v", got, want)
			}
			assertGitSteps(t, f, r.root, commandLinesOf(steps))
			assertRunFinished(t, rec)
		})
	}
}

// The outside is read only to warn: a read that fails says it couldn't check, in git's
// words, and the release goes on.
func TestRelease_InAPart_AFailedOutsideReadWarnsAndTheReleaseGoesOn(t *testing.T) {
	t.Parallel()

	const stderr = "fatal: unable to read index\n"
	for _, tc := range []struct {
		name  string
		reads func(r partRelease) []gitStep
	}{
		{
			name:  "the read before the hook",
			reads: func(r partRelease) []gitStep { return []gitStep{r.outsideReadAnswered(gitFailing(stderr))} },
		},
		{
			name: "the read after it",
			reads: func(r partRelease) []gitStep {
				return []gitStep{r.outsideRead(otherPartsWork), r.outsideReadAnswered(gitFailing(stderr))}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newPartRelease(t, partHooksConfig, "")
			steps := slices.Concat(
				r.gates(),
				tc.reads(r),
				r.artifacts(ScriptedOut("")),
				r.recordChecks(),
				r.bookkeeping(ScriptedOut("")),
				r.tagAndPush(ScriptedOut("")),
				[]gitStep{stashPop},
			)

			rec, f, err := r.run(t, steps)
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			want := []presenter.Warning{{Label: "pre_tag", Message: "couldn't check for changes outside apps/v1", Output: stderr}}
			if got := warnings(rec); len(got) != 1 || got[0].Label != want[0].Label || got[0].Message != want[0].Message || !strings.Contains(got[0].Output, stderr) {
				t.Errorf("warnings = %+v, want %+v", got, want)
			}
			assertGitSteps(t, f, r.root, commandLinesOf(steps))
			assertRunFinished(t, rec)
		})
	}
}

// A pre_tag hook that fails, or is interrupted, still has what changed outside the
// part while it ran warned of, read past the interrupt, before its stage fails; a read
// that fails then says nothing, the hook's failure being the news.
func TestRelease_InAPart_AFailedPreTagHookStillWarnsOfChangesOutside(t *testing.T) {
	t.Parallel()

	changed := []presenter.Warning{{
		Label:   "pre_tag",
		Message: "files outside apps/v1 changed while the pre_tag hook ran; mint left them as they are: dist/half",
	}}
	for _, tc := range []struct {
		name    string
		cancels bool
		after   runner.ScriptedCall
		want    []presenter.Warning
	}{
		{name: "a hook that fails", after: ScriptedOut(otherPartsWork + "?? dist/half\x00"), want: changed},
		{name: "a hook interrupted", cancels: true, after: ScriptedOut(otherPartsWork + "?? dist/half\x00"), want: changed},
		{name: "a hook that fails, the read after it failing too", after: gitFailing("fatal: unable to read index\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newPartRelease(t, partHooksConfig, "")
			r.hook.err = errors.New("exit status 1")
			r.hook.cancels = tc.cancels
			steps := slices.Concat(
				r.gates(),
				[]gitStep{r.outsideRead(otherPartsWork), r.outsideReadAnswered(tc.after), stashPop},
			)

			rec, f, err := r.run(t, steps)
			assertAbortNonZero(t, err)

			if got := warnings(rec); !slices.Equal(got, tc.want) {
				t.Errorf("warnings = %+v, want %+v", got, tc.want)
			}
			if sf := stageFailedName(t, rec); sf != "pre_tag" {
				t.Errorf("StageFailed = %q, want pre_tag", sf)
			}
			assertGitSteps(t, f, r.root, commandLinesOf(steps))
		})
	}
}

// An artifacts commit that fails leaves what it staged in the part staged, and the
// unwind puts back exactly that, read from the part's folder alone: the other part's
// staged pipeline/main.go is named by no step, so it stays staged. The autostash pops
// after.
func TestRelease_InAPart_AFailedArtifactsCommitPutsBackThePartsStagedPathsAlone(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "")
	steps := slices.Concat(
		r.gates(),
		[]gitStep{r.outsideRead(otherPartsWork), r.outsideRead(otherPartsWork)},
		r.artifacts(gitFailing(commitStderr)),
		[]gitStep{
			{r.git("diff --cached --name-only -z --no-renames -- :(top,literal)apps/v1"), ScriptedOut("apps/v1/bundle.js\x00")},
			{r.git("restore --source=HEAD --staged --worktree --pathspec-from-file=- --pathspec-file-nul") + piped("apps/v1/bundle.js"), ScriptedOut("")},
			stashPop,
		},
	)

	rec, f, err := r.run(t, steps)
	assertAbortNonZero(t, err)

	assertGitSteps(t, f, r.root, commandLinesOf(steps))
	for _, inv := range f.Invocations() {
		if strings.Contains(inv.Stdin, "pipeline/main.go") || slices.ContainsFunc(inv.Args, func(arg string) bool { return strings.Contains(arg, "pipeline") }) {
			t.Errorf("git step %q names the other part's staged file", stepLine(inv))
		}
	}
	if sf := stageFailedName(t, rec); sf != "pre_tag" {
		t.Errorf("StageFailed = %q, want pre_tag", sf)
	}
}

// A failure once the record stage has written puts back the part's changelog and
// version file alone, and resets the artifacts commit, keeping the user's work: the
// other part's staged change is staged again after the reset, and named by no other
// step of the unwind.
func TestRelease_InAPart_AnUnwindPutsBackThePartsFilesAlone(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "")
	steps := slices.Concat(
		r.gates(),
		r.preTag(otherPartsWork, otherPartsWork),
		r.recordChecks(),
		r.bookkeeping(gitFailing(commitStderr)),
		[]gitStep{{r.git("restore --source=HEAD --staged --worktree --pathspec-from-file=- --pathspec-file-nul") + piped("apps/v1/VERSION", "apps/v1/CHANGELOG.md"), ScriptedOut("")}},
		r.undoneCommits(),
		[]gitStep{stashPop},
	)

	rec, f, err := r.run(t, steps)
	assertAbortNonZero(t, err)

	assertGitSteps(t, f, r.root, commandLinesOf(steps))
	if want := "reset 1 commit, restored apps/v1/VERSION and removed apps/v1/CHANGELOG.md"; !strings.Contains(unwoundText(t, rec), want) {
		t.Errorf("unwound = %q, want it to say %q", unwoundText(t, rec), want)
	}
}

// A tag that fails unwinds both of mint's commits, the artifacts and the bookkeeping,
// with one reset to the starting commit, the other part's staged change staged again
// after it.
func TestRelease_InAPart_AFailedTagResetsBothCommits(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "")
	steps := slices.Concat(
		r.gates(),
		r.preTag(otherPartsWork, otherPartsWork),
		r.recordChecks(),
		r.bookkeeping(ScriptedOut("")),
		r.tagAndPush(gitFailing("fatal: tag '"+partTag+"' already exists\n")),
		r.undoneCommits(),
		[]gitStep{stashPop},
	)

	rec, f, err := r.run(t, steps)
	assertAbortNonZero(t, err)

	assertGitSteps(t, f, r.root, commandLinesOf(steps))
	if want := "reset 2 commits"; !strings.Contains(unwoundText(t, rec), want) {
		t.Errorf("unwound = %q, want it to say %q", unwoundText(t, rec), want)
	}
}

// A repo released whole runs its pre_tag hook in the root, MINT_PART ".", and reads
// nothing outside it: the hook's status reads and the artifacts commit are the ones it
// has always made.
func TestRelease_Whole_PreTagMakesNoOutsideReadAndNamesTheRootPart(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, preTagHookConfig)
	f := runner.NewFakeRunner()
	seedPreTagDirty(f, root, "main", "v0.0.1")
	f.Seed("sh", runner.Result{}, nil)
	f.Seed("gh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), patchOptions()); err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	want := append(rootReadLines(root),
		"git symbolic-ref --short refs/remotes/origin/HEAD",
		"git tag --list",
		"git rev-parse HEAD --abbrev-ref HEAD",
		"git fetch --tags",
		"git status --porcelain",
		"git rev-parse --abbrev-ref HEAD",
		"git rev-parse -q --verify refs/tags/v0.0.1",
		"git rev-list --left-right --count @{u}...HEAD",
		"git ls-remote --tags origin refs/tags/v0.0.1",
		"git remote get-url origin",
		"git rev-parse HEAD",
		"git -C "+root+" status --porcelain",
		"git -C "+root+" add -A",
		"git -C "+root+" commit -m "+pretagArtifactSubject("v0.0.1"),
		userChangesRead(root, "CHANGELOG.md"),
		"git -C "+root+" add CHANGELOG.md",
		headRead(root),
		"git -C "+root+" commit -m 🌿 Release v0.0.1 --pathspec-from-file=- --pathspec-file-nul <<< :(top,literal)CHANGELOG.md",
		headRead(root),
		committedPathsRead(root),
		"git tag -a --cleanup=verbatim v0.0.1 -F -",
		"git push --atomic origin HEAD v0.0.1",
	)
	if got := pathspecStepLines(f); !slices.Equal(got, want) {
		t.Errorf("git steps =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	hooks := invocationsNamed(f, "sh")
	if len(hooks) != 1 || hooks[0].Dir != root || !slices.Contains(hooks[0].Env, "MINT_PART=.") {
		t.Errorf("hooks = %+v, want build.sh alone, run in %q with MINT_PART=.", hooks, root)
	}
}

// A part's preview is its own: a dry run in one part clears that part's last preview
// alone, leaving the repo's, every other part's and a sibling repo's named for the
// part standing.
func TestRelease_DryRunInAPart_ClearsThatPartsPreviewAlone(t *testing.T) {
	t.Parallel()

	root := partRepo(t, map[string]string{"apps/v1": partCommitConfig, "pipeline": ""})
	store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
	owners := map[string]gitrepo.Part{
		"the repo's":         {Root: root},
		"apps/v1's":          {Root: root, Dir: "apps/v1"},
		"pipeline's":         {Root: root, Dir: "pipeline"},
		"the sibling repo's": {Root: root + "-apps-v1"},
	}
	for _, owner := range owners {
		last := notescache.Preview{Body: "## the last preview\n", Kind: notes.KindNoAI, Version: "0.3.5"}
		if err := store.WritePreview(owner, last, "", ""); err != nil {
			t.Fatalf("writing the last preview: %v", err)
		}
	}
	f := runner.NewFakeRunner()
	seedPartReads(f, root, "apps/v1/", "apps/v1/.mint.toml", "pipeline/.mint.toml")
	deps := newDeps(&presentertest.RecordingPresenter{}, f)
	deps.NoteCache = store
	opts := patchOptions()
	opts.DryRun = true

	// The part's [commit] table fails the run as config, once the preview is cleared.
	assertAbortNonZero(t, engine.Release(t.Context(), deps, opts))

	for name, owner := range owners {
		_, found, err := store.ReadPreview(owner)
		if err != nil {
			t.Fatalf("reading %s preview: %v", name, err)
		}
		if want := name != "apps/v1's"; found != want {
			t.Errorf("%s preview kept = %v, want %v", name, found, want)
		}
	}
}

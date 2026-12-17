package engine_test

// This file pins a release where the release branch takes no pushes ([release]
// push_branch = false): the remote sync refuses a branch ahead of origin, the pre_tag
// hook's leftovers fail the release where the artifacts commit would have committed
// them, and the push sends the tag alone.

import (
	"slices"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// tagAloneConfig is a .mint.toml whose release branch takes no pushes, with the
// changelog off, as Load requires beside it.
const tagAloneConfig = "[release]\npush_branch = false\nchangelog = false\n"

// tagAloneHooksConfig is tagAloneConfig with a pre_tag hook.
const tagAloneHooksConfig = tagAloneConfig + "\n[release.hooks]\npre_tag = \"build.sh\"\n"

// leftoversRead is the step reading what the pre_tag artifacts commit would stage in the
// releasable, untracked files each by name.
func (r releasableRelease) leftoversRead(status string) gitStep {
	return gitStep{"git --no-optional-locks status --porcelain -z --no-renames --untracked-files=all" + r.inReleasable(), ScriptedOut(status)}
}

// tagAloneGates are the releasable's gates where the branch is in sync with origin, as
// one that takes no pushes must be.
func (r releasableRelease) tagAloneGates() []gitStep {
	gates := r.gates()
	for i, step := range gates {
		if step.line == "git rev-list --left-right --count @{u}...HEAD" {
			gates[i].call = ScriptedOut("0\t0")
		}
	}
	return gates
}

// tagAloneSteps are a tag-alone release of the releasable up to and including its pre_tag
// stage, the hook leaving leftovers in the folder and the outside reading before then
// after around it.
func (r releasableRelease) tagAloneSteps(leftovers, before, after string) []gitStep {
	return slices.Concat(
		r.tagAloneGates(),
		[]gitStep{r.outsideRead(before), r.outsideRead(after), r.leftoversRead(leftovers)},
	)
}

// tagAloneReleased are the steps of a tag-alone release of the releasable that ends
// tagged and pushed: no commit of any kind, then the tag pushed alone.
func (r releasableRelease) tagAloneReleased(before, after string) []gitStep {
	return slices.Concat(
		r.tagAloneSteps("", before, after),
		[]gitStep{
			{"git tag -a --cleanup=verbatim " + releasableTag + " -F -", ScriptedOut("")},
			{"git push origin " + releasableTag, ScriptedOut("")},
			stashPop,
		},
	)
}

// stageFailure is the one StageFailed the run recorded, failing t where there isn't
// exactly one.
func stageFailure(t *testing.T, rec *presentertest.RecordingPresenter) presenter.StageFailure {
	t.Helper()
	var failures []presenter.StageFailure
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindStageFailed {
			failures = append(failures, ev.StageFailed)
		}
	}
	if len(failures) != 1 {
		t.Fatalf("stage failures = %+v, want exactly one", failures)
	}
	return failures[0]
}

// A pre_tag hook that leaves a tracked change or a new file in the releasable fails the
// release on the pre_tag stage before the tag, naming the files, the cause saying why:
// nothing is staged or committed, nothing tagged or pushed, and the files stay.
func TestRelease_BranchTakesNoPushes_PreTagLeftoversFailTheRelease(t *testing.T) {
	t.Parallel()

	const cause = "the pre_tag hook left changes in apps/v1 that the release can't commit, as the release branch takes no pushes (push_branch = false); have the hook write only where git ignores"
	for _, tc := range []struct {
		name, status, output string
	}{
		{name: "a tracked change", status: " M apps/v1/bundle.js\x00", output: "apps/v1/bundle.js\n"},
		{name: "a new untracked file", status: "?? apps/v1/dist/app.js\x00", output: "apps/v1/dist/app.js\n"},
		{name: "both", status: " M apps/v1/bundle.js\x00?? apps/v1/dist/app.js\x00", output: "apps/v1/bundle.js\napps/v1/dist/app.js\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newReleasableRelease(t, tagAloneHooksConfig, "")
			steps := append(r.tagAloneSteps(tc.status, otherReleasablesWork, otherReleasablesWork), stashPop)

			rec, f, err := r.run(t, steps)
			if err == nil {
				t.Fatal("Release returned nil, want the pre_tag leftovers to fail it")
			}

			failure := stageFailure(t, rec)
			if failure.Name != "pre_tag" || failure.Key != "pre_tag" || failure.Message != cause || failure.Output != tc.output {
				t.Errorf("failure = %q %q %q %q, want pre_tag pre_tag %q %q", failure.Name, failure.Key, failure.Message, failure.Output, cause, tc.output)
			}
			assertGitSteps(t, f, r.root, commandLinesOf(steps))
			assertNothingStagedOrCommitted(t, f)
			assertFileUnchanged(t, r.root+"/apps/v1/bundle.js", "built\n")
		})
	}
}

// The read of the leftovers runs at the repo root, so its root-anchored pathspecs read
// the releasable's folder whichever folder mint runs from.
func TestRelease_BranchTakesNoPushes_ReadsTheLeftoversAtTheRoot(t *testing.T) {
	t.Parallel()

	r := newReleasableRelease(t, tagAloneHooksConfig, "")
	_, f, err := r.run(t, r.tagAloneReleased(otherReleasablesWork, otherReleasablesWork))
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	var dirs []string
	for _, inv := range invocationsNamed(f, "git") {
		if slices.Contains(inv.Args, "--untracked-files=all") && !slices.Contains(inv.Args, "-C") {
			dirs = append(dirs, inv.Dir)
		}
	}
	if want := []string{r.root}; !slices.Equal(dirs, want) {
		t.Errorf("the leftovers read ran in %q, want %q", dirs, want)
	}
}

// A hook that leaves nothing in the releasable, or changes only the notes file inside it,
// which the read leaves out as the artifacts commit does, passes: the release makes no
// commit and pushes its tag alone.
func TestRelease_BranchTakesNoPushes_ACleanFolderTagsAndPushesTheTagAlone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, notes string }{
		{name: "a clean folder"},
		{name: "a notes file in the releasable", notes: "apps/v1/NOTES.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := newReleasableRelease(t, tagAloneHooksConfig, tc.notes)
			if tc.notes != "" {
				r.hook.writes[tc.notes] = "## Edited by the hook\n"
			}
			steps := r.tagAloneReleased(otherReleasablesWork, otherReleasablesWork)

			rec, f, err := r.run(t, steps)
			if err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			assertGitSteps(t, f, r.root, commandLinesOf(steps))
			assertRunFinished(t, rec)
		})
	}
}

// What changes outside the releasable while the hook runs is warned of as it always is,
// and fails nothing: the leftovers read covers the releasable's folder alone.
func TestRelease_BranchTakesNoPushes_ChangesOutsideTheReleasableAreWarnedOf(t *testing.T) {
	t.Parallel()

	r := newReleasableRelease(t, tagAloneHooksConfig, "")
	writeFile(t, r.root, "pipeline/main.go", "package main\n")
	r.hook.writes["dist/two"] = "two\n"
	steps := r.tagAloneReleased(otherReleasablesWork, otherReleasablesWork+"?? dist/two\x00")

	rec, f, err := r.run(t, steps)
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	want := []presenter.Warning{{
		Label:   "pre_tag",
		Message: "files outside apps/v1 changed while the pre_tag hook ran; mint left them as they are: dist/two",
	}}
	if got := warnings(rec); !slices.Equal(got, want) {
		t.Errorf("warnings = %+v, want %+v", got, want)
	}
	assertGitSteps(t, f, r.root, commandLinesOf(steps))
	assertRunFinished(t, rec)
}

// pushStage is the push stage's plan detail, running text and success, as the run
// recorded them.
type pushStage struct {
	plan, running string
	done          presenter.StageSuccess
}

// recordedPush is what rec recorded of the push stage.
func recordedPush(t *testing.T, rec *presentertest.RecordingPresenter) pushStage {
	t.Helper()
	var push pushStage
	for _, ev := range rec.Events {
		switch {
		case ev.Kind == presentertest.KindShowPlan:
			for _, stage := range ev.ShowPlan.Stages {
				if stage.Key == "push" {
					push.plan = stage.Detail
				}
			}
		case ev.Kind == presentertest.KindStageStarted && ev.StageStarted.Key == "push":
			push.running = ev.StageStarted.Text
		case ev.Kind == presentertest.KindStageSucceeded && ev.StageSucceeded.Key == "push":
			push.done = ev.StageSucceeded
		}
	}
	return push
}

// A repo released whole whose branch takes no pushes pushes its tag alone, `git push
// origin {tag}`, and every line naming what the push sends names the tag alone; where
// the branch takes pushes the push and its lines are the atomic push's.
func TestRelease_BranchTakesNoPushes_PushesTheTagAlone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, config string
		push         []string
		want         pushStage
	}{
		{
			name:   "the tag alone",
			config: tagAloneConfig,
			push:   []string{"push", "origin", "v0.0.1"},
			want: pushStage{
				plan:    "v0.0.1 → origin",
				running: "pushing tag to origin…",
				done:    presenter.StageSuccess{Detail: "v0.0.1 pushed", Row: "v0.0.1 pushed"},
			},
		},
		{
			name:   "the branch and the tag",
			config: "[release]\nchangelog = false\n",
			push:   []string{"push", "--atomic", "origin", "HEAD", "v0.0.1"},
			want: pushStage{
				plan:    "main + v0.0.1 → origin, atomic",
				running: "pushing branch and tag to origin…",
				done:    presenter.StageSuccess{Detail: "branch + v0.0.1 pushed atomically", Row: "main + v0.0.1 pushed atomically"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeConfig(t, root, tc.config)
			f := runner.NewFakeRunner()
			seedProvider(f)
			seedNoReleasables(f, root)
			f.SeedSequence("git",
				ScriptedOut(root),          // rev-parse --show-toplevel
				ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
				ScriptedOut(""),            // tag --list (no tags)
				ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
				ScriptedOut(""),            // fetch --tags
				ScriptedOut(""),            // status --porcelain (clean)
				ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD (on branch)
				ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1 (absent)
				ScriptedOut("0\t0"),        // rev-list left-right count (in sync)
				ScriptedOut(""),            // ls-remote --tags (tag free remote)
				ScriptedOut(startingSHA),   // rev-parse HEAD (capture the clean start)
				ScriptedOut(""),            // tag -a v0.0.1 -F -
				ScriptedOut(""),            // the push
			)
			rec := &presentertest.RecordingPresenter{}

			if err := engine.Release(t.Context(), newDeps(rec, f), patchOptions()); err != nil {
				t.Fatalf("Release returned unexpected error: %v", err)
			}

			var pushes [][]string
			for _, inv := range invocationsNamed(f, "git") {
				if inv.Args[0] == "push" {
					pushes = append(pushes, inv.Args)
				}
			}
			if len(pushes) != 1 || !slices.Equal(pushes[0], tc.push) {
				t.Errorf("pushes = %q, want exactly git %q", pushes, tc.push)
			}
			got := recordedPush(t, rec)
			if got.plan != tc.want.plan || got.running != tc.want.running || got.done.Detail != tc.want.done.Detail || got.done.Row != tc.want.done.Row {
				t.Errorf("push stage = plan %q, running %q, done %q / %q; want %q, %q, %q / %q",
					got.plan, got.running, got.done.Detail, got.done.Row,
					tc.want.plan, tc.want.running, tc.want.done.Detail, tc.want.done.Row)
			}
			assertRunFinished(t, rec)
		})
	}
}

// A repo released whole names the repo where its pre_tag hook left changes the release
// can't commit.
func TestRelease_BranchTakesNoPushes_LeftoversInARepoReleasedWhole(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, tagAloneHooksConfig)
	f := runner.NewFakeRunner()
	seedProvider(f)
	seedNoReleasables(f, root)
	f.SeedSequence("git",
		ScriptedOut(root),          // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(""),            // tag --list (no tags)
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
		ScriptedOut(""),            // fetch --tags
		ScriptedOut(""),            // status --porcelain (clean)
		ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1 (absent)
		ScriptedOut("0\t0"),        // rev-list left-right count (in sync)
		ScriptedOut(""),            // ls-remote --tags (tag free remote)
		ScriptedOut(startingSHA),   // rev-parse HEAD (capture the clean start)
		ScriptedOut("?? dist/app.js\x00"),
	)
	f.Seed("sh", runner.Result{}, nil)
	rec := &presentertest.RecordingPresenter{}

	if err := engine.Release(t.Context(), newDeps(rec, f), patchOptions()); err == nil {
		t.Fatal("Release returned nil, want the pre_tag leftovers to fail it")
	}

	failure := stageFailure(t, rec)
	const want = "the pre_tag hook left changes in the repo that the release can't commit, as the release branch takes no pushes (push_branch = false); have the hook write only where git ignores"
	if failure.Message != want || failure.Output != "dist/app.js\n" {
		t.Errorf("failure = %q %q, want %q %q", failure.Message, failure.Output, want, "dist/app.js\n")
	}
	read := invocationsNamed(f, "git")[len(invocationsNamed(f, "git"))-1]
	if wantArgs := strings.Fields("--no-optional-locks status --porcelain -z --no-renames --untracked-files=all"); read.Dir != root || !slices.Equal(read.Args, wantArgs) {
		t.Errorf("leftovers read = %q in %q, want %q in %q", read.Args, read.Dir, wantArgs, root)
	}
	assertNothingStagedOrCommitted(t, f)
}

// Where the branch takes no pushes, a branch ahead of origin is refused at preflight,
// in a dry run as in a real one, before any hook or any change.
func TestRelease_BranchTakesNoPushes_ABranchAheadOfOriginIsRefused(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		dryRun bool
	}{
		{name: "a real run"},
		{name: "a dry run", dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeConfig(t, root, tagAloneHooksConfig)
			f := runner.NewFakeRunner()
			seedProvider(f)
			seedNoReleasables(f, root)
			f.SeedSequence("git",
				ScriptedOut(root),          // rev-parse --show-toplevel
				ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
				ScriptedOut(""),            // tag --list (no tags)
				ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
				ScriptedOut(""),            // fetch --tags
				ScriptedOut(""),            // status --porcelain (clean)
				ScriptedOut("main"),        // rev-parse --abbrev-ref HEAD (on branch)
				ScriptedNonZero(),          // rev-parse -q --verify refs/tags/v0.0.1 (absent)
				ScriptedOut("0\t2"),        // rev-list left-right count (ahead)
			)
			rec := &presentertest.RecordingPresenter{}
			opts := patchOptions()
			opts.DryRun = tc.dryRun

			if err := engine.Release(t.Context(), newDeps(rec, f), opts); err == nil {
				t.Fatal("Release returned nil, want the branch ahead of origin refused")
			}

			failure := stageFailure(t, rec)
			const want = "2 commits ahead of origin/main, which takes no pushes (push_branch = false) — land them by pull request, then re-run"
			if failure.Name != "preflight" || failure.Message != want {
				t.Errorf("failure = %q %q, want preflight %q", failure.Name, failure.Message, want)
			}
			if got := invocationsNamed(f, "git"); commandLine(got[len(got)-1]) != "git rev-list --left-right --count @{u}...HEAD" {
				t.Errorf("last git = %q, want the sync check to be the last", commandLine(got[len(got)-1]))
			}
			if invocationsNamed(f, "sh") != nil {
				t.Error("a hook ran after the sync check refused")
			}
		})
	}
}

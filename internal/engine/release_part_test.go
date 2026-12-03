package engine_test

// This file pins a release of one part of a repo end to end: every check of the tree,
// the autostash and the pre_tag artifacts commit cover the part's folder alone, the
// notes file kept out beside it; the record stage writes and commits the part's own
// CHANGELOG.md and version file; the hooks run in the part's folder with MINT_PART
// naming it; a pre_tag hook that writes outside the part is warned of and left alone;
// an unwind puts back the part's files alone; and its preview is its own. A repo
// released whole makes none of these reads.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mint/internal/engine"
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
// notes, the notes file, as a path from the root ("" for none).
type partRelease struct {
	root  string
	notes string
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
	return gitStep{r.git("--no-optional-locks status --porcelain -z --no-renames" + r.outside()), ScriptedOut(status)}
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
// finding before then after, then the artifacts commit of what the hook left in the
// part, bundle.js, naming that path alone.
func (r partRelease) preTag(before, after string) []gitStep {
	return []gitStep{
		r.outsideRead(before),
		r.outsideRead(after),
		{r.git("status --porcelain" + r.inPart()), ScriptedOut(" M apps/v1/bundle.js\n")},
		{r.git("add -A" + r.inPart()), ScriptedOut("")},
		{r.git("diff --cached --name-only -z --no-renames" + r.inPart()), ScriptedOut("apps/v1/bundle.js\x00")},
		{headRead(r.root), headBeforeCommit},
		{r.git("commit -m "+partArtifactsSubject+" --pathspec-from-file=- --pathspec-file-nul") + piped("apps/v1/bundle.js"), ScriptedOut("")},
		{headRead(r.root), headAfterCommit},
		r.committed(),
	}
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
func newPartRelease(t *testing.T, config, notes string) partRelease {
	t.Helper()
	root := partRepo(t, map[string]string{"apps/v1": config, "pipeline": ""})
	writeFile(t, root, "apps/v1/VERSION", previousVersion)
	if notes != "" {
		writeFile(t, root, notes, "## Part notes\n")
	}
	return partRelease{root: root, notes: notes}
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
	err := engine.Release(t.Context(), newDeps(rec, f), opts)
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
			steps := slices.Concat(
				r.gates(),
				r.preTag(otherPartsWork, otherPartsWork),
				r.recordChecks(),
				r.bookkeeping(ScriptedOut("")),
				[]gitStep{
					{"git tag -a --cleanup=verbatim " + partTag + " -F -", ScriptedOut("")},
					{"git push --atomic origin HEAD " + partTag, ScriptedOut("")},
					{"git stash pop", ScriptedOut("")},
				},
			)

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
	steps := slices.Concat(
		r.gates(),
		r.preTag("", ""),
		r.recordChecks(),
		r.bookkeeping(ScriptedOut("")),
		[]gitStep{
			{"git tag -a --cleanup=verbatim " + partTag + " -F -", ScriptedOut("")},
			{"git push --atomic origin HEAD " + partTag, ScriptedOut("")},
			{"git stash pop", ScriptedOut("")},
		},
	)

	_, f, err := r.run(t, steps)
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

// A pre_tag hook that writes outside the part is warned of once, naming each file
// whose status it changed, new, changed or gone: mint commits none of them and the
// artifacts commit names the part's paths alone.
func TestRelease_InAPart_APreTagHookWritingOutsideIsWarnedOfAndLeftAlone(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "")
	before := otherPartsWork + " M shared/gone.go\x00"
	after := "MM pipeline/main.go\x00?? dist/\x00 M shared/lib.go\x00"
	steps := slices.Concat(
		r.gates(),
		r.preTag(before, after),
		r.recordChecks(),
		r.bookkeeping(ScriptedOut("")),
		[]gitStep{
			{"git tag -a --cleanup=verbatim " + partTag + " -F -", ScriptedOut("")},
			{"git push --atomic origin HEAD " + partTag, ScriptedOut("")},
			{"git stash pop", ScriptedOut("")},
		},
	)

	rec, f, err := r.run(t, steps)
	if err != nil {
		t.Fatalf("Release returned unexpected error: %v", err)
	}

	want := []presenter.Warning{{
		Label:   "pre_tag",
		Message: "the pre_tag hook changed files outside apps/v1; mint left them as they are: dist/, pipeline/main.go, shared/gone.go, shared/lib.go",
	}}
	if got := warnings(rec); !slices.Equal(got, want) {
		t.Errorf("warnings = %+v, want %+v", got, want)
	}
	assertGitSteps(t, f, r.root, commandLinesOf(steps))
	assertRunFinished(t, rec)
}

// A failure once the record stage has written puts back the part's changelog and
// version file alone, and resets the artifacts commit, keeping the user's work: the
// other part's staged change is named by no step of the unwind.
func TestRelease_InAPart_AnUnwindPutsBackThePartsFilesAlone(t *testing.T) {
	t.Parallel()

	r := newPartRelease(t, partHooksConfig, "")
	unwind := []gitStep{
		{r.git("restore --source=HEAD --staged --worktree --pathspec-from-file=- --pathspec-file-nul") + piped("apps/v1/VERSION", "apps/v1/CHANGELOG.md"), ScriptedOut("")},
		{indexRead(r.root), indexHolds("M.", "pipeline/main.go")},
		{"git write-tree", ScriptedOut(stagedTree + "\n")},
		{"git reset --keep " + startingSHA, ScriptedOut("")},
		{"git restore --source=" + stagedTree + " --staged --pathspec-from-file=- --pathspec-file-nul" + piped("pipeline/main.go"), ScriptedOut("")},
		{"git stash pop", ScriptedOut("")},
	}
	steps := slices.Concat(
		r.gates(),
		r.preTag(otherPartsWork, otherPartsWork),
		r.recordChecks(),
		r.bookkeeping(gitFailing(commitStderr)),
		unwind,
	)

	rec, f, err := r.run(t, steps)
	assertAbortNonZero(t, err)

	assertGitSteps(t, f, r.root, commandLinesOf(steps))
	if want := "reset 1 commit, restored apps/v1/VERSION and removed apps/v1/CHANGELOG.md"; !strings.Contains(unwoundText(t, rec), want) {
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

// A part's preview is its own, kept by its folder: a dry run in one part clears that
// part's last preview alone, leaving the repo's and every other part's standing.
func TestRelease_DryRunInAPart_ClearsThatPartsPreviewAlone(t *testing.T) {
	t.Parallel()

	root := partRepo(t, map[string]string{"apps/v1": partCommitConfig, "pipeline": ""})
	store := notescache.NewStore(t.TempDir(), func() time.Time { return fixedClock })
	folders := map[string]string{
		"the repo's": root,
		"apps/v1's":  filepath.Join(root, "apps", "v1"),
		"pipeline's": filepath.Join(root, "pipeline"),
	}
	for _, folder := range folders {
		last := notescache.Preview{Body: "## the last preview\n", Kind: notes.KindNoAI, Version: "0.3.5"}
		if err := store.WritePreview(folder, last, "", ""); err != nil {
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

	for name, folder := range folders {
		_, found, err := store.ReadPreview(folder)
		if err != nil {
			t.Fatalf("reading %s preview: %v", name, err)
		}
		if want := name != "apps/v1's"; found != want {
			t.Errorf("%s preview kept = %v, want %v", name, found, want)
		}
	}
}

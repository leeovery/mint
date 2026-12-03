package engine

// White-box proofs that a part's exclusion answers go to the part's own .mint.toml:
// the dead-entry scan reads the part's files alone, relative to its folder, and the
// guard, the write, the ignore check, the commit, the unwind's revert and re-commit
// and the manual steps all name apps/v1/.mint.toml. A release can't run on a part
// until the CLI resolves one, so the answers commit is driven directly.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mint/internal/cmdline"
	"mint/internal/config"
	"mint/internal/git"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter/presentertest"
	"mint/internal/record"
	"mint/internal/runner"
)

const (
	partAnswersTag     = "apps/v1/v0.3.4"
	partAnswersLastTag = "apps/v1/v0.3.3"
	partConfigFile     = "apps/v1/.mint.toml"
)

// partAnswersRepo is a repo whose root and apps/v1 part each hold a .mint.toml, the
// part's as partConfig, with git scripted on the runner returned: both trees hold
// gone/x.txt at the root and apps/v1/src/a.go in the part, git ignores neither file,
// and every other git call succeeds.
func partAnswersRepo(t *testing.T, partConfig string) (string, *runner.FakeRunner) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, config.FileName), "[commit]\n")
	writeTestFile(t, filepath.Join(root, "apps", "v1", config.FileName), partConfig)
	f := runner.NewFakeRunner()
	tree := runner.ScriptedCall{Result: runner.Result{Stdout: "gone/x.txt\x00apps/v1/src/a.go\x00"}}
	for _, rev := range []string{"HEAD", partAnswersLastTag} {
		f.SeedCall("git", []string{"ls-tree", "-r", "-z", "--name-only", "--full-tree", rev}, tree)
	}
	f.SeedCall("git", []string{"-C", root, "check-ignore", "-q", "--", partConfigFile},
		runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("exit status 1")})
	f.Seed("git", runner.Result{}, nil)
	return root, f
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// assertCalled fails unless f ran git with exactly want.
func assertCalled(t *testing.T, f *runner.FakeRunner, want []string) {
	t.Helper()
	called := slices.ContainsFunc(f.Invocations(), func(inv runner.Invocation) bool {
		return inv.Name == "git" && slices.Equal(inv.Args, want)
	})
	if !called {
		t.Errorf("no git call %q among %v", want, f.Invocations())
	}
}

func TestAnswersCommit_InAPart_RecordsTheAnswersInThePartsConfigAndCommitsItAlone(t *testing.T) {
	t.Parallel()

	partConfig := "[release]\ndiff_exclude = [\"gone/\"]\ndiff_keep = [\"src/\"]\n"
	root, f := partAnswersRepo(t, partConfig)
	rec := &presentertest.RecordingPresenter{}
	deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f)}
	answers := &answersCommit{part: gitrepo.Part{Root: root, Dir: "apps/v1"}, tag: partAnswersTag}
	release := config.Release{DiffExclude: []string{"gone/"}, DiffKeep: []string{"src/"}}

	if err := answers.record(deps, release, partAnswersLastTag)(t.Context(), notes.Answers{Exclude: []string{"docs/design/"}}); err != nil {
		t.Fatalf("recording the answers returned unexpected error: %v", err)
	}

	// gone/ matches only the root's gone/x.txt, outside the part, so it is dropped;
	// src/ matches the part's src/a.go, so it stays.
	want := "[release]\ndiff_exclude = [\"docs/design/\"]\ndiff_keep = [\"src/\"]\n"
	if got := readTestFile(t, filepath.Join(root, "apps", "v1", config.FileName)); got != want {
		t.Errorf("the part's .mint.toml =\n%s\nwant\n%s", got, want)
	}
	if got := readTestFile(t, filepath.Join(root, config.FileName)); got != "[commit]\n" {
		t.Errorf("the root's .mint.toml = %q, want it untouched", got)
	}
	assertCalled(t, f, []string{"-C", root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames", "--", ":(top,literal)" + partConfigFile})
	assertCalled(t, f, []string{"-C", root, "check-ignore", "-q", "--", partConfigFile})
	assertCalled(t, f, []string{"-C", root, "add", partConfigFile})
	committed := slices.ContainsFunc(f.Invocations(), func(inv runner.Invocation) bool {
		return slices.Contains(inv.Args, "commit") && inv.Stdin == string(record.PathspecInput([]string{partConfigFile}))
	})
	if !committed {
		t.Errorf("no commit of %s alone among %v", partConfigFile, f.Invocations())
	}
	if !answers.landed || answers.edit != nil {
		t.Errorf("landed, edit = %v, %v, want the commit landed holding the write", answers.landed, answers.edit)
	}
	recorded := slices.ContainsFunc(rec.Events, func(e presentertest.Event) bool {
		return e.Kind == presentertest.KindExclusionAnswersRecorded && e.ExclusionAnswers.File == partConfigFile
	})
	if !recorded {
		t.Errorf("no answers narration naming %s among %v", partConfigFile, rec.Events)
	}
}

func TestAnswersCommit_InAPart_TheUnwindRevertsAndRecommitsThePartsConfig(t *testing.T) {
	t.Parallel()

	partConfig := "[release]\ndiff_keep = [\"src/\"]\n"
	root, f := partAnswersRepo(t, partConfig)
	f.SeedCall("git", []string{"-C", root, "add", partConfigFile},
		runner.ScriptedCall{Result: runner.Result{ExitCode: 128, Stderr: "fatal: refused\n"}, Err: errors.New("exit status 128")})
	rec := &presentertest.RecordingPresenter{}
	deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f)}
	answers := &answersCommit{part: gitrepo.Part{Root: root, Dir: "apps/v1"}, tag: partAnswersTag}

	err := answers.record(deps, config.Release{DiffKeep: []string{"src/"}}, partAnswersLastTag)(t.Context(), notes.Answers{Exclude: []string{"docs/design/"}})
	var recordingErr *answersRecordingError
	if !errors.As(err, &recordingErr) {
		t.Fatalf("recording the answers returned %v, want the failed commit", err)
	}

	// The write no commit holds is reverted at the part's path.
	if !revertEditIfMade(t.Context(), deps, StartState{HEAD: "abc123"}, answers.edit) {
		t.Fatal("reverting the answers' write failed")
	}
	assertCalled(t, f, []string{"-C", root, "reset", "-q", "abc123", "--", partConfigFile})
	if got := readTestFile(t, filepath.Join(root, "apps", "v1", config.FileName)); got != partConfig {
		t.Errorf("the part's .mint.toml after the revert =\n%s\nwant\n%s", got, partConfig)
	}

	// A re-commit that fails hands back the steps that finish it, naming the part's file.
	manual, _, err := answers.recommit(t.Context(), deps.Mutator, rec, nil)
	if err == nil {
		t.Fatal("recommit returned no error, want the failed commit")
	}
	if len(manual) != 1 {
		t.Fatalf("manual steps = %d, want 1", len(manual))
	}
	if want := "commit the exclusion answers mint wrote to " + partConfigFile; manual[0].does != want {
		t.Errorf("step = %q, want %q", manual[0].does, want)
	}
	wantCommands := []string{
		"git -C " + cmdline.Quote(root) + " add " + partConfigFile,
		"git -C " + cmdline.Quote(root) + " commit -m " + cmdline.Quote(record.AnswersSubject(partAnswersTag)) + " -- " + partConfigFile,
	}
	if !slices.Equal(manual[0].commands, wantCommands) {
		t.Errorf("commands = %q, want %q", manual[0].commands, wantCommands)
	}
	if !strings.Contains(readTestFile(t, filepath.Join(root, "apps", "v1", config.FileName)), "docs/design/") {
		t.Error("the re-commit didn't write the answers to the part's .mint.toml")
	}
}

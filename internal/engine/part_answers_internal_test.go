package engine

// White-box proofs that a part's exclusion answers go to the part's own .mint.toml:
// the dead-entry scan reads the part's files alone, relative to its folder, and the
// guard, the write, the ignore check, the commit, the unwind's revert and re-commit
// and the manual steps all name the part's file, given to git so it matches only
// itself where the folder's name holds glob characters. A release can't run on a part
// until the CLI resolves one, so the answers commit is driven directly.

import (
	"errors"
	"os"
	"path/filepath"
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
)

// partAnswersRepo is a repo whose root and dir part each hold a .mint.toml, the part's
// as partConfig, with git scripted on the runner returned: both trees hold gone/x.txt
// at the root and src/a.go in the part, and git ignores neither file.
func partAnswersRepo(t *testing.T, dir, partConfig string) (string, *runner.FakeRunner) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, config.FileName), "[commit]\n")
	writeTestFile(t, filepath.Join(root, filepath.FromSlash(dir), config.FileName), partConfig)
	f := runner.NewFakeRunner()
	tree := runner.ScriptedCall{Result: runner.Result{Stdout: "gone/x.txt\x00" + dir + "/src/a.go\x00"}}
	for _, rev := range []string{"HEAD", partAnswersLastTag} {
		f.SeedCall("git", deadEntryScan(rev), tree)
	}
	f.SeedCall("git", []string{"-C", root, "check-ignore", "-q", "--", dir + "/.mint.toml"},
		runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("exit status 1")})
	return root, f
}

// gitOut is a git call writing stdout and succeeding.
func gitOut(stdout string) runner.ScriptedCall {
	return runner.ScriptedCall{Result: runner.Result{Stdout: stdout}}
}

// deadEntryScan is the read of the files in rev the dead-entry scan matches.
func deadEntryScan(rev string) []string {
	return []string{"ls-tree", "-r", "-z", "--name-only", "--full-tree", rev}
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

// gitCall is one git invocation as the answers commit makes it.
type gitCall struct {
	args  []string
	stdin string
}

// assertGitCalls fails unless f ran exactly want, in order, every one git.
func assertGitCalls(t *testing.T, f *runner.FakeRunner, want []gitCall) {
	t.Helper()
	invs := f.Invocations()
	if len(invs) != len(want) {
		t.Fatalf("git calls = %d, want %d: %v", len(invs), len(want), invs)
	}
	for i, inv := range invs {
		if inv.Name != "git" || strings.Join(inv.Args, "\x00") != strings.Join(want[i].args, "\x00") || inv.Stdin != want[i].stdin {
			t.Errorf("call %d = %s %q with stdin %q, want git %q with stdin %q", i, inv.Name, inv.Args, inv.Stdin, want[i].args, want[i].stdin)
		}
	}
}

func TestAnswersCommit_InAPart_RecordsTheAnswersInThePartsConfigAndCommitsItAlone(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		dir  string
		// add is the part's .mint.toml as the add names it.
		add string
	}{
		{name: "a plain folder name", dir: "apps/v1", add: "apps/v1/.mint.toml"},
		{name: "a folder name with glob characters", dir: "apps/v[1]", add: ":(top,literal)apps/v[1]/.mint.toml"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			file := tt.dir + "/.mint.toml"
			partConfig := "[release]\ndiff_exclude = [\"gone/\"]\ndiff_keep = [\"src/\"]\n"
			root, f := partAnswersRepo(t, tt.dir, partConfig)
			guard := []string{"-C", root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames", "--", ":(top,literal)" + file}
			f.SeedCall("git", guard, gitOut(""))
			f.SeedCall("git", []string{"-C", root, "add", tt.add}, gitOut(""))
			f.SeedSequence("git", gitOut("before\n"), gitOut(""), gitOut("after\n"), gitOut(""))
			rec := &presentertest.RecordingPresenter{}
			deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f)}
			answers := &answersCommit{part: gitrepo.Part{Root: root, Dir: tt.dir}, tag: partAnswersTag}
			release := config.Release{DiffExclude: []string{"gone/"}, DiffKeep: []string{"src/"}}

			if err := answers.record(deps, release, partAnswersLastTag)(t.Context(), notes.Answers{Exclude: []string{"docs/design/"}}); err != nil {
				t.Fatalf("recording the answers returned unexpected error: %v", err)
			}

			// gone/ matches only the root's gone/x.txt, outside the part, so it is dropped;
			// src/ matches the part's src/a.go, so it stays.
			want := "[release]\ndiff_exclude = [\"docs/design/\"]\ndiff_keep = [\"src/\"]\n"
			if got := readTestFile(t, filepath.Join(root, filepath.FromSlash(file))); got != want {
				t.Errorf("the part's .mint.toml =\n%s\nwant\n%s", got, want)
			}
			if got := readTestFile(t, filepath.Join(root, config.FileName)); got != "[commit]\n" {
				t.Errorf("the root's .mint.toml = %q, want it untouched", got)
			}
			// check-ignore reads the path as a path, never as a pattern, and takes no
			// pathspec magic but top, so it is given the plain path.
			assertGitCalls(t, f, []gitCall{
				{args: deadEntryScan("HEAD")},
				{args: deadEntryScan(partAnswersLastTag)},
				{args: guard},
				{args: []string{"-C", root, "check-ignore", "-q", "--", file}},
				{args: []string{"-C", root, "add", tt.add}},
				{args: []string{"-C", root, "rev-parse", "HEAD"}},
				{
					args:  []string{"-C", root, "commit", "-m", record.AnswersSubject(partAnswersTag), "--pathspec-from-file=-", "--pathspec-file-nul"},
					stdin: ":(top,literal)" + file + "\x00",
				},
				{args: []string{"-C", root, "rev-parse", "HEAD"}},
				{args: []string{"-C", root, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=d", "before", "after"}},
			})
			if !answers.landed || answers.edit != nil {
				t.Errorf("landed, edit = %v, %v, want the commit landed holding the write", answers.landed, answers.edit)
			}
			var files []string
			for _, e := range rec.Events {
				if e.Kind == presentertest.KindExclusionAnswersRecorded {
					files = append(files, e.ExclusionAnswers.File)
				}
			}
			if len(files) != 1 || files[0] != file {
				t.Errorf("answers narrations name %q, want one naming %s", files, file)
			}
		})
	}
}

func TestAnswersCommit_InAPart_TheUnwindRevertsAndRecommitsThePartsConfig(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		dir  string
		// pathspec is the part's .mint.toml as the add, the reset and the printed steps
		// name it.
		pathspec string
	}{
		{name: "a plain folder name", dir: "apps/v1", pathspec: "apps/v1/.mint.toml"},
		{name: "a folder name with glob characters", dir: "apps/v[1]", pathspec: ":(top,literal)apps/v[1]/.mint.toml"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			file := tt.dir + "/.mint.toml"
			partConfig := "[release]\ndiff_keep = [\"src/\"]\n"
			root, f := partAnswersRepo(t, tt.dir, partConfig)
			add := []string{"-C", root, "add", tt.pathspec}
			f.SeedCall("git", add, runner.ScriptedCall{Result: runner.Result{ExitCode: 128, Stderr: "fatal: refused\n"}, Err: errors.New("exit status 128")})
			f.Seed("git", runner.Result{}, nil)
			rec := &presentertest.RecordingPresenter{}
			deps := ReleaseDeps{Presenter: rec, Runner: f, Mutator: git.NewMutator(f)}
			answers := &answersCommit{part: gitrepo.Part{Root: root, Dir: tt.dir}, tag: partAnswersTag}

			err := answers.record(deps, config.Release{DiffKeep: []string{"src/"}}, partAnswersLastTag)(t.Context(), notes.Answers{Exclude: []string{"docs/design/"}})
			var recordingErr *answersRecordingError
			if !errors.As(err, &recordingErr) {
				t.Fatalf("recording the answers returned %v, want the failed commit", err)
			}

			// The write no commit holds is reverted at the part's path.
			if !revertEditIfMade(t.Context(), deps, StartState{HEAD: "abc123"}, answers.edit) {
				t.Fatal("reverting the answers' write failed")
			}
			if got := readTestFile(t, filepath.Join(root, filepath.FromSlash(file))); got != partConfig {
				t.Errorf("the part's .mint.toml after the revert =\n%s\nwant\n%s", got, partConfig)
			}

			// A re-commit that fails hands back the steps that finish it, naming the part's file.
			manual, _, err := answers.recommit(t.Context(), deps.Mutator, rec, nil)
			if err == nil {
				t.Fatal("recommit returned no error, want the failed commit")
			}
			assertGitCalls(t, f, []gitCall{
				{args: deadEntryScan("HEAD")},
				{args: deadEntryScan(partAnswersLastTag)},
				{args: []string{"-C", root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames", "--", ":(top,literal)" + file}},
				{args: []string{"-C", root, "check-ignore", "-q", "--", file}},
				{args: add},
				{args: []string{"-C", root, "reset", "-q", "abc123", "--", tt.pathspec}},
				{args: add},
			})
			if len(manual) != 1 {
				t.Fatalf("manual steps = %d, want 1", len(manual))
			}
			if want := "commit the exclusion answers mint wrote to " + file; manual[0].does != want {
				t.Errorf("step = %q, want %q", manual[0].does, want)
			}
			wantCommands := []string{
				"git -C " + cmdline.Quote(root) + " add " + cmdline.Quote(tt.pathspec),
				"git -C " + cmdline.Quote(root) + " commit -m " + cmdline.Quote(record.AnswersSubject(partAnswersTag)) + " -- " + cmdline.Quote(tt.pathspec),
			}
			if strings.Join(manual[0].commands, "\n") != strings.Join(wantCommands, "\n") {
				t.Errorf("commands = %q, want %q", manual[0].commands, wantCommands)
			}
			if !strings.Contains(readTestFile(t, filepath.Join(root, filepath.FromSlash(file))), "docs/design/") {
				t.Error("the re-commit didn't write the answers to the part's .mint.toml")
			}
		})
	}
}

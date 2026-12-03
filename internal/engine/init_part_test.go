package engine_test

// This file pins mint init below the repo root: it sets up the folder it runs in as a
// part, writing both files there and naming the part in its run, and refuses a folder
// that can't be a part before writing anything or opening the run.

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// seedFolder scripts init's read of where it runs: root, and dir below it with the
// trailing slash git prints.
func seedFolder(f *runner.FakeRunner, root, dir string) {
	f.SeedCall("git", []string{"rev-parse", "--show-toplevel", "--show-prefix"}, ScriptedOut(root+"\n"+dir+"/\n"))
}

// initIn runs init in dir below root, the repo's tracked .mint.toml files tracked, under
// a home that holds root.
func initIn(t *testing.T, root, dir string, tracked ...string) (*presentertest.RecordingPresenter, *runner.FakeRunner, error) {
	t.Helper()
	f := runner.NewFakeRunner()
	seedFolder(f, root, dir)
	var listed string
	for _, file := range tracked {
		listed += file + "\x00"
	}
	f.SeedCall("git", partsRead(root), ScriptedOut(listed))
	rec := &presentertest.RecordingPresenter{}
	deps := engine.InitDeps{Presenter: rec, Runner: f, MintVersion: "0.1.2", Home: filepath.Dir(root)}
	return rec, f, engine.Init(t.Context(), deps, engine.InitOptions{})
}

// Below the root, init writes both files in the folder it runs in, never at the root,
// once the repo's parts are listed; its run names the part and its folder.
func TestInit_InASubfolder_SetsUpAPartThere(t *testing.T) {
	t.Parallel()

	root := partRepo(t, map[string]string{"pipeline": ""})
	if err := os.MkdirAll(filepath.Join(root, "apps", "v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	rec, f, err := initIn(t, root, "apps/v1", "pipeline/.mint.toml")
	if err != nil {
		t.Fatalf("Init returned unexpected error: %v", err)
	}

	part := filepath.Join(root, "apps", "v1")
	for _, path := range []string{configPath(part), shimPath(part)} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v, want it written in the part", path, err)
		}
	}
	for _, path := range []string{configPath(root), shimPath(root)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: %v, want nothing written at the root", path, err)
		}
	}
	want := []string{"git rev-parse --show-toplevel --show-prefix", "git -C " + root + " ls-files -z -- :(top,glob)**/.mint.toml"}
	if got := commandLines(f.Invocations()); !slices.Equal(got, want) {
		t.Errorf("commands ran = %q, want %q", got, want)
	}
	base := filepath.Base(root)
	opened := presenter.RunInfo{Project: base + "/apps/v1", Header: presenter.Header{Command: "init", Where: "~/" + base + "/apps/v1", Version: "0.1.2"}, Quiet: true}
	if got := rec.Events[0].RunStarted; got != opened {
		t.Errorf("RunStarted = %+v, want %+v", got, opened)
	}
	if got := initEvents(rec); !reflect.DeepEqual(got, []presenter.InitOutcome{
		{Action: presenter.InitCreated, Target: ".mint.toml"},
		{Action: presenter.InitCreated, Target: "release"},
	}) {
		t.Errorf("outcomes = %+v, want both created", got)
	}
}

// A folder that can't be a part is refused on the init node in the resolver's words,
// with nothing written and no run opened: one inside a part, whether tracked or only on
// disk, and one holding a tracked part below it.
func TestInit_InAFolderThatCantBeAPart_Refuses(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		files   map[string]string
		dir     string
		tracked []string
		want    string
	}{
		{
			name:    "inside a tracked part",
			files:   map[string]string{"apps": ""},
			dir:     "apps/v1",
			tracked: []string{"apps/.mint.toml"},
			want:    "part apps/v1 sits inside part apps: a part can't hold another part",
		},
		{
			name:  "inside a part only on disk",
			files: map[string]string{"apps": ""},
			dir:   "apps/v1",
			want:  "part apps/v1 sits inside part apps: a part can't hold another part",
		},
		{
			name:    "above a tracked part",
			files:   map[string]string{"apps/v1": ""},
			dir:     "apps",
			tracked: []string{"apps/v1/.mint.toml"},
			want:    "part apps/v1 sits inside part apps: a part can't hold another part",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := partRepo(t, tc.files)
			folder := filepath.Join(root, filepath.FromSlash(tc.dir))
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadDir(folder)
			if err != nil {
				t.Fatal(err)
			}

			rec, _, err := initIn(t, root, tc.dir, tc.tracked...)
			assertAbortNonZero(t, err)

			if got := initFailures(rec); len(got) != 1 || got[0].Name != "init" || got[0].Message != tc.want {
				t.Errorf("StageFailed = %+v, want one init failure %q", got, tc.want)
			}
			if got := rec.Kinds(); slices.Contains(got, presentertest.KindRunStarted) || slices.Contains(got, presentertest.KindInitResult) {
				t.Errorf("kinds = %v, want no run opened and no file narrated", got)
			}
			after, err := os.ReadDir(folder)
			if err != nil {
				t.Fatal(err)
			}
			if len(after) != len(before) {
				t.Errorf("folder holds %v after a refusal, want it as before (%v)", after, before)
			}
		})
	}
}

// At the root of a repo that releases in parts, init still sets up the root, as it
// always has, never listing the parts: the root's .mint.toml is the one mint commit
// reads.
func TestInit_AtTheRoot_NeverChecksTheParts(t *testing.T) {
	t.Parallel()

	root := partRepo(t, map[string]string{"apps/v1": ""})
	f := runner.NewFakeRunner()
	seedRoot(f, root)
	rec := &presentertest.RecordingPresenter{}
	if err := engine.Init(t.Context(), engine.InitDeps{Presenter: rec, Runner: f}, engine.InitOptions{}); err != nil {
		t.Fatalf("Init returned unexpected error: %v", err)
	}

	if got := commandLines(f.Invocations()); !slices.Equal(got, []string{"git rev-parse --show-toplevel --show-prefix"}) {
		t.Errorf("commands ran = %q, want the folder read alone", got)
	}
	for _, path := range []string{configPath(root), shimPath(root)} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v, want it written at the root", path, err)
		}
	}
}

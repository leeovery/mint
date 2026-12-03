package engine_test

// This file pins mint init below the repo root: it sets up the folder it runs in as a
// releasable, writing both files there and naming the releasable in its run, and refuses
// a folder that can't be a releasable before writing anything or opening the run.

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mint/internal/engine"
	"mint/internal/initgen"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// seedFolder scripts init's read of where it runs: root, and dir below it with the
// trailing slash git prints.
func seedFolder(f *runner.FakeRunner, root, dir string) {
	f.SeedCall("git", []string{"rev-parse", "--show-toplevel", "--show-prefix"}, ScriptedOut(root+"\n"+dir+"/\n"))
}

// initIn runs init with opts in dir below root, the repo's tracked .mint.toml files
// tracked, under a home that holds root.
func initIn(t *testing.T, root, dir string, opts engine.InitOptions, tracked ...string) (*presentertest.RecordingPresenter, *runner.FakeRunner, error) {
	t.Helper()
	f := runner.NewFakeRunner()
	seedFolder(f, root, dir)
	var listed string
	for _, file := range tracked {
		listed += file + "\x00"
	}
	f.SeedCall("git", releasablesRead(root), ScriptedOut(listed))
	rec := &presentertest.RecordingPresenter{}
	deps := engine.InitDeps{Presenter: rec, Runner: f, MintVersion: "0.1.2", Home: filepath.Dir(root)}
	return rec, f, engine.Init(t.Context(), deps, opts)
}

// Below the root, init writes both files in the folder it runs in, never at the root,
// once the repo's releasables are listed; its run names the releasable and its folder.
func TestInit_InASubfolder_SetsUpAReleasableThere(t *testing.T) {
	t.Parallel()

	root := releasableRepo(t, map[string]string{"pipeline": ""})
	if err := os.MkdirAll(filepath.Join(root, "apps", "v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	rec, f, err := initIn(t, root, "apps/v1", engine.InitOptions{}, "pipeline/.mint.toml")
	if err != nil {
		t.Fatalf("Init returned unexpected error: %v", err)
	}

	releasable := filepath.Join(root, "apps", "v1")
	for _, path := range []string{configPath(releasable), shimPath(releasable)} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v, want it written in the releasable", path, err)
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

// A folder that can't be a releasable is refused on the init node in the resolver's words,
// with nothing written and no run opened: one inside a releasable, whether tracked or
// only on disk, and one holding a tracked releasable below it.
func TestInit_InAFolderThatCantBeAReleasable_Refuses(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		files   map[string]string
		dir     string
		tracked []string
		want    string
	}{
		{
			name:    "inside a tracked releasable",
			files:   map[string]string{"apps": ""},
			dir:     "apps/v1",
			tracked: []string{"apps/.mint.toml"},
			want:    "releasable apps/v1 sits inside releasable apps: a releasable can't hold another",
		},
		{
			name:  "inside a releasable only on disk",
			files: map[string]string{"apps": ""},
			dir:   "apps/v1",
			want:  "releasable apps/v1 sits inside releasable apps: a releasable can't hold another",
		},
		{
			name:    "above a tracked releasable",
			files:   map[string]string{"apps/v1": ""},
			dir:     "apps",
			tracked: []string{"apps/v1/.mint.toml"},
			want:    "releasable apps/v1 sits inside releasable apps: a releasable can't hold another",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := releasableRepo(t, tc.files)
			folder := filepath.Join(root, filepath.FromSlash(tc.dir))
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadDir(folder)
			if err != nil {
				t.Fatal(err)
			}

			rec, _, err := initIn(t, root, tc.dir, engine.InitOptions{}, tc.tracked...)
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

// At the root of a repo with releasables, init sets up the root's .mint.toml,
// the one mint commit reads, and writes no release shim, saying why: the root never
// releases there, so its shim could only be refused.
func TestInit_AtTheRootOfARepoWithReleasables_WritesTheConfigAlone(t *testing.T) {
	t.Parallel()

	root := releasableRepo(t, map[string]string{"apps/v1": ""})
	rec, f, err := initIn(t, root, "", engine.InitOptions{Force: true}, "apps/v1/.mint.toml")
	if err != nil {
		t.Fatalf("Init returned unexpected error: %v", err)
	}

	want := []string{"git rev-parse --show-toplevel --show-prefix", "git -C " + root + " ls-files -z -- :(top,glob)**/.mint.toml"}
	if got := commandLines(f.Invocations()); !slices.Equal(got, want) {
		t.Errorf("commands ran = %q, want %q", got, want)
	}
	if _, err := os.Stat(configPath(root)); err != nil {
		t.Errorf("%s: %v, want it written at the root", configPath(root), err)
	}
	if _, err := os.Stat(shimPath(root)); !os.IsNotExist(err) {
		t.Errorf("%s: %v, want no shim at the root", shimPath(root), err)
	}
	if got := initEvents(rec); !reflect.DeepEqual(got, []presenter.InitOutcome{
		{Action: presenter.InitCreated, Target: ".mint.toml"},
		{Action: presenter.InitSkipped, Target: "release", Reason: "this repo has releasables, each with its own release script"},
	}) {
		t.Errorf("outcomes = %+v, want the config created and the shim skipped saying why", got)
	}
	if got := warnings(rec); len(got) != 0 {
		t.Errorf("warnings = %+v, want none", got)
	}
}

// Below the root, a folder whose tag prefix can't form a tag name, its default from a
// folder named as no tag can be or one its .mint.toml sets, is set up with a warning
// naming the fix; a prefix that can stays quiet.
func TestInit_AReleasableWhosePrefixCantFormATag_WarnsToSetOne(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, dir, config string
		want              []presenter.Warning
	}{
		{
			name: "its folder's default", dir: "my app",
			want: []presenter.Warning{{Label: "init", Message: `the tag prefix "my app/v" can't form a git tag name: set [release].tag_prefix in my app/.mint.toml to one git can tag with`}},
		},
		{
			name: "an invalid prefix it sets", dir: "apps/v1", config: "[release]\ntag_prefix = \"apps v1/v\"\n",
			want: []presenter.Warning{{Label: "init", Message: `the tag prefix "apps v1/v" can't form a git tag name: set [release].tag_prefix in apps/v1/.mint.toml to one git can tag with`}},
		},
		{name: "a prefix it sets", dir: "my app", config: "[release]\ntag_prefix = \"my-app/v\"\n"},
		{name: "a folder a tag can carry", dir: "apps/v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := releasableRepo(t, map[string]string{"pipeline": ""})
			folder := filepath.Join(root, filepath.FromSlash(tc.dir))
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.config != "" {
				if err := os.WriteFile(configPath(folder), []byte(tc.config), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			rec, _, err := initIn(t, root, tc.dir, engine.InitOptions{}, "pipeline/.mint.toml")
			if err != nil {
				t.Fatalf("Init returned unexpected error: %v", err)
			}
			if got := warnings(rec); !slices.Equal(got, tc.want) {
				t.Errorf("warnings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The repo's first releasable ends the root releasing on its own, which init warns of once;
// a releasable beside others changes nothing for the root, and init says nothing.
func TestInit_TheReposFirstReleasable_WarnsTheRootNoLongerReleasesAlone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		tracked []string
		want    []presenter.Warning
	}{
		{name: "the first releasable", want: []presenter.Warning{{Label: "init", Message: "apps/v1 is now a releasable: the repo root no longer releases on its own"}}},
		{name: "a second releasable", tracked: []string{"pipeline/.mint.toml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := releasableRepo(t, map[string]string{"pipeline": ""})
			if err := os.MkdirAll(filepath.Join(root, "apps", "v1"), 0o755); err != nil {
				t.Fatal(err)
			}

			rec, _, err := initIn(t, root, "apps/v1", engine.InitOptions{}, tc.tracked...)
			if err != nil {
				t.Fatalf("Init returned unexpected error: %v", err)
			}
			if got := warnings(rec); !slices.Equal(got, tc.want) {
				t.Errorf("warnings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A folder's tag prefix must be free among the repo's releasables. With no .mint.toml yet
// it is the folder's default; one already there keeps its own, so init refuses where that
// clashes; under --force the file is about to become the template, which sets none, so
// the folder's default is checked in its place.
func TestInit_TheFoldersTagPrefixMustBeFree(t *testing.T) {
	t.Parallel()

	const claimsV1 = "[release]\ntag_prefix = \"apps/v1/v\"\n"
	const claimsV2 = "[release]\ntag_prefix = \"apps/v2/v\"\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		force bool
		want  string
	}{
		{
			name:  "no file yet, its default taken",
			files: map[string]string{"apps/v2": claimsV1},
			want:  `releasables apps/v1 and apps/v2 share the tag prefix "apps/v1/v": give one its own [release].tag_prefix`,
		},
		{
			name:  "its file's prefix taken",
			files: map[string]string{"apps/v1": claimsV2, "apps/v2": ""},
			want:  `releasables apps/v1 and apps/v2 share the tag prefix "apps/v2/v": give one its own [release].tag_prefix`,
		},
		{
			name:  "its file's prefix taken, under --force",
			files: map[string]string{"apps/v1": claimsV2, "apps/v2": ""},
			force: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := releasableRepo(t, tc.files)
			if err := os.MkdirAll(filepath.Join(root, "apps", "v1"), 0o755); err != nil {
				t.Fatal(err)
			}

			rec, _, err := initIn(t, root, "apps/v1", engine.InitOptions{Force: tc.force}, "apps/v2/.mint.toml")

			if tc.want == "" {
				if err != nil {
					t.Fatalf("Init returned unexpected error: %v", err)
				}
				if got := readFile(t, filepath.Join(root, "apps", "v1"), ".mint.toml"); got != initgen.MintTOML() {
					t.Errorf(".mint.toml = %q, want the template", got)
				}
				return
			}
			assertAbortNonZero(t, err)
			if got := initFailures(rec); len(got) != 1 || got[0].Message != tc.want {
				t.Errorf("StageFailed = %+v, want one init failure %q", got, tc.want)
			}
		})
	}
}

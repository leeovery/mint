package gitrepo_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"mint/internal/fsutil"
	"mint/internal/gitrepo"
	"mint/internal/runner"
)

// writeReleasables lays out a repo root holding a .mint.toml, with the given body, in
// each of the given slash folders ("" for the root).
func writeReleasables(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for dir, body := range files {
		folder := filepath.Join(root, filepath.FromSlash(dir))
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatalf("making %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(folder, ".mint.toml"), []byte(body), 0o644); err != nil {
			t.Fatalf("writing %s/.mint.toml: %v", dir, err)
		}
	}
	return root
}

func revParseArgs(start string) []string {
	args := []string{"rev-parse", "--show-toplevel", "--show-prefix"}
	if start != "" {
		return append([]string{"-C", start}, args...)
	}
	return args
}

func lsFilesArgs(root string) []string {
	return []string{"-C", root, "ls-files", "-z", "--", ":(top,glob)**/.mint.toml"}
}

func TestResolveReleasable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		files   map[string]string
		start   func(root string) string
		prefix  string
		tracked []string
		want    string
		wantErr error
		wantMsg string
	}{
		{
			name:  "a repo with no releasables and no config releases whole",
			files: map[string]string{},
			want:  "",
		},
		{
			name:    "a repo with only a root config releases whole",
			files:   map[string]string{"": ""},
			tracked: []string{".mint.toml"},
			want:    "",
		},
		{
			name:    "a subfolder with no config of its own walks up to the root",
			files:   map[string]string{"": ""},
			prefix:  "internal/engine/",
			tracked: []string{".mint.toml"},
			want:    "",
		},
		{
			name:    "a releasable is found from its own folder",
			files:   map[string]string{"apps/v1": "", "pipeline": ""},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			want:    "apps/v1",
		},
		{
			name:    "a releasable is found from a folder inside it",
			files:   map[string]string{"apps/v1": "", "pipeline": ""},
			prefix:  "apps/v1/Sources/App/",
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			want:    "apps/v1",
		},
		{
			name:    "the working directory, \".\", is handed to git as given, with no same-repo read",
			files:   map[string]string{"apps/v1": ""},
			start:   func(string) string { return "." },
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml"},
			want:    "apps/v1",
		},
		{
			// Any folder but "." may lie in another repo, so the same-repo read follows.
			name:    "another relative start is handed to git as given",
			files:   map[string]string{"apps/v1": ""},
			start:   func(string) string { return "../gitrepo" },
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml"},
			want:    "apps/v1",
		},
		{
			name:    "an absolute start is handed to git as given",
			files:   map[string]string{"apps/v1": ""},
			start:   func(root string) string { return filepath.Join(root, "apps", "v1") },
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml"},
			want:    "apps/v1",
		},
		{
			name:    "Ferry's layout releases a releasable beside a root config",
			files:   map[string]string{"": "", "apps/v1": "", "pipeline": ""},
			prefix:  "apps/v1/",
			tracked: []string{".mint.toml", "apps/v1/.mint.toml", "pipeline/.mint.toml"},
			want:    "apps/v1",
		},
		{
			name:    "a single-level releasable beside a root config is not inside the root",
			files:   map[string]string{"": "", "pipeline": ""},
			prefix:  "pipeline/stages/",
			tracked: []string{".mint.toml", "pipeline/.mint.toml"},
			want:    "pipeline",
		},
		{
			name:    "a releasable listed once per merge stage counts once",
			files:   map[string]string{"apps/v1": "", "pipeline": ""},
			tracked: []string{"apps/v1/.mint.toml", "apps/v1/.mint.toml", "apps/v1/.mint.toml", "pipeline/.mint.toml"},
			wantErr: gitrepo.RootWithReleasablesError{Releasables: []string{"apps/v1", "pipeline"}},
			wantMsg: "the repo root doesn't release on its own here: its releasables are apps/v1, pipeline; run mint in one of them, or pass --releasable",
		},
		{
			name:    "the root refuses where the repo has releasables and no root config",
			files:   map[string]string{"apps/v1": "", "pipeline": ""},
			tracked: []string{"pipeline/.mint.toml", "apps/v1/.mint.toml"},
			wantErr: gitrepo.RootWithReleasablesError{Releasables: []string{"apps/v1", "pipeline"}},
			wantMsg: "the repo root doesn't release on its own here: its releasables are apps/v1, pipeline; run mint in one of them, or pass --releasable",
		},
		{
			name:    "the root refuses where the repo has releasables beside a root config",
			files:   map[string]string{"": "", "apps/v1": "", "pipeline": ""},
			prefix:  "docs/",
			tracked: []string{".mint.toml", "apps/v1/.mint.toml", "pipeline/.mint.toml"},
			wantErr: gitrepo.RootWithReleasablesError{Releasables: []string{"apps/v1", "pipeline"}},
			wantMsg: "the repo root doesn't release on its own here: its releasables are apps/v1, pipeline; run mint in one of them, or pass --releasable",
		},
		{
			name:    "a releasable with a tracked releasable above it refuses",
			files:   map[string]string{"apps": "", "apps/v1": ""},
			prefix:  "apps/v1/",
			tracked: []string{"apps/.mint.toml", "apps/v1/.mint.toml"},
			wantErr: gitrepo.NestedReleasableError{Outer: "apps", Inner: "apps/v1"},
			wantMsg: "releasable apps/v1 sits inside releasable apps: a releasable can't hold another",
		},
		{
			name:    "a releasable with an untracked config above it refuses",
			files:   map[string]string{"apps": "", "apps/v1": ""},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml"},
			wantErr: gitrepo.NestedReleasableError{Outer: "apps", Inner: "apps/v1"},
			wantMsg: "releasable apps/v1 sits inside releasable apps: a releasable can't hold another",
		},
		{
			name:    "a releasable holding a tracked releasable below it refuses",
			files:   map[string]string{"apps": "", "apps/v1": ""},
			prefix:  "apps/",
			tracked: []string{"apps/.mint.toml", "apps/v1/.mint.toml"},
			wantErr: gitrepo.NestedReleasableError{Outer: "apps", Inner: "apps/v1"},
			wantMsg: "releasable apps/v1 sits inside releasable apps: a releasable can't hold another",
		},
		{
			name:    "a folder sharing a releasable's name prefix is not inside it",
			files:   map[string]string{"apps": "", "apps-legacy": ""},
			prefix:  "apps/",
			tracked: []string{"apps-legacy/.mint.toml", "apps/.mint.toml"},
			want:    "apps",
		},
		{
			name: "two explicit tag prefixes that match refuse",
			files: map[string]string{
				"apps/v1":  "[release]\ntag_prefix = \"ferry-v\"\n",
				"pipeline": "[release]\ntag_prefix = \"ferry-v\"\n",
			},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			wantErr: gitrepo.DuplicateTagPrefixError{Releasable: "apps/v1", Other: "pipeline", Prefix: "ferry-v"},
			wantMsg: `releasables apps/v1 and pipeline share the tag prefix "ferry-v": give one its own [release].tag_prefix`,
		},
		{
			name: "another releasable's explicit prefix matching this releasable's default refuses",
			files: map[string]string{
				"apps/v1":  "",
				"pipeline": "[release]\ntag_prefix = \"apps/v1/v\"\n",
			},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			wantErr: gitrepo.DuplicateTagPrefixError{Releasable: "apps/v1", Other: "pipeline", Prefix: "apps/v1/v"},
			wantMsg: `releasables apps/v1 and pipeline share the tag prefix "apps/v1/v": give one its own [release].tag_prefix`,
		},
		{
			name: "a prefix that extends another does not collide with it",
			files: map[string]string{
				"apps/v1":  "[release]\ntag_prefix = \"v\"\n",
				"pipeline": "[release]\ntag_prefix = \"vv\"\n",
			},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			want:    "apps/v1",
		},
		{
			name: "another releasable's unparseable config is skipped",
			files: map[string]string{
				"apps/v1":  "",
				"pipeline": "[release\ntag_prefix = \"apps/v1/v\"\n",
			},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "pipeline/.mint.toml"},
			want:    "apps/v1",
		},
		{
			name: "only this releasable's prefix is compared, never another pair",
			files: map[string]string{
				"apps/v1":  "",
				"design":   "[release]\ntag_prefix = \"shared-v\"\n",
				"pipeline": "[release]\ntag_prefix = \"shared-v\"\n",
			},
			prefix:  "apps/v1/",
			tracked: []string{"apps/v1/.mint.toml", "design/.mint.toml", "pipeline/.mint.toml"},
			want:    "apps/v1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := writeReleasables(t, tc.files)
			start := ""
			if tc.start != nil {
				start = tc.start(root)
			}
			r := runner.NewFakeRunner()
			r.SeedCall("git", revParseArgs(start), runner.ScriptedCall{Result: runner.Result{Stdout: root + "\n" + tc.prefix + "\n"}})
			wantArgv := [][]string{revParseArgs(start)}
			// "." is the working directory itself, so its repo is the caller's by definition.
			if start != "" && start != "." {
				r.SeedCall("git", callerRootArgs, runner.ScriptedCall{Result: runner.Result{Stdout: root + "\n"}})
				wantArgv = append(wantArgv, callerRootArgs)
			}
			listing := ""
			for _, file := range tc.tracked {
				listing += file + "\x00"
			}
			r.SeedCall("git", lsFilesArgs(root), runner.ScriptedCall{Result: runner.Result{Stdout: listing}})
			wantArgv = append(wantArgv, lsFilesArgs(root))

			releasable, err := resolveAndCheck(t.Context(), r, start)

			if tc.wantErr != nil {
				if !reflect.DeepEqual(err, tc.wantErr) {
					t.Fatalf("error = %#v, want %#v", err, tc.wantErr)
				}
				if err.Error() != tc.wantMsg {
					t.Errorf("message = %q, want %q", err.Error(), tc.wantMsg)
				}
			} else {
				if err != nil {
					t.Fatalf("ResolveReleasable returned unexpected error: %v", err)
				}
				if want := (gitrepo.Releasable{Root: root, Dir: tc.want}); releasable != want {
					t.Errorf("releasable = %+v, want %+v", releasable, want)
				}
			}
			assertArgv(t, r, wantArgv...)
		})
	}
}

// resolveAndCheck locates the releasable from start, then checks it can release, as a
// release does.
func resolveAndCheck(ctx context.Context, r runner.CommandRunner, start string) (gitrepo.Releasable, error) {
	releasable, err := gitrepo.ResolveReleasable(ctx, r, start)
	if err != nil {
		return gitrepo.Releasable{}, err
	}
	if err := gitrepo.CheckReleasable(ctx, r, releasable); err != nil {
		return gitrepo.Releasable{}, err
	}
	return releasable, nil
}

// Locating a releasable reads only where it is; checking it lists the repo's releasables
// and refuses it there, so a caller can act on the located releasable between the two.
func TestResolveReleasable_LocatesWithoutChecking(t *testing.T) {
	t.Parallel()

	root := writeReleasables(t, map[string]string{"apps": "", "apps/v1": ""})
	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(""), runner.ScriptedCall{Result: runner.Result{Stdout: root + "\napps/v1/\n"}})
	r.SeedCall("git", lsFilesArgs(root), runner.ScriptedCall{Result: runner.Result{Stdout: "apps/.mint.toml\x00apps/v1/.mint.toml\x00"}})

	releasable, err := gitrepo.ResolveReleasable(t.Context(), r, "")
	if err != nil {
		t.Fatalf("ResolveReleasable returned unexpected error: %v", err)
	}
	if want := (gitrepo.Releasable{Root: root, Dir: "apps/v1"}); releasable != want {
		t.Errorf("releasable = %+v, want %+v", releasable, want)
	}
	assertArgv(t, r, revParseArgs(""))

	err = gitrepo.CheckReleasable(t.Context(), r, releasable)
	if want := (gitrepo.NestedReleasableError{Outer: "apps", Inner: "apps/v1"}); !reflect.DeepEqual(err, want) {
		t.Errorf("error = %#v, want %#v", err, want)
	}
	assertArgv(t, r, revParseArgs(""), lsFilesArgs(root))
}

// The folder mint runs in is the releasable, with no walk up to the .mint.toml above it:
// the folder mint init sets up. At the root it is the root.
func TestResolveFolder_IsTheFolderMintRunsIn(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, prefix, want string
	}{
		{name: "the root", prefix: "", want: ""},
		{name: "a folder below a releasable", prefix: "apps/v1/src/", want: "apps/v1/src"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := writeReleasables(t, map[string]string{"apps/v1": ""})
			r := runner.NewFakeRunner()
			r.SeedCall("git", revParseArgs(""), runner.ScriptedCall{Result: runner.Result{Stdout: root + "\n" + tc.prefix + "\n"}})

			releasable, err := gitrepo.ResolveFolder(t.Context(), r)
			if err != nil {
				t.Fatalf("ResolveFolder returned unexpected error: %v", err)
			}
			if want := (gitrepo.Releasable{Root: root, Dir: tc.want}); releasable != want {
				t.Errorf("releasable = %+v, want %+v", releasable, want)
			}
			assertArgv(t, r, revParseArgs(""))
		})
	}
}

func TestResolveFolder_OutsideARepositoryIsErrNotARepository(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(""), runner.ScriptedCall{Err: errors.New("exit status 128")})

	if _, err := gitrepo.ResolveFolder(t.Context(), r); !errors.Is(err, gitrepo.ErrNotARepository) {
		t.Errorf("error = %v, want it to match ErrNotARepository", err)
	}
}

// A folder's own tag prefix is its .mint.toml's, or its folder's default where it holds
// none yet; CheckFresh takes the default whatever the file says, as for a folder about
// to get the template. Another releasable's missing file is still skipped.
func TestReleasables_TagPrefixOfAFolder(t *testing.T) {
	t.Parallel()

	const claimsV1 = "[release]\ntag_prefix = \"apps/v1/v\"\n"
	const claimsV2 = "[release]\ntag_prefix = \"apps/v2/v\"\n"
	clash := func(other string) error {
		return gitrepo.DuplicateTagPrefixError{Releasable: "apps/v1", Other: other, Prefix: "apps/v1/v"}
	}
	for _, tc := range []struct {
		name    string
		files   map[string]string
		tracked string
		fresh   bool
		want    error
	}{
		{name: "no file yet, its default another releasable claims", files: map[string]string{"pipeline": claimsV1}, tracked: "pipeline/.mint.toml\x00", want: clash("pipeline")},
		{name: "no file yet, its default free", files: map[string]string{"pipeline": ""}, tracked: "pipeline/.mint.toml\x00"},
		{name: "a tracked releasable whose file is gone is skipped", files: map[string]string{}, tracked: "pipeline/.mint.toml\x00"},
		{name: "its file's prefix another releasable claims", files: map[string]string{"apps/v1": claimsV2, "apps/v2": ""}, tracked: "apps/v2/.mint.toml\x00", want: gitrepo.DuplicateTagPrefixError{Releasable: "apps/v1", Other: "apps/v2", Prefix: "apps/v2/v"}},
		{name: "fresh, its file's clashing prefix set aside", files: map[string]string{"apps/v1": claimsV2, "apps/v2": ""}, tracked: "apps/v2/.mint.toml\x00", fresh: true},
		{name: "fresh, its default another releasable claims", files: map[string]string{"apps/v1": claimsV2, "pipeline": claimsV1}, tracked: "pipeline/.mint.toml\x00", fresh: true, want: clash("pipeline")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := writeReleasables(t, tc.files)
			r := runner.NewFakeRunner()
			r.SeedCall("git", lsFilesArgs(root), runner.ScriptedCall{Result: runner.Result{Stdout: tc.tracked}})
			releasables, err := gitrepo.ListReleasables(t.Context(), r, root)
			if err != nil {
				t.Fatalf("ListReleasables returned unexpected error: %v", err)
			}

			releasable := gitrepo.Releasable{Root: root, Dir: "apps/v1"}
			check := releasables.Check
			if tc.fresh {
				check = releasables.CheckFresh
			}
			if err := check(releasable); !reflect.DeepEqual(err, tc.want) {
				t.Errorf("error = %#v, want %#v", err, tc.want)
			}
		})
	}
}

// ListReleasables says whether the repo has any releasables.
func TestListReleasables_None(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		tracked string
		want    bool
	}{
		{tracked: "", want: true},
		{tracked: ".mint.toml\x00", want: true},
		{tracked: "pipeline/.mint.toml\x00", want: false},
	} {
		r := runner.NewFakeRunner()
		r.SeedCall("git", lsFilesArgs("/repo"), runner.ScriptedCall{Result: runner.Result{Stdout: tc.tracked}})
		releasables, err := gitrepo.ListReleasables(t.Context(), r, "/repo")
		if err != nil {
			t.Fatalf("ListReleasables returned unexpected error: %v", err)
		}
		if got := releasables.None(); got != tc.want {
			t.Errorf("tracked %q: None() = %v, want %v", tc.tracked, got, tc.want)
		}
	}
}

// callerRootArgs reads the working directory's repo root, asked only where a start is
// given.
var callerRootArgs = []string{"rev-parse", "--show-toplevel"}

func TestResolveReleasable_AStartInAnotherRepoRefuses(t *testing.T) {
	t.Parallel()

	ferry := writeReleasables(t, map[string]string{"apps/v1": ""})
	start := filepath.Join(ferry, "apps", "v1")
	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(start), runner.ScriptedCall{Result: runner.Result{Stdout: ferry + "\napps/v1/\n"}})
	r.SeedCall("git", callerRootArgs, runner.ScriptedCall{Result: runner.Result{Stdout: "/Users/dev/Code/mint\n"}})

	_, err := gitrepo.ResolveReleasable(t.Context(), r, start)

	if want := (gitrepo.OtherRepoError{Start: start, Root: ferry}); !reflect.DeepEqual(err, want) {
		t.Fatalf("error = %#v, want %#v", err, want)
	}
	if want := "--releasable " + start + " is in another repo (" + ferry + "): run mint from inside it"; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
	assertArgv(t, r, revParseArgs(start), callerRootArgs)
}

func TestResolveReleasable_AStartFromOutsideAnyRepoIsErrNotARepository(t *testing.T) {
	t.Parallel()

	ferry := writeReleasables(t, map[string]string{"apps/v1": ""})
	start := filepath.Join(ferry, "apps", "v1")
	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(start), runner.ScriptedCall{Result: runner.Result{Stdout: ferry + "\napps/v1/\n"}})
	r.SeedCall("git", callerRootArgs, runner.ScriptedCall{
		Result: runner.Result{ExitCode: 128, Stderr: "fatal: not a git repository (or any of the parent directories): .git\n"},
		Err:    errors.New("exit status 128"),
	})

	_, err := gitrepo.ResolveReleasable(t.Context(), r, start)

	if !errors.Is(err, gitrepo.ErrNotARepository) {
		t.Errorf("error = %v, want it to match ErrNotARepository", err)
	}
}

// A start in no repository at all says so in the folder's name, not git's words.
func TestResolveReleasable_AStartInNoRepoSaysSo(t *testing.T) {
	t.Parallel()

	start := t.TempDir()
	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(start), runner.ScriptedCall{
		Result: runner.Result{ExitCode: 128, Stderr: "fatal: not a git repository (or any of the parent directories): .git\n"},
		Err:    errors.New("exit status 128"),
	})

	_, err := gitrepo.ResolveReleasable(t.Context(), r, start)

	if want := (gitrepo.StartOutsideRepoError{Start: start}); !reflect.DeepEqual(err, want) {
		t.Fatalf("error = %#v, want %#v", err, want)
	}
	if want := "--releasable " + start + " is not inside a git repository"; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
	if !errors.Is(err, gitrepo.ErrNotARepository) {
		t.Errorf("error = %v, want it to match ErrNotARepository", err)
	}
}

// Any other refusal of git's at the start, such as dubious ownership, names the folder
// git refused and carries git's stderr verbatim, never claiming the folder is in no
// repository.
func TestResolveReleasable_AStartGitRefusesOtherwiseCarriesGitsStderr(t *testing.T) {
	t.Parallel()

	start := t.TempDir()
	stderr := "fatal: detected dubious ownership in repository at '" + start + "'"
	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(start), runner.ScriptedCall{
		Result: runner.Result{ExitCode: 128, Stderr: stderr + "\n"},
		Err:    errors.New("exit status 128"),
	})

	_, err := gitrepo.ResolveReleasable(t.Context(), r, start)

	var refused *gitrepo.StartRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("error = %#v, want a *StartRefusedError", err)
	}
	if want := "git refused to read --releasable " + start; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "not a git repository") || errors.Is(err, gitrepo.ErrNotARepository) {
		t.Errorf("error = %v, want no claim the folder is in no repository", err)
	}
	if refused.Stderr != stderr+"\n" {
		t.Errorf("Stderr = %q, want git's %q verbatim", refused.Stderr, stderr+"\n")
	}
}

// A start below the root that names no releasable, its walk reaching the root, says so
// where the repo has releasables, naming them; in a repo released whole it walks to the
// root, as any folder of the repo does.
func TestResolveReleasable_AStartThatNamesNoReleasable(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		tracked string
		refused bool
	}{
		{name: "in a repo with releasables", tracked: "apps/v1/.mint.toml\x00", refused: true},
		{name: "in a repo released whole", tracked: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := writeReleasables(t, map[string]string{"apps/v1": ""})
			start := filepath.Join(root, "pipeline")
			if err := os.MkdirAll(start, 0o755); err != nil {
				t.Fatal(err)
			}
			r := runner.NewFakeRunner()
			r.SeedCall("git", revParseArgs(start), runner.ScriptedCall{Result: runner.Result{Stdout: root + "\npipeline/\n"}})
			r.SeedCall("git", callerRootArgs, runner.ScriptedCall{Result: runner.Result{Stdout: root + "\n"}})
			r.SeedCall("git", lsFilesArgs(root), runner.ScriptedCall{Result: runner.Result{Stdout: tc.tracked}})

			releasable, err := gitrepo.ResolveReleasable(t.Context(), r, start)

			if !tc.refused {
				if err != nil || releasable != (gitrepo.Releasable{Root: root}) {
					t.Errorf("ResolveReleasable = %+v, %v, want the root", releasable, err)
				}
				return
			}
			want := gitrepo.NotReleasableError{Start: start, Releasables: []string{"apps/v1"}}
			if !reflect.DeepEqual(err, want) {
				t.Fatalf("error = %#v, want %#v", err, want)
			}
			if msg := "--releasable " + start + " holds no .mint.toml: this repo's releasables are apps/v1, so pass one of them"; err.Error() != msg {
				t.Errorf("message = %q, want %q", err.Error(), msg)
			}
		})
	}
}

func TestResolveReleasable_ACancelledReadStaysACancel(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(""), runner.ScriptedCall{Err: context.Canceled})

	_, err := gitrepo.ResolveReleasable(t.Context(), r, "")

	if !errors.Is(err, context.Canceled) || !errors.Is(err, gitrepo.ErrNotARepository) {
		t.Errorf("error = %v, want it to match both context.Canceled and ErrNotARepository", err)
	}
}

func TestCheckReleasable_TheRefusalsMatchByType(t *testing.T) {
	t.Parallel()

	root := writeReleasables(t, map[string]string{"apps": "", "apps/v1": ""})
	r := runner.NewFakeRunner()
	r.SeedCall("git", lsFilesArgs(root), runner.ScriptedCall{Result: runner.Result{Stdout: "apps/.mint.toml\x00apps/v1/.mint.toml\x00"}})

	err := gitrepo.CheckReleasable(t.Context(), r, gitrepo.Releasable{Root: root, Dir: "apps/v1"})

	var nested gitrepo.NestedReleasableError
	if !errors.As(fmt.Errorf("resolving the releasable: %w", err), &nested) || nested.Outer != "apps" || nested.Inner != "apps/v1" {
		t.Errorf("error = %v, want a NestedReleasableError naming apps and apps/v1 through a wrap", err)
	}
}

func TestResolveReleasable_AStartThatIsNotADirectoryRefusesBeforeGitRuns(t *testing.T) {
	t.Parallel()

	root := writeReleasables(t, map[string]string{"": ""})
	tests := []struct {
		name  string
		start string
	}{
		{"a folder that does not exist", filepath.Join(root, "apps", "v9")},
		{"a file", filepath.Join(root, ".mint.toml")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()

			_, err := gitrepo.ResolveReleasable(t.Context(), r, tc.start)

			if want := (gitrepo.StartNotDirectoryError{Start: tc.start}); !reflect.DeepEqual(err, want) {
				t.Fatalf("error = %#v, want %#v", err, want)
			}
			if want := tc.start + " is not a directory"; err.Error() != want {
				t.Errorf("message = %q, want %q", err.Error(), want)
			}
			if invs := r.Invocations(); len(invs) != 0 {
				t.Errorf("invocations = %+v, want none", invs)
			}
		})
	}
}

func TestResolveReleasable_AStartThatCannotBeReadIsWrappedNotCalledMissing(t *testing.T) {
	t.Parallel()

	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatalf("making the locked folder: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	start := filepath.Join(locked, "apps")
	if _, err := os.Stat(start); !errors.Is(err, fs.ErrPermission) {
		t.Skipf("stat through a locked folder gave %v, not a permission error (running as root?)", err)
	}
	r := runner.NewFakeRunner()

	_, err := gitrepo.ResolveReleasable(t.Context(), r, start)

	var notDir gitrepo.StartNotDirectoryError
	if errors.As(err, &notDir) || !errors.Is(err, fs.ErrPermission) || !strings.HasPrefix(err.Error(), "reading "+start+": ") {
		t.Errorf("error = %v, want the stat failure wrapped with the path", err)
	}
	if invs := r.Invocations(); len(invs) != 0 {
		t.Errorf("invocations = %+v, want none", invs)
	}
}

func TestResolveReleasable_OutsideARepositoryIsErrNotARepository(t *testing.T) {
	t.Parallel()

	start := t.TempDir()
	r := runner.NewFakeRunner()
	r.SeedCall("git", revParseArgs(start), runner.ScriptedCall{
		Result: runner.Result{ExitCode: 128, Stderr: "fatal: not a git repository (or any of the parent directories): .git\n"},
		Err:    errors.New("exit status 128"),
	})

	releasable, err := gitrepo.ResolveReleasable(t.Context(), r, start)

	if !errors.Is(err, gitrepo.ErrNotARepository) {
		t.Errorf("error = %v, want it to match ErrNotARepository", err)
	}
	if releasable != (gitrepo.Releasable{}) {
		t.Errorf("releasable = %+v, want the zero Releasable", releasable)
	}
	assertArgv(t, r, revParseArgs(start))
}

func TestCheckReleasable_AFailedReleasablesListingFailsTheCheck(t *testing.T) {
	t.Parallel()

	root := writeReleasables(t, map[string]string{})
	r := runner.NewFakeRunner()
	listErr := errors.New("exit status 128")
	r.SeedCall("git", lsFilesArgs(root), runner.ScriptedCall{Result: runner.Result{ExitCode: 128}, Err: listErr})

	err := gitrepo.CheckReleasable(t.Context(), r, gitrepo.Releasable{Root: root})

	if !errors.Is(err, listErr) || !strings.HasPrefix(err.Error(), "listing the repo's releasables: ") {
		t.Errorf("error = %v, want the listing's failure wrapped", err)
	}
}

func assertArgv(t *testing.T, r *runner.FakeRunner, want ...[]string) {
	t.Helper()
	invs := r.Invocations()
	if len(invs) != len(want) {
		t.Fatalf("invocations = %+v, want %d", invs, len(want))
	}
	for i, inv := range invs {
		if inv.Name != "git" || !slices.Equal(inv.Args, want[i]) {
			t.Errorf("invocation %d = %s %v, want git %v", i, inv.Name, inv.Args, want[i])
		}
	}
}

func TestReleasable_Paths(t *testing.T) {
	t.Parallel()

	root := gitrepo.Releasable{Root: "/repo"}
	releasable := gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}

	if !root.IsRoot() || releasable.IsRoot() {
		t.Errorf("IsRoot = %v, %v; want true for the root, false for a releasable", root.IsRoot(), releasable.IsRoot())
	}
	if got, want := root.Abs(), "/repo"; got != want {
		t.Errorf("root Abs = %q, want %q", got, want)
	}
	// The root's folder is its root as given, uncleaned and in git's slashes, so the
	// caches a repo released whole is keyed by carry on.
	for _, given := range []string{"/repo/", "C:/repo"} {
		if got := (gitrepo.Releasable{Root: given}).Abs(); got != given {
			t.Errorf("root %q Abs = %q, want it byte for byte", given, got)
		}
	}
	if got, want := releasable.Abs(), filepath.FromSlash("/repo/apps/v1"); got != want {
		t.Errorf("releasable Abs = %q, want %q", got, want)
	}
	repoPaths := []struct {
		releasable gitrepo.Releasable
		rel        string
		want       string
	}{
		{root, "CHANGELOG.md", "CHANGELOG.md"},
		{root, "./VERSION", "./VERSION"},
		{releasable, "CHANGELOG.md", "apps/v1/CHANGELOG.md"},
		{releasable, "Sources/App.swift", "apps/v1/Sources/App.swift"},
	}
	for _, tc := range repoPaths {
		if got := tc.releasable.RepoPath(tc.rel); got != tc.want {
			t.Errorf("%+v RepoPath(%q) = %q, want %q", tc.releasable, tc.rel, got, tc.want)
		}
	}

	inside := []struct {
		releasable gitrepo.Releasable
		repoPath   string
		wantRel    string
		wantIn     bool
	}{
		{root, "pipeline/main.go", "pipeline/main.go", true},
		{releasable, "apps/v1", "", true},
		{releasable, "apps/v1/CHANGELOG.md", "CHANGELOG.md", true},
		{releasable, "apps/v1/Sources/App.swift", "Sources/App.swift", true},
		{releasable, "apps/v10/CHANGELOG.md", "", false},
		{releasable, "apps", "", false},
		{releasable, "CHANGELOG.md", "", false},
	}
	for _, tc := range inside {
		if got := tc.releasable.Contains(tc.repoPath); got != tc.wantIn {
			t.Errorf("%+v Contains(%q) = %v, want %v", tc.releasable, tc.repoPath, got, tc.wantIn)
		}
		rel, ok := tc.releasable.Within(tc.repoPath)
		if rel != tc.wantRel || ok != tc.wantIn {
			t.Errorf("%+v Within(%q) = %q, %v; want %q, %v", tc.releasable, tc.repoPath, rel, ok, tc.wantRel, tc.wantIn)
		}
	}
}

// A repo released whole keeps the cache name it has always had; a releasable's is its own,
// never a repo's nor another releasable's, however the folder names line up.
func TestReleasable_Scope(t *testing.T) {
	t.Parallel()

	root := filepath.FromSlash("/code/app")
	if got, want := (gitrepo.Releasable{Root: root}).Scope(), fsutil.RepoScope(root); got != want {
		t.Errorf("root Scope = %q, want RepoScope's %q byte for byte", got, want)
	}
	if got, want := (gitrepo.Releasable{Root: root, Dir: "apps/v1"}).Scope(), "@-code-app@apps%2Fv1"; got != want {
		t.Errorf("releasable Scope = %q, want %q", got, want)
	}

	distinct := []struct {
		name string
		a, b gitrepo.Releasable
	}{
		{"a releasable and a sibling repo named for it", gitrepo.Releasable{Root: root, Dir: "pipeline"}, gitrepo.Releasable{Root: filepath.FromSlash("/code/app-pipeline")}},
		{"a releasable and a repo whose folder holds the @", gitrepo.Releasable{Root: root, Dir: "pipeline"}, gitrepo.Releasable{Root: filepath.FromSlash("/code/app@pipeline")}},
		{"a nested folder and a dashed one", gitrepo.Releasable{Root: root, Dir: "apps/v1"}, gitrepo.Releasable{Root: root, Dir: "apps-v1"}},
		{"a folder holding the @ and a root holding it", gitrepo.Releasable{Root: root, Dir: "a@b"}, gitrepo.Releasable{Root: filepath.FromSlash("/code/app@a"), Dir: "b"}},
		{"a releasable and its repo", gitrepo.Releasable{Root: root, Dir: "pipeline"}, gitrepo.Releasable{Root: root}},
	}
	for _, tc := range distinct {
		if tc.a.Scope() == tc.b.Scope() {
			t.Errorf("%s: %+v and %+v share the Scope %q", tc.name, tc.a, tc.b, tc.a.Scope())
		}
	}
}

// A releasable's Scope is one path component, so one that runs past 200 bytes is cut to
// them: as much of it as fits, never splitting a character, then "#" and 16 hex digits of
// its hash, which tell apart two cut ones that start alike. One of 200 bytes is whole.
func TestReleasable_Scope_ALongReleasablesNameIsCutToFit(t *testing.T) {
	t.Parallel()

	const longest = 200
	root := filepath.FromSlash("/code/app")
	prefix := "@" + fsutil.RepoScope(root) + "@"
	whole := gitrepo.Releasable{Root: root, Dir: strings.Repeat("a", longest-len(prefix))}
	if got, want := whole.Scope(), prefix+whole.Dir; got != want {
		t.Errorf("Scope of %d bytes = %q, want it whole, %q", longest, got, want)
	}

	hashed := regexp.MustCompile(`#[0-9a-f]{16}$`)
	deep := strings.Repeat("apps/", 60)
	accented := filepath.FromSlash("/code/x" + strings.Repeat("é", 120))
	for _, tc := range []struct {
		name       string
		releasable gitrepo.Releasable
		startsWith string
	}{
		{"a folder one byte past", gitrepo.Releasable{Root: root, Dir: whole.Dir + "a"}, prefix + whole.Dir[:longest-len(prefix)-17]},
		{"a deep folder whose slashes escape", gitrepo.Releasable{Root: root, Dir: deep + "v1"}, prefix + "apps%2Fapps%2F"},
		{"a long root of two-byte letters", gitrepo.Releasable{Root: accented, Dir: "v1"}, "@-code-xé"},
	} {
		got := tc.releasable.Scope()
		if len(got) > longest || !utf8.ValidString(got) || !hashed.MatchString(got) || !strings.HasPrefix(got, tc.startsWith) {
			t.Errorf("%s: Scope = %q (%d bytes), want valid UTF-8 of at most %d bytes starting %q and ending # and 16 hex digits", tc.name, got, len(got), longest, tc.startsWith)
		}
	}

	a, b := gitrepo.Releasable{Root: root, Dir: deep + "v1"}, gitrepo.Releasable{Root: root, Dir: deep + "v2"}
	if a.Scope() == b.Scope() {
		t.Errorf("%q and %q share the Scope %q", a.Dir, b.Dir, a.Scope())
	}
}

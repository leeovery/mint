package config_test

import (
	"path"
	"testing"

	"mint/internal/config"
)

// pushBranchWhere is each place a .mint.toml loads from: the root, through Load, and a
// releasable's folder, through LoadReleasable.
var pushBranchWhere = []struct {
	name string
	dir  string
}{
	{"root", ""},
	{"releasable", "apps/v1"},
}

// loadAt writes body as dir's .mint.toml under a fresh root and loads it.
func loadAt(t *testing.T, dir, body string) (config.Config, error) {
	t.Helper()
	root := t.TempDir()
	writeReleasableConfig(t, root, dir, body)
	return config.LoadReleasable(root, dir)
}

// push_branch is true by default, at the root and in a releasable, with a file and
// without one.
func TestLoad_PushBranchDefaultsToTrue(t *testing.T) {
	t.Parallel()

	for _, where := range pushBranchWhere {
		t.Run(where.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := loadAt(t, where.dir, "[release]\ntag_prefix = \"v\"\n")
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if !cfg.Release.PushBranch {
				t.Error("PushBranch = false with no push_branch written, want true")
			}

			absent, err := config.LoadReleasable(t.TempDir(), where.dir)
			if err != nil {
				t.Fatalf("load with no file: %v", err)
			}
			if !absent.Release.PushBranch {
				t.Error("PushBranch = false with no .mint.toml, want true")
			}
		})
	}
}

// push_branch = false loads beside changelog = false and no version file, and is
// carried as written.
func TestLoad_PushBranchFalseWithNothingToCommitLoads(t *testing.T) {
	t.Parallel()

	for _, where := range pushBranchWhere {
		t.Run(where.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := loadAt(t, where.dir, "[release]\npush_branch = false\nchangelog = false\n")
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.Release.PushBranch {
				t.Error("PushBranch = true, want false as written")
			}
			if cfg.Release.Changelog {
				t.Error("Changelog = true, want false as written")
			}
		})
	}
}

// push_branch = false is refused beside anything that needs a commit on the release
// branch, the changelog on by default included, the message naming the settings and why.
func TestLoad_PushBranchFalseRefusedBesideACommit(t *testing.T) {
	t.Parallel()

	const why = " — the changelog needs a commit on the release branch, which takes no pushes"
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "the changelog on by default",
			body: "[release]\npush_branch = false\n",
			want: "release.push_branch = false needs release.changelog = false" + why,
		},
		{
			name: "the changelog written on",
			body: "[release]\npush_branch = false\nchangelog = true\n",
			want: "release.push_branch = false needs release.changelog = false" + why,
		},
		{
			name: "a version file",
			body: "[release]\npush_branch = false\nchangelog = false\nversion_file = \"VERSION\"\n",
			want: "release.push_branch = false needs no release.version_file — the version file needs a commit on the release branch, which takes no pushes",
		},
		{
			name: "both",
			body: "[release]\npush_branch = false\nversion_file = \"VERSION\"\n",
			want: "release.push_branch = false needs release.changelog = false and no release.version_file — the changelog and the version file each need a commit on the release branch, which takes no pushes",
		},
	}
	for _, where := range pushBranchWhere {
		for _, tc := range cases {
			t.Run(where.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()

				_, err := loadAt(t, where.dir, tc.body)
				want := "invalid " + path.Join(where.dir, ".mint.toml") + ": " + tc.want
				if err == nil || err.Error() != want {
					t.Errorf("load error = %v, want %q", err, want)
				}
			})
		}
	}
}

// push_branch = true is the default spelled out: it loads beside the changelog and a
// version file.
func TestLoad_PushBranchTrueLoadsBesideACommit(t *testing.T) {
	t.Parallel()

	cfg, err := loadAt(t, "", "[release]\npush_branch = true\nversion_file = \"VERSION\"\n")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Release.PushBranch {
		t.Error("PushBranch = false, want true as written")
	}
}

// A push_branch that is no boolean fails loud naming the key and its type.
func TestLoad_PushBranchNotABoolean(t *testing.T) {
	t.Parallel()

	for _, where := range pushBranchWhere {
		t.Run(where.name, func(t *testing.T) {
			t.Parallel()

			_, err := loadAt(t, where.dir, "[release]\npush_branch = \"no\"\n")
			want := "invalid " + path.Join(where.dir, ".mint.toml") + ": release.push_branch must be a boolean"
			if err == nil || err.Error() != want {
				t.Errorf("load error = %v, want %q", err, want)
			}
		})
	}
}

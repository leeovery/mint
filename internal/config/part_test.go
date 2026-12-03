package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mint/internal/config"
)

// writePartConfig writes body to {root}/{dir}/.mint.toml, making the folder.
func writePartConfig(t *testing.T, root, dir, body string) {
	t.Helper()
	folder := filepath.Join(root, filepath.FromSlash(dir))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatalf("making %s: %v", dir, err)
	}
	writeConfig(t, folder, body)
}

func TestLoadPart_AtTheRootIsLoad(t *testing.T) {
	t.Parallel()

	bodies := map[string]string{
		"an absent file":                       "",
		"a commit table":                       "[commit]\ncontext = \"x\"\n",
		"paths that climb out":                 "diff_exclude = [\"../x\"]\n[release]\nversion_file = \"/etc/VERSION\"\nprompt = \"../p.md\"\n",
		"an unset tag prefix":                  "[release]\npublish = false\n",
		"a strict error":                       "[release]\nnope = 1\n",
		"a type error":                         "max_prompt_bytes = \"big\"\n",
		"a bad on_notes_failure":               "[release]\non_notes_failure = \"shrug\"\n",
		"a hook of the wrong shape":            "[release.hooks]\npre_tag = 3\n",
		"an ai_command naming no program":      "ai_command = \"''\"\n",
		"a max_prompt_bytes of zero":           "max_prompt_bytes = 0\n",
		"an explicit tag prefix and keep list": "[release]\ntag_prefix = \"x/v\"\ndiff_keep = [\"a\"]\n",
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if name != "an absent file" {
				writeConfig(t, root, body)
			}

			want, wantErr := config.Load(root)
			got, gotErr := config.LoadPart(root, "")

			if !reflect.DeepEqual(got, want) {
				t.Errorf("LoadPart = %+v, want Load's %+v", got, want)
			}
			if (gotErr == nil) != (wantErr == nil) || (gotErr != nil && gotErr.Error() != wantErr.Error()) {
				t.Errorf("LoadPart error = %v, want Load's %v", gotErr, wantErr)
			}
		})
	}
}

func TestLoadPart_TagPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body *string
		want string
	}{
		{"an absent file takes the part default", nil, "apps/v1/v"},
		{"an unset key takes the part default", ptr("[release]\npublish = false\n"), "apps/v1/v"},
		{"an explicit v stays v", ptr("[release]\ntag_prefix = \"v\"\n"), "v"},
		{"an explicit empty prefix stays empty", ptr("[release]\ntag_prefix = \"\"\n"), ""},
		{"an explicit prefix is used", ptr("[release]\ntag_prefix = \"ferry-ios-v\"\n"), "ferry-ios-v"},
		{"a dotted key is explicit", ptr("release.tag_prefix = \"v\"\n"), "v"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if tc.body != nil {
				writePartConfig(t, root, "apps/v1", *tc.body)
			}

			cfg, err := config.LoadPart(root, "apps/v1")
			if err != nil {
				t.Fatalf("LoadPart returned unexpected error: %v", err)
			}
			if cfg.Release.TagPrefix != tc.want {
				t.Errorf("TagPrefix = %q, want %q", cfg.Release.TagPrefix, tc.want)
			}
		})
	}
}

func TestLoadPart_Refusals(t *testing.T) {
	t.Parallel()

	const commitMsg = "invalid apps/v1/.mint.toml: [commit] is not valid in a part — commits cover the whole repo and read only the root's .mint.toml"
	tests := []struct {
		name string
		body string
		want string
	}{
		{"a commit table", "[commit]\ncontext = \"x\"\n", commitMsg},
		{"an empty commit table", "[commit]\n", commitMsg},
		{"a dotted commit key", "commit.prompt = \"p.md\"\n", commitMsg},
		{
			"a version file that climbs out", "[release]\nversion_file = \"../VERSION\"\n",
			`invalid apps/v1/.mint.toml: release.version_file "../VERSION" must be relative to the part's folder and stay inside it`,
		},
		{
			"an absolute version file", "[release]\nversion_file = \"/etc/VERSION\"\n",
			`invalid apps/v1/.mint.toml: release.version_file "/etc/VERSION" must be relative to the part's folder and stay inside it`,
		},
		{
			"a prompt with a .. segment inside it", "[release]\nprompt = \"docs/../../p.md\"\n",
			`invalid apps/v1/.mint.toml: release.prompt "docs/../../p.md" must be relative to the part's folder and stay inside it`,
		},
		{
			"a shared diff_exclude entry that climbs out", "diff_exclude = [\"*.lock\", \"../shared/**\"]\n",
			`invalid apps/v1/.mint.toml: diff_exclude "../shared/**" must be relative to the part's folder and stay inside it`,
		},
		{
			"an absolute release diff_exclude entry", "[release]\ndiff_exclude = [\"/vendor/**\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_exclude "/vendor/**" must be relative to the part's folder and stay inside it`,
		},
		{
			"a release diff_keep entry that climbs out", "[release]\ndiff_keep = [\"..\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_keep ".." must be relative to the part's folder and stay inside it`,
		},
		{
			"a strict error names the part's file", "[release]\nnope = 1\n",
			`invalid apps/v1/.mint.toml: unknown key "nope" in [release]`,
		},
		{
			"a type error names the part's file", "[release]\npublish = \"yes\"\n",
			"invalid apps/v1/.mint.toml: publish must be a boolean",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writePartConfig(t, root, "apps/v1", tc.body)

			_, err := config.LoadPart(root, "apps/v1")
			if err == nil {
				t.Fatalf("LoadPart returned nil error, want %q", tc.want)
			}
			if err.Error() != tc.want {
				t.Errorf("error = %q, want %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadPart_PathsInsideThePartLoad(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePartConfig(t, root, "apps/v1", `diff_exclude = ["**/*.snap"]
[release]
version_file = "Config/VERSION"
prompt = "./notes-prompt.md"
context = "../README.md"
diff_exclude = ["Generated/**"]
diff_keep = ["Generated/Keep.swift"]
`)

	cfg, err := config.LoadPart(root, "apps/v1")
	if err != nil {
		t.Fatalf("LoadPart returned unexpected error: %v", err)
	}
	if cfg.Release.VersionFile != "Config/VERSION" || cfg.Release.Prompt != "./notes-prompt.md" {
		t.Errorf("paths = %q, %q; want them carried verbatim", cfg.Release.VersionFile, cfg.Release.Prompt)
	}
	if cfg.Release.Context != "../README.md" {
		t.Errorf("Context = %q, want the literal left alone", cfg.Release.Context)
	}
}

func TestPartTagPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		dir    string
		body   *string
		want   string
		wantOK bool
	}{
		{"an explicit prefix", "pipeline", ptr("[release]\ntag_prefix = \"pipe-v\"\n"), "pipe-v", true},
		{"an unset key takes the part default", "pipeline", ptr("[release]\npublish = false\n"), "pipeline/v", true},
		{"the root's default is v", "", ptr(""), "v", true},
		{"keys a strict load refuses are not read", "pipeline", ptr("[commit]\nnope = 1\n[release]\ntag_prefix = \"pipe-v\"\nbogus = true\n"), "pipe-v", true},
		{"a missing file is skipped", "pipeline", nil, "", false},
		{"an unparseable file is skipped", "pipeline", ptr("[release\ntag_prefix = \"pipe-v\"\n"), "", false},
		{"a prefix of the wrong type is skipped", "pipeline", ptr("[release]\ntag_prefix = 3\n"), "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if tc.body != nil {
				writePartConfig(t, root, tc.dir, *tc.body)
			}

			got, ok := config.PartTagPrefix(root, tc.dir)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("PartTagPrefix = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestDefaultTagPrefix(t *testing.T) {
	t.Parallel()

	for dir, want := range map[string]string{"": "v", "pipeline": "pipeline/v", "apps/v1": "apps/v1/v"} {
		if got := config.DefaultTagPrefix(dir); got != want {
			t.Errorf("DefaultTagPrefix(%q) = %q, want %q", dir, got, want)
		}
	}
}

func ptr(s string) *string { return &s }

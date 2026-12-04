package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mint/internal/config"
)

// writeReleasableConfig writes body to {root}/{dir}/.mint.toml, making the folder.
func writeReleasableConfig(t *testing.T, root, dir, body string) {
	t.Helper()
	folder := filepath.Join(root, filepath.FromSlash(dir))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatalf("making %s: %v", dir, err)
	}
	writeConfig(t, folder, body)
}

func TestLoad_TheRootKeepsItsRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       *string
		wantErr    string
		wantPrefix string
	}{
		{name: "an absent file takes v", wantPrefix: "v"},
		{name: "a commit table loads", body: ptr("[commit]\ncontext = \"x\"\n"), wantPrefix: "v"},
		{
			name:       "paths that climb out load",
			body:       ptr("diff_exclude = [\"../x\"]\n[release]\nversion_file = \"/etc/VERSION\"\nprompt = \"../p.md\"\ndiff_keep = [\"../y\"]\n"),
			wantPrefix: "v",
		},
		{name: "a prefix no tag can carry loads", body: ptr("[release]\ntag_prefix = \"my app/v\"\n"), wantPrefix: "my app/v"},
		{name: "a strict error", body: ptr("[release]\nnope = 1\n"), wantErr: `invalid .mint.toml: unknown key "nope" in [release]`},
		{name: "a type error", body: ptr("max_prompt_bytes = \"big\"\n"), wantErr: "invalid .mint.toml: max_prompt_bytes must be an integer (bytes)"},
		{name: "a commit type error", body: ptr("[commit]\ncontext = 3\n"), wantErr: "invalid .mint.toml: commit.context must be a string"},
		{name: "a bad on_notes_failure", body: ptr("[release]\non_notes_failure = \"shrug\"\n"), wantErr: "invalid .mint.toml: on_notes_failure must be one of: abort, fallback"},
		{name: "a hook of the wrong shape", body: ptr("[release.hooks]\npre_tag = 3\n"), wantErr: "invalid .mint.toml: release.hooks.pre_tag must be a string or an array of strings"},
		{name: "a commit ai_command naming no program", body: ptr("[commit]\nai_command = \"''\"\n"), wantErr: "invalid .mint.toml: commit.ai_command names no program"},
		{name: "a max_prompt_bytes of zero", body: ptr("max_prompt_bytes = 0\n"), wantErr: "invalid .mint.toml: max_prompt_bytes must be a positive number of bytes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if tc.body != nil {
				writeConfig(t, root, *tc.body)
			}

			cfg, err := config.Load(root)

			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load returned unexpected error: %v", err)
			}
			if cfg.Release.TagPrefix != tc.wantPrefix {
				t.Errorf("TagPrefix = %q, want %q", cfg.Release.TagPrefix, tc.wantPrefix)
			}
		})
	}
}

func TestLoadReleasable_TagPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body *string
		want string
	}{
		{"an absent file takes the releasable default", nil, "apps/v1/v"},
		{"an unset key takes the releasable default", ptr("[release]\npublish = false\n"), "apps/v1/v"},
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
				writeReleasableConfig(t, root, "apps/v1", *tc.body)
			}

			cfg, err := config.LoadReleasable(root, "apps/v1")
			if err != nil {
				t.Fatalf("LoadReleasable returned unexpected error: %v", err)
			}
			if cfg.Release.TagPrefix != tc.want {
				t.Errorf("TagPrefix = %q, want %q", cfg.Release.TagPrefix, tc.want)
			}
		})
	}
}

func TestLoadReleasable_Refusals(t *testing.T) {
	t.Parallel()

	const commitMsg = "invalid apps/v1/.mint.toml: [commit] is not valid in a releasable — commits cover the whole repo and read only the root's .mint.toml"
	tests := []struct {
		name string
		body string
		want string
	}{
		{"a commit table", "[commit]\ncontext = \"x\"\n", commitMsg},
		{"an empty commit table", "[commit]\n", commitMsg},
		{"a dotted commit key", "commit.prompt = \"p.md\"\n", commitMsg},
		{"an inline commit table", "commit = {}\n", commitMsg},
		{"a commit table is refused before its bad ai_command", "[commit]\nai_command = \"'\"\n", commitMsg},
		{
			"a backslashed path that climbs out", "[release]\nversion_file = \"..\\\\VERSION\"\n",
			`invalid apps/v1/.mint.toml: release.version_file "..\\VERSION" must be relative to the releasable's folder and stay inside it`,
		},
		{
			"an explicit prefix no tag can carry", "[release]\ntag_prefix = \"ios app/v\"\n",
			`invalid apps/v1/.mint.toml: release.tag_prefix "ios app/v" can't form a git tag name`,
		},
		{
			"a version file that climbs out", "[release]\nversion_file = \"../VERSION\"\n",
			`invalid apps/v1/.mint.toml: release.version_file "../VERSION" must be relative to the releasable's folder and stay inside it`,
		},
		{
			"an absolute version file", "[release]\nversion_file = \"/etc/VERSION\"\n",
			`invalid apps/v1/.mint.toml: release.version_file "/etc/VERSION" must be relative to the releasable's folder and stay inside it`,
		},
		{
			"a prompt with a .. segment inside it", "[release]\nprompt = \"docs/../../p.md\"\n",
			`invalid apps/v1/.mint.toml: release.prompt "docs/../../p.md" must be relative to the releasable's folder and stay inside it`,
		},
		{
			"a shared diff_exclude entry that climbs out", "diff_exclude = [\"*.lock\", \"../shared/**\"]\n",
			`invalid apps/v1/.mint.toml: diff_exclude "../shared/**" must be relative to the releasable's folder and stay inside it`,
		},
		{
			"an absolute release diff_exclude entry", "[release]\ndiff_exclude = [\"/vendor/**\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_exclude "/vendor/**" must be relative to the releasable's folder and stay inside it`,
		},
		{
			"a release diff_keep entry that climbs out", "[release]\ndiff_keep = [\"..\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_keep ".." must be relative to the releasable's folder and stay inside it`,
		},
		{
			"a version file written from the repo root", "[release]\nversion_file = \"apps/v1/Config/Ferry.xcconfig\"\n",
			`invalid apps/v1/.mint.toml: release.version_file "apps/v1/Config/Ferry.xcconfig" starts with the releasable's own folder; paths here are relative to apps/v1 (did you mean "Config/Ferry.xcconfig"?)`,
		},
		{
			"a prompt written from the repo root", "[release]\nprompt = \"apps/v1/prompt.md\"\n",
			`invalid apps/v1/.mint.toml: release.prompt "apps/v1/prompt.md" starts with the releasable's own folder; paths here are relative to apps/v1 (did you mean "prompt.md"?)`,
		},
		{
			"a shared diff_exclude entry written from the repo root", "diff_exclude = [\"*.lock\", \"apps/v1/docs/**\"]\n",
			`invalid apps/v1/.mint.toml: diff_exclude "apps/v1/docs/**" starts with the releasable's own folder; paths here are relative to apps/v1 (did you mean "docs/**"?)`,
		},
		{
			"a release diff_exclude entry written from the repo root", "[release]\ndiff_exclude = [\"apps/v1/Generated/\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_exclude "apps/v1/Generated/" starts with the releasable's own folder; paths here are relative to apps/v1 (did you mean "Generated/"?)`,
		},
		{
			"a release diff_keep entry written from the repo root", "[release]\ndiff_keep = [\"apps/v1/docs/api/\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_keep "apps/v1/docs/api/" starts with the releasable's own folder; paths here are relative to apps/v1 (did you mean "docs/api/"?)`,
		},
		{
			"a version file written from the repo root behind ./", "[release]\nversion_file = \"./apps/v1/VERSION\"\n",
			`invalid apps/v1/.mint.toml: release.version_file "./apps/v1/VERSION" starts with the releasable's own folder; paths here are relative to apps/v1 (did you mean "VERSION"?)`,
		},
		{
			"a diff_keep entry naming the releasable's folder", "[release]\ndiff_keep = [\"apps/v1\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_keep "apps/v1" names the releasable's own folder from the repo root; paths here are relative to apps/v1, so name what lies inside it`,
		},
		{
			"a diff_exclude folder glob naming the releasable's folder", "[release]\ndiff_exclude = [\"apps/v1/\"]\n",
			`invalid apps/v1/.mint.toml: release.diff_exclude "apps/v1/" names the releasable's own folder from the repo root; paths here are relative to apps/v1, so name what lies inside it`,
		},
		{
			"a strict error names the releasable's file", "[release]\nnope = 1\n",
			`invalid apps/v1/.mint.toml: unknown key "nope" in [release]`,
		},
		{
			"a type error names the releasable's file", "[release]\npublish = \"yes\"\n",
			"invalid apps/v1/.mint.toml: publish must be a boolean",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeReleasableConfig(t, root, "apps/v1", tc.body)

			_, err := config.LoadReleasable(root, "apps/v1")
			if err == nil {
				t.Fatalf("LoadReleasable returned nil error, want %q", tc.want)
			}
			if err.Error() != tc.want {
				t.Errorf("error = %q, want %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadReleasable_TheDefaultPrefixMustFormATagName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		dir  string
		body *string
		want string
	}{
		{"my app", ptr(""), `invalid my app/.mint.toml: the releasable's default tag prefix "my app/v" can't form a git tag name — set [release].tag_prefix`},
		{".github/actions", ptr("[release]\npublish = false\n"), `invalid .github/actions/.mint.toml: the releasable's default tag prefix ".github/actions/v" can't form a git tag name — set [release].tag_prefix`},
		{"my app", nil, `invalid my app/.mint.toml: the releasable's default tag prefix "my app/v" can't form a git tag name — set [release].tag_prefix`},
	}
	for _, tc := range tests {
		t.Run(tc.dir, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if tc.body != nil {
				writeReleasableConfig(t, root, tc.dir, *tc.body)
			}

			_, err := config.LoadReleasable(root, tc.dir)
			if err == nil || err.Error() != tc.want {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}

	root := t.TempDir()
	writeReleasableConfig(t, root, "my app", "[release]\ntag_prefix = \"my-app-v\"\n")
	if cfg, err := config.LoadReleasable(root, "my app"); err != nil || cfg.Release.TagPrefix != "my-app-v" {
		t.Errorf("LoadReleasable = %q, %v; want an explicit prefix to stand in for the default", cfg.Release.TagPrefix, err)
	}
}

func TestLoadReleasable_TagNameRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		prefix string
		valid  bool
	}{
		{"apps/v1/v", true},
		{"ferry-ios-v", true},
		{"", true},
		{"release-", true},
		{"a b/v", false},
		{"a~v", false},
		{"a^v", false},
		{"a:v", false},
		{"a?v", false},
		{"a*v", false},
		{"a[v", false},
		{`a\v`, false},
		{"a\tv", false},
		{"a\x7fv", false},
		{"a..v", false},
		{"a@{v", false},
		{".hidden/v", false},
		{"apps/.v", false},
		{"x.lock/v", false},
		{"a//v", false},
		{"/v", false},
	}
	for _, tc := range tests {
		t.Run(tc.prefix, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeReleasableConfig(t, root, "apps/v1", "[release]\ntag_prefix = \""+escapeTOML(tc.prefix)+"\"\n")

			_, err := config.LoadReleasable(root, "apps/v1")
			if valid := err == nil; valid != tc.valid {
				t.Errorf("tag_prefix %q: err = %v, want valid %v", tc.prefix, err, tc.valid)
			}
		})
	}
}

// escapeTOML escapes s for the inside of a TOML basic string.
func escapeTOML(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\\' || r == '"':
			b.WriteRune('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestLoadReleasable_PathsInsideTheReleasableLoad(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeReleasableConfig(t, root, "apps/v1", `diff_exclude = ["**/*.snap"]
[release]
version_file = "Config/VERSION"
prompt = "./notes-prompt.md"
context = "../README.md"
diff_exclude = ["Generated/**"]
diff_keep = ["Generated/Keep.swift"]
`)

	cfg, err := config.LoadReleasable(root, "apps/v1")
	if err != nil {
		t.Fatalf("LoadReleasable returned unexpected error: %v", err)
	}
	if cfg.Release.VersionFile != "Config/VERSION" || cfg.Release.Prompt != "./notes-prompt.md" {
		t.Errorf("paths = %q, %q; want them carried verbatim", cfg.Release.VersionFile, cfg.Release.Prompt)
	}
	if cfg.Release.Context != "../README.md" {
		t.Errorf("Context = %q, want the literal left alone", cfg.Release.Context)
	}
}

// A [release].context written from the repo root is refused where it names a file
// there, which it would otherwise miss, being read relative to the releasable, and ship as
// its literal path; one that names no file is the literal text it always may be.
func TestLoadReleasable_AContextWrittenFromTheRoot(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, context, want string
	}{
		{
			name: "names a file", context: "apps/v1/notes-context.md",
			want: `invalid apps/v1/.mint.toml: release.context "apps/v1/notes-context.md" starts with the releasable's own folder; paths here are relative to apps/v1 (did you mean "notes-context.md"?)`,
		},
		{name: "names a folder", context: "apps/v1/Sources"},
		{name: "names nothing", context: "apps/v1/ is the iOS app"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeReleasableConfig(t, root, "apps/v1", fmt.Sprintf("[release]\ncontext = %q\n", tc.context))
			if err := os.WriteFile(filepath.Join(root, "apps", "v1", "notes-context.md"), []byte("Write for iOS users.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(root, "apps", "v1", "Sources"), 0o755); err != nil {
				t.Fatal(err)
			}

			_, err := config.LoadReleasable(root, "apps/v1")
			if tc.want == "" {
				if err != nil {
					t.Errorf("LoadReleasable returned unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.want {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// Only the releasable's folder and a slash open a path written from the root: a folder that
// merely starts with the same letters is the releasable's own.
func TestLoadReleasable_AFolderNamedLikeTheReleasablesLoads(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeReleasableConfig(t, root, "apps/v1", "[release]\nversion_file = \"apps/v10/VERSION\"\ndiff_exclude = [\"apps/v1*\"]\n")

	if _, err := config.LoadReleasable(root, "apps/v1"); err != nil {
		t.Errorf("LoadReleasable returned unexpected error: %v", err)
	}
}

// A releasable holding a folder of its own name, Xcode's Ferry/Ferry/ or Python's
// pkg/pkg/, means that folder by Ferry/…: its paths and globs load as written.
func TestLoadReleasable_AFolderHoldingOneOfItsOwnNameLoads(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Ferry", "Ferry"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeReleasableConfig(t, root, "Ferry", "diff_exclude = [\"Ferry/Generated/**\"]\n[release]\nversion_file = \"Ferry/Info.plist\"\ndiff_keep = [\"Ferry\"]\n")

	cfg, err := config.LoadReleasable(root, "Ferry")
	if err != nil {
		t.Fatalf("LoadReleasable returned unexpected error: %v", err)
	}
	if cfg.Release.VersionFile != "Ferry/Info.plist" {
		t.Errorf("VersionFile = %q, want Ferry/Info.plist, the file inside Ferry/Ferry/", cfg.Release.VersionFile)
	}
}

// A folder's own-name entry counts toward a path inside it only where it is a folder: a
// Go releasable server/ whose build left a server binary in it holds no server/VERSION,
// so that spelling is refused, while server naming the binary itself loads. A nested
// releasable opens its root spelling with its first segment, so apps/v1 holding apps/
// reads apps/v1/VERSION as its own.
func TestLoadReleasable_AnOwnNameEntryCountsForAPathInsideItOnlyAsAFolder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, dir, entry string
		folder           bool
		config, refusal  string
	}{
		{
			name: "a binary of the folder's name", dir: "server", entry: "server",
			config:  "[release]\nversion_file = \"server/VERSION\"\n",
			refusal: `version_file "server/VERSION" starts with the releasable's own folder`,
		},
		{
			name: "a binary named by the folder's name", dir: "server", entry: "server",
			config: "[release]\ndiff_keep = [\"server\"]\n",
		},
		{
			name: "a nested releasable holding its first segment", dir: "apps/v1", entry: "apps", folder: true,
			config: "[release]\nversion_file = \"apps/v1/VERSION\"\n",
		},
		{
			name: "a nested releasable holding its last segment", dir: "apps/v1", entry: "v1", folder: true,
			config:  "[release]\nversion_file = \"apps/v1/VERSION\"\n",
			refusal: `version_file "apps/v1/VERSION" starts with the releasable's own folder`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			entry := filepath.Join(root, filepath.FromSlash(tc.dir), tc.entry)
			if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
				t.Fatal(err)
			}
			var err error
			if tc.folder {
				err = os.Mkdir(entry, 0o755)
			} else {
				err = os.WriteFile(entry, []byte("binary\n"), 0o755)
			}
			if err != nil {
				t.Fatal(err)
			}
			writeReleasableConfig(t, root, tc.dir, tc.config)

			_, err = config.LoadReleasable(root, tc.dir)
			switch {
			case tc.refusal == "" && err != nil:
				t.Errorf("LoadReleasable returned unexpected error: %v", err)
			case tc.refusal != "" && (err == nil || !strings.Contains(err.Error(), tc.refusal)):
				t.Errorf("LoadReleasable error = %v, want one saying %q", err, tc.refusal)
			}
		})
	}
}

// EditReleaseGlobs writes the glob the exclusion check's Exclude answer gives, relative to
// the releasable's folder, so in the Xcode layout it opens with the folder's name, and
// what it writes loads again.
func TestLoadReleasable_AGlobEditReleaseGlobsWroteLoadsAgain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	folder := filepath.Join(root, "Ferry")
	if err := os.MkdirAll(filepath.Join(folder, "Ferry"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeReleasableConfig(t, root, "Ferry", "")
	if err := config.EditReleaseGlobs(folder, config.ReleaseGlobs{DiffExclude: []string{"Ferry/Generated/**"}}, config.ReleaseGlobs{}); err != nil {
		t.Fatalf("EditReleaseGlobs returned unexpected error: %v", err)
	}

	cfg, err := config.LoadReleasable(root, "Ferry")
	if err != nil {
		t.Fatalf("LoadReleasable returned unexpected error: %v", err)
	}
	if want := []string{"Ferry/Generated/**"}; !slices.Equal(cfg.Release.DiffExclude, want) {
		t.Errorf("release diff_exclude = %q, want %q", cfg.Release.DiffExclude, want)
	}
}

func TestReleasableTagPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		dir    string
		body   *string
		want   string
		wantOK bool
	}{
		{"an explicit prefix", "pipeline", ptr("[release]\ntag_prefix = \"pipe-v\"\n"), "pipe-v", true},
		{"an unset key takes the releasable default", "pipeline", ptr("[release]\npublish = false\n"), "pipeline/v", true},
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
				writeReleasableConfig(t, root, tc.dir, *tc.body)
			}

			got, ok := config.ReleasableTagPrefix(root, tc.dir)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("ReleasableTagPrefix = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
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

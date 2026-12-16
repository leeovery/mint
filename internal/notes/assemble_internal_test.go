package notes

import (
	"slices"
	"testing"
)

// versionFileExcludePathspec is the pure, strategy-aware decision for whether the
// configured version_file is excluded from the diff, and if so as which pathspec.
// It is unexported (an internal assembly detail), so this white-box test exercises
// it directly — the three branches are the whole contract:
//   - plain mode (version_file set, no version_pattern) → EXCLUDE the file (pure
//     bookkeeping: the whole file is the version);
//   - embedded mode (version_file + version_pattern) → do NOT exclude (a real source
//     file we want in notes; the lone version-line bump is neutralised by the
//     prompt's ignore-version-bumps rule, not by hiding source);
//   - no version_file → nothing for this rule.
func TestVersionFileExcludePathspec(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		versionFile    string
		versionPattern string
		wantPathspec   string
		wantExclude    bool
	}{
		{
			name:         "plain mode excludes the whole-file version",
			versionFile:  "release.txt",
			wantPathspec: ":(exclude)release.txt",
			wantExclude:  true,
		},
		{
			name:           "embedded mode does not exclude the source file",
			versionFile:    "main.go",
			versionPattern: `RELEASE_VERSION="{version}"`,
			wantPathspec:   "",
			wantExclude:    false,
		},
		{
			name:         "no version_file adds nothing for this rule",
			versionFile:  "",
			wantPathspec: "",
			wantExclude:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gotPathspec, gotExclude := versionFileExcludePathspec(tt.versionFile, tt.versionPattern)
			if gotExclude != tt.wantExclude {
				t.Errorf("exclude = %v, want %v", gotExclude, tt.wantExclude)
			}
			if gotPathspec != tt.wantPathspec {
				t.Errorf("pathspec = %q, want %q", gotPathspec, tt.wantPathspec)
			}
		})
	}
}

// The release shim's built-in exclusion takes out a path named release in the folder
// holding the .mint.toml and nothing beneath a folder of that name, matched as git
// matches the pathspec (checked against real git: a folder named release keeps its files
// in the diff, the Change Map's reads and the commit log, at the root and anchored at a
// releasable's folder).
func TestFileOnly_TheShimsExclusionTakesThePathButNoFolderOfItsName(t *testing.T) {
	t.Parallel()

	if got, want := fileOnly("release"), "releas[e]"; got != want {
		t.Fatalf("fileOnly(%q) = %q, want %q", "release", got, want)
	}
	if !slices.Contains(builtinExcludePathspecs, ":(exclude)releas[e]") {
		t.Fatalf("built-in exclusions = %q, want the release shim's among them", builtinExcludePathspecs)
	}

	tests := []struct {
		path string
		want bool
	}{
		{path: "release", want: true},
		{path: "release/build.sh", want: false},
		{path: "release/sub/notes.txt", want: false},
		{path: "tools/release", want: false},
		{path: "release.sh", want: false},
		{path: "releases", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()

			if got := pathspecMatches(fileOnly("release"), tt.path); got != tt.want {
				t.Errorf("the shim's exclusion matches %q = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

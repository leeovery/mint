package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mint/internal/config"
)

func TestEditReleaseGlobs_GivenAReleasablesFolder_EditsTheReleasablesFileAndLeavesTheRootsAsItWas(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	rootFile := "[commit]\ndiff_exclude = [\"specs/\"]\n"
	releasableFile := "[release]\ndiff_exclude = [\"specs/\", \"gone/\"]\n"
	writeConfig(t, root, rootFile)
	writeReleasableConfig(t, root, "apps/v1", releasableFile)

	add := config.ReleaseGlobs{DiffExclude: []string{"docs/design/"}, DiffKeep: []string{"docs/api/"}}
	if err := config.EditReleaseGlobs(filepath.Join(root, "apps", "v1"), add, config.ReleaseGlobs{DiffExclude: []string{"gone/"}}); err != nil {
		t.Fatalf("EditReleaseGlobs returned unexpected error: %v", err)
	}

	if got := readConfig(t, root); got != rootFile {
		t.Errorf("the root's .mint.toml =\n%s\nwant it as it was\n%s", got, rootFile)
	}
	want := "[release]\ndiff_exclude = [\"specs/\", \"docs/design/\"]\ndiff_keep = [\"docs/api/\"]\n"
	if got := readConfig(t, filepath.Join(root, "apps", "v1")); got != want {
		t.Errorf("the releasable's .mint.toml =\n%s\nwant\n%s", got, want)
	}
	cfg, err := config.LoadReleasable(root, "apps/v1")
	if err != nil {
		t.Fatalf("the releasable's written .mint.toml does not load: %v", err)
	}
	if want := []string{"specs/", "docs/design/"}; !slices.Equal(cfg.Release.DiffExclude, want) {
		t.Errorf("[release].diff_exclude = %q, want %q", cfg.Release.DiffExclude, want)
	}
}

// readConfig is {dir}/.mint.toml as it reads now.
func readConfig(t *testing.T, dir string) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

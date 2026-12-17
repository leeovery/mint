package config_test

import (
	"slices"
	"strings"
	"testing"

	"mint/internal/config"
)

// The lines EditedReleaseLines hands over are each changed [release] list as
// EditReleaseGlobs leaves it: loaded back, the edited file's lists hold what the lines
// say, and a list the edit leaves alone has no line.
func TestEditedReleaseLines_AreTheListsAsTheEditLeavesThem(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		file      string
		add, drop config.ReleaseGlobs
		want      []string
	}{
		{
			name: "an answer with no list yet",
			file: "[release]\npush_branch = false\nchangelog = false\n",
			add:  config.ReleaseGlobs{DiffExclude: []string{"docs/design/"}},
			want: []string{`diff_exclude = ["docs/design/"]`},
		},
		{
			name: "answers joining both lists, one entry dropped",
			file: "[release]\ndiff_exclude = [\"specs/\", \"old/\"]\ndiff_keep = [\"docs/api/\"]\n",
			add:  config.ReleaseGlobs{DiffExclude: []string{"docs/design/"}, DiffKeep: []string{"test/fixtures/"}},
			drop: config.ReleaseGlobs{DiffExclude: []string{"old/"}},
			want: []string{`diff_exclude = ["specs/", "docs/design/"]`, `diff_keep = ["docs/api/", "test/fixtures/"]`},
		},
		{
			name: "a keep answer, the exclude list left alone",
			file: "[release]\ndiff_exclude = [\"specs/\"]\n",
			add:  config.ReleaseGlobs{DiffKeep: []string{"test/fixtures/"}},
			want: []string{`diff_keep = ["test/fixtures/"]`},
		},
		{
			name: "a list's every entry dropped, repeats too",
			file: "[release]\ndiff_keep = [\".goreleaser.yaml\", \".goreleaser.yaml\"]\n",
			drop: config.ReleaseGlobs{DiffKeep: []string{".goreleaser.yaml"}},
			want: []string{`diff_keep = []`},
		},
		{
			name: "an entry with a quote",
			file: "[release]\n",
			add:  config.ReleaseGlobs{DiffExclude: []string{`a"b/`}},
			want: []string{`diff_exclude = ["a\"b/"]`},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			have := loadedReleaseGlobs(t, tt.file)
			got := config.EditedReleaseLines(have, tt.add, tt.drop)
			if !slices.Equal(got, tt.want) {
				t.Errorf("lines = %q, want %q", got, tt.want)
			}

			root, _ := edited(t, tt.file, tt.add, tt.drop)
			cfg, err := config.Load(root)
			if err != nil {
				t.Fatalf("loading the edited file: %v", err)
			}
			after := config.ReleaseGlobs{DiffExclude: cfg.Release.DiffExclude, DiffKeep: cfg.Release.DiffKeep}
			for _, line := range got {
				fromLine := loadedReleaseGlobs(t, "[release]\n"+line+"\n")
				read, left := fromLine.DiffKeep, after.DiffKeep
				if strings.HasPrefix(line, "diff_exclude ") {
					read, left = fromLine.DiffExclude, after.DiffExclude
				}
				if !slices.Equal(read, left) {
					t.Errorf("line %q reads %q, but the edit left %q", line, read, left)
				}
			}
		})
	}
}

// loadedReleaseGlobs is the [release] lists of file as Load reads them.
func loadedReleaseGlobs(t *testing.T, file string) config.ReleaseGlobs {
	t.Helper()
	root, _ := edited(t, file, config.ReleaseGlobs{}, config.ReleaseGlobs{})
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("loading %q: %v", file, err)
	}
	return config.ReleaseGlobs{DiffExclude: cfg.Release.DiffExclude, DiffKeep: cfg.Release.DiffKeep}
}

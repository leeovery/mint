package config_test

import (
	"strings"
	"testing"
)

// The README's paragraph on a release branch that takes no pushes says what the
// person must do that mint can't, and what mint does with the exclusion check's
// answers: set the changelog off beside it, land work by pull request first, keep
// pre_tag's outputs where git ignores; the answers asked about once the run is over,
// written uncommitted on a yes, each changed key shown whole on a no, and that key
// replacing the one there rather than added beside it, which would set the key twice
// and stop .mint.toml loading.
func TestReadme_ABranchThatTakesNoPushes_SaysWhatThePersonMustDo(t *testing.T) {
	t.Parallel()

	section := strings.Join(strings.Fields(readmeSection(t, readREADME(t, readmePath(t)), "#### A release branch that takes no pushes")), " ")
	for _, want := range []string{
		"set `push_branch = false` under `[release]`, with `changelog = false` and no `version_file`",
		"mint refuses a branch ahead of `origin` here",
		"A `pre_tag` hook must leave nothing in the tree that git would commit, writing its outputs where git ignores: whatever it leaves fails the release, named, before the tag.",
		"Once the run is over, landed, failed or declined, it asks whether to write them to `.mint.toml`, Enter writing: a yes writes them as a branch that takes pushes would, dropping the `[release]` entries that match no file, and stages and commits nothing.",
		"A no, or a `.mint.toml` you changed while the run went on, leaves the file as it was, and mint shows each changed `[release]` key whole",
		"Each key shown is the whole key, replacing the one in `.mint.toml`: added beside it, it sets the key twice, and `.mint.toml` no longer loads.",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the README's paragraph does not say %q", want)
		}
	}
}

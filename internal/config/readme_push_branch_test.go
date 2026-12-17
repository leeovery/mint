package config_test

import (
	"strings"
	"testing"
)

// The README's paragraph on a release branch that takes no pushes says what the
// person must do that mint can't: set the changelog off beside it, land work by pull
// request first, keep pre_tag's outputs where git ignores, and replace each printed key
// rather than add it beside the one there, which would set the key twice and stop
// .mint.toml loading.
func TestReadme_ABranchThatTakesNoPushes_SaysWhatThePersonMustDo(t *testing.T) {
	t.Parallel()

	section := strings.Join(strings.Fields(readmeSection(t, readREADME(t, readmePath(t)), "#### A release branch that takes no pushes")), " ")
	for _, want := range []string{
		"set `push_branch = false` under `[release]`, with `changelog = false` and no `version_file`",
		"mint refuses a branch ahead of `origin` here",
		"A `pre_tag` hook must leave nothing in the tree that git would commit, writing its outputs where git ignores: whatever it leaves fails the release, named, before the tag.",
		"Each line replaces that key in `.mint.toml` by pull request; added beside the key already there, it sets the key twice, and `.mint.toml` no longer loads.",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the README's paragraph does not say %q", want)
		}
	}
}

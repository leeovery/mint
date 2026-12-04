package config_test

import (
	"strings"
	"testing"

	"mint/internal/initgen"
)

// The README's Upgrading section brings an older release shim moved into a releasable up to
// date with the exec line mint init writes now, or with mint init run there without
// --force.
func TestREADME_UpgradingBringsAnOldShimUpToDate(t *testing.T) {
	t.Parallel()

	const exec = `exec mint release --releasable "$(dirname "$0")" "$@"`
	if !strings.Contains(initgen.ReleaseShim(), exec) {
		t.Fatal("the release shim's exec line has changed: reword the README's Upgrading section")
	}
	section := strings.Join(strings.Fields(readmeSection(t, readREADME(t, readmePath(t)), "### Upgrading")), " ")
	for _, want := range []string{
		"A `release` shim from an older `mint init` passes no `--releasable`.",
		"Don't pass `--force`: it overwrites that `.mint.toml` too.",
		"Change its last line to `" + exec + "`.",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("README's Upgrading section does not say %q; got:\n%s", want, section)
		}
	}
}

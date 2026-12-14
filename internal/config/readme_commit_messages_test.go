package config_test

import (
	"strings"
	"testing"
)

// The README states what the AI's notes read of the commits, how much of the cap the
// commit messages take, and that the cache and --from-preview track them.

func TestREADME_BigReleasesSectionStatesTheCommitMessagesShareOfTheCap(t *testing.T) {
	t.Parallel()

	section := readmeSection(t, readREADME(t, readmePath(t)), "### Big releases")
	flat := strings.Join(strings.Fields(section), " ")
	for _, want := range []string{
		"the Change Map summarising every changed file, the release's commit messages, the diff and a closing reminder",
		"The commit messages take at most a quarter of `max_prompt_bytes`: past that the prompt carries their subjects alone, and past that again, none.",
		"the whole release's Change Map and commit messages, and which part it is. One merge call, carrying the same,",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("README big-releases section does not say %q", want)
		}
	}
}

func TestREADME_DryRunsSectionTracksTheCommitMessages(t *testing.T) {
	t.Parallel()

	section := readmeSection(t, readREADME(t, readmePath(t)), "### Dry runs and cached notes")
	flat := strings.Join(strings.Fields(section), " ")
	for _, want := range []string{
		"keyed on the diff, the commit messages, the version and the prompt",
		"the notes prompt and context and the commit messages for the AI's notes",
		"a commit message, or the commits have changed since it",
		"So does an older mint's preview of the AI's notes, or of the commit-subject list that stood in for them under `fallback`, as it kept no record of the commit messages.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("README dry-runs section does not say %q", want)
		}
	}
}

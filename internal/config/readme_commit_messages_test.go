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

// The commit messages the AI reads come through the notes diff's own pathspec, so a
// commit that touched only files the diff leaves out isn't among them and a merge
// counts where it's on the released branch and brought in changes the diff reads, while
// the subject list keeps the commits that touched the releasable's folder.
func TestREADME_SaysTheCommitMessagesLeaveOutCommitsTouchingOnlyExcludedFiles(t *testing.T) {
	t.Parallel()

	readme := readREADME(t, readmePath(t))
	for heading, want := range map[string]string{
		"### `release`": "then the AI writes the notes from the diff and the commit messages since the last tag. A commit that touched only files the diff leaves out isn't among them. A merge counts where it's on the branch you release and brought in changes the diff reads.",
		"### The notes read only the releasable": "The commit-subject list holds the commits that touched the folder, and those that touched a file at its path outside the folder before it moved in, or after it moved out. " +
			"The commit messages the AI reads are those of the commits that touched what the diff reads, and of the merges on the branch you release that brought in changes it reads.",
	} {
		flat := strings.Join(strings.Fields(readmeSection(t, readme, heading)), " ")
		if !strings.Contains(flat, want) {
			t.Errorf("README section %s does not say %q", heading, want)
		}
	}
}

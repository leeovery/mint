package notes

import "strings"

// breakingHeader opens the section DefaultPrompt lists a breaking change under.
const breakingHeader = "💥 Breaking"

// ListsBreaking reports whether body lists a breaking change as DefaultPrompt's format
// does: a line that opens, once trimmed, with the Breaking section's header. It only
// reads the format, which lives in DefaultPrompt alone, so notes written to another
// format, as a [release].prompt override may ask, never list one here.
func ListsBreaking(body string) bool {
	for line := range strings.Lines(body) {
		if strings.HasPrefix(strings.TrimSpace(line), breakingHeader) {
			return true
		}
	}
	return false
}

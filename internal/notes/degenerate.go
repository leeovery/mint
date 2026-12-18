package notes

import "strings"

// stubBody is the fixed body written for a DEGENERATE release: a single, honest
// line recorded under the version header (added by the Phase 1 changelog writer,
// not here). It is kept a package-level constant so the wording is tunable in one
// place. The em-dash matches the spec's example wording verbatim.
//
// A too-small (empty/whitespace-only) diff routes to this stub — a truthful
// record for a no-op release, never a hallucination, never a hard error, never a
// skipped entry.
const stubBody = "Maintenance release — no notable source changes"

// IsDegenerate reports whether the POST-exclusion diff carries nothing notable:
// it is EMPTY or WHITESPACE-ONLY (spaces, tabs, newlines, CR, in any combination).
// When true, the caller (the notes-path precedence, a later task) writes the
// StubBody entry and NEVER calls the AI — an empty diff is the one input the AI
// will reliably hallucinate on.
//
// The input is ALREADY post-exclusion (the output of AssembleDiff, where git has
// dropped the built-in always-excludes and any configured diff_exclude paths). So three distinct
// situations collapse to the SAME degenerate signal and are handled uniformly:
//   - a re-tag with no source change → empty diff;
//   - a release where every changed file fell under exclusion (e.g. only
//     CHANGELOG.md or .mint.toml changed) → empty diff straight from git;
//   - pure churn that leaves only whitespace → whitespace-only diff.
//
// Whitespace AROUND real content does NOT make a diff degenerate — only an
// entirely-blank diff does. strings.TrimSpace removes the leading/trailing
// whitespace before testing for emptiness, so a diff padded with blank lines but
// carrying a real hunk is correctly NOT degenerate.
//
// This is a pure function of the diff: no git, no AI, no I/O. Its structural
// guarantee — that the degenerate path never invokes the AI — is that this file
// imports nothing AI-related (only strings); there is no transport to reach.
func IsDegenerate(diff string) bool {
	return strings.TrimSpace(diff) == ""
}

// StubBody returns the minimal, honest body for the degenerate path: a single
// non-empty line (see stubBody), NOT an error and NOT a skipped/empty entry. It
// is a normal body string — the caller flows it to the sinks under the version
// header, exactly like any other notes body. Like IsDegenerate, it touches no AI.
func StubBody() string {
	return stubBody
}

// IsMaintenanceLine reports whether body, written from the diff, is the maintenance
// line: one non-empty line once trimmed. The empty diff's StubBody is one; so is the line
// DefaultPrompt has the AI write where every change it read is one its rules leave out,
// asked for in the shape of StubBody, so its words vary. One line is the test because
// it is the one body the format allows without sections: every other has a section
// header and its items. Notes in another format, under a [release].prompt override, that
// come to one line read as it too, which only points out what the diff left out.
func IsMaintenanceLine(body string) bool {
	trimmed := strings.TrimSpace(body)
	return trimmed != "" && !strings.Contains(trimmed, "\n")
}

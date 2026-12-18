package setupguide_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mint/internal/agentguide"
	"mint/internal/config"
	"mint/internal/configtest"
	"mint/internal/hooks"
	"mint/internal/initgen"
	"mint/internal/setupguide"
)

// configReferenceBody returns the slice of the emitted guide at and after the
// config-reference marker — the section whose table this task renders. Driving
// the row assertions from this slice (rather than the whole guide) keeps them
// scoped to the rendered table.
func configReferenceBody(t *testing.T) string {
	t.Helper()

	body := setupguide.Guide()
	idx := strings.Index(body, setupguide.MarkerConfigReference)
	if idx < 0 {
		t.Fatalf("guide is missing the config-reference marker %q", setupguide.MarkerConfigReference)
	}
	return body[idx:]
}

// containsRowLine reports whether section carries a single line that holds the
// key, the level cell, the default cell, and the description together — the
// per-row presence the drift-resistant assertions key on. A markdown row
// "| key | level | default | description |" satisfies this; metadata split
// across lines does not.
//
// A blank default (defaultDefault == "") is the LOAD-BEARING special case: a
// plain strings.Contains(line, "") is unconditionally true and would assert
// nothing about the blank cell, so this routes a blank default through the exact
// single-space-cell shape check (blankDefaultCellRenders) — the row's parsed
// default cell must be empty AND the delimiter intact — instead of the vacuous
// Contains. Non-blank defaults stay driven by the verbatim row.Default token.
func containsRowLine(section, key, level, defaultDefault, description string) bool {
	for _, line := range strings.Split(section, "\n") {
		if !strings.Contains(line, key) ||
			!strings.Contains(line, level) ||
			!strings.Contains(line, description) {
			continue
		}
		if defaultDefault == "" {
			if blankDefaultCellRenders(line) {
				return true
			}
			continue
		}
		if strings.Contains(line, defaultDefault) {
			return true
		}
	}
	return false
}

// blankDefaultCellRenders reports whether line is a well-formed four-column
// markdown row whose DEFAULT cell (third column) is the single-space blank cell
// defaultCell emits for an empty SoT default — the `| | ` shape: a lone space
// padded by the surrounding `| ... | ` separators, so the RAW (untrimmed) default
// field is exactly three spaces. Inspecting the raw field (not the trimmed cell)
// is what makes this bite on all three blank-default regressions:
//   - "auto" (or any non-blank token): the raw field would carry that token.
//   - a truly-empty cell with no space (`||`): the raw field would be two spaces,
//     not three.
//   - a dropped/duplicated delimiter: the row would not split into the expected
//     six pipe-delimited fields.
//
// It does NOT collapse to Contains(line, "").
func blankDefaultCellRenders(line string) bool {
	// renderConfigReference joins cells with the fixed "| ... | ... |" delimiter
	// (a leading "| ", " | " between columns, a trailing " |"), so a four-column
	// row splits on "|" into six fields: a leading "", four padded cells, a
	// trailing "". The default cell is the third padded field (index 3).
	const blankDefaultField = "   " // " " separator + defaultCell("") space + " " separator
	fields := strings.Split(line, "|")
	if len(fields) != 6 {
		return false
	}
	return fields[3] == blankDefaultField
}

// sectionMarkers pairs each required section's exported marker constant with a
// human label used in failure messages. The structural test keys on these
// CONSTANTS, never on representative prose, so a wording change inside any
// section cannot break the test and removing a marker must break it.
var sectionMarkers = []struct {
	label  string
	marker string
}{
	{"overview", setupguide.MarkerOverview},
	{"pipeline", setupguide.MarkerPipeline},
	{"releasables", setupguide.MarkerReleasables},
	{"etiquette", setupguide.MarkerEtiquette},
	{"minimalism", setupguide.MarkerMinimalism},
	{"existing-config", setupguide.MarkerExistingConfig},
	{"agent-file", setupguide.MarkerAgentFile},
	{"config-reference", setupguide.MarkerConfigReference},
}

// TestGuide_EmitsEverySectionMarker proves Guide() carries each of the required
// section markers. Detection keys on the marker CONSTANTS, decoupled from prose,
// so this is the structural presence proof the spec's "Stable section markers"
// mandate requires.
func TestGuide_EmitsEverySectionMarker(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()

	for _, sm := range sectionMarkers {
		if !strings.Contains(body, sm.marker) {
			t.Errorf("guide missing %s section marker %q", sm.label, sm.marker)
		}
	}
}

// TestGuide_EachMarkerAppearsExactlyOnce strengthens the presence proof: each marker
// must occur EXACTLY once in Guide(). Presence alone (TestGuide_EmitsEverySectionMarker)
// survives a duplicated section — e.g. a copy-pasted block emitting its marker twice —
// which the doc contract ("emitted on its own line immediately before its section")
// forbids. Counting per marker over the rendered body closes that gap.
func TestGuide_EachMarkerAppearsExactlyOnce(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()

	for _, sm := range sectionMarkers {
		if got := strings.Count(body, sm.marker); got != 1 {
			t.Errorf("guide contains %s section marker %q %d times, want exactly 1", sm.label, sm.marker, got)
		}
	}
}

// TestConfigReference_DescriptionsCarryNoTablePipe enforces the markdown-table contract
// at the SoT boundary: the config reference renders each row into a four-column
// `key | level | default | description` row with the Description written unescaped, so a
// Description containing a literal "|" would silently split the row into extra columns
// while the per-row strings.Contains assertions still passed. No description carries a
// pipe today; this fails loudly (naming the offending row) if one is ever added.
func TestConfigReference_DescriptionsCarryNoTablePipe(t *testing.T) {
	t.Parallel()

	for _, row := range config.MetadataRows() {
		if strings.Contains(row.Description, "|") {
			t.Errorf("SoT row (key %q, level %q) Description contains a '|' that breaks the markdown table column: %q", row.Key, row.Level, row.Description)
		}
	}
}

// TestGuide_MarkersAreUnique guards against two sections sharing a marker — a
// collision would let one section's presence mask another's absence, defeating
// the per-section structural proof.
func TestGuide_MarkersAreUnique(t *testing.T) {
	t.Parallel()

	seen := make(map[string]string, len(sectionMarkers))
	for _, sm := range sectionMarkers {
		if prior, dup := seen[sm.marker]; dup {
			t.Errorf("marker %q is shared by %s and %s sections", sm.marker, prior, sm.label)
		}
		seen[sm.marker] = sm.label
	}
}

// TestGuide_MarkersAreCommentAnchorsNotProse proves the markers are HTML-comment
// anchors that will not collide incidentally with prose: each begins with the
// fixed `<!-- mint:section:` namespace and closes the comment. This is what
// keeps detection decoupled from the body text.
func TestGuide_MarkersAreCommentAnchorsNotProse(t *testing.T) {
	t.Parallel()

	for _, sm := range sectionMarkers {
		if !strings.HasPrefix(sm.marker, "<!-- mint:section:") {
			t.Errorf("%s marker %q must use the <!-- mint:section: anchor namespace", sm.label, sm.marker)
		}
		if !strings.HasSuffix(sm.marker, "-->") {
			t.Errorf("%s marker %q must close the HTML comment with -->", sm.label, sm.marker)
		}
	}
}

// TestGuide_EachMarkerSitsOnItsOwnLine proves every marker is emitted on its own
// line immediately preceding its section. This is the negative guard the spec
// demands: detection is line-anchored on the marker, so prose alone — a section
// body without its marker line — would NOT be detected. A marker buried mid-line
// inside prose would fail here.
func TestGuide_EachMarkerSitsOnItsOwnLine(t *testing.T) {
	t.Parallel()

	lines := strings.Split(setupguide.Guide(), "\n")
	for _, sm := range sectionMarkers {
		if !lineEquals(lines, sm.marker) {
			t.Errorf("%s marker %q must appear on its own line, not embedded in prose", sm.label, sm.marker)
		}
	}
}

// lineEquals reports whether marker appears as a whole line (ignoring leading or
// trailing whitespace) anywhere in lines.
func lineEquals(lines []string, marker string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) == marker {
			return true
		}
	}
	return false
}

// TestGuide_MentionsReleaseShimRole proves the pipeline section carries the
// release shim's role: what ./release is, that mint init creates it, and that
// it is then the project's, the place for a step that must ask in the terminal
// before mint starts, since hooks have no terminal to ask on.
func TestGuide_MentionsReleaseShimRole(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()

	if !strings.Contains(body, "./release") {
		t.Error("guide must mention the ./release shim by name")
	}
	if !strings.Contains(body, "mint init") {
		t.Error("guide must say mint init creates the release shim")
	}
	if !strings.Contains(body, "it is then the project's") {
		t.Error("guide must say the release shim is the project's once mint init writes it")
	}
	if !strings.Contains(body, "hooks run with no terminal to ask on") {
		t.Error("guide must say a step that asks in the terminal goes in the shim, as hooks have no terminal")
	}
}

// TestGuide_FirstProcedureStepIsCwdConfirm proves the cwd-confirm safety step is
// the FIRST ordered procedure step — the in-instructions safety net that
// replaces mint setup's missing cwd guard. The procedure numbers its steps, so
// step "1." must reference confirming the working directory / repo root before
// any other numbered step.
func TestGuide_FirstProcedureStepIsCwdConfirm(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()

	firstStep := firstNumberedStep(body)
	if firstStep == "" {
		t.Fatal("guide carries no numbered procedure steps")
	}
	lower := strings.ToLower(firstStep)
	if !strings.Contains(lower, "working directory") && !strings.Contains(lower, "repo root") {
		t.Errorf("first procedure step must confirm the working directory / repo root, got: %q", firstStep)
	}
}

// firstNumberedStep returns the first line that opens an ordered "1." procedure
// step, trimmed. Returns "" if none is found.
func firstNumberedStep(body string) string {
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "1.") {
			return trimmed
		}
	}
	return ""
}

// TestGuide_LearnMintStepIsSelfContained proves procedure step 2 ("Learn mint")
// keeps the agent INSIDE this guide — it must signal self-containment and must
// NOT send the agent to mint's README (the prior contract). The guide is
// version-matched to the installed binary, so pointing at the (possibly-stale,
// human) README would defeat the embedding; step 2 instead routes the agent to
// the guide's own sections. The minimalism-philosophy clause must survive the
// reword.
func TestGuide_LearnMintStepIsSelfContained(t *testing.T) {
	t.Parallel()

	step := numberedStep(setupguide.Guide(), "2.")
	if step == "" {
		t.Fatal("guide carries no numbered procedure step 2")
	}
	if strings.Contains(step, "README") {
		t.Errorf("procedure step 2 must not point the agent at any README — the guide is self-contained, got: %q", step)
	}
	if !strings.Contains(strings.ToLower(step), "self-contained") {
		t.Errorf("procedure step 2 must signal the guide is self-contained, got: %q", step)
	}
	if !strings.Contains(strings.ToLower(step), "minimalist philosophy") {
		t.Errorf("procedure step 2 must retain the minimalism-philosophy clause, got: %q", step)
	}
}

// TestGuide_NamesNoExternalReadme is the self-containment tripwire: the WHOLE
// emitted guide must never mention a README. The guide is the version-matched
// agent surface and must carry everything itself; any "README" token would be a
// regression that reintroduces a pointer to the (human, drift-prone) surface the
// design deliberately keeps the agent away from.
func TestGuide_NamesNoExternalReadme(t *testing.T) {
	t.Parallel()

	if strings.Contains(setupguide.Guide(), "README") {
		t.Error("guide must not mention a README anywhere — it is the self-contained, version-matched agent surface")
	}
}

// TestGuide_OverviewCarriesCommandSurface proves the overview names every command
// so the agent can advise the user on the whole tool from this guide alone,
// without an external README.
func TestGuide_OverviewCarriesCommandSurface(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()

	for _, cmd := range []string{
		"mint release",
		"mint release regenerate",
		"mint commit",
		"mint init",
		"mint setup",
		"mint agent",
		"mint version",
	} {
		if !strings.Contains(body, cmd) {
			t.Errorf("overview must name the %q command", cmd)
		}
	}
}

// TestGuide_OverviewCarriesCommitModel proves the overview carries the commit
// model — the [commit] half of the tool that the release-only pipeline section
// does not cover — including its load-bearing invariant: nothing is staged or
// committed until the user accepts, and a decline leaves the index untouched.
func TestGuide_OverviewCarriesCommitModel(t *testing.T) {
	t.Parallel()

	lower := strings.ToLower(setupguide.Guide())

	if !strings.Contains(lower, "until the user accepts") {
		t.Error("overview must state nothing is staged or committed until the user accepts")
	}
	if !strings.Contains(lower, "byte-for-byte") {
		t.Error("overview must state a decline leaves the index byte-for-byte untouched")
	}
}

// TestGuide_OverviewCarriesAITransport proves the overview carries the AI
// transport contract the ai_command / timeout / on_notes_failure keys configure:
// the stdin/stdout contract and the fatal-timeout behaviour. This is the content
// the pre-self-contained guide delegated to the README's "AI Transport" section.
func TestGuide_OverviewCarriesAITransport(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()
	lower := strings.ToLower(body)

	if !strings.Contains(lower, "stdin") || !strings.Contains(lower, "stdout") {
		t.Error("overview must carry the ai_command stdin/stdout transport contract")
	}
	if !strings.Contains(body, "on_notes_failure") {
		t.Error("overview must route release transport failure through on_notes_failure")
	}
	if !strings.Contains(body, "FATAL") {
		t.Error("overview must state a timeout is fatal, never retried")
	}
}

// aiTransportParagraph returns the guide's "The AI transport" subsection, up to the
// next heading.
func aiTransportParagraph(t *testing.T) string {
	t.Helper()

	const heading = "### The AI transport\n"
	body := setupguide.Guide()
	start := strings.Index(body, heading)
	if start < 0 {
		t.Fatalf("guide is missing the %q subsection", strings.TrimSpace(heading))
	}
	rest := body[start+len(heading):]
	if end := strings.Index(rest, "\n#"); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

func TestGuide_AITransportParagraphNamesLeanDefault(t *testing.T) {
	t.Parallel()

	const lean = "`claude -p --model sonnet --safe-mode --tools \"\" --strict-mcp-config --no-session-persistence --system-prompt \"Follow the instructions you are given and output only what they ask for.\"`"
	paragraph := aiTransportParagraph(t)

	if !strings.Contains(paragraph, lean) {
		t.Errorf("AI-transport paragraph must name the lean default %s; got:\n%s", lean, paragraph)
	}
	if strings.Contains(paragraph, "`claude -p --model sonnet`") {
		t.Errorf("AI-transport paragraph still names the plain `claude -p --model sonnet`; got:\n%s", paragraph)
	}
}

func TestGuide_AITransportParagraphCoversThePerCallCapAndChunking(t *testing.T) {
	t.Parallel()

	flat := strings.Join(strings.Fields(aiTransportParagraph(t)), " ")

	for _, want := range []string{
		"max_prompt_bytes",
		"default " + strconv.Itoa(config.DefaultMaxPromptBytes) + " bytes",
		"chunk calls",
		"one merge call",
		"Chunking has no setting",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("AI-transport paragraph must carry %q; got:\n%s", want, flat)
		}
	}
}

func TestGuide_AITransportParagraphNamesBothShippedTimeouts(t *testing.T) {
	t.Parallel()

	paragraph := aiTransportParagraph(t)
	flat := strings.Join(strings.Fields(paragraph), " ")

	want := "per-attempt timeout (seconds; default " + wholeSeconds(config.DefaultReleaseTimeout) +
		" for release, " + wholeSeconds(config.DefaultCommitTimeout) + " for commit; 0 means unbounded)"
	if !strings.Contains(flat, want) {
		t.Errorf("AI-transport paragraph must carry %q; got:\n%s", want, paragraph)
	}
	if strings.Contains(flat, "default 60;") {
		t.Errorf("AI-transport paragraph still states a single default 60; got:\n%s", paragraph)
	}
}

// The cap is stated in the ungrouped digits an agent writes in .mint.toml and
// the config reference's own cell uses — never a thousands-grouped copy.
func TestGuide_StatesThePromptCapUngrouped(t *testing.T) {
	t.Parallel()

	if strings.Contains(setupguide.Guide(), "1,500,000") {
		t.Error("guide still states the prompt cap thousands-grouped as 1,500,000")
	}
}

// wholeSeconds renders d in the integer seconds a timeout key takes, matching
// how the guide states a shipped timeout.
func wholeSeconds(d time.Duration) string {
	return strconv.Itoa(int(d / time.Second))
}

func TestGuide_ConfigReferenceNamesShippedTimeouts(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)
	rows := configtest.MustByLevelKey(t)

	tests := []struct {
		level       config.MetadataLevel
		wantDefault string
	}{
		{config.LevelShared, "180 on release, 60 on commit"},
		{config.LevelRelease, "shared, else 180"},
	}

	for _, tt := range tests {
		row := rows[configtest.RowKey{Level: tt.level, Key: "timeout"}]
		if !containsRowLine(section, "timeout", setupguide.LevelCell(tt.level), tt.wantDefault, row.Description) {
			t.Errorf("config reference must render the (level %q, timeout) row with default %q", tt.level, tt.wantDefault)
		}
	}
}

// numberedStep returns the procedure step that opens with the given ordered
// prefix (e.g. "2."), joined across its continuation lines up to the next
// numbered step, and trimmed. Procedure steps wrap across multiple indented
// lines, so this gathers the whole step rather than just its opening line.
// Returns "" if no step opens with prefix.
func numberedStep(body, prefix string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), prefix) {
			continue
		}
		step := []string{strings.TrimSpace(line)}
		for _, next := range lines[i+1:] {
			trimmed := strings.TrimSpace(next)
			if isNumberedStepOpener(trimmed) || trimmed == "" {
				break
			}
			step = append(step, trimmed)
		}
		return strings.Join(step, " ")
	}
	return ""
}

// isNumberedStepOpener reports whether a trimmed line opens an ordered procedure
// step ("1.", "2.", …) — the boundary numberedStep stops a step at.
func isNumberedStepOpener(trimmed string) bool {
	dot := strings.IndexByte(trimmed, '.')
	if dot <= 0 {
		return false
	}
	for _, r := range trimmed[:dot] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// TestGuide_CarriesAIModelPerVerbMapping proves the guide explains the
// AI-model-per-verb mapping: the same model -> the shared top-level ai_command;
// different models -> [release].ai_command + [commit].ai_command per-verb
// overrides.
func TestGuide_CarriesAIModelPerVerbMapping(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()

	for _, want := range []string{"ai_command", "[release].ai_command", "[commit].ai_command"} {
		if !strings.Contains(body, want) {
			t.Errorf("AI-model-per-verb mapping must reference %q", want)
		}
	}
}

// TestGuide_CarriesDiffExcludeScope proves the guide carries diff_exclude scope:
// it is release-notes noise (tracked process/meta/doc files such as .workflows/,
// .claude/, docs/), not generated code, and gitignore'd paths are already
// absent.
func TestGuide_CarriesDiffExcludeScope(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()

	if !strings.Contains(body, "diff_exclude") {
		t.Error("guide must reference diff_exclude")
	}
	lower := strings.ToLower(body)
	if !strings.Contains(lower, "release-notes noise") && !strings.Contains(lower, "release notes noise") {
		t.Error("diff_exclude scope must frame it as release-notes noise, not generated code")
	}
	if !strings.Contains(lower, "gitignore") {
		t.Error("diff_exclude scope must note that gitignore'd paths are already absent from the diff")
	}
}

// TestGuide_ConfigReferenceHasLinePerSoTRow proves the config-reference section
// renders one table line per config.MetadataRows() row, each carrying the key,
// the level (via setupguide.LevelCell — MetadataLevel.String() with the
// shared-level placeholder), the verbatim default token, and the description —
// together on a single line. The expectations are DRIVEN by
// config.MetadataRows() (not a frozen literal table), so adding or removing a
// SoT row propagates here without a test edit, and a re-derived table that
// diverged from the SoT would fail this assertion. The level cell expectation
// is single-sourced through the production LevelCell seam, so it tracks
// production's placeholder rather than re-deriving it.
func TestGuide_ConfigReferenceHasLinePerSoTRow(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)

	for _, row := range config.MetadataRows() {
		if !containsRowLine(section, row.Key, setupguide.LevelCell(row.Level), row.Default, row.Description) {
			t.Errorf("config reference missing a line for SoT row (level %q, key %q, default %q)",
				row.Level, row.Key, row.Default)
		}
	}
}

// TestGuide_ConfigReferenceRendersDualLevelKeysDistinctly proves ai_command and
// timeout each render as THREE distinct rows — shared, [release], [commit] —
// never collapsed. Each (level, key) pair must appear as its own line carrying
// that level's cell, mirroring the SoT's per-level model.
func TestGuide_ConfigReferenceRendersDualLevelKeysDistinctly(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)
	levels := []config.MetadataLevel{config.LevelShared, config.LevelRelease, config.LevelCommit}

	for _, key := range []string{"ai_command", "timeout"} {
		for _, level := range levels {
			if !lineHasKeyAtLevel(section, key, setupguide.LevelCell(level)) {
				t.Errorf("config reference missing a distinct %q row at level %q", key, setupguide.LevelCell(level))
			}
		}
	}
}

// lineHasKeyAtLevel reports whether section carries a single line holding both
// the key and the level cell — the per-(level, key) row distinctness check the
// dual-level assertion needs.
func lineHasKeyAtLevel(section, key, levelCell string) bool {
	for _, line := range strings.Split(section, "\n") {
		if strings.Contains(line, key) && strings.Contains(line, levelCell) {
			return true
		}
	}
	return false
}

// TestGuide_ConfigReferenceCarriesDefaultTokensVerbatim proves the default-column
// tokens are carried verbatim from the SoT — the empty-collection "[]"
// (diff_exclude), the sentinel "auto" (release_branch / provider), the per-verb
// inherit "shared" ([release]/[commit] ai_command), and a blank cell for
// empty-string-default keys ([release] context). The render performs zero
// metadata logic; it copies row.Default through.
func TestGuide_ConfigReferenceCarriesDefaultTokensVerbatim(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)
	rows := configtest.MustByLevelKey(t)

	tests := []struct {
		name  string
		level config.MetadataLevel
		key   string
	}{
		{"empty-collection diff_exclude renders []", config.LevelShared, "diff_exclude"},
		{"sentinel-auto release_branch renders auto", config.LevelRelease, "release_branch"},
		{"sentinel-auto provider renders auto", config.LevelRelease, "provider"},
		{"per-verb [release].ai_command inherits shared", config.LevelRelease, "ai_command"},
		{"per-verb [commit].ai_command inherits shared", config.LevelCommit, "ai_command"},
		{"empty-string [release].context renders blank", config.LevelRelease, "context"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			row := rows[configtest.RowKey{Level: tt.level, Key: tt.key}]
			if !containsRowLine(section, row.Key, setupguide.LevelCell(row.Level), row.Default, row.Description) {
				t.Errorf("config reference must carry default %q verbatim for (level %q, key %q)",
					row.Default, tt.level, tt.key)
			}
		})
	}
}

// TestGuide_ConfigReferenceBlankDefaultRendersSingleSpaceCell pins the
// blank-default render at the AGENT-FACING seam: a key whose SoT default is the
// empty string (e.g. [release].context) must render the well-formed single-space
// default cell — the `| | ` shape — so the markdown row stays valid and the
// blank-vs-auto-vs-shared distinction the minimalism guidance rests on survives
// to the agent. This is the real assertion the blank case lacked: a regression
// that emitted "auto" (or any non-blank token), collapsed the cell to truly empty
// (`||`), or dropped a delimiter for a blank-default key turns this red. The row
// is located by its exact Key cell and the assertion runs through the production
// render, so it tracks defaultCell's actual output rather than re-deriving it.
func TestGuide_ConfigReferenceBlankDefaultRendersSingleSpaceCell(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)
	rows := configtest.MustByLevelKey(t)

	// [release].context is a genuinely-no-value key: its SoT default is "" (not a
	// sentinel), so it is the canonical blank-default row to pin.
	const blankKey = "context"
	row := rows[configtest.RowKey{Level: config.LevelRelease, Key: blankKey}]
	if row.Default != "" {
		t.Fatalf("(level %q, key %q) Default = %q, want blank — pick a blank-default key for this seam test",
			config.LevelRelease, blankKey, row.Default)
	}

	line := rowLineFor(section, blankKey)
	if line == "" {
		t.Fatalf("config reference has no row line for blank-default key %q", blankKey)
	}

	// The line must carry this exact row (level + description) AND render the
	// single-space default cell — proven via the raw-field shape check, not a
	// trimmed-cell compare, so a truly-empty cell or a non-blank token bites.
	if !strings.Contains(line, setupguide.LevelCell(row.Level)) || !strings.Contains(line, row.Description) {
		t.Fatalf("row line for %q does not carry the expected level/description: %q", blankKey, line)
	}
	if !blankDefaultCellRenders(line) {
		t.Errorf("blank-default key %q must render the single-space `| | ` default cell, got line: %q", blankKey, line)
	}
}

// TestGuide_ConfigReferenceRendersLevelViaString proves the level column is
// rendered from MetadataLevel.String() (TOML form): each non-shared row carries
// its bracketed header verbatim on its line. The shared rows carry the empty
// String() form, surfaced as the "top-level" placeholder cell. The expectation
// flows through the production setupguide.LevelCell seam, so changing
// production's placeholder turns this red rather than silently tracking it.
func TestGuide_ConfigReferenceRendersLevelViaString(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)

	for _, row := range config.MetadataRows() {
		if !lineHasKeyAtLevel(section, row.Key, setupguide.LevelCell(row.Level)) {
			t.Errorf("config reference must render level %q (via String()) on the %q row",
				setupguide.LevelCell(row.Level), row.Key)
		}
	}
}

// TestGuide_ConfigReferenceSharedLevelUsesNonCollidingToken proves the shared
// (top-level) rows render their LEVEL cell with a token that does NOT collide
// with the Default-column inherit "shared" token. A shared-level row's level
// cell must carry "top-level" and must NOT carry the bare "shared" word, so the
// reading agent never sees "shared" meaning two things in one table.
func TestGuide_ConfigReferenceSharedLevelUsesNonCollidingToken(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)

	// max_prompt_bytes is a shared-level-only key (no dual-level twin), so its row
	// is unambiguously a shared row: its level cell is the placeholder under test.
	const sharedOnlyKey = "max_prompt_bytes"
	line := rowLineFor(section, sharedOnlyKey)
	if line == "" {
		t.Fatalf("config reference has no row line for shared-only key %q", sharedOnlyKey)
	}

	levelCell := levelCellOf(line)
	if levelCell != "top-level" {
		t.Errorf("shared-level row %q level cell = %q, want %q", sharedOnlyKey, levelCell, "top-level")
	}
	if strings.Contains(levelCell, "shared") {
		t.Errorf("shared-level row %q level cell %q must not collide with the Default inherit token %q",
			sharedOnlyKey, levelCell, "shared")
	}
}

func TestGuide_ConfigReferenceCarriesNoMaxDiffLinesRow(t *testing.T) {
	t.Parallel()

	if line := rowLineFor(configReferenceBody(t), "max_diff_lines"); line != "" {
		t.Errorf("config reference still carries a max_diff_lines row: %q", line)
	}
}

// TestLevelCell_OutOfRangeLevelDoesNotRenderTopLevel proves the render seam ONLY maps
// the genuine LevelShared (whose String() is "") to the "top-level" placeholder: an
// out-of-range MetadataLevel now carries a non-empty Stringer sentinel, so LevelCell
// returns that sentinel verbatim rather than masquerading as a valid shared/top-level
// cell in the agent-facing config table. This is the render-path half of the closed-enum
// enforcement (the config package's String() distinguishability test is the other half).
func TestLevelCell_OutOfRangeLevelDoesNotRenderTopLevel(t *testing.T) {
	t.Parallel()

	// One past the last declared constant — a value the closed enum never produces.
	outOfRange := config.LevelCommit + 1

	got := setupguide.LevelCell(outOfRange)
	if got == "top-level" {
		t.Errorf("LevelCell(out-of-range MetadataLevel(%d)) = %q, must not render the shared/top-level cell", int(outOfRange), got)
	}
	if got != outOfRange.String() {
		t.Errorf("LevelCell(out-of-range MetadataLevel(%d)) = %q, want the level's sentinel %q rendered verbatim", int(outOfRange), got, outOfRange.String())
	}
}

// rowLineFor returns the markdown table row line in section whose first cell
// (the Key column) is exactly key, or "" if none matches. Matching on the key
// cell (not Contains) pins the right row even when several rows share a key.
func rowLineFor(section, key string) string {
	for _, line := range strings.Split(section, "\n") {
		cells := splitRow(line)
		if len(cells) >= 1 && cells[0] == key {
			return line
		}
	}
	return ""
}

// levelCellOf returns the LEVEL column (second cell) of a markdown table row.
func levelCellOf(line string) string {
	cells := splitRow(line)
	if len(cells) < 2 {
		return ""
	}
	return cells[1]
}

// splitRow splits a "| a | b | c |" markdown row into its trimmed cell values,
// dropping the empty leading/trailing fields the surrounding pipes produce.
func splitRow(line string) []string {
	if !strings.HasPrefix(strings.TrimSpace(line), "|") {
		return nil
	}
	parts := strings.Split(line, "|")
	cells := make([]string, 0, len(parts))
	for _, p := range parts[1 : len(parts)-1] {
		cells = append(cells, strings.TrimSpace(p))
	}
	return cells
}

// TestGuide_ConfigReferenceListsMaxPromptBytesSharedOnly proves the config reference
// renders the per-call byte cap at the top level with its 1500000 default, and at no
// verb level.
func TestGuide_ConfigReferenceListsMaxPromptBytesSharedOnly(t *testing.T) {
	t.Parallel()

	section := configReferenceBody(t)

	const description = "cap, in bytes, on the composed prompt of any single AI call"
	if !containsRowLine(section, "max_prompt_bytes", "top-level", "1500000", description) {
		t.Errorf("config reference must render a top-level max_prompt_bytes row with default %q and description %q", "1500000", description)
	}
	for _, level := range []config.MetadataLevel{config.LevelRelease, config.LevelCommit} {
		if lineHasKeyAtLevel(section, "max_prompt_bytes", setupguide.LevelCell(level)) {
			t.Errorf("config reference renders max_prompt_bytes at %q; the key is shared-only", setupguide.LevelCell(level))
		}
	}
}

func TestGuide_ConfigReferenceCarriesNoFallbackRow(t *testing.T) {
	t.Parallel()

	if line := rowLineFor(configReferenceBody(t), "fallback"); line != "" {
		t.Errorf("config reference still carries a fallback row: %q", line)
	}
}

func TestGuide_ConfigReferenceOnNotesFailureNamesTheCommitSubjectList(t *testing.T) {
	t.Parallel()

	line := rowLineFor(configReferenceBody(t), "on_notes_failure")
	if line == "" {
		t.Fatal("config reference has no on_notes_failure row")
	}
	if !strings.Contains(line, "fallback ships the commit-subject list") {
		t.Errorf("on_notes_failure row = %q, want it to say fallback ships the commit-subject list", line)
	}
	if strings.Contains(line, "fixed") {
		t.Errorf("on_notes_failure row = %q still names a fixed string", line)
	}
}

func TestGuide_AITransportParagraphNamesTheOneNonAIBody(t *testing.T) {
	t.Parallel()

	paragraph := aiTransportParagraph(t)
	flat := strings.Join(strings.Fields(paragraph), " ")

	const want = "the commit-subject list, the one non-AI body"
	if !strings.Contains(flat, want) {
		t.Errorf("AI-transport paragraph must carry %q; got:\n%s", want, paragraph)
	}
	if strings.Contains(flat, "fallback body") {
		t.Errorf("AI-transport paragraph still names a fallback body; got:\n%s", paragraph)
	}
	if strings.Contains(flat, "--no-ai") {
		t.Errorf("AI-transport paragraph names the --no-ai flag in a flag-free guide; got:\n%s", paragraph)
	}
}

const (
	floorOffer = "an attended release is offered the commit-subject list, writing the notes in the editor, or an abort"
	floorStop  = "an unattended one stops"
	floorMoves = "an unattended one stops with next moves fitted to the cause"
)

func TestGuide_ConfigReferenceOnNotesFailureNamesTheFloorChoice(t *testing.T) {
	t.Parallel()

	line := rowLineFor(configReferenceBody(t), "on_notes_failure")
	for _, want := range []string{floorOffer, floorStop} {
		if !strings.Contains(line, want) {
			t.Errorf("on_notes_failure row = %q, want it to say %q", line, want)
		}
	}
}

func TestGuide_AITransportParagraphNamesTheFloorChoiceWithoutAFlag(t *testing.T) {
	t.Parallel()

	paragraph := aiTransportParagraph(t)
	flat := strings.Join(strings.Fields(paragraph), " ")

	for _, want := range []string{floorOffer, floorStop, floorMoves} {
		if !strings.Contains(flat, want) {
			t.Errorf("AI-transport paragraph must say %q; got:\n%s", want, paragraph)
		}
	}
	for _, flag := range []string{" -y", "--yes", "--no-ai", "--notes-file", "--dry-run"} {
		if strings.Contains(flat, flag) {
			t.Errorf("AI-transport paragraph names mint's %q flag; got:\n%s", flag, paragraph)
		}
	}
}

func TestGuide_ConfigReferenceListsReleaseDiffExclude(t *testing.T) {
	t.Parallel()

	row, ok := configtest.MustByLevelKey(t)[configtest.RowKey{Level: config.LevelRelease, Key: "diff_exclude"}]
	if !ok {
		t.Fatal("missing SoT row for ([release], diff_exclude)")
	}
	if !containsRowLine(configReferenceBody(t), "diff_exclude", "[release]", "[]", row.Description) {
		t.Error("config reference has no [release] diff_exclude row with the [] default")
	}
}

// etiquetteBody returns the etiquette section: from its marker to the next section's.
func etiquetteBody(t *testing.T) string {
	t.Helper()

	body := setupguide.Guide()
	start := strings.Index(body, setupguide.MarkerEtiquette)
	end := strings.Index(body, setupguide.MarkerMinimalism)
	if start < 0 || end < start {
		t.Fatal("guide has no etiquette section ahead of the minimalism section")
	}
	return body[start:end]
}

func TestGuide_DiffExcludeScopeSplitsTheLevels(t *testing.T) {
	t.Parallel()

	flat := strings.Join(strings.Fields(etiquetteBody(t)), " ")
	for _, want := range []string{
		"[release].diff_exclude keeps paths out of the release-notes diff only, so commit messages still read them",
		"such as .workflows/, .claude/, other agent directories, and docs/",
		"Keep it for what neither release notes nor commit messages should read, such as lockfiles and tracked build output",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("diff_exclude scope does not say %q", want)
		}
	}
}

// The guide has the agent keep a file the project ships, which the exclusion check could
// take for tooling, in [release].diff_keep, and say so at the confirmation step.
func TestGuide_DiffExcludeScopeKeepsAShippedFileThatReadsAsTooling(t *testing.T) {
	t.Parallel()

	flat := strings.Join(strings.Fields(etiquetteBody(t)), " ")
	const want = "- [release].diff_keep lists paths the exclusion check never asks about on their own. " +
		"Where the project ships a file that reads as tooling, such as a reusable workflow other repos call (on: workflow_call), " +
		"a GitHub Action's action.yml, or a skill, prompt or template it exists to share, list it there, " +
		"and surface it in the confirmation step."
	if !strings.Contains(flat, want) {
		t.Errorf("diff_exclude scope does not say %q", want)
	}
	shared := strings.Index(flat, "Keep it for what neither release notes nor commit messages should read")
	if keep := strings.Index(flat, want); keep < shared {
		t.Errorf("the diff_keep bullet sits at %d, want it after the shared list's bullet at %d", keep, shared)
	}
}

func TestGuide_ProcedureStepFourRoutesNoiseByLevel(t *testing.T) {
	t.Parallel()

	step := numberedStep(setupguide.Guide(), "4.")
	for _, want := range []string{
		"noise only release notes should skip -> [release].diff_exclude",
		"what neither verb should read (lockfiles, build output) -> the shared diff_exclude",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("procedure step 4 does not say %q; got:\n%s", want, step)
		}
	}
}

// A repo whose release branch takes changes only by pull request sets push_branch =
// false beside changelog = false and no version_file: step 4 says so, and the pipeline
// says what such a release pushes and what its answers become. Load refuses the
// setting beside the changelog, so the guide's pairing is the one that loads.
func TestGuide_SaysHowToSetUpABranchThatTakesNoPushes(t *testing.T) {
	t.Parallel()

	guide := setupguide.Guide()
	step := numberedStep(guide, "4.")
	if want := "a release branch that takes changes only by pull request (an org ruleset or branch protection that blocks pushes but lets tags through) -> [release].push_branch = false, with [release].changelog = false and no version_file"; !strings.Contains(step, want) {
		t.Errorf("procedure step 4 does not say %q; got:\n%s", want, step)
	}
	if want := "Its pre_tag hook must leave nothing in the releasable's folder that git would commit, writing its outputs where git ignores: whatever it leaves fails the release"; !strings.Contains(step, want) {
		t.Errorf("procedure step 4 does not say %q; got:\n%s", want, step)
	}
	flat := strings.Join(strings.Fields(guide), " ")
	for _, want := range []string{
		"the annotated tag and the branch go up together in one `git push --atomic`, or, where [release].push_branch = false, the tag alone.",
		"Where [release].push_branch = false, mint commits none of this: the answers apply to that release's notes, and once the run is over an attended release asks whether to write them, a yes writing them to .mint.toml uncommitted and a no showing each changed [release] key whole, which replaces that key, never added beside it (a key set twice stops .mint.toml loading).",
		"Where [release].push_branch = false there is no artifacts commit: whatever pre_tag leaves that git would commit fails the release",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the guide does not say %q", want)
		}
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, config.FileName), []byte("[release]\npush_branch = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(root); err == nil {
		t.Error("Load took push_branch = false beside the changelog: the guide's pairing with changelog = false is stale")
	}
}

// A set ai_command replaces the shipped default whole, lean flags included, so
// step 4 must say so and name the copy-it-and-edit-`--model` remedy: an agent
// that writes a model-only command silently drops the lean flags on that verb.
func TestGuide_ProcedureStepFourSaysAICommandReplacesDefaultWhole(t *testing.T) {
	t.Parallel()

	step := numberedStep(setupguide.Guide(), "4.")
	for _, want := range []string{
		"replaces the shipped default WHOLE, lean flags included",
		"copy the shipped default",
		"--model",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("procedure step 4 does not say %q; got:\n%s", want, step)
		}
	}
}

func TestGuide_ConfigReferenceListsCommitDiffExclude(t *testing.T) {
	t.Parallel()

	row, ok := configtest.MustByLevelKey(t)[configtest.RowKey{Level: config.LevelCommit, Key: "diff_exclude"}]
	if !ok {
		t.Fatal("missing SoT row for ([commit], diff_exclude)")
	}
	if !containsRowLine(configReferenceBody(t), "diff_exclude", "[commit]", "[]", row.Description) {
		t.Error("config reference has no [commit] diff_exclude row with the [] default")
	}
}

func TestGuide_DiffExcludeScopeNamesTheCommitLevel(t *testing.T) {
	t.Parallel()

	flat := strings.Join(strings.Fields(etiquetteBody(t)), " ")
	for _, want := range []string{
		"It has three levels, and each verb's list adds to the shared one rather than replacing it",
		"[commit].diff_exclude keeps paths out of the commit-message diff only, so release notes still read them",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("diff_exclude scope does not say %q", want)
		}
	}
}

func TestGuide_ConfigReferenceSharedDiffExcludeNamesBothBuiltInExclusions(t *testing.T) {
	t.Parallel()

	for _, line := range strings.Split(configReferenceBody(t), "\n") {
		if !strings.HasPrefix(line, "| diff_exclude | top-level |") {
			continue
		}
		for _, want := range []string{"CHANGELOG.md", ".mint.toml"} {
			if !strings.Contains(line, want) {
				t.Errorf("shared diff_exclude row does not name the built-in %s exclusion; got %q", want, line)
			}
		}
		return
	}
	t.Fatal("config reference has no shared diff_exclude row")
}

func TestGuide_ConfigReferenceListsReleaseDiffKeep(t *testing.T) {
	t.Parallel()

	row, ok := configtest.MustByLevelKey(t)[configtest.RowKey{Level: config.LevelRelease, Key: "diff_keep"}]
	if !ok {
		t.Fatal("missing SoT row for ([release], diff_keep)")
	}
	if !containsRowLine(configReferenceBody(t), "diff_keep", "[release]", "[]", row.Description) {
		t.Error("config reference has no [release] diff_keep row with the [] default")
	}
}

// agentFileSection returns the agent-file section of the guide: from its marker to
// the next section's.
func agentFileSection(t *testing.T) string {
	t.Helper()

	body := setupguide.Guide()
	start := strings.Index(body, setupguide.MarkerAgentFile)
	end := strings.Index(body, setupguide.MarkerConfigReference)
	if start < 0 || end < start {
		t.Fatalf("agent-file section not found before the config reference (start %d, end %d)", start, end)
	}
	return body[start:end]
}

// The section the agent writes is found again on a later run by its heading, so
// the guide must name it as the agent guides do, and point at mint agent release.
func TestGuide_AgentFileSectionNamesTheHeadingAndPointer(t *testing.T) {
	t.Parallel()

	section := agentFileSection(t)
	for _, want := range []string{
		"## " + agentguide.SectionHeading,
		"This repo releases with mint: `./release` runs `mint release` with the\n    flags you pass.",
		"Run `mint agent release` before releasing or suggesting a\n    release, and `mint agent` for mint's other guides.",
		"CLAUDE.md or AGENTS.md, whichever the repo keeps",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("agent-file section does not say %q", want)
		}
	}
}

// The procedure closes by naming the files setup wrote, which a release refuses
// to run past until they are committed.
func TestGuide_ProcedureClosesWithTheFilesToCommit(t *testing.T) {
	t.Parallel()

	const want = "Name the files you wrote or changed (.mint.toml, ./release,\nthe agent file), and say they need committing before the next release, since a\nrelease refuses a tree that isn't clean."
	if !strings.Contains(setupguide.Guide(), want) {
		t.Errorf("procedure's closing does not say %q", want)
	}
}

// Who releases is the person's answer, defaulting to the person and bound to it
// where ./release needs a terminal; a recorded answer is kept on a re-run, and
// mint itself never edits the file.
func TestGuide_AgentFileSectionAsksWhoReleases(t *testing.T) {
	t.Parallel()

	section := agentFileSection(t)
	for _, want := range []string{
		"- the user (the default)",
		"- the agent, once the user approves",
		"- the agent, on its own.",
		"keep that choice unless the user asks to change it",
		"first read ./release, as it stands or as this setup leaves",
		"Where it asks for something in a terminal before mint starts",
		"only the user can release:\n   propose the user's line, and say why.",
		"read what the file already\n   says about releasing",
		"put that to the user as the proposed answer",
		"mint itself never",
		"Never remove it without the",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("agent-file section does not say %q", want)
		}
	}
}

// Each line the section records matches a case the release guide teaches, so an
// agent reading the file and then mint agent release finds its case there.
func TestGuide_AgentFileLinesMatchTheReleaseGuide(t *testing.T) {
	t.Parallel()

	section := agentFileSection(t)
	release, _ := agentguide.Guide(agentguide.TopicRelease)
	for _, pair := range []struct{ line, guideCase string }{
		{"The person releases this repo.", "**The person releases.**"},
		{"You release this repo once the person approves.", "**You release once the person approves.**"},
		{"You release this repo. When", "**You release.**"},
	} {
		if !strings.Contains(section, pair.line) {
			t.Errorf("agent-file section has no line %q", pair.line)
		}
		if !strings.Contains(release, pair.guideCase) {
			t.Errorf("release guide has no case %q for the line %q", pair.guideCase, pair.line)
		}
	}
}

// A re-run brings an older setup current: the procedure checks the shim, through
// mint init on the user's yes and never --force, then the agent file's section.
func TestGuide_ProcedureChecksTheShimAndTheAgentFile(t *testing.T) {
	t.Parallel()

	body := setupguide.Guide()
	step7 := numberedStep(body, "7.")
	for _, want := range []string{
		"tell the user what `mint init` will write: the shim, and a .mint.toml with no settings where there is none.",
		"With their yes, run `mint init`",
		"Never pass --force",
	} {
		if !strings.Contains(step7, want) {
			t.Errorf("procedure step 7 must say what mint init writes, run it on the user's yes, never --force: missing %q in %q", want, step7)
		}
	}
	if step := numberedStep(body, "8."); !strings.Contains(step, `"`+agentguide.SectionHeading+`" section`) {
		t.Errorf("procedure step 8 must name the agent file's section; got %q", step)
	}
	if !strings.Contains(body, "Run again in a repo mint already serves") {
		t.Error("guide must say a re-run brings a repo up to this mint's setup")
	}
}

// releasablesSection returns the releasables section of the guide: from its marker to the
// next section's.
func releasablesSection(t *testing.T) string {
	t.Helper()

	body := setupguide.Guide()
	start := strings.Index(body, setupguide.MarkerReleasables)
	end := strings.Index(body, setupguide.MarkerEtiquette)
	if start < 0 || end < start {
		t.Fatalf("releasables section not found before the etiquette section (start %d, end %d)", start, end)
	}
	return body[start:end]
}

// An agent setting mint up in a monorepo puts each releasable's config and shim in the
// releasable's folder, through mint init run there, with its paths relative to the
// releasable, and keeps [commit] at the root.
func TestGuide_ReleasablesSectionPutsEachReleasablesConfigInItsFolder(t *testing.T) {
	t.Parallel()

	section := releasablesSection(t)
	for _, want := range []string{
		"Put each releasable's .mint.toml AND its release shim in the releasable's\n  folder: run mint init in that folder",
		"Every path in a releasable's .mint.toml is relative to the releasable's\n  folder",
		"A releasable never reads the root's .mint.toml",
		"[commit] never goes in a releasable's .mint.toml, which mint refuses",
		"mint commit reads only the root's .mint.toml",
		"once the repo tracks a releasable the root\n  never releases",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("releasables section does not say %q", want)
		}
	}
}

// The tag the releasables section shows is the one mint gives a releasable with no
// tag_prefix.
func TestGuide_ReleasablesSectionShowsTheReleasablesDefaultTag(t *testing.T) {
	t.Parallel()

	if want := "`" + config.DefaultTagPrefix("apps/web") + "1.4.0`"; !strings.Contains(releasablesSection(t), want) {
		t.Errorf("releasables section does not show the default tag %s", want)
	}
}

// The guide says mint refuses [commit] in a releasable: a releasable's file holding one
// must fail to load, saying so.
func TestGuide_ReleasablesSectionCommitRefusalHolds(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "apps", "web")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte("[commit]\ncontext = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := config.LoadReleasable(root, "apps/web")
	if err == nil || !strings.Contains(err.Error(), "[commit] is not valid in a releasable") {
		t.Errorf("LoadReleasable of a releasable holding [commit] = %v, want the [commit] refusal the guide names", err)
	}
}

// The hook paragraph names MINT_RELEASABLE, "." for a repo released whole, as hooks get it,
// and says hooks run from the releasable's folder.
func TestGuide_HookParagraphNamesMintReleasable(t *testing.T) {
	t.Parallel()

	if !slices.Contains(hooks.HookEnv{}.Render(), "MINT_RELEASABLE=.") {
		t.Fatal("a repo released whole no longer gets MINT_RELEASABLE=.: reword the guide's hook paragraph")
	}
	body := setupguide.Guide()
	for _, want := range []string{
		"sh -c from the releasable's folder (the repo root for a repo released whole)",
		"MINT_RELEASABLE (the releasable's folder from the\nrepo root, such as apps/web, or . for a repo released whole)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("hook paragraph does not say %q", want)
		}
	}
}

// The guide says the shim passes --releasable with its own folder ahead of the arguments it
// is given, so a --releasable passed to it overrides its own, as the shim mint init writes
// does.
func TestGuide_ShimPassesItsFolderFirst(t *testing.T) {
	t.Parallel()

	if !strings.Contains(initgen.ReleaseShim(), `exec mint release --releasable "$(dirname "$0")" "$@"`) {
		t.Fatal("the release shim no longer passes --releasable with its own folder ahead of its arguments: reword the guide's shim paragraph")
	}
	body := setupguide.Guide()
	for _, want := range []string{
		"passing --releasable with its own folder ahead\nof the arguments it is given",
		"so it releases that folder's releasable from\nanywhere in its repo",
		"a --releasable passed to it overrides its own",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("shim paragraph does not say %q", want)
		}
	}
}

// The upgrade section brings an older shim moved into a releasable up to date with the exec
// line mint init now writes, or by running mint init there without --force.
func TestGuide_ExistingConfigUpgradesAnOldShimInAReleasable(t *testing.T) {
	t.Parallel()

	const exec = `exec mint release --releasable "$(dirname "$0")" "$@"`
	if !strings.Contains(initgen.ReleaseShim(), exec) {
		t.Fatal("the release shim's exec line has changed: reword the guide's old-shim upgrade")
	}
	body := setupguide.Guide()
	start := strings.Index(body, setupguide.MarkerExistingConfig)
	end := strings.Index(body, setupguide.MarkerAgentFile)
	if start < 0 || end < start {
		t.Fatalf("existing-config section not found before the agent-file section (at %d, %d)", start, end)
	}
	section := body[start:end]
	for _, want := range []string{
		"A shim an older mint init wrote passes no --releasable",
		"(never\n  --force, which also overwrites that .mint.toml)",
		"change its last line to\n  `" + exec + "`",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("upgrade section does not say %q", want)
		}
	}
}

// The guide says what mint init refuses below the root and that it warns when it makes
// the repo's first releasable, so the agent tells the user before running it.
func TestGuide_ReleasablesSectionNamesInitsReleasableChecks(t *testing.T) {
	t.Parallel()

	section := releasablesSection(t)
	for _, want := range []string{
		"mint init refuses a folder inside a\n  releasable or holding one",
		"one whose tag prefix another releasable\n  already uses",
		"When it makes the repo's first releasable it warns that the repo root\n  no longer releases on its own",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("releasables section does not say %q", want)
		}
	}
}

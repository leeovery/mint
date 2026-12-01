package main

import (
	"bytes"
	"errors"
	"flag"
	"regexp"
	"strings"
	"testing"

	"mint/internal/agentguide"
)

// TestRunAgent_PrintsEachGuide proves the happy path for the index and every
// topic: the guide byte for byte on stdout, nothing on stderr, exit 0.
func TestRunAgent_PrintsEachGuide(t *testing.T) {
	t.Parallel()

	for _, topic := range append([]string{""}, agentguide.Topics()...) {
		want, _ := agentguide.Guide(topic)
		var args []string
		if topic != "" {
			args = []string{topic}
		}

		var out, errBuf bytes.Buffer
		if code := runAgent(args, &out, &errBuf); code != 0 {
			t.Errorf("mint agent %s exited %d, want 0", topic, code)
		}
		if out.String() != want {
			t.Errorf("mint agent %s stdout = %q, want agentguide.Guide(%q)", topic, out.String(), topic)
		}
		if errBuf.Len() != 0 {
			t.Errorf("mint agent %s wrote to stderr: %q", topic, errBuf.String())
		}
	}
}

// TestRunAgent_RunsAnywhere proves mint agent, like setup, resolves no repo: from
// a directory that is not a git repository it still prints its guide.
func TestRunAgent_RunsAnywhere(t *testing.T) {
	t.Chdir(t.TempDir())

	var out, errBuf bytes.Buffer
	if code := runAgent([]string{agentguide.TopicRelease}, &out, &errBuf); code != 0 {
		t.Fatalf("mint agent release exited %d outside a git repo, want 0: %s", code, errBuf.String())
	}
	if want, _ := agentguide.Guide(agentguide.TopicRelease); out.String() != want {
		t.Error("mint agent release outside a git repo did not print the release guide")
	}
}

func TestRunAgent_HelpExitsZero(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"-h"}, {"--help"}, {"release", "--help"}} {
		var out, errBuf bytes.Buffer
		if code := runAgent(args, &out, &errBuf); code != 0 {
			t.Errorf("mint agent %s exited %d, want 0", strings.Join(args, " "), code)
		}
		if out.String() != agentUsage {
			t.Errorf("mint agent %s stdout = %q, want agentUsage", strings.Join(args, " "), out.String())
		}
	}
}

// TestRunAgent_BadArgsAreUsageErrors proves an unknown topic, an empty one, a
// second topic and an unknown flag each fail as a usage error: exit 2, a diagnostic on stderr and
// no guide on stdout.
func TestRunAgent_BadArgsAreUsageErrors(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"releases"}, {""}, {"release", "commit"}, {"--nope"}} {
		var out, errBuf bytes.Buffer
		if code := runAgent(args, &out, &errBuf); code != usageExitCode {
			t.Errorf("mint agent %s exited %d, want the usage error %d", strings.Join(args, " "), code, usageExitCode)
		}
		if errBuf.Len() == 0 {
			t.Errorf("mint agent %s wrote no diagnostic to stderr", strings.Join(args, " "))
		}
		if out.Len() != 0 {
			t.Errorf("mint agent %s wrote to stdout: %q", strings.Join(args, " "), out.String())
		}
	}
}

func TestRunAgent_UnknownTopicNamesTheTopics(t *testing.T) {
	t.Parallel()

	_, err := parseAgentArgs([]string{"releases"})
	if err == nil {
		t.Fatal("parseAgentArgs(releases) returned no error")
	}
	if errors.Is(err, flag.ErrHelp) {
		t.Fatal("parseAgentArgs(releases) returned flag.ErrHelp")
	}
	for _, topic := range agentguide.Topics() {
		if !strings.Contains(err.Error(), topic) {
			t.Errorf("unknown-topic diagnostic %q does not name the topic %q", err, topic)
		}
	}
}

func TestRun_Agent_EmitsGuideToStdout(t *testing.T) {
	stdout, stderr := captureStdStreams(t)

	if code := run([]string{"agent", "release"}); code != 0 {
		t.Fatalf("run([agent release]) exit code = %d, want 0", code)
	}
	want, _ := agentguide.Guide(agentguide.TopicRelease)
	if out := stdout(); out != want {
		t.Errorf("run([agent release]) stdout is not the release guide; got %q", out)
	}
	if errOut := stderr(); errOut != "" {
		t.Errorf("run([agent release]) wrote to stderr: %q", errOut)
	}
}

func TestUnknownCommandMessage_ListsAgent(t *testing.T) {
	t.Parallel()

	if !strings.Contains(unknownCommandMessage, "mint agent") {
		t.Errorf("unknown-command message = %q, want it to list `mint agent`", unknownCommandMessage)
	}
}

// TestAgentGuides_TrackTheirVerbsFlags keeps each agent guide in step with the
// --help texts of the verbs it covers, both ways: every flag a verb's help lists
// is named in the guide, by its short or long spelling, so a new flag can't ship
// with the agent unaware of it; and every flag the guide names is one those verbs
// take, so a renamed or removed flag can't leave the guide naming it.
func TestAgentGuides_TrackTheirVerbsFlags(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		topic  string
		usages []string
	}{
		{agentguide.TopicRelease, []string{releaseUsage, regenerateUsage}},
		{agentguide.TopicCommit, []string{commitUsage}},
	} {
		body, _ := agentguide.Guide(tc.topic)

		known := map[string]bool{"--help": true}
		for _, usage := range tc.usages {
			for _, spellings := range usageFlagSpellings(usage) {
				named := false
				for _, s := range spellings {
					known[s] = true
					if flagToken(s).MatchString(body) {
						named = true
					}
				}
				if !named {
					t.Errorf("mint agent %s names none of %v", tc.topic, spellings)
				}
			}
		}

		for _, f := range guideFlags(body) {
			if !known[f] {
				t.Errorf("mint agent %s names %s, which its verbs' --help doesn't list", tc.topic, f)
			}
		}
	}
}

// usageFlagSpellings reads a curated usage text's flag lines: "  -p, --patch   …"
// gives [-p --patch], and "      --set-version V  …" gives [--set-version].
func usageFlagSpellings(usage string) [][]string {
	var flags [][]string
	for _, line := range strings.Split(usage, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "-") {
			continue
		}
		head, _, _ := strings.Cut(trimmed, "  ")
		var spellings []string
		for _, part := range strings.Split(head, ", ") {
			spellings = append(spellings, strings.Fields(part)[0])
		}
		flags = append(flags, spellings)
	}
	return flags
}

// flagToken matches a flag spelling as a token of its own, so -p never matches
// inside --plain.
func flagToken(spelling string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^A-Za-z0-9-])` + regexp.QuoteMeta(spelling) + `(?:[^A-Za-z0-9-]|$)`)
}

// dashedWord finds each run that opens with one or two dashes, for guideFlags to
// judge.
var dashedWord = regexp.MustCompile(`--?[A-Za-z][A-Za-z0-9-]*`)

// gitCommand finds a git command the guide names, inline in backticks or on a code
// block's line of its own: its flags are git's, not mint's.
var gitCommand = regexp.MustCompile("`git [^`]*`|(?m)^git .*$")

// guideFlags returns every flag spelling a guide names outside its git commands: a
// long --flag, or a short -x, each standing as a token of its own, so the
// "-release" of "pre-release" is no flag.
func guideFlags(body string) []string {
	body = gitCommand.ReplaceAllString(body, "")
	var flags []string
	for _, loc := range dashedWord.FindAllStringIndex(body, -1) {
		if loc[0] > 0 && isWordByte(body[loc[0]-1]) {
			continue
		}
		word := body[loc[0]:loc[1]]
		if !strings.HasPrefix(word, "--") && len(word) != 2 {
			continue
		}
		flags = append(flags, word)
	}
	return flags
}

func isWordByte(b byte) bool {
	return b == '-' || b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

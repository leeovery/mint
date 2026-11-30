package agentguide_test

import (
	"strings"
	"testing"
	"time"

	"mint/internal/agentguide"
	"mint/internal/notescache"
	"mint/internal/presenter"
	"mint/internal/version"
)

func guide(t *testing.T, topic string) string {
	t.Helper()

	body, ok := agentguide.Guide(topic)
	if !ok {
		t.Fatalf("Guide(%q) reports no such topic", topic)
	}
	if strings.TrimSpace(body) == "" {
		t.Fatalf("Guide(%q) is empty", topic)
	}
	return body
}

// Every topic the index promises must exist, and the index must name each one as
// the command that prints it, so an agent reading the index can reach every guide.
func TestIndex_NamesEveryTopicsCommand(t *testing.T) {
	t.Parallel()

	index := guide(t, "")
	for _, topic := range agentguide.Topics() {
		guide(t, topic)
		if want := "`mint agent " + topic + "`"; !strings.Contains(index, want) {
			t.Errorf("index does not name %s", want)
		}
	}
}

func TestGuide_UnknownTopicIsNotFound(t *testing.T) {
	t.Parallel()

	for _, topic := range []string{"releases", "setup", "Release", " "} {
		if body, ok := agentguide.Guide(topic); ok || body != "" {
			t.Errorf("Guide(%q) = %q, %v; want \"\", false", topic, body, ok)
		}
	}
}

// Each guide opens with a heading of its own, so a reader can tell them apart.
func TestGuides_OpenWithADistinctHeading(t *testing.T) {
	t.Parallel()

	seen := map[string]string{}
	for _, topic := range append([]string{""}, agentguide.Topics()...) {
		first, _, _ := strings.Cut(guide(t, topic), "\n")
		if !strings.HasPrefix(first, "# ") {
			t.Errorf("guide %q must open with a level-one heading, got %q", topic, first)
		}
		if other, dup := seen[first]; dup {
			t.Errorf("guides %q and %q share the heading %q", topic, other, first)
		}
		seen[first] = topic
	}
}

// The guides match the installed mint, as the setup guide does, so none of them
// may send an agent to the README, which can lag the binary.
func TestGuides_NameNoReadme(t *testing.T) {
	t.Parallel()

	for _, topic := range append([]string{""}, agentguide.Topics()...) {
		if strings.Contains(guide(t, topic), "README") {
			t.Errorf("guide %q mentions a README", topic)
		}
	}
}

// The index and the release guide send the agent to the repo's section on who
// releases by the heading the setup guide writes it under.
func TestGuides_NameTheReleasingSectionByItsHeading(t *testing.T) {
	t.Parallel()

	for _, topic := range []string{"", agentguide.TopicRelease} {
		if want := `"` + agentguide.SectionHeading + `"`; !strings.Contains(guide(t, topic), want) {
			t.Errorf("guide %q does not name the section %s", topic, want)
		}
	}
}

// The release guide states who releases where nothing says: the person. It
// carries all three answers the setup guide records, and says the person's word
// at the time wins over the file.
func TestRelease_CarriesWhoReleases(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, want := range []string{
		"**The person releases.** This is the default, and it applies wherever nothing says otherwise.",
		"Their asking is the go-ahead: release straight through.",
		"**You release once the person approves.**",
		"**You release.**",
		"What the person says at the time wins over the file",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
	}
}

// The overuse this guide exists to stop: an agent working out the next version
// and pinning it. The bump flags compute it; --set-version is the person's.
func TestRelease_KeepsSetVersionForThePerson(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, want := range []string{
		"`--set-version X.Y.Z` pins an exact version, only when the person names one.",
		"Never work out the next version and pass it: the bump flags do that.",
		"Never edit the version file or `CHANGELOG.md` for a release: mint writes both.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
	}
}

// The guide quotes mint's own words for a question with no terminal, and tells
// the agent they are not an instruction. A reworded message must reword the guide.
func TestRelease_QuotesTheNotInteractiveMessage(t *testing.T) {
	t.Parallel()

	const quoted = "pass -y to run unattended"
	if !strings.Contains(presenter.ErrNotInteractive.Error(), quoted) {
		t.Fatalf("presenter.ErrNotInteractive = %q no longer says %q: reword the release guide", presenter.ErrNotInteractive, quoted)
	}
	if !strings.Contains(guide(t, agentguide.TopicRelease), `"`+quoted+`"`) {
		t.Errorf("release guide does not quote %q", quoted)
	}
}

// The preview flow reuses the dry run's notes "within the hour": the notes
// cache's lifetime. A changed lifetime must change the guide.
func TestRelease_StatesTheNotesCacheLifetime(t *testing.T) {
	t.Parallel()

	if notescache.TTL != time.Hour {
		t.Fatalf("notescache.TTL = %v: the release guide says the preview's notes last \"within the hour\"", notescache.TTL)
	}
	if !strings.Contains(guide(t, agentguide.TopicRelease), "within the hour") {
		t.Error("release guide does not say how long the preview's notes last")
	}
}

// A repo with no tag bumps from 0.0.0, so -m cuts 0.1.0 and -M cuts 1.0.0, as the
// guide says: no first release needs --set-version.
func TestRelease_FirstReleaseVersionsHold(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, tc := range []struct {
		bump version.Bump
		flag string
	}{
		{version.BumpMinor, "-m"},
		{version.BumpMajor, "-M"},
	} {
		next := version.Next(version.SemVer{}, tc.bump).String("")
		if want := "`" + tc.flag + "` cuts " + next; !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
	}
}

// The commit guide keeps mint commit the person's choice: the agent writes its
// own commits unless asked.
func TestCommit_LeavesCommittingToTheAgentUnlessAsked(t *testing.T) {
	t.Parallel()

	if want := "Write your own commits unless the person asks you to use mint."; !strings.Contains(guide(t, agentguide.TopicCommit), want) {
		t.Errorf("commit guide does not say %q", want)
	}
}

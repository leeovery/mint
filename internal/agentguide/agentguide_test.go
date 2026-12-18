package agentguide_test

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"mint/internal/agentguide"
	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/preflight"
	"mint/internal/presenter"
	"mint/internal/record"
	"mint/internal/runner"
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

// The preview's real run ships the notes the person approved, from the preview or,
// where they changed them or mint keeps no preview, from a file, never notes the AI
// writes afresh that nobody saw; where mint refuses the preview, the person sees a new
// one.
func TestRelease_PreviewReleasesWithTheApprovedNotes(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, want := range []string{
		"Run `./release -m --dry-run --plain`.",
		"`" + notesOpener + "`",
		"`" + notesCloser + "`",
		"On their yes, release with the same bump plus `--from-preview -y`: `./release -m --from-preview -y`.",
		"mint ships exactly the notes the preview showed, and calls no AI",
		"mint refuses before changing anything, says which, and exits 1: preview again, and show the person again.",
		"Where it says mint has no cache directory, previewing again can't help, as no preview can be kept: write the notes the person saw to a file outside the repo, and release with the same bump plus `--notes-file <file> -y`, as in step 4.",
		"Where the person changed the notes, write their version of those lines to a file outside the repo",
		"release with the same bump plus `--notes-file <file> -y`",
		"mint ships that file's text as it is, and calls no AI",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
	}
}

// The delimiters the guide tells the agent to cut the notes from.
const (
	notesOpener = "--- release notes v<version> ---"
	notesCloser = "--- end notes ---"
)

// Plain prints the notes between the delimiters the guide names: renamed
// delimiters must reword the guide.
func TestRelease_PlainNotesDelimitersHold(t *testing.T) {
	t.Parallel()

	const version, body = "1.2.0", "## Features\n\n- a thing"
	var out bytes.Buffer
	presenter.NewPlainPresenter(&out, io.Discard).ShowNotes(presenter.Notes{Version: version, Body: body})

	want := strings.Replace(notesOpener, "<version>", version, 1) + "\n" + body + "\n" + notesCloser + "\n"
	if out.String() != want {
		t.Errorf("plain notes = %q, want the guide's delimiters around the body: %q", out.String(), want)
	}
}

// The first release's body is the one the guide quotes.
func TestRelease_QuotesTheFirstReleaseBody(t *testing.T) {
	t.Parallel()

	if want := `"` + record.FirstReleaseBody + `"`; !strings.Contains(guide(t, agentguide.TopicRelease), want) {
		t.Errorf("release guide does not quote the first release's body %s", want)
	}
}

// The remote check refuses a branch behind its remote: the release pushes the
// agent's unpushed commits with the tag, unless push_branch = false, where it refuses
// one ahead too, so the agent lands them by pull request first, and the exclusion
// check's answers are asked about once the run is over.
func TestRelease_NeedsABranchNotBehindItsRemote(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, want := range []string{
		"on the release branch, not behind its remote.",
		"Your commits needn't be pushed: the release pushes them with the tag, unless the release branch takes no pushes.",
		"Where `.mint.toml` sets `push_branch = false` under `[release]`, the release branch takes changes only by pull request. Land your commits there by pull request before a release: mint refuses a branch ahead of its remote.",
		"once the run is over mint asks whether to write them to `.mint.toml`. A yes writes them and commits nothing, leaving `.mint.toml` changed in the tree. A no leaves the file as it was, and mint shows each changed `[release]` key whole.",
		"Each key shown replaces that key in `.mint.toml`, never added beside it: a key set twice stops `.mint.toml` loading.",
		`Being behind the remote is the person's to settle: mint says "` + pullAndReview + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
	}
}

// What the guide quotes mint saying to a branch behind its remote.
const pullAndReview = "pull and review"

// The remote check says the words the guide quotes: a reworded refusal must
// reword the guide.
func TestRelease_QuotesTheBehindRemoteRefusal(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.SeedCall("git", []string{"rev-list", "--left-right", "--count", "@{u}...HEAD"}, runner.ScriptedCall{Result: runner.Result{Stdout: "1\t0\n"}})

	err := preflight.CheckRemoteSync(t.Context(), r, "main", true)
	if err == nil {
		t.Fatal("CheckRemoteSync passed a branch one commit behind its remote")
	}
	if !strings.Contains(err.Error(), pullAndReview) {
		t.Errorf("CheckRemoteSync's refusal %q no longer says %q: reword the release guide", err, pullAndReview)
	}
}

// A failure after the push only warns and still exits 0, so the guide sends the
// agent to the output, not only the exit code.
func TestRelease_ExitZeroCanCarryAWarning(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, want := range []string{
		"the release stands, and the run still exits 0.",
		"read the output for a warning, not only the exit code",
		"Exit 0 means it finished. For a real release, that means the release happened, though it may carry a warning from after the push; for a dry run, that nothing changed.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
	}
}

// The steps an unwind that can't finish lists are the person's to run.
func TestRelease_UnwindStepsGoToThePerson(t *testing.T) {
	t.Parallel()

	if want := "Take those steps to the person, and never run them yourself."; !strings.Contains(guide(t, agentguide.TopicRelease), want) {
		t.Errorf("release guide does not say %q", want)
	}
}

// ./release is the project's script and may do more than run mint, so the agent
// reads it before using it.
func TestRelease_ReadsTheReleaseScriptFirst(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, want := range []string{
		"Read `./release` first.",
		"you can't release: the person does.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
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

// -a and -A sweep in the person's changes too, and a bare mint commit takes the
// whole index, so the guide's example stages the agent's own files, checks that
// nothing else is staged, and leaves those flags to the person.
func TestCommit_ExampleStagesYourOwnFiles(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicCommit)
	for _, want := range []string{
		"git add <your files>\ngit diff --cached --name-only\nmint commit -y\n",
		"With no flag, mint commits the whole index.",
		"lists files that aren't yours, ask the person before you commit.",
		"`-a` takes every change to tracked files, and `-A` every change, the person's included, so use them only when the person asks.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("commit guide does not say %q", want)
		}
	}
	for _, unwanted := range []string{"mint commit -a", "mint commit -A"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("commit guide's example must not use %q", unwanted)
		}
	}
}

// In a repo with releasables the guide sends the agent to the releasable's own script or
// --releasable, and shows the tag a releasable with no tag_prefix gets.
func TestRelease_ReleasesAReleasableWithItsScriptOrTheFlag(t *testing.T) {
	t.Parallel()

	body := guide(t, agentguide.TopicRelease)
	for _, want := range []string{
		"release a releasable with its own script, `apps/web/release`, which works from anywhere in the repo, or with `mint release --releasable apps/web`.",
		"A releasable's tags carry its folder: `" + config.DefaultTagPrefix("apps/web") + "1.4.0`.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("release guide does not say %q", want)
		}
	}
}

// What the guide quotes mint saying at the root of a repo with releasables.
const rootWithReleasables = "run mint in one of them, or pass --releasable"

// The root's refusal says the words the guide quotes: a reworded refusal must reword
// the guide.
func TestRelease_QuotesTheRootWithReleasablesRefusal(t *testing.T) {
	t.Parallel()

	if msg := (gitrepo.RootWithReleasablesError{Releasables: []string{"apps/web"}}).Error(); !strings.Contains(msg, rootWithReleasables) {
		t.Fatalf("RootWithReleasablesError = %q no longer says %q: reword the release guide", msg, rootWithReleasables)
	}
	if want := `"` + rootWithReleasables + `"`; !strings.Contains(guide(t, agentguide.TopicRelease), want) {
		t.Errorf("release guide does not quote %s", want)
	}
}

package engine_test

// This file holds the golden release runs whose notes have something pointed out under
// them, each drawn two ways: on the rail, its frame in testdata/frames beside the other
// release runs' (TestRail_Frames), and in plain, its transcript, stdout then stderr, held
// to testdata/plain beside regenerate's.

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"mint/internal/engine"
	"mint/internal/presenter"
	"mint/internal/version"
)

// breakingNotes are notes listing a breaking change, as DefaultPrompt's format lists one.
const breakingNotes = "Webhooks are signed with SHA-256 now.\n" +
	"\n" +
	"💥 Breaking\n" +
	"- Webhook signatures move to SHA-256 — update your verifier to read the new header.\n" +
	"\n" +
	"✨ Added\n" +
	"- Failed webhook deliveries retry with backoff for up to an hour.\n"

// githubExcluded is a [release] list leaving the repo's workflows out of the notes, as
// infra-ci's answers did.
const githubExcluded = "[release]\ndiff_exclude = [\".github/\"]\n"

// pointedRun is one golden release run of pigeon from v1.2.3 to v1.3.0, a minor: its
// config, whether it runs under -y, the review's answers after the version's y on an
// attended run, whether its frame is the screen as the review asks rather than once the
// run is over, whether it ends in an abort, and what it scripts.
type pointedRun struct {
	config   string
	yes      bool
	review   string
	atReview bool
	aborted  bool
	script   func(w *railWorld)
}

var pointedRuns = map[string]pointedRun{
	// The release's notes the maintenance line, its every change under .github/, which
	// its [release] list leaves out: the review names what the list left out under the
	// notes, the first three paths and a count of the rest.
	"release-maintenance-left-out-100": {config: githubExcluded, review: "y\n", atReview: true, script: func(w *railWorld) {
		w.workflowsOnly()
	}},
	// The same release under -y, which draws no notes on the rail: what the list left out
	// warns on the notes node, and plain prints it once, as the warning.
	"release-maintenance-left-out-yes-100": {config: githubExcluded, yes: true, script: func(w *railWorld) {
		w.workflowsOnly()
	}},
	// A minor whose notes list a breaking change: the review says it calls for a major.
	"release-breaking-review-100": {review: "y\n", atReview: true, script: func(w *railWorld) {
		w.breakingNotes()
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
	}},
	// The same review answered n: the run's next move is the release again as a major.
	"release-breaking-aborted-100": {review: "n\n", aborted: true, script: func(w *railWorld) {
		w.breakingNotes()
	}},
	// The same release under -y, which draws no notes on the rail: the breaking change
	// warns on the notes node, and plain prints it once, as the warning.
	"release-breaking-yes-100": {yes: true, script: func(w *railWorld) {
		w.breakingNotes()
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
	}},
}

// workflowsOnly scripts a release whose every change is under .github/: the preflight, the
// empty diff the [release] list leaves, the read of what it left out, and the release
// landing.
func (w *railWorld) workflowsOnly() {
	w.readGates(false)
	w.f.SeedSequence("git", ScriptedOut("")) // diff v1.2.3..HEAD: every change under .github/
	seedLeftOut(w.f, priorTag+"..HEAD", ".",
		".github/workflows/build.yml", ".github/workflows/deploy.yml", "CHANGELOG.md",
		".github/actions/setup/action.yml", ".github/dependabot.yml")
	w.recorded()
	w.pushed()
	w.published(ScriptedOut(railURL + "\n"))
}

// breakingNotes scripts the preflight and the AI notes, listing a breaking change.
func (w *railWorld) breakingNotes() {
	w.readGates(false)
	seedNormalAINotes(w.f)
	seedClaudeAfterCheck(w.f, ScriptedOut(breakingNotes))
}

// railPointed runs r on the rail, and returns its frame and error.
func railPointed(t *testing.T, r pointedRun) (string, error) {
	t.Helper()
	var screen string
	var w *railWorld
	var in io.Reader = strings.NewReader(r.answers())
	if r.atReview {
		in = io.MultiReader(strings.NewReader("y\n"), &askedInput{r: strings.NewReader(r.review), asked: func() { screen = w.term.ANSI() }})
	}
	w = newRailWorldReading(t, railCols, railRows, r.config, in, r.yes)
	r.script(w)
	drawn, err := w.release(t, nil)
	if r.atReview {
		return screen, err
	}
	return drawn, err
}

// answers is what r's run reads: nothing under -y, else the version's y, then the
// review's answers.
func (r pointedRun) answers() string {
	if r.yes {
		return ""
	}
	return "y\n" + r.review
}

// plainPointed runs r in plain, as the startup seam builds it under -y, and returns its
// transcript and error.
func plainPointed(t *testing.T, r pointedRun) (string, error) {
	t.Helper()
	w := newRailWorld(t, r.config, "", r.yes)
	var p presenter.Presenter
	var read func() string
	if r.yes {
		p, read = plainUnderYes(t)
	} else {
		var out, errOut bytes.Buffer
		p = presenter.NewPlainPresenterWithInput(&out, &errOut, strings.NewReader(r.answers()))
		read = func() string { return transcript(out.String(), errOut.String()) }
	}
	w.deps.Presenter = p
	r.script(w)
	err := engine.Release(t.Context(), w.deps, engine.ReleaseOptions{Bump: version.BumpMinor, Now: fixedClock})
	presenter.Close(p)
	return read(), err
}

// pointedFrames draws every pointed run on the rail, by name.
func pointedFrames(t *testing.T) map[string]string {
	t.Helper()
	drawn := map[string]string{}
	for name, r := range pointedRuns {
		screen, err := railPointed(t, r)
		if aborted := err != nil; aborted != r.aborted {
			t.Errorf("%s: Release returned %v, want aborted %v", name, err, r.aborted)
		}
		drawn[name] = screen
	}
	return drawn
}

func TestPointedRuns_PlainTranscripts(t *testing.T) {
	t.Parallel()

	for name, r := range pointedRuns {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			transcript, err := plainPointed(t, r)
			if aborted := err != nil; aborted != r.aborted {
				t.Errorf("the run returned %v, want aborted %v", err, r.aborted)
			}
			heldPlain(t, name, transcript)
		})
	}
}

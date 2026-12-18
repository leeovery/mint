package engine_test

// This file holds the golden runs of a release on the rail, and the check holding them,
// the regenerate runs (regenerate_runs_test.go) and the init runs (init_runs_test.go)
// to their frames: the real
// orchestrator, its git, AI and gh scripted on a FakeRunner, drawing through a RailPresenter onto a
// virtual terminal 100 columns wide with colour off. Each run's whole screen once it
// is over, scrollback included, is held to its frame in testdata/frames cell for
// cell. The engine is timed by a clock that steps at each read, and the presenter's
// spinner never ticks, so every time and frame is the same in every run.
// `go test ./internal/engine -run Frames -update` writes the frames again.

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muesli/termenv"

	"mint/internal/ai"
	"mint/internal/engine"
	"mint/internal/git"
	"mint/internal/presenter"
	"mint/internal/presenter/frametest"
	"mint/internal/release"
	"mint/internal/runner"
	"mint/internal/timings"
	"mint/internal/version"
)

const (
	railCols, railRows = 100, 40
	railURL            = "https://github.com/acme/pigeon/releases/tag/v1.3.0"
	railNotes          = "Webhooks retry on their own now, so a flaky endpoint no longer drops events.\n" +
		"\n" +
		"## ✨ Added\n" +
		"- Failed webhook deliveries retry with backoff for up to an hour.\n" +
		"\n" +
		"## 🐛 Fixed\n" +
		"- Signing secrets with a trailing newline are accepted again.\n"
	railRegenNotes = "Webhooks now retry failed deliveries for up to an hour.\n" +
		"\n" +
		"## ✨ Added\n" +
		"- Backoff retries for failed webhook deliveries.\n"
	pushRejectedStderr = " ! [rejected]        main -> main (fetch first)\n" +
		"error: failed to push some refs to 'https://github.com/acme/pigeon'\n"
	ghFailure = "HTTP 502: Bad Gateway (https://api.github.com/repos/acme/pigeon/releases)\n"
	// changelogRefusalStderr is git refusing a reset --keep over the user's own edit to
	// CHANGELOG.md, which mint's commit changed.
	changelogRefusalStderr = "error: Entry 'CHANGELOG.md' not uptodate. Cannot merge.\n" +
		"fatal: Could not reset index file to revision 'startsha'.\n"
)

// railEpoch is when every golden run starts.
var railEpoch = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

// steppingClock is the engine's clock in the golden runs: each read is step past the
// one before.
type steppingClock struct {
	mu   sync.Mutex
	now  time.Time
	step time.Duration
}

func (c *steppingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(c.step)
	return c.now
}

// pigeonHistory is pigeon's history of each stage a release with a pre_tag hook times,
// and of the rest: 3m 09.6s of hook (~3m 10s), 4s of check, 38s of notes, 3s of push
// and 8s of the rest, 4m 02.6s in all, which the rail cuts to ~4m 02s.
func pigeonHistory() *timings.History {
	h := new(timings.History)
	h.Add("pre_tag", "build.sh", 189600*time.Millisecond)
	h.Add("check", "", 4*time.Second)
	h.Add("notes", "", 38*time.Second)
	h.Add("push", "", 3*time.Second)
	h.Add("rest", "", 8*time.Second)
	return h
}

// stillTicker is a spinner clock that never ticks.
func stillTicker(time.Duration) (<-chan time.Time, func()) {
	return make(chan time.Time), func() {}
}

// railWorld is pigeon released on the rail: its root at ~/Code/pigeon under a home of
// its own, its commands scripted, and the deps of a run drawing on the terminal.
type railWorld struct {
	root string
	f    *runner.FakeRunner
	term *frametest.Terminal
	p    *presenter.RailPresenter
	deps engine.ReleaseDeps
}

// newRailWorld is pigeon at a terminal under config, answering its questions with
// answers, a line each, under -y where yes says so.
func newRailWorld(t *testing.T, config, answers string, yes bool) *railWorld {
	t.Helper()
	return newRailWorldSized(t, railCols, railRows, config, answers, yes)
}

// newRailWorldSized is newRailWorld on a terminal cols wide and rows tall.
func newRailWorldSized(t *testing.T, cols, rows int, config, answers string, yes bool) *railWorld {
	t.Helper()
	return newRailWorldReading(t, cols, rows, config, strings.NewReader(answers), yes)
}

// newRailWorldReading is newRailWorldSized reading its answers from in.
func newRailWorldReading(t *testing.T, cols, rows int, config string, in io.Reader, yes bool) *railWorld {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, "Code", "pigeon")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		writeConfig(t, root, config)
	}
	w := &railWorld{root: root, f: runner.NewFakeRunner(), term: frametest.NewTerminal(cols, rows)}
	seedCommitsBehind(w.f, "Sketch the export design")
	w.p = presenter.NewRailPresenter(w.term,
		presenter.WithRailInput(in),
		presenter.WithRailGating(yes, true),
		presenter.WithRailProfile(termenv.Ascii),
		presenter.WithRailSize(func() (int, int) { return cols, rows }),
		presenter.WithRailTicker(stillTicker),
		presenter.WithRailClock(func() time.Time { return railEpoch }),
	)
	mut := git.NewMutator(w.f)
	w.deps = engine.ReleaseDeps{
		Presenter:        w.p,
		Runner:           w.f,
		Mutator:          mut,
		Releaser:         release.NewReleaser(mut),
		Yes:              yes,
		StdinInteractive: true,
		MintVersion:      "0.1.2",
		Home:             home,
		Clock:            (&steppingClock{now: railEpoch, step: 700 * time.Millisecond}).Now,
	}
	w.deps = withNoteCache(t, w.deps)
	return w
}

// readGates scripts git from the repo's root to the starting commit's capture: pigeon
// at v1.2.3 on main, a commit ahead of origin, every preflight gate passing, its work
// stashed first under --autostash.
func (w *railWorld) readGates(stash bool) {
	w.readGatesSynced(stash, "0\t1")
}

// readGatesSynced is readGates with the remote sync check answering sync, its behind
// and ahead counts.
func (w *railWorld) readGatesSynced(stash bool, sync string) {
	seedNoReleasables(w.f, w.root)
	seedNoCommitMessages(w.f, priorTag+"..HEAD")
	w.f.SeedSequence("git",
		ScriptedOut(w.root),        // rev-parse --show-toplevel
		ScriptedOut("origin/main"), // symbolic-ref --short origin/HEAD
		ScriptedOut(priorTag+"\n"), // tag --list
		ScriptedHead(),             // rev-parse HEAD --abbrev-ref HEAD (the start station)
	)
	if stash {
		w.f.SeedSequence("git", stashSaved()) // stash push --include-untracked
	}
	seedProvider(w.f)
	w.f.SeedSequence("git",
		ScriptedOut(""),          // fetch --tags
		ScriptedOut(""),          // status --porcelain (clean)
		ScriptedOut("main"),      // rev-parse --abbrev-ref HEAD (on branch)
		ScriptedNonZero(),        // rev-parse -q --verify refs/tags/v1.3.0 (absent)
		ScriptedOut(sync),        // rev-list left-right count
		ScriptedOut(""),          // ls-remote --tags (tag free remote)
		ScriptedOut(startingSHA), // rev-parse HEAD (capture the clean start)
	)
}

// notes scripts the AI notes: the diff and its Change Map, the exclusion check
// finding nothing, then the notes written in one call.
func (w *railWorld) notes() {
	seedNormalAINotes(w.f)
	seedClaudeAfterCheck(w.f, ScriptedOut(railNotes))
}

// recorded scripts the bookkeeping commit, the provider's detection and the tag.
func (w *railWorld) recorded() {
	w.f.SeedSequence("git",
		unchangedFiles,   // the read of whether the user changed the files mint writes
		ScriptedOut(""),  // -C root add CHANGELOG.md
		headBeforeCommit, // HEAD before the commit
		ScriptedOut(""),  // -C root commit -m
		headAfterCommit,  // HEAD after it
		committedPaths,   // the paths the commit changed
		ScriptedOut(""),  // tag -a v1.3.0 -F -
	)
}

// pushed scripts the atomic push going through.
func (w *railWorld) pushed() {
	w.f.SeedSequence("git", ScriptedOut("")) // push --atomic origin HEAD v1.3.0
}

// published scripts gh signed in, and the release's creation answering with publish.
func (w *railWorld) published(publish runner.ScriptedCall) {
	w.f.SeedSequence("gh", ScriptedOut(""), publish) // auth status, release create
}

// downgraded scripts origin on a host mint can't publish to: the release warns that
// it is tag + push only, and never asks gh anything.
func (w *railWorld) downgraded() {
	seedRemote(w.f, ScriptedOut("git@gitlab.com:me/pigeon.git"))
}

// commitsBehind scripts the read of the commits behind the check's suggestion of glob
// to list subjects, one a line.
func (w *railWorld) commitsBehind(glob string, subjects ...string) {
	w.f.SeedCall("git", []string{"log", "--reverse", "--format=%s", "v1.2.3..HEAD", "--", glob}, ScriptedOut(strings.Join(subjects, "\n")+"\n"))
}

// atReview is a world answering the version y, then keeping in screen the terminal
// as the next question asks, the review or else the exclusion check's first pause,
// then answering it, and those after it, with answers.
func atReview(t *testing.T, answers string, screen *string) *railWorld {
	t.Helper()
	var w *railWorld
	in := io.MultiReader(strings.NewReader("y\n"), &askedInput{r: strings.NewReader(answers), asked: func() { *screen = w.term.ANSI() }})
	w = newRailWorldReading(t, railCols, railRows, "", in, false)
	return w
}

// askedInput is answers that, as the first is read, call asked: once the question
// reading it is drawn.
type askedInput struct {
	r     io.Reader
	once  sync.Once
	asked func()
}

func (in *askedInput) Read(p []byte) (int, error) {
	in.once.Do(in.asked)
	return in.r.Read(p)
}

// release runs a minor release with opts set, then ends the drawing as the cmd layer
// does, and returns the run's error and everything on the terminal.
func (w *railWorld) release(t *testing.T, set func(*engine.ReleaseOptions)) (string, error) {
	t.Helper()
	opts := engine.ReleaseOptions{Bump: version.BumpMinor, Now: fixedClock}
	if set != nil {
		set(&opts)
	}
	err := engine.Release(t.Context(), w.deps, opts)
	w.p.Close()
	if terr := w.term.Err(); terr != nil {
		t.Fatalf("the terminal was written what it can't apply: %v", terr)
	}
	return w.term.ANSI(), err
}

// glimpse keeps the terminal's screen as it stands when the run first runs name with
// arg as its first argument, as a reader sees it while that command runs; frame holds
// it once the run is over.
func (w *railWorld) glimpse(name, arg string) *glimpsing {
	g := &glimpsing{FakeRunner: w.f, term: w.term, name: name, arg: arg}
	g.wire(&w.deps)
	return g
}

// wire runs every command deps runs, its git mutations included, through g.
func (g *glimpsing) wire(deps *engine.ReleaseDeps) {
	mut := git.NewMutator(g)
	deps.Runner, deps.Mutator, deps.Releaser = g, mut, release.NewReleaser(mut)
}

// glimpsing is the world's runner keeping the screen at the command it watches for.
type glimpsing struct {
	*runner.FakeRunner
	term      *frametest.Terminal
	name, arg string
	screen    string
}

func (g *glimpsing) Run(ctx context.Context, name string, args ...string) (runner.Result, error) {
	g.look(name, args)
	return g.FakeRunner.Run(ctx, name, args...)
}

func (g *glimpsing) RunWith(ctx context.Context, stdin io.Reader, name string, args ...string) (runner.Result, error) {
	g.look(name, args)
	return g.FakeRunner.RunWith(ctx, stdin, name, args...)
}

func (g *glimpsing) RunInDir(ctx context.Context, dir string, env []string, name string, args ...string) (runner.Result, error) {
	g.look(name, args)
	return g.FakeRunner.RunInDir(ctx, dir, env, name, args...)
}

func (g *glimpsing) look(name string, args []string) {
	if g.screen == "" && name == g.name && len(args) > 0 && args[0] == g.arg {
		g.screen = g.term.ANSI()
	}
}

// frame is the screen kept, failing t where the run never ran the command.
func (g *glimpsing) frame(t *testing.T) string {
	t.Helper()
	if g.screen == "" {
		t.Fatalf("the run never ran %s %s", g.name, g.arg)
	}
	return g.screen
}

// railRegenerator writes the notes again, in one call, as body.
type railRegenerator string

func (r railRegenerator) Regenerate(context.Context, string) (string, error) { return string(r), nil }

// railAI answers the exclusion check with check, a failed notes call's classification
// with OTHER, and every notes call with railNotes, or with failure where it is set.
func railAI(check string, failure error) transportFunc {
	return func(_ context.Context, prompt string) (string, error) {
		switch {
		case isCheckPrompt(prompt):
			return check, nil
		case isClassifyPrompt(prompt):
			return "OTHER", nil
		case failure != nil:
			return "", failure
		}
		return railNotes, nil
	}
}

// designNotes scripts git's notes diff and Change Map with the design document the
// check flags still in them.
func (w *railWorld) designNotes(calls ...runner.ScriptedCall) {
	w.f.SeedSequence("git", slices.Concat([]runner.ScriptedCall{ScriptedOut(exportGoDiff + designDocDiff)}, calls, []runner.ScriptedCall{
		ScriptedOut("M\tsrc/export.go\nA\tdocs/design/export.md\n"),       // diff --name-status
		ScriptedOut("1\t1\tsrc/export.go\n1\t0\tdocs/design/export.md\n"), // diff --numstat
	})...)
}

// answeredTagAlone scripts a release whose branch takes no pushes, in sync with origin,
// its check asking about the design document, answered exclude, through its notes
// without it, the tag pushed alone and the release published, git answering each of
// after in turn once the push is done.
func (w *railWorld) answeredTagAlone(after ...runner.ScriptedCall) {
	w.answeredTagAloneNotes()
	w.f.SeedSequence("git", append([]runner.ScriptedCall{
		ScriptedOut(""), // tag -a v1.3.0 -F -
		ScriptedOut(""), // push origin v1.3.0
	}, after...)...)
	w.published(ScriptedOut(railURL + "\n"))
}

// answeredTagAloneRejected is answeredTagAlone with the push rejected and the tag
// deleted by the unwind.
func (w *railWorld) answeredTagAloneRejected() {
	w.answeredTagAloneNotes()
	w.f.SeedSequence("git",
		ScriptedOut(""),                 // tag -a v1.3.0 -F -
		gitRejected(pushRejectedStderr), // push origin v1.3.0
		ScriptedOut(""),                 // unwind: tag -d v1.3.0
	)
}

// answeredTagAloneNotes scripts answeredTagAlone up to its notes.
func (w *railWorld) answeredTagAloneNotes() {
	w.readGatesSynced(false, "0\t0")
	w.f.SeedSequence("git", append([]runner.ScriptedCall{
		ScriptedOut(exportGoDiff + designDocDiff), // diff, the check asking about docs/design/
		ScriptedOut(exportGoDiff),                 // diff, docs/design/ excluded
	}, exportOnlyChangeMap...)...)
	w.f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(railNotes))
}

// tagAloneLists is a branch that takes no pushes, its [release] list holding three
// entries, each matching a file.
const tagAloneLists = "[release]\npush_branch = false\nchangelog = false\ndiff_exclude = [\"bun.lockb\", \"CLAUDE.md\", \"release-context.md\"]\n"

// atTheEnd is a world under config answering the version, the check's pause and the
// review with before, then keeping in screen the terminal as the question at the run's
// end asks, then answering it with answer.
func atTheEnd(t *testing.T, config, before, answer string, screen *string) *railWorld {
	t.Helper()
	var w *railWorld
	in := io.MultiReader(strings.NewReader(before), &askedInput{r: strings.NewReader(answer), asked: func() { *screen = w.term.ANSI() }})
	w = newRailWorldReading(t, railCols, railRows, config, in, false)
	return w
}

// railRun is one golden run: the run it draws, and whether it ends in an abort.
type railRun struct {
	run     func(t *testing.T) (string, error)
	aborted bool
}

var railRuns = map[string]railRun{
	// A release through its review, accepted.
	"release-accepted-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\ny\n", false)
		w.readGates(false)
		w.notes()
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// A release of the releasable apps/v1 of pigeon through its review, accepted: the
	// header names the releasable's folder, the stations its tags.
	"release-releasable-100": {run: releaseReleasable},
	// A release whose input closes at its review, Ctrl-D: the notes node fails saying
	// why, as commit's message does.
	"release-closed-at-review-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\n", false)
		w.readGates(false)
		w.notes()
		return w.release(t, nil)
	}},
	// A release whose review is answered r, the notes written again in one call, then y.
	"release-regenerated-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\nr\n\ny\n", false)
		w.deps.Regenerator = railRegenerator(railRegenNotes)
		w.readGates(false)
		w.notes()
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// A release whose pre_tag hook committed artifacts and whose review is answered r,
	// the r's call failing: the notes asked about stay as answered, the r's own node
	// fails with the call's output, and the artifacts commit unwinds.
	"release-regen-failed-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "y\nr\n"+exportNudge+"\n", false)
		w.deps.Transport = &gateAbortTransport{nudge: exportNudge, classify: "OTHER", regen: failsWith(&ai.GenerationError{Stdout: loginOutput, ExitCode: 1})}
		w.readGates(false)
		seedPreTagArtifactCommit(w.f)
		singlePassNotesAndRegen(w.f)
		w.f.SeedSequence("git", ScriptedOut(""), ScriptedOut("")) // unwind: status (nothing staged), reset --keep startsha
		return w.release(t, nil)
	}},
	// A release whose pre_tag hook committed artifacts, its AI notes failing at a
	// terminal: the floor's choice answered c, the commit subjects reviewed and shipped.
	"release-floor-subjects-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "y\nc\ny\n", false)
		w.deps.Transport = railAI("none", &ai.GenerationError{Stdout: loginOutput, ExitCode: 1})
		w.readGates(false)
		seedPreTagArtifactCommit(w.f)
		seedNormalAINotes(w.f)
		w.f.SeedSequence("git", ScriptedOut(commitSubjects)) // log --format=%s v1.2.3..HEAD
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// The same failure answered e at the floor: a final choice, so it settles the failed
	// notes with its tail as c does, and the notes written in the editor are reviewed
	// and shipped.
	"release-floor-editor-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "y\ne\ny\n", false)
		w.deps.Transport = railAI("none", &ai.GenerationError{Stdout: loginOutput, ExitCode: 1})
		w.deps.Editor = &fakeEditor{edited: railNotes}
		w.readGates(false)
		seedPreTagArtifactCommit(w.f)
		seedNormalAINotes(w.f)
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// The same failure under -y: the check's suggestion flagged, not asked, and the run
	// stopping at the floor with its next moves, the suggestion's last.
	"release-floor-unattended-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.deps.Transport = railAI(designDocAnswer, &ai.GenerationError{Stdout: loginOutput, ExitCode: 1})
		w.readGates(false)
		w.designNotes()
		return w.release(t, nil)
	}},
	// A release of notes the operator wrote, --notes-file, kept outside the repo: no
	// check, no AI.
	"release-notes-file-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\ny\n", false)
		notesFile := filepath.Join(w.deps.Home, "NEXT_RELEASE.md")
		if err := os.WriteFile(notesFile, []byte(railNotes), 0o644); err != nil {
			t.Fatal(err)
		}
		w.readGates(false)
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, func(o *engine.ReleaseOptions) { o.NotesFile, o.NotesFileSet = notesFile, true })
	}},
	// A release of the notes a dry run showed, --from-preview under -y: no check, no AI,
	// the notes from the preview.
	"release-from-preview-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.previewed(t, priorTagDiff)
		seedPriorTagBinding(w.f, w.root, ScriptedOut(priorTagDiff))
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, func(o *engine.ReleaseOptions) { o.FromPreview = true })
	}},
	// --from-preview over code that changed since the preview: preflight refuses it
	// before any hook or write, saying how to go on.
	"release-from-preview-refused-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "", true)
		w.previewed(t, priorTagDiff)
		seedPriorTagBinding(w.f, w.root, ScriptedOut(otherDiff))
		return w.release(t, func(o *engine.ReleaseOptions) { o.FromPreview = true })
	}},
	// The exclusion check's pause answered keep, the answer committed.
	"release-kept-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\nk\ny\n", false)
		w.deps.Transport = railAI(designDocAnswer, nil)
		w.readGates(false)
		w.designNotes(answersCommitCalls...)
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// An exclusion check whose answer names nothing it can use: the check's own node
	// warns, and the release carries on.
	"release-check-failed-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.deps.Transport = railAI("I couldn't tell which of these belong.", nil)
		w.readGates(false)
		seedNormalAINotes(w.f)
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// A release whose push is rejected, before the point of no return, unwinding.
	"release-unwound-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.readGates(false)
		w.notes()
		w.recorded()
		w.f.SeedSequence("gh", ScriptedOut("")) // auth status
		w.f.SeedSequence("git",
			gitRejected(pushRejectedStderr), // push --atomic origin HEAD v1.3.0
			ScriptedOut(""),                 // unwind: tag -d v1.3.0
			ScriptedOut(""),                 // unwind: status (nothing staged)
			ScriptedOut(""),                 // unwind: reset --keep startsha
		)
		return w.release(t, nil)
	}},
	// The same rejected push, git refusing the unwind's reset of the commit it made, as the
	// user changed CHANGELOG.md, which that commit changed, while the run was under way.
	"release-unwind-incomplete-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.readGates(false)
		w.notes()
		w.recorded()
		w.f.SeedSequence("gh", ScriptedOut("")) // auth status
		w.f.SeedSequence("git",
			gitRejected(pushRejectedStderr),    // push --atomic origin HEAD v1.3.0
			ScriptedOut(""),                    // unwind: tag -d v1.3.0
			ScriptedOut(""),                    // unwind: status (nothing staged)
			gitFailing(changelogRefusalStderr), // unwind: reset --keep startsha, refused
			ScriptedOut("9f3e2a1c4b\nmain"),    // where HEAD stands, never reset
		)
		return w.release(t, nil)
	}},
	// A release whose bookkeeping commit fails once CHANGELOG.md is staged, before any
	// commit of mint's: the unwind restores the changelog it wrote over.
	"release-record-unwound-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		writeRepoFile(t, w.root, "CHANGELOG.md", "# Changelog\n")
		w.readGates(false)
		w.notes()
		w.f.SeedSequence("gh", ScriptedOut("")) // auth status
		w.f.SeedSequence("git",
			unchangedFiles,           // the read of whether the user changed the files mint writes
			ScriptedOut(""),          // -C root add CHANGELOG.md
			headBeforeCommit,         // HEAD before the commit
			gitFailing(commitStderr), // -C root commit -m
			ScriptedOut(""),          // unwind: restore CHANGELOG.md
		)
		return w.release(t, nil)
	}},
	// The same failure, its unwind unable to restore the changelog.
	"release-restore-incomplete-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		writeRepoFile(t, w.root, "CHANGELOG.md", "# Changelog\n")
		w.readGates(false)
		w.notes()
		w.f.SeedSequence("gh", ScriptedOut("")) // auth status
		w.f.SeedSequence("git",
			unchangedFiles,           // the read of whether the user changed the files mint writes
			ScriptedOut(""),          // -C root add CHANGELOG.md
			headBeforeCommit,         // HEAD before the commit
			gitFailing(commitStderr), // -C root commit -m
			gitFailing(stageStderr),  // unwind: restore CHANGELOG.md
		)
		return w.release(t, nil)
	}},
	// A release whose pre_tag hook dirtied the tree and whose commit of it fails once
	// staged: the unwind takes back what mint staged.
	"release-pre-tag-unwound-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "", true)
		w.readGates(false)
		w.f.SeedSequence("gh", ScriptedOut("")) // auth status
		w.f.Seed("sh", runner.Result{}, nil)
		w.f.SeedSequence("git",
			ScriptedOut(" M bundle.js\n"), // -C root status --porcelain (post-hook: dirty)
			ScriptedOut(""),               // -C root add -A
			gitFailing(commitStderr),      // -C root commit -m chore(release): pre-tag artifacts
			ScriptedOut(stagedArtifacts),  // unwind: diff --cached --name-only
			ScriptedOut(""),               // unwind: restore bundle.js
		)
		return w.release(t, nil)
	}},
	// A release whose branch takes no pushes, a commit ahead of origin: preflight
	// refuses it, naming the setting.
	"release-ahead-refused-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "[release]\npush_branch = false\nchangelog = false\n", "y\n", false)
		w.readGates(false)
		return w.release(t, nil)
	}},
	// A release whose branch takes no pushes, its pre_tag hook leaving a change and a
	// new file the release can't commit: pre-tag fails naming them, and nothing is
	// committed or pushed.
	"release-pre-tag-leftovers-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "[release]\npush_branch = false\nchangelog = false\n\n"+preTagHookConfig, "", true)
		w.readGatesSynced(false, "0\t0")
		w.f.SeedSequence("gh", ScriptedOut("")) // auth status
		w.f.Seed("sh", runner.Result{}, nil)
		w.f.SeedSequence("git", ScriptedOut(" M bundle.js\x00?? dist/app.js\x00")) // status of what the hook left
		return w.release(t, nil)
	}},
	// A release whose branch takes no pushes, accepted: no commit, and the tag pushed
	// alone.
	"release-tag-alone-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "[release]\npush_branch = false\nchangelog = false\n", "y\ny\n", false)
		w.readGatesSynced(false, "0\t0")
		w.notes()
		w.f.SeedSequence("git",
			ScriptedOut(""), // tag -a v1.3.0 -F -
			ScriptedOut(""), // push origin v1.3.0
		)
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// A release whose branch takes no pushes, its check's pause answered exclude: the
	// answers apply to this release, nothing is written or committed as the check
	// records them, and the question at the end is answered no: its node left to the
	// person, and the [release] list, whole, an entry a line, under the end station.
	"release-answers-tag-alone-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, tagAloneLists, "y\ne\ny\nn\n", false)
		seedTrees(w.f, "src/export.go", "bun.lockb", "CLAUDE.md", "release-context.md")
		w.answeredTagAlone()
		return w.release(t, nil)
	}},
	// The same, its [release] list holding an entry that matches no file: the entry is
	// named as matching no file, and the list under the end station leaves it out.
	"release-answers-dropped-tag-alone-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "[release]\npush_branch = false\nchangelog = false\ndiff_exclude = [\"old/\"]\n", "y\ne\ny\nn\n", false)
		seedTrees(w.f, "src/export.go", "docs/design/export.md")
		w.answeredTagAlone()
		return w.release(t, nil)
	}},
	// The same, the release published: the question about the answers asked on the
	// rail, before the end station.
	"release-answers-asked-tag-alone-100": {run: func(t *testing.T) (string, error) {
		var screen string
		w := atTheEnd(t, tagAloneLists, "y\ne\ny\n", "y\n", &screen)
		seedTrees(w.f, "src/export.go", "bun.lockb", "CLAUDE.md", "release-context.md")
		w.answeredTagAlone(ScriptedOut("")) // the read of whether the user changed .mint.toml
		_, err := w.release(t, nil)
		return screen, err
	}},
	// The same, answered yes: the answers written to .mint.toml, uncommitted.
	"release-answers-written-tag-alone-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, tagAloneLists, "y\ne\ny\ny\n", false)
		seedTrees(w.f, "src/export.go", "bun.lockb", "CLAUDE.md", "release-context.md")
		w.answeredTagAlone(ScriptedOut("")) // the read of whether the user changed .mint.toml
		return w.release(t, nil)
	}},
	// The same, its push rejected: the question asked once the unwind is done.
	"release-answers-unwound-asked-tag-alone-100": {aborted: true, run: func(t *testing.T) (string, error) {
		var screen string
		w := atTheEnd(t, tagAloneLists, "y\ne\ny\n", "n\n", &screen)
		seedTrees(w.f, "src/export.go", "bun.lockb", "CLAUDE.md", "release-context.md")
		w.answeredTagAloneRejected()
		_, err := w.release(t, nil)
		return screen, err
	}},
	// The same, answered no: the node left to the person under the unwind, the list
	// under the end station.
	"release-answers-unwound-tag-alone-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, tagAloneLists, "y\ne\ny\nn\n", false)
		seedTrees(w.f, "src/export.go", "bun.lockb", "CLAUDE.md", "release-context.md")
		w.answeredTagAloneRejected()
		return w.release(t, nil)
	}},
	// The version answered and preflight fetching: preflight runs on the rail while
	// its gates go over the network, the plan not yet known.
	"release-preflight-running-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\n", false)
		g := w.glimpse("git", "fetch")
		w.readGates(false)
		w.notes()
		_, err := w.release(t, nil)
		return g.frame(t), err
	}},
	// The project's preflight hook running, on preflight's own node.
	"release-preflight-hook-running-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preflightHookConfig, "y\n", false)
		g := w.glimpse("sh", "-c")
		w.readGates(false)
		w.f.SeedSequence("sh", ScriptedOut("")) // the preflight hook
		w.notes()
		_, err := w.release(t, nil)
		return g.frame(t), err
	}},
	// A release of a repo with history of every stage it times, its pre_tag hook
	// running: the hook's node shows its time against its typical time, and the end
	// station the run's work against the projection of its whole.
	"release-estimated-running-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "y\ny\n", false)
		w.deps.Timings = &fakeTimings{history: pigeonHistory()}
		g := w.glimpse("sh", "-c")
		w.readGates(false)
		w.f.SeedSequence("git", ScriptedOut("")) // status --porcelain after pre_tag: clean
		w.f.Seed("sh", runner.Result{}, nil)     // the pre_tag hook
		w.notes()
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		_, err := w.release(t, nil)
		return g.frame(t), err
	}},
	// The review accepted and the bookkeeping commit under way, which runs the repo's
	// own commit hooks: record runs on the rail.
	"release-record-running-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\ny\n", false)
		g := w.glimpse("git", "-C")
		w.readGates(false)
		w.notes()
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		_, err := w.release(t, nil)
		return g.frame(t), err
	}},
	// Past the push, the release being written on GitHub: publish runs on the rail.
	"release-publish-running-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\ny\n", false)
		g := w.glimpse("gh", "release")
		w.readGates(false)
		w.notes()
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		_, err := w.release(t, nil)
		return g.frame(t), err
	}},
	// Ctrl-C as the pre_tag hook runs: the hook's node fails saying the run was
	// interrupted, not what its command said of the cancelled context, the hook's own
	// output still under it.
	"release-interrupted-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "y\n", false)
		w.readGates(false)
		w.f.SeedSequence("sh", runner.ScriptedCall{ // the pre_tag hook, cancelled
			Result: runner.Result{Stderr: "ok  \tpigeon/webhooks\t0.412s\n", ExitCode: -1},
			Err:    fmt.Errorf("running %q: %w", "sh", context.Canceled),
		})
		return w.release(t, nil)
	}},
	// A second Ctrl-C as the pre_tag hook stops: the hook's node settles saying the
	// second press forced the hook to stop, the hook's own output still under it.
	"release-forced-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "y\n", false)
		w.readGates(false)
		w.f.SeedSequence("sh", runner.ScriptedCall{ // the pre_tag hook, forced to stop
			Result: runner.Result{Stderr: "ok  \tpigeon/webhooks\t0.412s\n", ExitCode: -1},
			Err:    fmt.Errorf("running %q: %w: %w", "sh", runner.ErrForced, context.Canceled),
		})
		return w.release(t, nil)
	}},
	// gh signed out: preflight fails on its own node, before any hook, the notes or
	// any write, so nothing changed.
	"release-gh-signed-out-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preTagHookConfig, "y\n", false)
		w.readGates(false)
		w.f.SeedSequence("gh", gitFailing("You are not logged into any GitHub hosts. To log in, run: gh auth login\n")) // auth status
		return w.release(t, nil)
	}},
	// The version answered n: the version fails as aborted, and nothing changed.
	"release-version-declined-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "n\n", false)
		w.readGates(false)
		return w.release(t, nil)
	}},
	// A dry run's preflight fetching: it runs on the rail as a real run's does.
	"release-dry-run-preflight-running-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, preflightHookConfig, "", false)
		g := w.glimpse("git", "fetch")
		w.readGates(false)
		w.notes()
		_, err := w.release(t, func(o *engine.ReleaseOptions) { o.DryRun = true })
		return g.frame(t), err
	}},
	// A dry run: its hooks skipped, the notes written, the review previewed, nothing
	// changed.
	"release-dry-run-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "[release.hooks]\npreflight = \"make lint\"\npre_tag = \"npm ci && npm run build\"\npost_release = \"./scripts/notify.sh\"\n", "", false)
		w.readGates(false)
		w.notes()
		return w.release(t, func(o *engine.ReleaseOptions) { o.DryRun = true })
	}},
	// An attended dry run whose check flags three globs: each previewed where its pause
	// would be, in the answer's order, in its own words with its own reason.
	"release-dry-run-previews-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", false)
		w.deps.Transport = railAI("docs/design/: design documents\ndocs/: documentation\nsrc/: source code\n", nil)
		w.readGates(false)
		w.designNotes()
		w.commitsBehind("docs/", "Sketch the export design", "Document the webhook retries")
		w.commitsBehind("src/", "Retry failed webhook deliveries")
		return w.release(t, func(o *engine.ReleaseOptions) { o.DryRun = true })
	}},
	// A publish failing past the point of no return: it warns, and the run still lands.
	"release-publish-warned-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.readGates(false)
		w.notes()
		w.recorded()
		w.pushed()
		w.published(gitFailing(ghFailure))
		return w.release(t, nil)
	}},
	// The exclusion check's pause, answered exclude, its answers committed.
	"release-excluded-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\ne\ny\n", false)
		w.readGates(false)
		w.f.SeedSequence("git", withAnswersCommit(append([]runner.ScriptedCall{
			ScriptedOut(exportGoDiff + designDocDiff), // diff, the check asking about docs/design/
			ScriptedOut(exportGoDiff),                 // diff, docs/design/ excluded
		}, exportOnlyChangeMap...)...)...)
		w.f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(railNotes))
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, nil)
	}},
	// The exclusion check's pause as it asks, naming the first three commits behind its
	// suggestion, oldest first, the longest cut to the row, and counting the one more.
	"release-paused-commits-100": {run: func(t *testing.T) (string, error) {
		var screen string
		w := atReview(t, "e\ny\n", &screen)
		w.readGates(false)
		w.commitsBehind("docs/design/",
			"Sketch the export design",
			"Settle the export format with the support team after the long thread about retries, backoff and the dead-letter queue",
			"Add the retry diagram",
			"Fix a typo in the export design",
		)
		w.f.SeedSequence("git", withAnswersCommit(append([]runner.ScriptedCall{
			ScriptedOut(exportGoDiff + designDocDiff), // diff, the check asking about docs/design/
			ScriptedOut(exportGoDiff),                 // diff, docs/design/ excluded
		}, exportOnlyChangeMap...)...)...)
		w.f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(railNotes))
		w.recorded()
		w.pushed()
		w.published(ScriptedOut(railURL + "\n"))
		_, err := w.release(t, nil)
		return screen, err
	}},
	// The same pause answered exclude, then the review answered n: the unwind says
	// once, on its row, that it kept the answers, and the close names their commit.
	"release-answers-aborted-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\ne\nn\n", false)
		w.readGates(false)
		w.f.SeedSequence("git", withAnswersCommit(append([]runner.ScriptedCall{
			ScriptedOut(exportGoDiff + designDocDiff), // diff, the check asking about docs/design/
			ScriptedOut(exportGoDiff),                 // diff, docs/design/ excluded
		}, exportOnlyChangeMap...)...)...)
		w.f.SeedSequence("claude", ScriptedOut(designDocAnswer), ScriptedOut(railNotes))
		w.f.SeedSequence("git",
			ScriptedOut(answersSHA+"\n"), // rev-parse HEAD, the answers commit
			ScriptedOut(""),              // unwind: status (nothing staged)
			ScriptedOut(""),              // unwind: reset --keep startsha
			ScriptedOut(""),              // unwind: -C root add .mint.toml
			headBeforeCommit,             // HEAD before the commit
			ScriptedOut(""),              // unwind: -C root commit -m
			headAfterCommit,              // HEAD after it
			committedPaths,               // the paths the commit changed
		)
		return w.release(t, nil)
	}},
	// A downgraded release's review asking: the publish slot's warning waits in its
	// place below the point of no return, the notes and the question under notes.
	"release-downgraded-review-100": {run: func(t *testing.T) (string, error) {
		var screen string
		w := atReview(t, "y\n", &screen)
		w.readGates(false)
		w.downgraded()
		w.notes()
		w.recorded()
		w.pushed()
		_, err := w.release(t, nil)
		return screen, err
	}},
	// A downgraded release that lands, tag + push only.
	"release-downgraded-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\ny\n", false)
		w.readGates(false)
		w.downgraded()
		w.notes()
		w.recorded()
		w.pushed()
		return w.release(t, nil)
	}},
	// A downgraded release whose review is answered r, then y: the r's notes node under
	// the notes, above what is still to come.
	"release-downgraded-regenerated-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\nr\n\ny\n", false)
		w.deps.Regenerator = railRegenerator(railRegenNotes)
		w.readGates(false)
		w.downgraded()
		w.notes()
		w.recorded()
		w.pushed()
		return w.release(t, nil)
	}},
	// A downgraded release whose review is answered n: the abort row under the notes.
	"release-downgraded-aborted-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "y\nn\n", false)
		w.readGates(false)
		w.downgraded()
		w.notes()
		return w.release(t, nil)
	}},
	// A downgraded release whose push is rejected: the unwind hangs under the failed
	// push, above the publish slot's warning the run never reached.
	"release-downgraded-unwound-100": {aborted: true, run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.readGates(false)
		w.downgraded()
		w.notes()
		w.recorded()
		w.f.SeedSequence("git",
			gitRejected(pushRejectedStderr), // push --atomic origin HEAD v1.3.0
			ScriptedOut(""),                 // unwind: tag -d v1.3.0
			ScriptedOut(""),                 // unwind: status (nothing staged)
			ScriptedOut(""),                 // unwind: reset --keep startsha
		)
		return w.release(t, nil)
	}},
	// A release under --autostash whose work won't go back cleanly once it is out.
	"release-autostash-conflict-100": {run: func(t *testing.T) (string, error) {
		w := newRailWorld(t, "", "", true)
		w.readGates(true)
		w.notes()
		w.recorded()
		w.pushed()
		w.f.SeedSequence("git", stashPopConflict()) // stash pop
		w.published(ScriptedOut(railURL + "\n"))
		return w.release(t, func(o *engine.ReleaseOptions) { o.AutoStash = true })
	}},
}

// gitRejected is a push git rejected, as production's runner reports it: a non-zero
// exit writing stderr, which the releaser wraps in release.ErrPushRejected.
func gitRejected(stderr string) runner.ScriptedCall {
	return gitFailing(stderr)
}

// TestRail_Frames holds the release, regenerate and init runs to their frames in
// one check, as -update clears the frames no run draws.
func TestRail_Frames(t *testing.T) {
	t.Parallel()

	drawn := map[string]string{}
	for name, r := range railRuns {
		screen, err := r.run(t)
		if aborted := err != nil; aborted != r.aborted {
			t.Errorf("%s: Release returned %v, want aborted %v", name, err, r.aborted)
		}
		drawn[name] = screen
	}
	maps.Copy(drawn, regenerateFrames(t))
	maps.Copy(drawn, regenerateGlimpses(t))
	maps.Copy(drawn, initFrames(t))

	frametest.Check(t, "testdata/frames", drawn)
}

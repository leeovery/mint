package presenter

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/muesli/termenv"
	"golang.org/x/term"

	"mint/internal/presenter/rail"
)

// spinnerFrame is how long the running spinner shows each frame.
const spinnerFrame = 80 * time.Millisecond

// The rail's own words for what its payloads leave to it.
const (
	// committedAs leads the subject of a commit a stage made, hung under its node.
	committedAs = "committed as "
	// unwindName names the unwind's node.
	unwindName = "unwind"
	// flaggedNotAsked leads a suggestion the exclusion check made that no pause asked
	// about.
	flaggedNotAsked = "flagged, not asked: "
)

// Ticker starts a tick every d, until stop is called: the spinner's clock.
type Ticker func(d time.Duration) (ticks <-chan time.Time, stop func())

func newTicker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// RailPresenter draws a run as the Rail (.ledger/specs/built/terminal-ui.md): from the station the
// run starts at, through a node per stage, to the station it lands at. It keeps the
// run as a model built from each event's payload, which the rail package draws, and
// a liveRegion puts it on the terminal: lines above the live region settle and never
// change, and the region, from the live node down to the end station waiting, is
// redrawn in place at each event and each spinner frame.
//
// One mutex holds every write to the terminal. Each method holds it while it changes
// the run and redraws, letting it go only while a question reads its answer; the
// spinner's ticker runs only while a stage runs and nothing else holds the terminal
// (no question waiting, the terminal not handed away), and takes the mutex for each
// frame, drawing only while it is still the ticker running, so nothing writes once it
// is stopped.
//
// The run's clock, its work so far at the end station, and each running stage's are
// read from now at each redraw. Neither counts the time a question waits on its
// answer, and the run's stands still too while the terminal is handed away (to the
// editor, or for a block the engine prints whole): each goes on from where it stood,
// so it shows work alone.
type RailPresenter struct {
	mu  sync.Mutex
	out io.Writer
	// err gets the one-line failure and warning summaries, as plain's does, for a
	// stream split from out; nil writes none.
	err io.Writer
	// input is the stream questions read their answers from, os.Stdin by default.
	input            input
	yes              bool
	stdinInteractive bool
	// echo is whether in is a terminal, which echoes a typed line where the cursor is,
	// as echoes judges it.
	echo   bool
	echoes func(in io.Reader) bool
	level  rail.Level
	// size is the terminal's columns and rows, 0 where it gives none, read at each
	// redraw.
	size func() (cols, rows int)
	tick Ticker
	now  func() time.Time

	region *liveRegion
	run    *runModel
	layout rail.Layout
	// fits is whether the terminal had room for a region when last measured.
	fits bool
	// dumb is a terminal that can't move its cursor, which gets no region.
	dumb    bool
	ticking *ticker
	// suspended is the terminal handed away, to the editor or for a block the engine
	// prints whole, the run's clock standing still meanwhile; asking is a question
	// waiting.
	suspended, asking bool
}

// Compile-time proof the rail presenter satisfies the seam it renders.
var _ Presenter = (*RailPresenter)(nil)

// RailOption configures a RailPresenter at construction.
type RailOption func(*RailPresenter)

// WithRailErr wires the stream the failure and warning summaries go to.
func WithRailErr(err io.Writer) RailOption { return func(p *RailPresenter) { p.err = err } }

// WithRailInput wires the stream questions read their answers from, os.Stdin
// without it.
func WithRailInput(in io.Reader) RailOption { return func(p *RailPresenter) { p.input.in = in } }

// WithRailInterrupts sets the interrupt Ctrl-C sends while a typed line is read,
// which ends the read with ErrInputClosed. Without it a typed line is read to its
// Enter.
func WithRailInterrupts(interrupts Interrupts) RailOption {
	return func(p *RailPresenter) { p.input.interrupts = interrupts }
}

// WithRailGating sets the -y decision and whether stdin can answer a question, an
// interactive stdin without -y without it.
func WithRailGating(yes, stdinInteractive bool) RailOption {
	return func(p *RailPresenter) { p.yes, p.stdinInteractive = yes, stdinInteractive }
}

// WithRailProfile sets the colour the run is drawn in, NO_COLOR, COLORTERM and TERM's
// without it.
func WithRailProfile(profile termenv.Profile) RailOption {
	return func(p *RailPresenter) { p.level = rail.LevelOf(profile) }
}

// WithRailSize sets where the terminal's columns and rows are read from at each
// redraw, the out terminal's without it.
func WithRailSize(size func() (cols, rows int)) RailOption {
	return func(p *RailPresenter) { p.size = size }
}

// WithRailTicker sets the spinner's clock, a ticker of real time without it.
func WithRailTicker(tick Ticker) RailOption { return func(p *RailPresenter) { p.tick = tick } }

// WithRailEcho sets whether the input echoes a typed line where the cursor is, as a
// terminal does, in place of asking the input whether it is a terminal: so a test
// reading scripted answers can draw a typed line as a terminal shows it.
func WithRailEcho(echo bool) RailOption {
	return func(p *RailPresenter) { p.echoes = func(io.Reader) bool { return echo } }
}

// WithRailDumb sets whether the terminal can't move its cursor, TERM=dumb's, so the
// run prints as it happens, as on a terminal too narrow for a region.
func WithRailDumb(dumb bool) RailOption { return func(p *RailPresenter) { p.dumb = dumb } }

// WithRailClock sets the time a running stage's time and the run's are read from,
// the wall clock without it.
func WithRailClock(now func() time.Time) RailOption {
	return func(p *RailPresenter) { p.now = now }
}

// NewRailPresenter is a RailPresenter drawing to out, a terminal, configured by opts.
func NewRailPresenter(out io.Writer, opts ...RailOption) *RailPresenter {
	p := &RailPresenter{
		out:              out,
		input:            input{in: os.Stdin},
		stdinInteractive: true,
		level:            rail.LevelOf(termenv.EnvColorProfile()),
		size:             terminalSize(out),
		tick:             newTicker,
		now:              time.Now,
		region:           newLiveRegion(out),
		run:              newRunModel(),
		echoes:           isTerminal,
	}
	for _, opt := range opts {
		opt(p)
	}
	p.echo = p.echoes(p.input.in)
	return p
}

func isTerminal(in io.Reader) bool {
	_, ok := rawKeyFile(in)
	return ok
}

// terminalSize reads out's size where out is a terminal, and 0 by 0 otherwise.
func terminalSize(out io.Writer) func() (int, int) {
	f, ok := out.(*os.File)
	return func() (int, int) {
		if !ok {
			return 0, 0
		}
		cols, rows, err := term.GetSize(int(f.Fd()))
		if err != nil {
			return 0, 0
		}
		return cols, rows
	}
}

// RunStarted opens the run: its header, then its start station.
func (p *RailPresenter) RunStarted(info RunInfo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.run.start(info, p.now())
	p.redraw()
}

// ShowPlan lays the plan's stages out on the rail to come; a plan with no stages
// draws nothing.
func (p *RailPresenter) ShowPlan(plan Plan) {
	if len(plan.Stages) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.run.plan(plan)
	p.redraw()
}

// StageStarted sets the stage running: the spinner in its mark's place, what it is
// doing in its detail and, for one that takes time, its time so far, against its
// typical time, the start's or else the plan's, where that is estimateFloor or more,
// which a stage started again while it runs (an `r` that turns into a run in parts)
// keeps counting, and one ongoing (a --all version past its notes) counts on from the
// time it ran, never the time it waited on its review. An open question's own
// activity, as the review's edit, draws nothing.
func (p *RailPresenter) StageStarted(s StageStart) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run.activity(s.Key) {
		return
	}
	pt := p.run.stage(s.Key, s.Name)
	p.run.reach(pt)
	p.run.launched(s.Key)
	switch {
	case pt.ongoing:
		pt.clock.start(p.now().Add(-pt.worked))
	case pt.node.State != rail.Running:
		pt.clock.start(p.now())
	}
	pt.ongoing = false
	pt.node.State, pt.node.Detail, pt.node.Time, pt.node.Progress = rail.Running, firstOf(s.Text, pt.plan, s.Name), "", nil
	pt.timed, pt.typical = s.Blocking, cmp.Or(s.Typical, p.run.typicalOf(s.Key))
	p.redraw()
}

// StageSucceeded settles the stage done: its detail, its time where it takes time,
// and the subject of any commit it made and its note hung under it. An Ongoing
// success draws the node done with no time and keeps it open for what its stage does
// next. An open question's own activity draws nothing.
func (p *RailPresenter) StageSucceeded(s StageSuccess) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run.activity(s.Key) {
		return
	}
	pt := p.run.stage(s.Key, s.Name)
	if s.Ongoing && pt.node.State == rail.Running {
		pt.worked = pt.clock.read(p.now())
	}
	pt.ongoing = s.Ongoing
	if !s.Ongoing {
		p.run.ended(s.Key, false)
	}
	n := pt.node
	n.State, n.Detail, n.Time, n.Progress = rail.Done, firstOf(s.Row, s.Detail, pt.plan), "", nil
	if s.Blocking && !s.Ongoing {
		n.Time, pt.measured = stageTime(s.Elapsed), s.Elapsed
	}
	if s.Commit != "" {
		n.Lines = append(n.Lines, rail.Hang{Kind: rail.Did, Text: committedAs + s.Commit})
	}
	if s.Note != "" {
		n.Lines = append(n.Lines, rail.Hang{Kind: rail.Note, Text: s.Note})
	}
	p.redraw()
}

// StageStopping sets the running node's detail to what mint is waiting on, its spinner
// and its clock going on. A node no longer running draws nothing new.
func (p *RailPresenter) StageStopping(s StageStop) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pt := p.run.find(s.Key)
	if pt == nil || !pt.running() {
		return
	}
	pt.node.Detail = s.Text + "…"
	p.redraw()
}

// StageFailed marks the stage failed with its message, the command's output verbatim
// under it behind a gutter of its own and any saved part notes' path on a line of
// its own, and writes the one-line summary to err. A failure is always drawn, an
// open question's own activity's too.
func (p *RailPresenter) StageFailed(s StageFailure) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pt := p.run.stage(s.Key, s.Name)
	n := pt.node
	pt.ongoing = false
	p.run.ended(s.Key, true)
	n.State, n.Detail, n.Time, n.Progress = rail.Failed, s.Message, "", nil
	switch {
	case s.Forced:
		n.Detail = forcedText
	case s.Interrupted:
		n.Detail = interrupted
	}
	if s.Elapsed > 0 {
		n.Time, pt.measured = stageTime(s.Elapsed), s.Elapsed
	}
	if s.Output != "" {
		n.Lines = append(n.Lines, rail.Hang{Kind: rail.Output, Text: s.Output})
	}
	if s.SavedNotes != "" {
		n.Lines = append(n.Lines, rail.Hang{Kind: rail.Did, Text: savedNotesLead}, rail.Hang{Kind: rail.Path, Text: s.SavedNotes})
	}
	p.errf("✗ %s  %s\n", s.Name, s.Message)
	p.redraw()
}

// interrupted is a failed stage's detail where the run was interrupted as it ran.
const interrupted = "interrupted"

// NotesChecking runs the exclusion check as its own node, saying what it is doing,
// holding back the notes stage, which started first, to come, saying nothing, until
// it starts again, the check done.
func (p *RailPresenter) NotesChecking(c NotesCheck) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.run.running(); r != nil && r.key != c.Key {
		r.node.State, r.node.Detail, r.node.Progress = rail.ToCome, "", nil
	}
	pt := p.run.stage(c.Key, c.Key)
	pt.node.State, pt.node.Detail, pt.node.Time = rail.Running, checkingText+"…", ""
	pt.clock.start(p.now())
	pt.timed, pt.typical = true, p.run.typicalOf(c.Key)
	p.redraw()
}

// NotesChecked settles the exclusion check done in its time, stating what its call
// found where the engine gives it and its plan where it gives nothing; its questions
// ask inside it, and their answers hang under it as they come. The stage it held
// back stays to come until it starts again, once the check is done. A Failed check
// keeps its node, timed, for the warning that follows to end.
func (p *RailPresenter) NotesChecked(c NotesCheck) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pt := p.run.stage(c.Key, c.Key)
	pt.timed, pt.node.Time, pt.measured = false, stageTime(c.Elapsed), c.Elapsed
	if !c.Failed {
		pt.node.State, pt.node.Detail = rail.Done, firstOf(c.Detail, pt.plan)
	}
	p.redraw()
}

// NotesProgress draws the running notes' bar: the parts done of the parts.
func (p *RailPresenter) NotesProgress(n NotesProgress) {
	p.progress(func(bar *rail.Progress) {
		*bar = rail.Progress{Label: fmt.Sprintf("%d of %d parts done", n.Done, n.Parts), Done: n.Done, Total: n.Parts}
	})
}

// NotesHalving names the re-cut as the bar's label.
func (p *RailPresenter) NotesHalving(h NotesHalving) {
	p.progress(func(bar *rail.Progress) {
		bar.Label = halvingText(h)
		if bar.Total == 0 {
			bar.Total = h.Parts
		}
	})
}

// NotesMerging names the merge as the bar's label, every part done.
func (p *RailPresenter) NotesMerging(m NotesMerge) {
	p.progress(func(bar *rail.Progress) {
		*bar = rail.Progress{Label: fmt.Sprintf("merging %d parts", m.Parts), Done: m.Parts, Total: m.Parts}
	})
}

// progress sets the running node's bar; with no node running it draws nothing.
func (p *RailPresenter) progress(set func(*rail.Progress)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pt := p.run.running()
	if pt == nil {
		return
	}
	var bar rail.Progress
	if pt.node.Progress != nil {
		bar = *pt.node.Progress
	}
	set(&bar)
	pt.node.Progress = &bar
	p.run.touched = pt
	p.redraw()
}

// NextMoves keeps the moves for next, under the end station once the run is over.
func (p *RailPresenter) NextMoves(m NextMoves) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, move := range m.Moves {
		p.run.keep(&p.run.moves, rail.Move{Lead: move.Lead, Command: move.Command})
	}
}

// ExclusionSuggestions draws each suggestion no pause asked about as a warning above
// the stage it came from, and keeps it, with the diff_exclude line that acts on it,
// for next after the failure's moves.
func (p *RailPresenter) ExclusionSuggestions(s ExclusionSuggestions) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range s.Suggestions {
		p.run.flag(s.Stage, rail.Node{
			State:  rail.Warning,
			Name:   x.Glob,
			Detail: flaggedNotAsked + about(x),
			Lines:  []rail.Hang{{Kind: rail.Listed, List: changedList(x)}},
		})
		p.run.keep(&p.run.suggested, rail.Move{
			Lead:    fmt.Sprintf("Leave %s out of the notes, under %s in %s:", x.Glob, s.Table, s.File),
			Command: x.Line,
		})
	}
	p.redraw()
}

// about is what a suggestion is about: the AI's reason, then the files it matches
// and their size.
func about(x ExclusionSuggestion) string {
	return x.Reason + " · " + x.Matches
}

// changedList is the commits behind a suggestion as the rail lists them under what it
// is about: each subject it names, then the count of the rest where there are more.
func changedList(x ExclusionSuggestion) rail.List {
	items := slices.Clone(x.Commits)
	if x.MoreCommits > 0 {
		items = append(items, moreCommits(x.MoreCommits))
	}
	return rail.List{Lead: changedIn, Items: items}
}

// ExclusionAnswersRecorded hangs where the answers went under the exclusion check's
// node, below the answers, or, where they are not written yet, a line saying so and
// that they are asked about at the end, marked as left to the run's end.
func (p *RailPresenter) ExclusionAnswersRecorded(a ExclusionAnswers) {
	p.mu.Lock()
	defer p.mu.Unlock()
	h := rail.Hang{Kind: rail.Did, Text: exclusionAnswersText(a)}
	if a.Unwritten {
		h = rail.Hang{Kind: rail.Deferred, Text: strings.Join(unwrittenAnswersParts(a), " · ")}
	}
	p.run.hang(a.Key, h)
	p.redraw()
}

// ExclusionAnswersUnwritten draws the node of the question asked about the answers
// left alone, where one was asked, and keeps their keys for next, each line of each
// key a command of its own, never wrapped.
func (p *RailPresenter) ExclusionAnswersUnwritten(u UnwrittenAnswers) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if u.Node != "" {
		pt := p.run.stage(u.Node, u.Node)
		pt.node.State, pt.node.Detail = rail.LeftAlone, leftToYou
	}
	lines := u.lines()
	move := rail.Move{Lead: u.lead()}
	if len(lines) > 0 {
		move.Command, move.More = lines[0], lines[1:]
	}
	p.run.keep(&p.run.suggested, move)
	p.redraw()
}

// Warn draws a warning as a node, timed where it ended a stage that ran, a Failed one
// as its key's failed node, and writes its summary to err. A Skipped one draws
// nothing: its stage stays to come.
func (p *RailPresenter) Warn(w Warning) {
	if w.Skipped {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var pt *part
	if w.Failed {
		pt = p.run.stage(w.Key, w.Key)
		pt.waits, pt.node.State = true, rail.Failed
	} else {
		pt = p.warned(w.Key, w.Label)
		pt.ahead = pt.toCome()
		pt.node.State = rail.Warning
	}
	p.run.ended(w.Key, w.Failed)
	p.run.loopWarned = p.run.loopWarned || p.run.looping
	n := pt.node
	pt.ongoing, n.Detail, n.Progress = false, firstOf(w.Row, w.Message), nil
	if w.Elapsed > 0 {
		n.Time, pt.measured = stageTime(w.Elapsed), w.Elapsed
	}
	if w.Output != "" {
		n.Lines = append(n.Lines, rail.Hang{Kind: rail.Output, Text: w.Output})
	}
	p.errf("⚠ %s\n", warnText(w))
	p.redraw()
}

// warnText is a warning's summary after the ⚠: the label, then a two-space gap and
// the message when there is one, so an empty message leaves no trailing space.
func warnText(w Warning) string {
	if w.Message == "" {
		return w.Label
	}
	return w.Label + "  " + w.Message
}

// warned is the node a warning about the stage keyed key draws as: the stage's own
// where it is running, ongoing or still to come, which the warning ends; else a node
// of its own, labelled, under the stage's node where that is done or warned already
// (a --all version whose release no provider could take), which it leaves as it was,
// and at the run's edge where it has settled or there is none, named for that
// node where it settled going on past a step (a --all version).
func (p *RailPresenter) warned(key, label string) *part {
	pt := p.run.find(key)
	switch {
	case pt != nil && (pt.node.State == rail.Done || pt.node.State == rail.Warning) && !pt.ongoing:
		return p.run.aside(pt, rail.Node{Name: label})
	case pt == nil && p.run.gone[key]:
		return p.run.add(rail.Node{Name: firstOf(p.run.wentOn[key], label)})
	}
	return p.run.stage(key, label)
}

// Unwound draws the unwind's node: what it undid, then what it kept, on its row. An
// unwind that couldn't finish is already drawn, as the failed nodes of its steps
// keyed as it is, which wait for it, unsettled, however the run is drawn: it hangs
// what it undid first under the last, above the output of the step that failed, and
// what it kept last, and lets them settle. Where it left the repo is a claim about the
// tree the rail doesn't make; a step left to do by hand reaches next.
func (p *RailPresenter) Unwound(u Unwind) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var kept []rail.Hang
	if u.KeptRow != "" {
		kept = append(kept, rail.Hang{Kind: rail.Did, Text: u.KeptRow})
	}
	for _, pt := range p.run.parts {
		if pt.key == u.Key {
			pt.waits = false
		}
	}
	if failed := p.run.find(u.Key); failed != nil && failed.node.State == rail.Failed {
		if u.Undone != "" {
			failed.node.Lines = slices.Insert(slices.Clone(failed.node.Lines), 0, rail.Hang{Kind: rail.Did, Text: u.Undone})
		}
		failed.node.Lines = append(failed.node.Lines, kept...)
		p.run.touched = failed
	} else {
		p.run.add(rail.Node{State: rail.Unwind, Name: unwindName, Detail: joinNonEmpty(" · ", u.Undone, u.KeptRow)})
	}
	p.redraw()
}

// ShowNotes shows the notes for review, hanging off the rail above the question that
// follows, drawn as their Markdown reads, with what mint points out about them under
// them: what the diff left out dim, a breaking change in a warning's colour.
func (p *RailPresenter) ShowNotes(notes Notes) {
	body := rail.Body{Text: notes.Body, Markdown: true}
	for _, r := range notes.remarks() {
		body.Remarks = append(body.Remarks, rail.Remark{Text: r.text, Warn: r.warns})
	}
	p.show(body)
}

// ShowMessage shows the message for review, as ShowNotes does the notes but as
// written: a commit message is no Markdown.
func (p *RailPresenter) ShowMessage(m Message) { p.show(rail.Body{Text: m.Body}) }

func (p *RailPresenter) show(body rail.Body) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.run.show(body)
	p.redraw()
}

// ShowVersion draws the version line.
func (p *RailPresenter) ShowVersion(v Version) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.run.settleItem(rail.Version{Value: v.Value})
	p.redraw()
}

// InitResult draws a row for the file: done where it was created, dim where it was
// left alone, with why.
func (p *RailPresenter) InitResult(r InitOutcome) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := rail.Node{Name: r.Target, Detail: r.Action.String()}
	if r.Action == InitSkipped {
		n.State, n.Detail = rail.LeftAlone, r.Reason
	}
	p.run.add(n)
	p.run.touched = nil
	p.redraw()
}

// SuspendSpinner takes the live region off the terminal, and stops the spinner and
// the run's clock, handing the terminal away: to the editor, or for a block the
// engine prints whole.
func (p *RailPresenter) SuspendSpinner() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suspended = true
	p.syncRunClock()
	p.region.Erase()
	p.syncTicker()
}

// ResumeSpinner draws the live region again once the terminal is handed back, its
// spinner and the run's clock running again.
func (p *RailPresenter) ResumeSpinner() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suspended = false
	p.syncRunClock()
	p.redraw()
}

// RunFinished closes the run at its end station, with its time and any URL under
// it; next follows once the drawing ends, under whatever arrives after the close.
// What it never reached leaves the drawing with the live region, but for a dry run's
// stages to come. A line sent Ahead of the close draws nothing: the run goes on.
func (p *RailPresenter) RunFinished(r RunResult) {
	if r.Ahead {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	end := rail.End{Landed: landed(r.Outcome), Name: r.End.Name, Detail: r.End.Detail, Time: stageTime(r.Elapsed), URL: r.URL}
	p.run.finish(end, r.Outcome == OutcomeDryRun)
	p.redraw()
}

// landed is whether a run that ended as o reached the station it set out for.
func landed(o Outcome) bool {
	switch o {
	case OutcomeDryRun, OutcomeDeclined, OutcomeUnwound, OutcomeFailed:
		return false
	}
	return true
}

// Close ends the presenter's drawing: a run still open, one no RunFinished closed,
// settles as a run that never landed, next settles last, and the spinner stops for
// good. Whatever presents after it settles straight away.
func (p *RailPresenter) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run.open {
		p.run.finish(rail.End{}, false)
	}
	p.run.closed = true
	p.run.settleNext()
	p.redraw()
}

// minRegionRows is the fewest rows a terminal must have, where it gives its height,
// to hold a live region: a shorter one can't keep the run's edge and a question
// under it on screen while the question waits.
const minRegionRows = 12

// redraw draws the run at the terminal's size now.
func (p *RailPresenter) redraw() { p.draw(p.measure()) }

// draw draws the run, the terminal rows tall as last measured: what has settled
// since the last draw, then the live region. With no room for a region, a terminal
// too narrow or too short, the run prints as it happens instead. It starts or stops
// the spinner to match.
func (p *RailPresenter) draw(rows int) {
	p.run.pass()
	var run rail.Run
	var region []string
	if p.fits {
		p.run.settleFinished()
		run, region = p.fit(rows)
	} else {
		p.run.log()
		run = p.drawing()
	}
	p.region.Draw(p.layout.Settled(run, p.run.printed), region, rows)
	p.run.printed = len(run.Settled)
	p.syncTicker()
}

// measure reads the terminal's size and lays the run out for it, settling whether it
// has room for a region, which a dumb terminal never has, and returns its rows.
func (p *RailPresenter) measure() int {
	cols, rows := p.size()
	p.layout = rail.NewLayout(cols, p.level)
	p.fits = !p.dumb && p.layout.RegionFits() && (rows <= 0 || rows >= minRegionRows)
	return rows
}

// fit is the run and its region, a region too tall for the terminal giving way: the
// plan still to come at its foot first, which Draw cuts, then its top, settling what
// can settle early, until what the run has reached fits.
func (p *RailPresenter) fit(rows int) (rail.Run, []string) {
	for {
		run := p.drawing()
		reached := p.layout.Region(p.run.reached(p.now()))
		if len(reached) <= regionRows(rows) || !p.run.settleFirst() {
			return run, p.layout.Region(run)
		}
	}
}

func (p *RailPresenter) drawing() rail.Run { return p.run.drawing(p.now()) }

// syncRunClock stands the run's clock still while a question waits on its answer or
// the terminal is handed away, and sets it going again, from where it stood, once
// neither does.
func (p *RailPresenter) syncRunClock() {
	if p.asking || p.suspended {
		p.run.clock.stop(p.now())
		return
	}
	p.run.clock.resume(p.now())
}

// ticker is the spinner's ticker running: stop ends its ticks, done its goroutine.
type ticker struct {
	stop func()
	done chan struct{}
}

// syncTicker runs the spinner's ticker while a stage runs in a region drawn, the
// run open and nothing else holding the terminal, and stops it otherwise.
func (p *RailPresenter) syncTicker() {
	want := p.fits && !p.run.closed && !p.suspended && !p.asking && p.run.running() != nil
	switch {
	case want && p.ticking == nil:
		ticks, stop := p.tick(spinnerFrame)
		p.ticking = &ticker{stop: stop, done: make(chan struct{})}
		go p.spin(p.ticking, ticks)
	case !want && p.ticking != nil:
		p.ticking.stop()
		close(p.ticking.done)
		p.ticking = nil
	}
}

// spin redraws at each tick, the spinner's frame and the running stage's time read
// from the clock, for as long as t is the ticker running. A tick it takes after t has
// stopped finds it no longer running and draws nothing.
func (p *RailPresenter) spin(t *ticker, ticks <-chan time.Time) {
	for {
		select {
		case <-t.done:
			return
		case <-ticks:
			p.mu.Lock()
			if p.ticking == t {
				p.redraw()
			}
			p.mu.Unlock()
		}
	}
}

// errf writes a summary line to err, unstyled: err is a redirect-visibility channel.
func (p *RailPresenter) errf(format string, args ...any) {
	if p.err == nil {
		return
	}
	_, _ = fmt.Fprintf(p.err, format, args...)
}

// joinNonEmpty is those of texts that aren't empty, joined with sep.
func joinNonEmpty(sep string, texts ...string) string {
	return strings.Join(slices.DeleteFunc(texts, func(t string) bool { return t == "" }), sep)
}

// firstOf is the first of texts that isn't empty.
func firstOf(texts ...string) string {
	for _, t := range texts {
		if t != "" {
			return t
		}
	}
	return ""
}

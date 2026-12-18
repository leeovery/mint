package presenter

import (
	"fmt"
	"slices"
	"time"

	"mint/internal/presenter/rail"
)

// partKind is what a part of the live region is.
type partKind int

const (
	// nodePart is a node: a stage, a warning, the unwind.
	nodePart partKind = iota
	// rulePart is the point of no return.
	rulePart
	// endPart is the end station waiting at the foot of the plan.
	endPart
	// bodyPart is a body shown for review.
	bodyPart
	// questionPart is a question waiting for its answer.
	questionPart
	// previewPart is a question a dry run shows without asking it.
	previewPart
	// hangingPart is lines hanging off a node that settled before they came.
	hangingPart
)

// part is one piece of the live region as the presenter keeps it, the rail item it
// draws as made from it at each redraw.
type part struct {
	kind partKind
	// key is the plan stage a node fills, "" for none.
	key  string
	node *rail.Node
	// plan is what a planned node will do: its detail where its stage's events give
	// none, and, a dry run past it, its report of what a real run would have done.
	plan string
	// clock counts the node's work since it began running: its spinner's frame
	// counts from it, and, where timed, its time. A question opened while it runs
	// stands it still until the answer, so its time never counts the wait. worked is
	// how long an ongoing node ran before it went on past its step, which its time
	// goes on from when it runs again. typical is its stage's typical time, as the
	// plan gave it, shown beside its time while it runs. measured is the
	// engine-measured work of the node once it ended, 0 where none was measured.
	clock    stopwatch
	worked   time.Duration
	timed    bool
	typical  time.Duration
	measured time.Duration
	// hidden is a node to come that a question asks about, drawn as the question.
	hidden bool
	// passed is a stage a dry run went past without running it, hollow for good.
	passed bool
	// ahead is a stage still to come that a warning ended before the run reached
	// it, as a downgrade warns of the publish it won't do at preflight.
	ahead bool
	// waits is a node finished, so final, but kept from settling until what goes
	// under it comes: a failed recovery step of the unwind, until the Unwound keyed as
	// it is hangs what the unwind undid under the last, or the run closes.
	waits bool
	// inside is a planned stage that runs inside the next one, which starts first.
	inside bool
	// out is a body shown once one before it, for the same question, has settled: it
	// settles too, as it is shown.
	out bool
	// shown is a part printed as it was when it showed while it stays live: a stage
	// running where there is no region to hold it, a question printed to read a
	// typed line at.
	shown bool
	// read is a question printed for a line typed at it, which stays, with the line,
	// as its answer's record; typed is the line typed at it.
	read  bool
	typed string
	// record names the row that records the question's answer once what it asked
	// about has settled: the node's own name where that node goes on past the
	// question (a --all version), "" for the review's row.
	record string
	// ongoing is a node done with a step its stage goes on past (a --all version
	// past its notes), which, while it stays in the region, takes the stage's later
	// events in place. It is finished for every settling rule: whatever settles it
	// settles it as it stands, and what the stage does after draws as a node of its
	// own.
	ongoing bool
	// reached, crossed and ended are the point of no return's: its stage under way,
	// launched and not failed, and over, done or not.
	reached, crossed, ended bool
	station                 rail.Station
	// text is a body's, drawn as its Markdown reads where markdown is set.
	text     string
	markdown bool
	question rail.Question
	// hanging are a hangingPart's lines.
	hanging []rail.Hang
}

// live is the part as the rail draws it now: a running node at its spinner's frame,
// one every spinnerFrame since it began, with its time so far where it takes time.
func (pt *part) live(now time.Time) rail.Live {
	switch pt.kind {
	case rulePart:
		return rail.Rule{Reached: pt.reached, Crossed: pt.crossed}
	case endPart:
		return pt.station
	case bodyPart:
		return rail.Body{Text: pt.text, Markdown: pt.markdown}
	case questionPart, previewPart:
		return pt.question
	case hangingPart:
		return rail.Hanging{Lines: pt.hanging}
	}
	n := *pt.node
	if n.State == rail.Running {
		work := pt.clock.read(now)
		n.Frame = int(work / spinnerFrame)
		if pt.timed {
			n.Time = runningTime(work, pt.typical)
		}
	}
	return n
}

// stop stands the clock of each node running at now, a question open.
func (m *runModel) stop(now time.Time) {
	for _, pt := range m.parts {
		if pt.running() {
			pt.clock.stop(now)
		}
	}
}

// restart sets each clock stop stood going again at now, from where it stood.
func (m *runModel) restart(now time.Time) {
	for _, pt := range m.parts {
		pt.clock.resume(now)
	}
}

// count counts pt, one of the nodes of the stage s stands for, into s as the run
// stands at now: running, on its clock; to come, unless a dry run passed it by, as
// it then never runs; else over, by its measured work.
func (pt *part) count(s *stageWork, now time.Time) {
	switch {
	case pt.running():
		s.running, s.live = true, pt.clock.read(now)
	case pt.toCome() && !pt.passed:
		s.toCome = true
	default:
		s.worked += pt.measured
	}
}

// still is the part as it prints the moment it shows where there is no region: a
// running node at its spinner's first frame, with no time and no bar, as it never
// moves; a question as it is asked.
func (pt *part) still() rail.Item {
	if pt.kind == questionPart {
		return pt.question
	}
	n := *pt.node
	n.Time, n.Progress = "", nil
	return n
}

// hangsUnder is whether the part hangs under the node above it: a body, a dry run's
// preview, so each preview after it goes below it, or a node of no stage's that has
// finished, a warning.
func (pt *part) hangsUnder() bool {
	return pt.kind == bodyPart || pt.kind == previewPart || pt.kind == nodePart && pt.key == "" && pt.finished()
}

// running is whether the part is a node running.
func (pt *part) running() bool {
	return pt.kind == nodePart && !pt.hidden && pt.node.State == rail.Running
}

// failed is whether the part is a node failed.
func (pt *part) failed() bool {
	return pt.kind == nodePart && pt.node.State == rail.Failed
}

// finished is whether the part may settle as it stands: a node past running or
// passed by, an ongoing one included, a rule whose stage is over, a previewed
// question. A body and a question go when the question is answered, the end station
// when the run ends.
func (pt *part) finished() bool {
	switch pt.kind {
	case nodePart:
		return !pt.hidden && (pt.passed || pt.node.State != rail.Running && pt.node.State != rail.ToCome)
	case rulePart:
		return pt.ended
	case previewPart, hangingPart:
		return true
	case bodyPart:
		return pt.out
	}
	return false
}

// settleable is whether the part can settle before the run moves past it, when the
// region is too tall for it or there is no region: anything finished that waits on
// nothing, a body, and a point of no return the run has reached, so it stays above
// its stage. A question open stays on the terminal's last rows until it is answered.
func (pt *part) settleable() bool {
	return pt.settles() || pt.kind == bodyPart || pt.kind == rulePart && pt.reached
}

// settles is whether the part is finished and waits on nothing more under it.
func (pt *part) settles() bool {
	return pt.finished() && !pt.waits
}

// toCome is whether the part is still ahead of the run.
func (pt *part) toCome() bool {
	switch pt.kind {
	case nodePart:
		return pt.hidden || pt.node.State == rail.ToCome
	case rulePart:
		return !pt.reached
	}
	return pt.kind == endPart
}

// runModel is the run as the rail draws it: the items settled, printed once and never
// changed, and the parts of the live region under them.
//
// The region starts at the part the last event touched, the node an open question's
// loop asks about, or the first part not yet finished, whichever is highest:
// everything above it settles. So a node stays live while the run is still at it (the exclusion
// check gathering its answers, the notes waiting for the review's), and settles once
// the run moves on.
type runModel struct {
	settled []rail.Item
	// printed is how many of settled are on the terminal.
	printed int
	parts   []*part
	touched *part
	// gone are the stage keys whose nodes settled: an event for one draws a new node.
	// wentOn names those that settled ongoing, for the record of a question about one.
	gone   map[string]bool
	wentOn map[string]string
	// looping is a question's loop open: from a review's e until the next answer
	// to any gate. asked is the stage that question asks about. loopWarned is a
	// warning drawn while it was open, as an editor that wouldn't launch: the answer
	// came after it, so it records on a row of its own under it.
	looping, loopWarned bool
	asked               string
	// planned are the plan's stage keys, each with the name it gave the stage.
	planned map[string]string
	// bodyOut is a body of the question under review settled, too tall for the region
	// or ahead of a typed read: every later one settles as it is shown, and the answer
	// records on a row under the last, so the scrollback ends with the body that
	// ships.
	bodyOut bool
	// lastBody is the text of the last body settled or shown so, under bodyOut: shown
	// again unchanged, it isn't settled twice.
	lastBody        string
	pointOfNoReturn string
	// endName is the name of the end station the plan waits on, "" for a run with no
	// start station, and stationed whether the run has drawn its start station.
	endName   string
	stationed bool
	// moves are the ways forward from a failure, and suggested the exclusion
	// check's suggestions and the keys of its answers left unwritten, next's items in
	// that order.
	moves, suggested []rail.Move
	// next is next's items once the run has closed, kept to settle when the drawing
	// ends or another run starts, so what arrives after the close (the autostash's
	// warning) still draws under the end station and next stays last.
	next   []rail.Move
	dryRun bool
	open   bool
	closed bool
	// clock counts the run's work from its start, stood still while a question waits
	// or the terminal is handed away; timing is what the plan knows of its time.
	clock  stopwatch
	timing timing
}

func newRunModel() *runModel {
	return &runModel{gone: map[string]bool{}, wentOn: map[string]string{}, planned: map[string]string{}, timing: newTiming()}
}

// drawing is the run as the rail draws it now.
func (m *runModel) drawing(now time.Time) rail.Run {
	return rail.Run{Settled: m.settled, Region: m.lives(m.parts, now)}
}

// reached is the run as drawn now down to the run's edge, without the plan still to
// come: the region a too-tall one must keep, its foot cut first.
func (m *runModel) reached(now time.Time) rail.Run {
	return rail.Run{Settled: m.settled, Region: m.lives(m.parts[:m.insertionPoint()], now)}
}

// lives is parts as the rail draws them now, the end station waiting with the run's
// time so far.
func (m *runModel) lives(parts []*part, now time.Time) []rail.Live {
	region := make([]rail.Live, 0, len(parts))
	for _, pt := range parts {
		switch {
		case pt.hidden:
		case pt.kind == endPart:
			st := pt.station
			st.Time = m.runTime(now)
			region = append(region, st)
		default:
			region = append(region, pt.live(now))
		}
	}
	return region
}

// runTime is the run's work at now, against its projected total where the plan says
// the run can be estimated.
func (m *runModel) runTime(now time.Time) string {
	work := m.clock.read(now)
	if !m.timing.estimated {
		return liveTime(work)
	}
	return against(work, projected(work, m.timing.rest, m.stageWorks(now)))
}

// stageWorks is each stage with a typical time as the run stands at now.
func (m *runModel) stageWorks(now time.Time) []stageWork {
	works := make([]stageWork, 0, len(m.timing.typical))
	for key, typical := range m.timing.typical {
		s := stageWork{typical: typical, worked: m.timing.worked[key]}
		for _, pt := range m.parts {
			if pt.kind == nodePart && pt.key == key {
				pt.count(&s, now)
			}
		}
		works = append(works, s)
	}
	return works
}

// typicalOf is the typical time the plan gave the stage keyed key, 0 for none.
func (m *runModel) typicalOf(key string) time.Duration { return m.timing.typical[key] }

// start opens a run under info's header, at its start station where it has one, its
// clock counting from now. A run opens once: a start while one is open (the station
// of a regenerate whose header came ahead of its questions, plain's start line after
// it, one per version under --all) draws only the start station the run lacks, below
// what came before it.
func (m *runModel) start(info RunInfo, now time.Time) {
	if !m.open {
		m.settleNext()
		m.settleItem(rail.Header{Command: info.Header.Command, Where: info.Header.Where, Version: info.Header.Version})
		m.endName, m.stationed = "", false
		m.dryRun = info.DryRun
		m.open, m.closed, m.touched = true, false, nil
		m.clock.start(now)
		m.timing = newTiming()
	}
	if m.stationed || info.Start.Name == "" {
		return
	}
	m.settle(len(m.parts))
	m.settleItem(rail.Station{Kind: rail.Start, Name: info.Start.Name, Detail: info.Start.Detail})
	m.stationed = true
	m.endName = firstOf(info.Toward, info.Tag, versionTag(info.Version), info.Start.Name)
}

// versionTag is version as the end station names it where the run gives no tag:
// v{version}, or "" for none.
func versionTag(version string) string {
	if version == "" {
		return ""
	}
	return "v" + version
}

// plan lays the plan's stages out as nodes to come, below the stages already drawn,
// with the point of no return across the rail above its stage and the end station
// waiting at the foot, and takes what the plan knows of the run's time. A stage
// waiting says nothing: its plan detail is kept for what it settles to, and for a dry
// run's report of the stages it never ran (see passBy).
func (m *runModel) plan(p Plan) {
	m.pointOfNoReturn = p.PointOfNoReturn
	m.timing.plan(p)
	at := m.insertionPoint()
	for _, s := range p.Stages {
		m.planned[s.Key] = s.Name
		if pt := m.find(s.Key); pt != nil {
			pt.node.Name, pt.plan, pt.inside = s.Name, s.Detail, s.Inside
			at = slices.Index(m.parts, pt) + 1
			continue
		}
		if m.gone[s.Key] {
			continue
		}
		if s.Key == p.PointOfNoReturn {
			m.insert(&part{kind: rulePart}, at)
			at++
		}
		m.insert(&part{key: s.Key, plan: s.Detail, inside: s.Inside, node: &rail.Node{State: rail.ToCome, Name: s.Name}}, at)
		at++
	}
	if m.endName != "" && m.partOf(endPart) == nil {
		m.parts = append(m.parts, &part{kind: endPart, station: rail.Station{Kind: rail.Pending, Name: m.endName}})
	}
}

// stage is the node an event for the stage keyed key fills, touched: its live node,
// unless that is gone or finished, else a new node named as the plan named the stage,
// or name where the plan has none. A finished node is final, settled or still in the
// region alike: a stage that runs again after it finished, as the notes do for the
// review's r, draws a node of its own below it. An ongoing node still in the region
// takes its stage's later events in place.
func (m *runModel) stage(key, name string) *part {
	pt := m.find(key)
	if pt == nil || pt.finished() && !pt.ongoing {
		if planned, ok := m.planned[key]; ok {
			name = planned
		}
		pt = m.add(rail.Node{Name: name})
		pt.key = key
	}
	if r := m.rule(key); r != nil {
		r.reached = true
	}
	m.touched = pt
	return pt
}

// launched marks the stage keyed key started: where it is the point of no return's
// stage, the run has crossed that point as the stage starts, as a rocket has once it
// leaves the ground, though a Ctrl-C landed before anything left could still stop it.
func (m *runModel) launched(key string) {
	if r := m.rule(key); r != nil {
		r.crossed = true
	}
}

// ended marks the stage keyed key over, failed or not: where it is the point of no
// return's stage, a failure takes the crossing back, as the push that failed sent
// nothing and the run unwinds, and anything else leaves it crossed.
func (m *runModel) ended(key string, failed bool) {
	if r := m.rule(key); r != nil {
		r.reached, r.ended, r.crossed = true, true, !failed
	}
}

// rule is the point of no return where key is its stage, nil otherwise.
func (m *runModel) rule(key string) *part {
	if key == "" || key != m.pointOfNoReturn {
		return nil
	}
	return m.partOf(rulePart)
}

// isPlanned is whether the plan laid out the stage keyed key.
func (m *runModel) isPlanned(key string) bool {
	_, ok := m.planned[key]
	return ok
}

// activity is whether a stage keyed key is an open question's own doing, as the
// review's edit is, rather than a stage of the run's: a key that names no stage
// planned and no node drawn, inside the question's loop. Its start and its success
// draw nothing; its failure is drawn.
func (m *runModel) activity(key string) bool {
	return m.looping && !m.isPlanned(key) && m.find(key) == nil && !m.gone[key]
}

// reach marks, in a dry run, the planned stages still to come above pt, a planned
// stage that has started, passed, so they settle above it in plan order: all but one
// that runs inside it, as the exclusion check runs inside the notes, which start
// first.
func (m *runModel) reach(pt *part) {
	if !m.dryRun || !m.isPlanned(pt.key) {
		return
	}
	at := slices.Index(m.parts, pt)
	for i, q := range m.parts[:at] {
		if q.kind != nodePart || q.hidden || q.node.State != rail.ToCome || !m.isPlanned(q.key) {
			continue
		}
		if !q.inside || m.nextPlanned(i) != pt {
			q.passBy()
		}
	}
}

// passBy marks the part a stage a dry run went past without running it, hollow for
// good, and says what a real run would have done there, its plan detail: once the
// run is past it, the row is the dry run's report, no longer a stage waiting.
func (pt *part) passBy() {
	pt.passed = true
	pt.node.Detail = pt.plan
}

// nextPlanned is the first planned stage's node below index i, nil for none.
func (m *runModel) nextPlanned(i int) *part {
	for _, pt := range m.parts[i+1:] {
		if pt.kind == nodePart && m.isPlanned(pt.key) {
			return pt
		}
	}
	return nil
}

// add puts n at the run's edge, touched.
func (m *runModel) add(n rail.Node) *part {
	pt := &part{node: &n}
	m.insert(pt, m.insertionPoint())
	m.touched = pt
	return pt
}

// aside puts n, a warning about the node pt that leaves it as it was, under it and
// what hangs under it, touched.
func (m *runModel) aside(pt *part, n rail.Node) *part {
	w := &part{node: &n}
	m.insert(w, m.under(pt))
	m.touched = w
	return w
}

// under is where a part goes under the node pt: past the body shown off it and the
// nodes of no stage's drawn since, its warnings.
func (m *runModel) under(pt *part) int {
	at := slices.Index(m.parts, pt) + 1
	for at < len(m.parts) && m.parts[at].hangsUnder() {
		at++
	}
	return at
}

// flag puts n above the live node of the stage keyed stage, the stage it came from,
// or at the run's edge where that has none.
func (m *runModel) flag(stage string, n rail.Node) {
	at := m.insertionPoint()
	if pt := m.find(stage); pt != nil {
		at = slices.Index(m.parts, pt)
	}
	m.insert(&part{node: &n}, at)
}

// find is the live node of the stage keyed key, nil for none.
func (m *runModel) find(key string) *part {
	if key == "" {
		return nil
	}
	for i := len(m.parts) - 1; i >= 0; i-- {
		if pt := m.parts[i]; pt.kind == nodePart && pt.key == key {
			return pt
		}
	}
	return nil
}

// running is the node running, nil for none.
func (m *runModel) running() *part {
	for _, pt := range m.parts {
		if pt.running() {
			return pt
		}
	}
	return nil
}

func (m *runModel) partOf(kind partKind) *part {
	for _, pt := range m.parts {
		if pt.kind == kind {
			return pt
		}
	}
	return nil
}

// insertionPoint is where a new part goes: at the run's edge, under the last part the
// run has reached, so above the plan still to come but below a stage it passed by,
// as a dry run passes its hooks. A stage a warning ended ahead of the run is reached
// only once the run has got there, every part above it past: one above it still to
// come or running leaves the run above it, and so does one failed, as the run stops
// there, its unwind under it.
func (m *runModel) insertionPoint() int {
	edge, short := 0, false
	for i, pt := range m.parts {
		if !pt.toCome() && (!pt.ahead || !short) {
			edge = i + 1
		}
		short = short || pt.toCome() || pt.running() || pt.failed()
	}
	return edge
}

func (m *runModel) insert(pt *part, at int) {
	m.parts = slices.Insert(m.parts, at, pt)
}

func (m *runModel) remove(pt *part) {
	m.parts = slices.DeleteFunc(m.parts, func(p *part) bool { return p == pt })
	if m.touched == pt {
		m.touched = nil
	}
}

// hang hangs a line under the stage keyed key: its node settled, under what that node
// drew last, as the node would have hung it. A stage never drawn leaves the line
// nothing to hang under, so it draws as a node of its own.
func (m *runModel) hang(key string, h rail.Hang) {
	pt := m.find(key)
	switch {
	case pt == nil && m.gone[key]:
		hung := &part{kind: hangingPart, hanging: []rail.Hang{h}}
		m.insert(hung, m.insertionPoint())
		m.touched = hung
		return
	case pt == nil:
		m.add(rail.Node{Name: key, Detail: joinNonEmpty(" · ", h.Text, h.About)})
		return
	}
	pt.node.Lines = append(pt.node.Lines, h)
	m.touched = pt
}

// show shows text for review under the run's edge, in place of any body shown, drawn
// as its Markdown reads where markdown is set.
func (m *runModel) show(text string, markdown bool) {
	if m.bodyOut {
		if text != m.lastBody {
			m.insert(&part{kind: bodyPart, text: text, markdown: markdown, out: true}, m.insertionPoint())
			m.lastBody = text
		}
		return
	}
	if b := m.partOf(bodyPart); b != nil {
		b.text, b.markdown = text, markdown
		return
	}
	m.insert(&part{kind: bodyPart, text: text, markdown: markdown}, m.insertionPoint())
}

// rerun makes the node of the stage keyed key final where it goes on past the
// question a regenerate answered: the stage runs again, so what it does next draws
// as a node of its own, and the node settles as it stands, the answer its tail.
func (m *runModel) rerun(key string) {
	if pt := m.find(key); pt != nil {
		pt.ongoing = false
	}
}

// keepBody keeps the body a review's regenerate was answered over: body, shown live,
// settles where it is, and from there, as when a body settled before, out says, every
// body shown settles as it is shown, last being the last of those.
func (m *runModel) keepBody(body *part, out bool, last string) {
	switch {
	case body != nil && !body.out:
		body.out = true
		m.bodyOut, m.lastBody = true, body.text
	case out:
		m.bodyOut, m.lastBody = true, last
	}
}

// ask puts the question q about the stage keyed stage on the rail: in place of its
// node where that is still to come, under it and what hangs under it where the node
// is drawn, or at the run's edge where it has none.
func (m *runModel) ask(q *part, stage string) {
	asked := m.find(stage)
	switch {
	case asked != nil && asked.node.State == rail.ToCome:
		asked.hidden = q.kind == questionPart
		m.insert(q, slices.Index(m.parts, asked))
	case asked != nil:
		m.insert(q, m.under(asked))
	default:
		m.insert(q, m.insertionPoint())
	}
	switch {
	case asked != nil && asked.ongoing:
		q.record = asked.node.Name
	case asked == nil:
		q.record = m.wentOn[stage]
	}
}

// pass marks the stages a dry run went past without running them: a stage to come
// with one finished below it. A dry run never comes back for one, so it settles,
// hollow, as the run moves on.
func (m *runModel) pass() {
	if !m.dryRun {
		return
	}
	past := false
	for i := len(m.parts) - 1; i >= 0; i-- {
		switch pt := m.parts[i]; {
		case pt.finished():
			past = true
		case past && pt.kind == nodePart && !pt.hidden && pt.node.State == rail.ToCome:
			pt.passBy()
		}
	}
}

// settleFinished settles every part above the region's start: the part last
// touched, the node an open question's loop asks about, or the first part not
// finished or still waiting, whichever is highest. Once the run is closed, nothing is live, so all of
// it settles.
func (m *runModel) settleFinished() {
	n := len(m.parts)
	if !m.closed {
		var asked *part
		if m.looping {
			asked = m.find(m.asked)
		}
		for _, i := range []int{
			slices.Index(m.parts, m.touched),
			slices.Index(m.parts, asked),
			slices.IndexFunc(m.parts, func(pt *part) bool { return !pt.settles() }),
		} {
			if i >= 0 {
				n = min(n, i)
			}
		}
	}
	m.settle(n)
}

// settleFirst settles the region's first part where it can settle early, and
// reports whether it did.
func (m *runModel) settleFirst() bool {
	if len(m.parts) == 0 || !m.parts[0].settleable() {
		return false
	}
	m.settle(1)
	return true
}

// log is the run where there is no region to hold it, printed as it happens:
// whatever is finished settles, wherever it is, and a body as it is shown; a stage
// running and a question print the moment they show, still, and stay in the model
// for what comes of them. Nothing waits to be shown.
func (m *runModel) log() {
	parts := m.parts
	m.parts = nil
	for _, pt := range parts {
		if pt.settleable() {
			m.settlePart(pt)
			continue
		}
		if !pt.shown && (pt.running() || pt.kind == questionPart) {
			m.settleItem(pt.still())
			pt.shown = true
		}
		m.parts = append(m.parts, pt)
	}
}

// settleAbove settles what can settle early above q, finished parts and bodies, down
// to the first part that can't: a stage still running stays live.
func (m *runModel) settleAbove(q *part) {
	at := slices.Index(m.parts, q)
	n := 0
	for n < at && m.parts[n].settleable() {
		n++
	}
	m.settle(n)
}

// settle settles the first n parts.
func (m *runModel) settle(n int) {
	for _, pt := range m.parts[:n] {
		m.settlePart(pt)
	}
	m.parts = slices.Delete(m.parts, 0, n)
}

// settlePart settles pt as it is now, which the caller takes out of the region: a
// stage still running as it shows still, no spinner frame nor time read from a
// clock it has none of.
func (m *runModel) settlePart(pt *part) {
	if pt.running() {
		m.settleItem(pt.still())
	} else {
		m.settleItem(pt.live(time.Time{}))
	}
	// A body shown once one before it settled is out already: it settles as it shows,
	// or, kept by a regenerate, after its question's answer, which bodyOut must not
	// outlive.
	if pt.kind == bodyPart && !pt.out {
		m.bodyOut, m.lastBody = true, pt.text
	}
	if pt.key != "" {
		m.gone[pt.key] = true
		m.timing.worked[pt.key] += pt.measured
	}
	if pt.ongoing {
		m.wentOn[pt.key] = pt.node.Name
	}
	if m.touched == pt {
		m.touched = nil
	}
}

func (m *runModel) settleItem(it rail.Item) {
	m.settled = append(m.settled, it)
}

// finish closes the run at end, an End with no name drawing none, keeping any moves
// the run left for next, which settleNext puts under it. What the run never reached
// leaves the drawing, but for a dry run's stages to come, which stay hollow above
// its end, each saying what a real run would have done there.
func (m *runModel) finish(end rail.End, dryRun bool) {
	m.drop(dryRun)
	for _, pt := range m.parts {
		if pt.kind == nodePart && pt.toCome() {
			pt.passBy()
		}
	}
	m.settle(len(m.parts))
	if end.Name != "" {
		m.settleItem(end)
	}
	m.next = append(m.next, append(m.moves, m.suggested...)...)
	m.moves, m.suggested, m.looping, m.bodyOut, m.lastBody = nil, nil, false, false, ""
	m.open, m.closed, m.touched, m.planned = false, true, nil, map[string]string{}
}

// keep keeps move for next in list, the run's moves or its suggestions, while the run
// is open, each list in its place at the close; once the run has closed, in next
// itself after what it holds, so nothing that arrives after the close is lost.
func (m *runModel) keep(list *[]rail.Move, move rail.Move) {
	if m.closed {
		list = &m.next
	}
	*list = append(*list, move)
}

// settleNext settles next, with the moves kept since the run closed, if any.
func (m *runModel) settleNext() {
	if len(m.next) > 0 {
		m.settleItem(rail.Next{Moves: m.next})
		m.next = nil
	}
}

// drop takes what the run never reached out of the region: the end station waiting,
// a question, and, but for a dry run's, the stages to come and a point of no return
// not reached. A stage still running never finished, so it goes too.
func (m *runModel) drop(dryRun bool) {
	m.parts = slices.DeleteFunc(m.parts, func(pt *part) bool {
		switch {
		case pt.kind == endPart || pt.kind == questionPart || pt.running():
			return true
		}
		return pt.toCome() && !dryRun
	})
	for _, pt := range m.parts {
		pt.hidden = false
	}
}

// unreached takes the stages the run never reached off the rail, and a point of no
// return it never reached, as its close will, once the run is over and before it
// closes: the end station waiting stays.
func (m *runModel) unreached() {
	m.parts = slices.DeleteFunc(m.parts, func(pt *part) bool {
		return pt.kind != endPart && pt.toCome()
	})
}

// liveTime is a running stage's time so far, in whole seconds, as it ticks.
func liveTime(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d/time.Second))
	}
	return minutes(d)
}

// stageTime is a stage's or a run's time, as it settles: to a tenth of a second
// under a minute, then minutes and seconds.
func stageTime(d time.Duration) string {
	d = d.Round(100 * time.Millisecond)
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return minutes(d)
}

func minutes(d time.Duration) string {
	return fmt.Sprintf("%dm %02ds", int(d/time.Minute), int(d%time.Minute/time.Second))
}

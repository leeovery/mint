package runclose

import (
	"time"

	"mint/internal/presenter"
)

// Waits sums the time spent waiting on the person at the terminal: a question's
// answer, a typed line, the editor. A run's time leaves its waits out, and so does a
// stage's, so each counts only mint's work. A wait that both time, a question asked
// while a stage runs, is timed once by each. A nil Waits times nothing.
type Waits struct {
	now   func() time.Time
	total time.Duration
}

// NewWaits sums waits timed by now.
func NewWaits(now func() time.Time) *Waits {
	return &Waits{now: now}
}

// Timed runs wait, adding how long it took to the waits.
func (w *Waits) Timed(wait func()) {
	if w == nil {
		wait()
		return
	}
	start := w.now()
	wait()
	w.total += w.now().Sub(start)
}

// Total is the time the waits have taken so far.
func (w *Waits) Total() time.Duration {
	if w == nil {
		return 0
	}
	return w.total
}

// Reset forgets the waits so far, for what is timed afresh from here.
func (w *Waits) Reset() {
	if w != nil {
		w.total = 0
	}
}

// Asking is p with each question it asks and each line it reads timed as one of w's
// waits.
func Asking(p presenter.Presenter, w *Waits) presenter.Presenter {
	return asking{Presenter: p, waits: w}
}

type asking struct {
	presenter.Presenter
	waits *Waits
}

func (p asking) Prompt(g presenter.Gate) (c presenter.Choice, err error) {
	p.waits.Timed(func() { c, err = p.Presenter.Prompt(g) })
	return c, err
}

func (p asking) AskLine(prompt string) (line string, err error) {
	p.waits.Timed(func() { line, err = p.Presenter.AskLine(prompt) })
	return line, err
}

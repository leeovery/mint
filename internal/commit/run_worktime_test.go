package commit_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"mint/internal/commit"
	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
)

// workClock is a clock that moves only when the test moves it.
type workClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *workClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *workClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// slowAI writes its message after work on clock.
type slowAI struct {
	clock *workClock
	work  time.Duration
	body  string
}

func (a slowAI) Generate(context.Context, string) (string, error) {
	a.clock.advance(a.work)
	return a.body, nil
}

// TestRun_TheRunsTimeLeavesOutEveryWaitOnAnAnswer pins a commit's time as its work:
// a minute at each answer of the review and five minutes in the editor are none of it,
// so the run closes at the AI's two seconds alone.
func TestRun_TheRunsTimeLeavesOutEveryWaitOnAnAnswer(t *testing.T) {
	t.Parallel()

	const aiWork = 2 * time.Second
	clock := &workClock{now: runEpoch}
	answers := []presenter.Choice{presenter.ChoiceEdit, presenter.ChoiceYes}
	rec := &presentertest.RecordingPresenter{PromptResult: func(presenter.Gate) (presenter.Choice, error) {
		clock.advance(time.Minute)
		c := answers[0]
		answers = answers[1:]
		return c, nil
	}}
	er := &editorRunner{
		fake:     seedEditThenAccept("diff --git a/x b/x\n+work", "myedit", 1),
		saves:    []string{"feat: hand-edited\n"},
		onLaunch: func(string) { clock.advance(5 * time.Minute) },
	}
	deps := editDeps(rec, er, slowAI{clock: clock, work: aiWork, body: "feat: generated\n"}, t.TempDir())
	deps.Clock = clock.Now

	if err := commit.Run(t.Context(), deps); err != nil {
		t.Fatalf("Run returned unexpected error: %v", err)
	}

	if got := closingResult(t, rec).Elapsed; got != aiWork {
		t.Errorf("run closed at %v, want its work alone, %v", got, aiWork)
	}
}

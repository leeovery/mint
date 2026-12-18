package presenter_test

import (
	"bytes"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
)

var releaseTableAnswers = presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]"}

// driveAnsweredNotesStage plays a notes stage whose exclusion check paused and
// recorded its answers before the notes were written.
func driveAnsweredNotesStage(p presenter.Presenter) {
	p.StageStarted(presenter.StageStart{Name: "notes", Blocking: true, Text: "generating release notes…"})
	p.NotesChecking(presenter.NotesCheck{})
	p.NotesChecked(presenter.NotesCheck{})
	p.SuspendSpinner()
	p.ExclusionAnswersRecorded(releaseTableAnswers)
	p.ResumeSpinner()
	p.StageSucceeded(presenter.StageSuccess{
		Name:     "notes",
		Detail:   "generated",
		Elapsed:  4200 * time.Millisecond,
		Blocking: true,
	})
}

func TestPlainPresenter_ExclusionAnswersRecorded_PrintsItsOwnLine(t *testing.T) {
	t.Parallel()

	out, errBuf := drive(func(p *presenter.PlainPresenter) { driveAnsweredNotesStage(p) })

	want := "notes: running...\n" +
		"notes: checking for files that don't belong in the notes\n" +
		"notes: answers written to .mint.toml's [release] table and committed\n" +
		"notes: generated (4.2s)\n"
	if got := out.String(); got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
	if errBuf.Len() != 0 {
		t.Errorf("err = %q, want nothing", errBuf.String())
	}
	assertBytePureASCIIStreams(t, "plain exclusion answers narration", out, errBuf)
}

func TestRecordingPresenter_ExclusionAnswersRecorded_RecordsItsPayload(t *testing.T) {
	t.Parallel()

	rec := &presentertest.RecordingPresenter{}
	answers := releaseTableAnswers
	answers.Key = "check"
	rec.ExclusionAnswersRecorded(answers)

	if len(rec.Events) != 1 {
		t.Fatalf("events = %d, want one", len(rec.Events))
	}
	if got := rec.Events[0]; got.Kind != presentertest.KindExclusionAnswersRecorded || !reflect.DeepEqual(got.ExclusionAnswers, answers) {
		t.Errorf("event = %v %+v, want %v %+v", got.Kind, got.ExclusionAnswers, presentertest.KindExclusionAnswersRecorded, answers)
	}
	if got := presentertest.KindExclusionAnswersRecorded.String(); got != "ExclusionAnswersRecorded" {
		t.Errorf("kind string = %q, want ExclusionAnswersRecorded", got)
	}
}

var ignoredReleaseTableAnswers = presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]", Ignored: true}

var (
	droppedReleaseTableEntries = presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
		Dropped: []string{".github/workflows/", ".goreleaser.yaml"}}
	answeredAndDroppedReleaseTableEntries = presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
		Answered: true, Dropped: []string{"old/"}}
)

// TestPlainPresenter_ExclusionAnswersRecorded_NamesTheEntriesTheEditDropped pins the
// plain line for an edit that dropped entries matching no file: on its own, where no
// pause was answered, and with the answers.
func TestPlainPresenter_ExclusionAnswersRecorded_NamesTheEntriesTheEditDropped(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		answers presenter.ExclusionAnswers
		want    string
	}{
		{
			name:    "dropped, nothing answered",
			answers: droppedReleaseTableEntries,
			want:    "notes: dropped .github/workflows/ and .goreleaser.yaml from .mint.toml's [release] table as they match no file, and committed\n",
		},
		{
			name:    "answered and dropped",
			answers: answeredAndDroppedReleaseTableEntries,
			want:    "notes: answers written to .mint.toml's [release] table, with old/ dropped from it as it matches no file, and committed\n",
		},
		{
			name: "three dropped, git ignoring the file",
			answers: presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]", Ignored: true,
				Dropped: []string{"a/", "b/", "c/"}},
			want: "notes: dropped a/, b/ and c/ from .mint.toml's [release] table as they match no file, and not committed, as git ignores .mint.toml\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, errBuf := drive(func(p *presenter.PlainPresenter) { p.ExclusionAnswersRecorded(tt.answers) })
			if got := out.String(); got != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", got, tt.want)
			}
			assertBytePureASCIIStreams(t, "plain dropped entries narration", out, errBuf)
		})
	}
}

func TestPlainPresenter_ExclusionAnswersRecorded_ForAnIgnoredFile_SaysTheyWereNotCommitted(t *testing.T) {
	t.Parallel()

	out, errBuf := drive(func(p *presenter.PlainPresenter) { p.ExclusionAnswersRecorded(ignoredReleaseTableAnswers) })

	want := "notes: answers written to .mint.toml's [release] table and not committed, as git ignores .mint.toml\n"
	if got := out.String(); got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
	assertBytePureASCIIStreams(t, "plain ignored exclusion answers narration", out, errBuf)
}

// TestRailPresenter_ExclusionAnswersRecorded_HangsWhereTheAnswersWent pins the row
// the Rail hangs under the check's node once the answers are written: committed, or
// left uncommitted where git ignores the file.
func TestRailPresenter_ExclusionAnswersRecorded_HangsWhereTheAnswersWent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers presenter.ExclusionAnswers
		want    []string
	}{
		{
			name:    "committed",
			answers: releaseTableAnswers,
			want:    []string{" │                written to .mint.toml's [release] table and committed"},
		},
		{
			name:    "ignored",
			answers: ignoredReleaseTableAnswers,
			want: []string{
				" │                written to .mint.toml's [release] table and not committed, as git ignores",
				" │                .mint.toml",
			},
		},
		{
			name:    "dropped, nothing answered",
			answers: droppedReleaseTableEntries,
			want: []string{
				" │                dropped .github/workflows/ and .goreleaser.yaml from .mint.toml's [release] table",
				" │                as they match no file, and committed",
			},
		},
		{
			name:    "answered and dropped",
			answers: answeredAndDroppedReleaseTableEntries,
			want: []string{
				" │                written to .mint.toml's [release] table, with old/ dropped from it as it matches",
				" │                no file, and committed",
			},
		},
		{
			name:    "not written yet, as the branch takes no pushes",
			answers: unwrittenAnswers,
			want:    []string{" │                ↓ not written to .mint.toml yet, as push_branch = false · asked at the end"},
		},
		{
			name: "not written yet, an entry matching no file",
			answers: presenter.ExclusionAnswers{Stage: "notes", File: "apps/v1/.mint.toml", Table: "[release]", Answered: true,
				Dropped: []string{"old/"}, Unwritten: true},
			want: []string{
				" │                ↓ not written to apps/v1/.mint.toml yet, as push_branch = false · old/ matches no",
				" │                  file · asked at the end",
			},
		},
		{
			name: "not dropped yet, nothing answered",
			answers: presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
				Dropped: []string{"old/", "x/"}, Unwritten: true},
			want: []string{
				" │                ↓ old/ and x/ match no file · not dropped from .mint.toml yet, as push_branch =",
				" │                  false · asked at the end",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := newRailTerm(t, 100, 24, answers())
			r.RunStarted(releaseStarted(false))
			r.ShowPlan(presenter.Plan{Stages: []presenter.PlanStage{
				{Key: "check", Name: "check", Detail: "files that don't belong in the notes", Inside: true},
				{Key: "notes", Name: "notes", Detail: "written by the AI"},
			}})
			r.StageStarted(notesStarted())
			r.NotesChecking(presenter.NotesCheck{Key: "check"})
			r.NotesChecked(presenter.NotesCheck{Key: "check", Detail: "1 flagged"})
			a := tt.answers
			a.Key = "check"
			r.SuspendSpinner()
			r.ExclusionAnswersRecorded(a)
			r.ResumeSpinner()
			r.StageStarted(notesRestarted())

			screen := r.screen(t)
			if got := hungUnder(screen, " ●  check ", " ⠋  notes "); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rows under the check =\n%q\nwant\n%q\nscreen:\n%s", got, tt.want, strings.Join(screen, "\n"))
			}
		})
	}
}

// hungUnder is the rows of screen between the row that starts with node and the
// next that starts with next.
func hungUnder(screen []string, node, next string) []string {
	var rows []string
	in := false
	for _, l := range screen {
		switch {
		case strings.HasPrefix(l, node):
			in = true
		case strings.HasPrefix(l, next):
			return rows
		case in:
			rows = append(rows, l)
		}
	}
	return rows
}

// unwrittenAnswers are answers not written yet, as the release branch takes no
// pushes.
var unwrittenAnswers = presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
	Answered: true, Unwritten: true}

// TestPlainPresenter_ExclusionAnswersRecorded_WhereNothingIsWrittenYet_SaysSoAndThatTheyAreAskedAtTheEnd
// pins plain's line at the check where the release branch takes no pushes: the answers
// not written yet, naming the setting, any entries matching no file, and that they are
// asked about at the end.
func TestPlainPresenter_ExclusionAnswersRecorded_WhereNothingIsWrittenYet_SaysSoAndThatTheyAreAskedAtTheEnd(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		answers presenter.ExclusionAnswers
		want    string
	}{
		{
			name:    "answered",
			answers: unwrittenAnswers,
			want:    "notes: answers not written to .mint.toml yet, as push_branch = false; asked at the end\n",
		},
		{
			name: "answered and dropped, in a releasable",
			answers: presenter.ExclusionAnswers{Stage: "notes", File: "apps/v1/.mint.toml", Table: "[release]", Answered: true,
				Dropped: []string{"old/"}, Unwritten: true},
			want: "notes: answers not written to apps/v1/.mint.toml yet, as push_branch = false; old/ matches no file; asked at the end\n",
		},
		{
			name: "dropped, nothing answered",
			answers: presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
				Dropped: []string{".github/workflows/", ".goreleaser.yaml"}, Unwritten: true},
			want: "notes: .github/workflows/ and .goreleaser.yaml match no file; not dropped from .mint.toml yet, as push_branch = false; asked at the end\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, errBuf := drive(func(p *presenter.PlainPresenter) {
				p.ExclusionAnswersRecorded(tt.answers)
				p.Close()
			})
			if got := out.String(); got != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", got, tt.want)
			}
			if errBuf.Len() != 0 {
				t.Errorf("err = %q, want nothing", errBuf.String())
			}
			assertBytePureASCIIStreams(t, "plain unwritten answers narration", out, errBuf)
		})
	}
}

// leftAnswers are answers a run left unwritten, asked about at its end, one key of
// several entries, then one of one.
var leftAnswers = presenter.UnwrittenAnswers{Stage: "notes", Node: "answers", File: ".mint.toml", Table: "[release]", Answered: true,
	Keys: []string{"diff_exclude = [\n  \"bun.lockb\",\n  \"CLAUDE.md\",\n]", `diff_keep = ["test/fixtures/"]`}}

// TestPlainPresenter_ExclusionAnswersUnwritten_LeavesTheNodeThenPrintsEachLineAtTheEnd
// pins plain's lines for answers left unwritten: where a question was asked, its node
// left to the person, then, at Close, an UNWRITTEN lead saying what the keys hold,
// and each line of each key behind its own prefix.
func TestPlainPresenter_ExclusionAnswersUnwritten_LeavesTheNodeThenPrintsEachLineAtTheEnd(t *testing.T) {
	t.Parallel()
	keys := "notes: UNWRITTEN - diff_exclude = [\n" +
		"notes: UNWRITTEN -   \"bun.lockb\",\n" +
		"notes: UNWRITTEN -   \"CLAUDE.md\",\n" +
		"notes: UNWRITTEN - ]\n" +
		"notes: UNWRITTEN - diff_keep = [\"test/fixtures/\"]\n"
	for _, tt := range []struct {
		name      string
		left      func(presenter.UnwrittenAnswers) presenter.UnwrittenAnswers
		atTheEnd  string
		afterDone string
	}{
		{
			name:      "answered no",
			left:      func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers { return u },
			atTheEnd:  "answers: left to you\n",
			afterDone: "notes: UNWRITTEN - With this run's answers, .mint.toml's [release] reads:\n" + keys,
		},
		{
			name: "asked nothing",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.Node = ""
				return u
			},
			afterDone: "notes: UNWRITTEN - With this run's answers, .mint.toml's [release] reads:\n" + keys,
		},
		{
			name: "the autostash holding the file, asked nothing",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.Node, u.Stashed = "", true
				return u
			},
			afterDone: "notes: UNWRITTEN - .mint.toml holds changes of yours, stashed for this run, so mint wrote nothing. With this run's answers, its [release] reads:\n" + keys,
		},
		{
			name: "the autostash holding the file, dropped, nothing answered",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.Node, u.Stashed, u.Answered, u.Dropped = "", true, false, []string{"old/"}
				return u
			},
			afterDone: "notes: UNWRITTEN - .mint.toml holds changes of yours, stashed for this run, so mint wrote nothing. With old/ dropped, its [release] reads:\n" + keys,
		},
		{
			name: "the file changed during the run",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.Changed = true
				return u
			},
			atTheEnd:  "answers: left to you\n",
			afterDone: "notes: UNWRITTEN - .mint.toml changed during the run, so mint wrote nothing. With this run's answers, its [release] reads:\n" + keys,
		},
		{
			name: "dropped, nothing answered, in a releasable",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.File, u.Answered, u.Dropped = "apps/v1/.mint.toml", false, []string{"old/", "x/"}
				return u
			},
			atTheEnd:  "answers: left to you\n",
			afterDone: "notes: UNWRITTEN - With old/ and x/ dropped, apps/v1/.mint.toml's [release] reads:\n" + keys,
		},
		{
			name: "the file no longer loads",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.Unloaded = true
				return u
			},
			atTheEnd:  "answers: left to you\n",
			afterDone: "notes: UNWRITTEN - .mint.toml no longer loads. As the run read it, with this run's answers, its [release] reads:\n" + keys,
		},
		{
			name: "dropped, the file changed during the run and no longer loading",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.Answered, u.Dropped, u.Changed, u.Unloaded = false, []string{"old/"}, true, true
				return u
			},
			atTheEnd:  "answers: left to you\n",
			afterDone: "notes: UNWRITTEN - .mint.toml changed during the run, so mint wrote nothing, and no longer loads. As the run read it, with old/ dropped, its [release] reads:\n" + keys,
		},
		{
			name: "answered and dropped, the file changed during the run",
			left: func(u presenter.UnwrittenAnswers) presenter.UnwrittenAnswers {
				u.Dropped, u.Changed = []string{"old/"}, true
				return u
			},
			atTheEnd:  "answers: left to you\n",
			afterDone: "notes: UNWRITTEN - .mint.toml changed during the run, so mint wrote nothing. With this run's answers, its [release] reads:\n" + keys,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, errBuf := drive(func(p *presenter.PlainPresenter) {
				p.ExclusionAnswersUnwritten(tt.left(leftAnswers))
				p.RunFinished(presenter.RunResult{Outcome: presenter.OutcomeReleased, Project: "pigeon", Version: "1.3.0"})
				p.Close()
				p.Close()
			})
			if want := tt.atTheEnd + "done: pigeon v1.3.0\n" + tt.afterDone; out.String() != want {
				t.Errorf("output =\n%s\nwant\n%s", out.String(), want)
			}
			if errBuf.Len() != 0 {
				t.Errorf("err = %q, want nothing", errBuf.String())
			}
			assertBytePureASCIIStreams(t, "plain unwritten answers keys", out, errBuf)
		})
	}
}

// TestPlainPresenter_WriteAnswersGate_AsksInPlainsGateForm pins the question about
// unwritten answers as plain asks it: the answers', or, where nothing was answered,
// the drops', naming the setting, then its key hint, Y the default.
func TestPlainPresenter_WriteAnswersGate_AsksInPlainsGateForm(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		left presenter.UnwrittenAnswers
		want string
	}{
		{
			name: "answered, an entry dropped too",
			left: presenter.UnwrittenAnswers{Node: "answers", File: ".mint.toml", Answered: true, Dropped: []string{"old/"}},
			want: "Write this run's answers to .mint.toml? Nothing is committed, as push_branch = false [Y/n]\n",
		},
		{
			name: "one entry dropped, nothing answered",
			left: presenter.UnwrittenAnswers{Node: "answers", File: "apps/v1/.mint.toml", Dropped: []string{"old/"}},
			want: "Drop old/ from apps/v1/.mint.toml, as it matches no file? Nothing is committed, as push_branch = false [Y/n]\n",
		},
		{
			name: "two entries dropped, nothing answered",
			left: presenter.UnwrittenAnswers{Node: "answers", File: ".mint.toml", Dropped: []string{"old/", "x/"}},
			want: "Drop old/ and x/ from .mint.toml, as they match no file? Nothing is committed, as push_branch = false [Y/n]\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := new(bytes.Buffer)
			p := presenter.NewPlainPresenterWithInput(out, io.Discard, strings.NewReader("\n"))
			choice, err := p.Prompt(presenter.WriteAnswersGate(tt.left))
			if err != nil || choice != presenter.ChoiceYes {
				t.Fatalf("Enter answered %q, %v, want y", choice, err)
			}
			if got := out.String(); got != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestRail_TheUnwrittenAnswersKeysStayUnderARunThatFailed pins that answers left
// unwritten draw the node of the question asked about them left alone, and their keys
// under the end station of a run that failed, as under one that landed: a lead saying
// what the keys hold, then each line of each key a command of its own.
func TestRail_TheUnwrittenAnswersKeysStayUnderARunThatFailed(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 100, 24, answers())
	commitRun(r)
	r.StageFailed(presenter.StageFailure{Name: "tag", Key: "push", Message: "push rejected"})
	left := leftAnswers
	left.File = "apps/v1/.mint.toml"
	r.ExclusionAnswersUnwritten(left)
	r.RunFinished(presenter.RunResult{Outcome: presenter.OutcomeUnwound, End: presenter.Station{Name: "main", Detail: "back where it started · nothing pushed"}, Elapsed: secs(4.9)})
	r.Close()

	screen := r.screen(t)
	if !slices.Contains(screen, " ○  answers       left to you") {
		t.Errorf("no answers node left alone in\n%s", strings.Join(screen, "\n"))
	}
	want := []string{
		" next",
		"   With this run's answers, apps/v1/.mint.toml's [release] reads:",
		"     diff_exclude = [",
		`       "bun.lockb",`,
		`       "CLAUDE.md",`,
		"     ]",
		`     diff_keep = ["test/fixtures/"]`,
	}
	if got := screen[len(screen)-len(want):]; !slices.Equal(got, want) {
		t.Errorf("next ends\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRail_TheWriteAnswersQuestionsAnswerDrawsNothingOfItsOwn pins the question about
// unwritten answers on the rail: its answer leaves no row of its own, and what came
// of it, the write's stage done, is the one answers node.
func TestRail_TheWriteAnswersQuestionsAnswerDrawsNothingOfItsOwn(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 100, 24, strings.NewReader("y\n"))
	commitRun(r)
	choice, err := r.Prompt(presenter.WriteAnswersGate(leftAnswers))
	if err != nil || choice != presenter.ChoiceYes {
		t.Fatalf("y answered %q, %v, want y", choice, err)
	}
	for _, row := range r.screen(t) {
		if strings.Contains(row, "answers") {
			t.Fatalf("the answer drew %q, want nothing of its own", row)
		}
	}
	r.StageSucceeded(presenter.StageSuccess{Name: "answers", Key: "answers", Detail: "written to .mint.toml, uncommitted"})

	var rows []string
	for _, row := range r.screen(t) {
		if strings.Contains(row, "answers") {
			rows = append(rows, row)
		}
	}
	if want := []string{" ●  answers       written to .mint.toml, uncommitted"}; !slices.Equal(rows, want) {
		t.Errorf("answers rows = %q, want %q", rows, want)
	}
}

// TestRail_TheWriteAnswersQuestionAfterARunStoppedShort_TakesWhatItNeverReachedOff pins
// the question asked once a run has stopped short: the stages it never reached are off
// the rail before it is drawn, as the close would take them, the end station alone
// staying below it.
func TestRail_TheWriteAnswersQuestionAfterARunStoppedShort_TakesWhatItNeverReachedOff(t *testing.T) {
	t.Parallel()
	var screen []string
	var r *railTerm
	r = newRailTerm(t, 100, 24, &readNotice{r: strings.NewReader("n\n"), read: func() { screen = r.screen(t) }})
	r.RunStarted(releaseStarted(false))
	r.ShowPlan(presenter.Plan{PointOfNoReturn: "push", Stages: []presenter.PlanStage{
		{Key: "notes", Name: "notes", Detail: "written by the AI"},
		{Key: "push", Name: "push", Detail: "v1.4.0 → origin"},
		{Key: "publish", Name: "publish", Detail: "GitHub release"},
	}})
	r.StageSucceeded(presenter.StageSuccess{Name: "notes", Key: "notes", Detail: "generated"})
	r.StageFailed(presenter.StageFailure{Name: "push", Key: "push", Message: "push rejected"})
	r.Unwound(presenter.Unwind{Undone: "deleted tag v1.4.0", Key: "unwind"})
	if _, err := r.Prompt(presenter.WriteAnswersGate(leftAnswers)); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var below []string
	for i, row := range screen {
		if strings.HasPrefix(row, " ?  Write this run's answers") {
			below = screen[i+1:]
		}
	}
	for _, row := range below {
		if strings.Contains(row, "publish") {
			t.Errorf("under the question %q, want nothing the run never reached:\n%s", row, strings.Join(screen, "\n"))
		}
	}
	if !slices.ContainsFunc(below, func(row string) bool { return strings.HasPrefix(row, " ◇  v1.4.0") }) {
		t.Errorf("no end station under the question:\n%s", strings.Join(screen, "\n"))
	}
}

// readNotice is r, calling read as it is first read: once the question reading it is
// drawn.
type readNotice struct {
	r    io.Reader
	once sync.Once
	read func()
}

func (n *readNotice) Read(p []byte) (int, error) {
	n.once.Do(n.read)
	return n.r.Read(p)
}

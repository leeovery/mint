package presenter_test

import (
	"reflect"
	"slices"
	"strings"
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
			name:    "nothing written, as the branch takes no pushes",
			answers: unwrittenAnswers,
			want: []string{
				" │                apply to this release only: with push_branch = false the release branch takes no",
				" │                pushes, so the line to land by pull request follows",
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

// unwrittenAnswers are answers mint wrote nothing of, as the release branch takes no
// pushes, with the one line to land.
var unwrittenAnswers = presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
	Answered: true, Land: []string{`diff_exclude = ["docs/design/"]`}}

// TestPlainPresenter_ExclusionAnswersRecorded_WhereNothingWasWritten_PrintsTheLinesToLand
// pins the plain lines where the release branch takes no pushes: the answers apply to
// this release only, the entries matching no file are named, and each line to land is
// a LAND line naming where it goes.
func TestPlainPresenter_ExclusionAnswersRecorded_WhereNothingWasWritten_PrintsTheLinesToLand(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		answers presenter.ExclusionAnswers
		want    string
	}{
		{
			name:    "answered",
			answers: unwrittenAnswers,
			want: "notes: answers apply to this release only: with push_branch = false the release branch takes no pushes, so the line to land by pull request follows\n" +
				"notes: LAND - diff_exclude = [\"docs/design/\"] under [release] in .mint.toml\n",
		},
		{
			name: "answered and dropped, in a releasable",
			answers: presenter.ExclusionAnswers{Stage: "notes", File: "apps/v1/.mint.toml", Table: "[release]", Answered: true,
				Dropped: []string{"old/"}, Land: []string{`diff_exclude = ["specs/", "docs/design/"]`, `diff_keep = ["test/fixtures/"]`}},
			want: "notes: answers apply to this release only, and old/ in apps/v1/.mint.toml's [release] table matches no file; with push_branch = false the release branch takes no pushes, so the lines to land by pull request follow\n" +
				"notes: LAND - diff_exclude = [\"specs/\", \"docs/design/\"] under [release] in apps/v1/.mint.toml\n" +
				"notes: LAND - diff_keep = [\"test/fixtures/\"] under [release] in apps/v1/.mint.toml\n",
		},
		{
			name: "dropped, nothing answered",
			answers: presenter.ExclusionAnswers{Stage: "notes", File: ".mint.toml", Table: "[release]",
				Dropped: []string{".github/workflows/", ".goreleaser.yaml"}, Land: []string{`diff_exclude = ["specs/"]`, `diff_keep = []`}},
			want: "notes: .github/workflows/ and .goreleaser.yaml in .mint.toml's [release] table match no file; with push_branch = false the release branch takes no pushes, so the lines to land by pull request follow\n" +
				"notes: LAND - diff_exclude = [\"specs/\"] under [release] in .mint.toml\n" +
				"notes: LAND - diff_keep = [] under [release] in .mint.toml\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, errBuf := drive(func(p *presenter.PlainPresenter) { p.ExclusionAnswersRecorded(tt.answers) })
			if got := out.String(); got != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", got, tt.want)
			}
			if errBuf.Len() != 0 {
				t.Errorf("err = %q, want nothing", errBuf.String())
			}
		})
	}
}

// TestRail_TheLinesToLandStayUnderARunThatFailed pins that answers mint wrote nothing
// of leave their lines to land under the end station of a run that failed after them,
// as they do under one that landed.
func TestRail_TheLinesToLandStayUnderARunThatFailed(t *testing.T) {
	t.Parallel()
	r := newRailTerm(t, 100, 24, answers())
	commitRun(r)
	r.ExclusionAnswersRecorded(presenter.ExclusionAnswers{Key: "check", File: "apps/v1/.mint.toml", Table: "[release]", Answered: true,
		Land: []string{`diff_exclude = ["docs/design/"]`, `diff_keep = ["test/fixtures/"]`}})
	r.StageFailed(presenter.StageFailure{Name: "tag", Key: "push", Message: "push rejected"})
	r.RunFinished(presenter.RunResult{Outcome: presenter.OutcomeUnwound, End: presenter.Station{Name: "main", Detail: "back where it started · nothing pushed"}, Elapsed: secs(4.9)})
	r.Close()

	screen := r.screen(t)
	want := []string{
		" next",
		"   Land by pull request, under [release] in apps/v1/.mint.toml:",
		`     diff_exclude = ["docs/design/"]`,
		"   Land by pull request, under [release] in apps/v1/.mint.toml:",
		`     diff_keep = ["test/fixtures/"]`,
	}
	if got := screen[len(screen)-len(want):]; !slices.Equal(got, want) {
		t.Errorf("next ends\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

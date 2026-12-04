package presenter_test

import (
	"strings"
	"testing"

	"mint/internal/presenter"
)

// While a release runs, its end station waits at the tag it sets out for: a releasable's
// under its folder, a custom prefix's under that prefix, and v{Version} where the run
// gives no tag.
func TestRail_TheEndStationWaitsAtTheRunsTag(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, tag, want string
	}{
		{name: "a releasable's tag", tag: "apps/v1/v1.4.0", want: " ◇  apps/v1/v1.4.0"},
		{name: "a custom prefix", tag: "release-1.4.0", want: " ◇  release-1.4.0"},
		{name: "a v prefix", tag: "v1.4.0", want: " ◇  v1.4.0"},
		{name: "no tag", tag: "", want: " ◇  v1.4.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRailTerm(t, 80, 24, answers())
			r.RunStarted(presenter.RunInfo{
				Version: "1.4.0",
				Tag:     tc.tag,
				Header:  presenter.Header{Command: "release", Where: pigeonWhere},
				Start:   presenter.Station{Name: "v1.3.2", Detail: "main @ 7c1e0b4"},
			})
			r.ShowPlan(presenter.Plan{Quiet: true, Stages: []presenter.PlanStage{{Key: "notes", Name: "notes"}}})

			screen := r.screen(t)
			if end, want := screen[len(screen)-1], row(tc.want, "0s"); end != want {
				t.Errorf("the end station reads %q, want %q\n%s", end, want, strings.Join(screen, "\n"))
			}
		})
	}
}

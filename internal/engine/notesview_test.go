package engine_test

import (
	"strings"

	"mint/internal/presenter"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
)

// leftOutArgs is the argv of the read of the paths a release's exclusions left out of
// the diff over diffRange, folder being the releasable's pathspec: `.` at the root.
func leftOutArgs(diffRange, folder string) []string {
	return []string{"diff", "--name-only", "--no-renames", "--no-color", "-z", diffRange, "--", folder}
}

// seedLeftOut answers the left-out read over diffRange of folder with paths, each
// NUL-terminated as git writes them, without taking a git sequence entry.
func seedLeftOut(f *runner.FakeRunner, diffRange, folder string, paths ...string) {
	var out strings.Builder
	for _, path := range paths {
		out.WriteString(path + "\x00")
	}
	f.SeedCall("git", leftOutArgs(diffRange, folder), ScriptedOut(out.String()))
}

// shownNotes is every notes body rec was shown, in order.
func shownNotes(rec *presentertest.RecordingPresenter) []presenter.Notes {
	var shown []presenter.Notes
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindShowNotes {
			shown = append(shown, ev.ShowNotes)
		}
	}
	return shown
}

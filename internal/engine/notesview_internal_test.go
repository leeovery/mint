package engine

import (
	"reflect"
	"testing"

	"mint/internal/gitrepo"
	"mint/internal/presenter"
	"mint/internal/version"
)

// The breaking line names the version as the version node shows it: under the tag prefix,
// a releasable's included.
func TestBreakingShortOf_NamesTheVersionUnderTheTagPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		got  *presenter.Breaking
		want *presenter.Breaking
	}{
		{
			name: "a minor from 1.0.0 in a releasable",
			got:  breakingShortOf(version.SemVer{Major: 1, Minor: 1, Patch: 2}, version.SemVer{Major: 1, Minor: 2}, "apps/v1/v"),
			want: &presenter.Breaking{Version: "apps/v1/v2.0.0", Major: true},
		},
		{
			name: "a patch below 1.0.0",
			got:  breakingShortOf(version.SemVer{Minor: 6}, version.SemVer{Minor: 6, Patch: 1}, "v"),
			want: &presenter.Breaking{Version: "v0.7.0"},
		},
		{
			name: "a major",
			got:  breakingShortOf(version.SemVer{Major: 1, Minor: 9}, version.SemVer{Major: 2}, "v"),
		},
		{
			name: "a regenerated minor, from its tags",
			got:  tagsShortOf("apps/v1/v1.1.2", "apps/v1/v1.2.0", "apps/v1/v"),
			want: &presenter.Breaking{Version: "apps/v1/v2.0.0", Major: true},
		},
		{
			name: "a regenerated oldest release, no tag before it",
			got:  tagsShortOf("", "v1.0.0", "v"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("breaking line = %+v, want %+v", tt.got, tt.want)
			}
		})
	}
}

// The move after an abort is the run's own command, its version flags replaced by the
// one that cuts what the breaking change calls for, every other flag kept, where its
// notes came from included, but --from-preview, whose preview was of the version
// replaced.
func TestBreakingMove_IsTheRunsCommandWithItsVersionFlagReplaced(t *testing.T) {
	t.Parallel()

	releasable := gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}
	tests := []struct {
		name    string
		opts    ReleaseOptions
		command string
	}{
		{
			name:    "a set version, with the flags that shape it",
			opts:    ReleaseOptions{SetVersion: "1.3.0", AnyBranch: true, AutoStash: true, Releasable: "apps/v1"},
			command: "mint release -M --any-branch --autostash --releasable apps/v1",
		},
		{
			name:    "notes from a file, quoted as given",
			opts:    ReleaseOptions{Bump: version.BumpMinor, NotesFile: "my notes.md", NotesFileSet: true, Releasable: "apps/v1"},
			command: "mint release -M --releasable apps/v1 --notes-file 'my notes.md'",
		},
		{
			name:    "the commit-subject list",
			opts:    ReleaseOptions{Bump: version.BumpMinor, NoAI: true},
			command: "mint release -M --no-ai",
		},
		{
			name:    "a preview's notes",
			opts:    ReleaseOptions{Bump: version.BumpMinor, FromPreview: true},
			command: "mint release -M",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := breakingMove(presenter.Breaking{Version: "apps/v1/v2.0.0", Major: true}, tt.opts, releasable)
			want := presenter.NextMoves{Stage: stageReview, Moves: []presenter.NextMove{{Lead: "Release it as a major:", Command: tt.command, Sentence: "release it as a major with " + tt.command}}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("move = %+v, want %+v", got, want)
			}
		})
	}
}

// The floor's moves bring notes of their own, so their command still leaves the run's
// out.
func TestReleaseRerun_KeepsNoNotesFlag(t *testing.T) {
	t.Parallel()

	opts := ReleaseOptions{Bump: version.BumpMinor, NotesFile: "notes.md", NotesFileSet: true}
	if got := releaseRerun(opts, gitrepo.Releasable{Root: "/repo"}).command; got != "mint release -m" {
		t.Errorf("rerun = %q, want the run's command without its notes", got)
	}
}

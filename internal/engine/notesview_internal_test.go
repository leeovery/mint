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
// one that cuts what the breaking change calls for, every other flag kept.
func TestBreakingMove_IsTheRunsCommandWithItsVersionFlagReplaced(t *testing.T) {
	t.Parallel()

	opts := ReleaseOptions{SetVersion: "1.3.0", AnyBranch: true, AutoStash: true, Releasable: "apps/v1"}
	releasable := gitrepo.Releasable{Root: "/repo", Dir: "apps/v1"}

	got := breakingMove(presenter.Breaking{Version: "apps/v1/v2.0.0", Major: true}, opts, releasable)

	const command = "mint release -M --any-branch --autostash --releasable apps/v1"
	want := presenter.NextMoves{Stage: stageReview, Moves: []presenter.NextMove{{Lead: "Release it as a major:", Command: command, Sentence: "release it as a major with " + command}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("move = %+v, want %+v", got, want)
	}
}

package git_test

import (
	"slices"
	"testing"

	"mint/internal/git"
)

func TestScope_Pathspec(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		scope git.Scope
		want  []string
	}{
		{name: "the whole repo adds no arguments", scope: git.Scope{}, want: nil},
		{name: "the whole repo less the notes file is the exclusion alone", scope: git.Scope{KeepOut: "notes.md"}, want: []string{"--", ":(top,literal,exclude)notes.md"}},
		{name: "a releasable is its folder", scope: git.Scope{Dir: "apps/v1"}, want: []string{"--", ":(top,literal)apps/v1"}},
		{name: "a releasable less the notes file", scope: git.Scope{Dir: "apps/v1", KeepOut: "apps/v1/notes.md"}, want: []string{"--", ":(top,literal)apps/v1", ":(top,literal,exclude)apps/v1/notes.md"}},
		{name: "a folder with glob characters is matched literally", scope: git.Scope{Dir: "apps/v[1]*"}, want: []string{"--", ":(top,literal)apps/v[1]*"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.scope.Pathspec(); !slices.Equal(got, tt.want) {
				t.Errorf("Pathspec() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestScope_Outside(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		scope git.Scope
		want  []string
	}{
		{name: "the whole repo has no outside", scope: git.Scope{KeepOut: "notes.md"}, want: nil},
		{name: "everything but the folder", scope: git.Scope{Dir: "apps/v1"}, want: []string{"--", ":(top,literal,exclude)apps/v1"}},
		{name: "everything but the folder and the notes file", scope: git.Scope{Dir: "apps/v1", KeepOut: "notes.md"}, want: []string{"--", ":(top,literal,exclude)apps/v1", ":(top,literal,exclude)notes.md"}},
		{name: "a folder with glob characters is left out literally", scope: git.Scope{Dir: "apps/v[1]*"}, want: []string{"--", ":(top,literal,exclude)apps/v[1]*"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.scope.Outside(); !slices.Equal(got, tt.want) {
				t.Errorf("Outside() = %q, want %q", got, tt.want)
			}
		})
	}
}

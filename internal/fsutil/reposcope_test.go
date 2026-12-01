package fsutil_test

import (
	"path/filepath"
	"testing"

	"mint/internal/fsutil"
)

func TestRepoScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		root string
		want string
	}{
		{name: "separators become dashes", root: "/Users/lee/Code/mint", want: "-Users-lee-Code-mint"},
		{name: "the path is cleaned first", root: "/Users/lee/Code/mint/", want: "-Users-lee-Code-mint"},
		{name: "dot segments resolve", root: "/Users/lee/Code/press/../mint", want: "-Users-lee-Code-mint"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fsutil.RepoScope(filepath.FromSlash(tt.root)); got != tt.want {
				t.Errorf("RepoScope(%q) = %q, want %q", tt.root, got, tt.want)
			}
		})
	}
}

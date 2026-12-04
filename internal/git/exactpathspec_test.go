package git_test

import (
	"testing"

	"mint/internal/git"
)

func TestExactPathspec_IsLiteralOnlyWhereGitWouldReadThePathOtherwise(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "a root-level file stays plain", path: ".mint.toml", want: ".mint.toml"},
		{name: "a nested path stays plain", path: "apps/v1/.mint.toml", want: "apps/v1/.mint.toml"},
		{name: "a bracket is literal", path: "apps/v[1]/.mint.toml", want: ":(top,literal)apps/v[1]/.mint.toml"},
		{name: "a star is literal", path: "a*/.mint.toml", want: ":(top,literal)a*/.mint.toml"},
		{name: "a question mark is literal", path: "a?/.mint.toml", want: ":(top,literal)a?/.mint.toml"},
		{name: "a backslash is literal", path: `a\b/.mint.toml`, want: `:(top,literal)a\b/.mint.toml`},
		{name: "a leading colon is literal, not magic", path: ":a/.mint.toml", want: ":(top,literal):a/.mint.toml"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := git.ExactPathspec(tt.path); got != tt.want {
				t.Errorf("ExactPathspec(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

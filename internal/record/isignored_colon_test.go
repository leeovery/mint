package record_test

import (
	"slices"
	"testing"

	"mint/internal/record"
	"mint/internal/runner"
)

func TestIsIgnored_GivesAPathOpeningWithAColonAfterTop(t *testing.T) {
	t.Parallel()

	// check-ignore takes no literal magic, so a leading ":" that would open magic is
	// put after :(top); any other path goes as written.
	for _, tc := range []struct {
		path string
		arg  string
	}{
		{path: "apps/v1/.mint.toml", arg: "apps/v1/.mint.toml"},
		{path: "apps/v[1]/.mint.toml", arg: "apps/v[1]/.mint.toml"},
		{path: ":a/.mint.toml", arg: ":(top):a/.mint.toml"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			r.SeedSequence("git", runner.ScriptedCall{})

			if _, err := record.IsIgnored(t.Context(), mutator(r), "/repo/root", tc.path); err != nil {
				t.Fatalf("IsIgnored returned unexpected error: %v", err)
			}
			invs := r.Invocations()
			if want := []string{"-C", "/repo/root", "check-ignore", "-q", "--", tc.arg}; len(invs) != 1 || !slices.Equal(invs[0].Args, want) {
				t.Errorf("calls = %+v, want git %q alone", invs, want)
			}
		})
	}
}

package version_test

import (
	"testing"

	"mint/internal/runner"
	"mint/internal/version"
)

// seedTags returns a FakeRunner whose `git` invocation yields the given lines as
// the tag list (one tag per line), mirroring `git tag --list` output.
func seedTags(t *testing.T, tags ...string) *runner.FakeRunner {
	t.Helper()

	r := runner.NewFakeRunner()

	stdout := ""
	for _, tag := range tags {
		stdout += tag + "\n"
	}
	r.Seed("git", runner.Result{Stdout: stdout}, nil)

	return r
}

func TestCurrentVersion_NoTags_ReturnsZero(t *testing.T) {
	t.Parallel()

	r := seedTags(t)

	got, err := version.CurrentVersion(t.Context(), r, "v")
	if err != nil {
		t.Fatalf("CurrentVersion returned unexpected error: %v", err)
	}

	want := version.SemVer{Major: 0, Minor: 0, Patch: 0}
	if got != want {
		t.Errorf("CurrentVersion = %+v, want %+v", got, want)
	}
}

func TestCurrentVersion_NoMatchingPrefix_ReturnsZero(t *testing.T) {
	t.Parallel()

	// Tags exist but none carry the configured prefix.
	r := seedTags(t, "1.2.3", "release-2.0.0", "pkg/v1.0.0")

	got, err := version.CurrentVersion(t.Context(), r, "v")
	if err != nil {
		t.Fatalf("CurrentVersion returned unexpected error: %v", err)
	}

	want := version.SemVer{Major: 0, Minor: 0, Patch: 0}
	if got != want {
		t.Errorf("CurrentVersion = %+v, want %+v", got, want)
	}
}

func TestCurrentVersion_IgnoresNonConformingTags(t *testing.T) {
	t.Parallel()

	// Every non-conforming shape must be ignored entirely; only the strict
	// 3-part SemVer tag (v1.2.0) should be recognised.
	r := seedTags(t,
		"v1.2",          // too few segments
		"v1.2.0-rc.1",   // pre-release
		"v1.2.0.4",      // 4 segments
		"v1.2.0+build5", // build metadata
		"release-1.2",   // wrong prefix / not semver
		"v1.2.0",        // the only valid tag
	)

	got, err := version.CurrentVersion(t.Context(), r, "v")
	if err != nil {
		t.Fatalf("CurrentVersion returned unexpected error: %v", err)
	}

	want := version.SemVer{Major: 1, Minor: 2, Patch: 0}
	if got != want {
		t.Errorf("CurrentVersion = %+v, want %+v", got, want)
	}
}

func TestCurrentVersion_GlobalNumericMax_NotLexical(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		tags []string
		want version.SemVer
	}{
		{
			name: "double-digit major beats single-digit lexically-higher",
			tags: []string{"v9.0.0", "v10.0.0"},
			want: version.SemVer{Major: 10, Minor: 0, Patch: 0},
		},
		{
			name: "double-digit minor beats single-digit lexically-higher",
			tags: []string{"v1.9.0", "v1.10.0"},
			want: version.SemVer{Major: 1, Minor: 10, Patch: 0},
		},
		{
			name: "double-digit patch beats single-digit lexically-higher",
			tags: []string{"v1.0.9", "v1.0.10"},
			want: version.SemVer{Major: 1, Minor: 0, Patch: 10},
		},
		{
			name: "global max across unordered mixed tags",
			tags: []string{"v1.5.0", "v2.0.1", "v2.0.0", "v0.9.9"},
			want: version.SemVer{Major: 2, Minor: 0, Patch: 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := seedTags(t, tt.tags...)

			got, err := version.CurrentVersion(t.Context(), r, "v")
			if err != nil {
				t.Fatalf("CurrentVersion returned unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("CurrentVersion = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCurrentVersion_IgnoresOtherPrefixes_MatchesConfigured(t *testing.T) {
	t.Parallel()

	// Only the configured "pkg-name/v" prefix counts; v-prefixed and bare tags
	// (even though they are numerically higher) must be ignored.
	r := seedTags(t,
		"v9.9.9",
		"3.3.3",
		"pkg-name/v1.2.3",
		"pkg-name/v1.0.0",
	)

	got, err := version.CurrentVersion(t.Context(), r, "pkg-name/v")
	if err != nil {
		t.Fatalf("CurrentVersion returned unexpected error: %v", err)
	}

	want := version.SemVer{Major: 1, Minor: 2, Patch: 3}
	if got != want {
		t.Errorf("CurrentVersion = %+v, want %+v", got, want)
	}
}

func TestCurrentVersion_EmptyPrefix_MatchesBareSemVer(t *testing.T) {
	t.Parallel()

	// With an empty prefix, bare X.Y.Z tags match and v-prefixed ones do not.
	r := seedTags(t, "v5.0.0", "1.2.3", "0.9.0")

	got, err := version.CurrentVersion(t.Context(), r, "")
	if err != nil {
		t.Fatalf("CurrentVersion returned unexpected error: %v", err)
	}

	want := version.SemVer{Major: 1, Minor: 2, Patch: 3}
	if got != want {
		t.Errorf("CurrentVersion = %+v, want %+v", got, want)
	}
}

func TestCurrentVersion_ListsTagsViaRunner(t *testing.T) {
	t.Parallel()

	r := seedTags(t, "v1.0.0")

	if _, err := version.CurrentVersion(t.Context(), r, "v"); err != nil {
		t.Fatalf("CurrentVersion returned unexpected error: %v", err)
	}

	invs := r.Invocations()
	if len(invs) != 1 {
		t.Fatalf("recorded %d invocations, want exactly 1", len(invs))
	}
	if invs[0].Name != "git" {
		t.Errorf("invoked %q, want it to run via git", invs[0].Name)
	}
}

func TestNext_Bumps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current version.SemVer
		bump    version.Bump
		want    version.SemVer
	}{
		{
			name:    "patch from zero",
			current: version.SemVer{Major: 0, Minor: 0, Patch: 0},
			bump:    version.BumpPatch,
			want:    version.SemVer{Major: 0, Minor: 0, Patch: 1},
		},
		{
			name:    "minor from zero",
			current: version.SemVer{Major: 0, Minor: 0, Patch: 0},
			bump:    version.BumpMinor,
			want:    version.SemVer{Major: 0, Minor: 1, Patch: 0},
		},
		{
			name:    "major from zero",
			current: version.SemVer{Major: 0, Minor: 0, Patch: 0},
			bump:    version.BumpMajor,
			want:    version.SemVer{Major: 1, Minor: 0, Patch: 0},
		},
		{
			name:    "patch increments only patch",
			current: version.SemVer{Major: 1, Minor: 2, Patch: 3},
			bump:    version.BumpPatch,
			want:    version.SemVer{Major: 1, Minor: 2, Patch: 4},
		},
		{
			name:    "minor increments minor and zeroes patch",
			current: version.SemVer{Major: 1, Minor: 2, Patch: 3},
			bump:    version.BumpMinor,
			want:    version.SemVer{Major: 1, Minor: 3, Patch: 0},
		},
		{
			name:    "major increments major and zeroes minor and patch",
			current: version.SemVer{Major: 1, Minor: 2, Patch: 3},
			bump:    version.BumpMajor,
			want:    version.SemVer{Major: 2, Minor: 0, Patch: 0},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := version.Next(tt.current, tt.bump)
			if got != tt.want {
				t.Errorf("Next(%+v, %v) = %+v, want %+v", tt.current, tt.bump, got, tt.want)
			}
		})
	}
}

func TestNext_DefaultBumpIsPatch(t *testing.T) {
	t.Parallel()

	// The zero value of Bump must behave as patch — no flag given defaults to patch.
	var defaultBump version.Bump

	got := version.Next(version.SemVer{Major: 0, Minor: 0, Patch: 0}, defaultBump)

	want := version.SemVer{Major: 0, Minor: 0, Patch: 1}
	if got != want {
		t.Errorf("Next with zero-value Bump = %+v, want %+v (patch)", got, want)
	}
}

func TestParseSemVer_Valid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		value  string
		prefix string
		want   version.SemVer
	}{
		{
			name:   "bare three-part with empty prefix",
			value:  "1.2.3",
			prefix: "",
			want:   version.SemVer{Major: 1, Minor: 2, Patch: 3},
		},
		{
			name:   "zeroes are valid",
			value:  "0.0.1",
			prefix: "",
			want:   version.SemVer{Major: 0, Minor: 0, Patch: 1},
		},
		{
			name:   "double-digit segments",
			value:  "10.12.3",
			prefix: "",
			want:   version.SemVer{Major: 10, Minor: 12, Patch: 3},
		},
		{
			name:   "leading configured prefix is stripped",
			value:  "v2.0.0",
			prefix: "v",
			want:   version.SemVer{Major: 2, Minor: 0, Patch: 0},
		},
		{
			name:   "bare value still parses when a prefix is configured",
			value:  "2.0.0",
			prefix: "v",
			want:   version.SemVer{Major: 2, Minor: 0, Patch: 0},
		},
		{
			name:   "component prefix is stripped",
			value:  "pkg-name/v1.2.3",
			prefix: "pkg-name/v",
			want:   version.SemVer{Major: 1, Minor: 2, Patch: 3},
		},
		{
			name:   "a releasable's whole prefix is stripped",
			value:  "apps/v1/v0.4.0",
			prefix: "apps/v1/v",
			want:   version.SemVer{Major: 0, Minor: 4, Patch: 0},
		},
		{
			name:   "a releasable's bare version",
			value:  "0.4.0",
			prefix: "apps/v1/v",
			want:   version.SemVer{Major: 0, Minor: 4, Patch: 0},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := version.ParseSemVer(tt.value, tt.prefix)
			if err != nil {
				t.Fatalf("ParseSemVer(%q, %q) returned error: %v", tt.value, tt.prefix, err)
			}
			if got != tt.want {
				t.Errorf("ParseSemVer(%q, %q) = %+v, want %+v", tt.value, tt.prefix, got, tt.want)
			}
		})
	}
}

func TestParseSemVer_Rejects(t *testing.T) {
	t.Parallel()

	// Every non-strict-3-part shape must be rejected: the parser reuses the same
	// strict SemVer 2.0.0 grammar the tag scanner uses, so pre-release, build
	// metadata, wrong segment counts, and non-numeric segments all fail loudly.
	invalid := []string{
		"2.0",        // too few segments
		"2.0.0.1",    // too many segments
		"2.0.0-rc.1", // pre-release
		"2.0.0+b5",   // build metadata
		"abc",        // non-numeric / not a version
		"",           // empty
		"v2.0.0.1",   // prefixed but four segments
		"1.2.x",      // non-numeric patch
	}
	for _, value := range invalid {
		if _, err := version.ParseSemVer(value, "v"); err == nil {
			t.Errorf("ParseSemVer(%q, %q) returned nil error, want a rejection", value, "v")
		}
	}
}

// A version the person gives takes a lone leading v only in a releasable below the
// root whose prefix ends in v, once and never twice; at the root every prefix reads it
// as ParseSemVer does, so a v the prefix doesn't open with is refused.
func TestParseGiven(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		value, prefix string
		releasable    bool
		want          string
	}{
		{value: "v0.4.0", prefix: "apps/v1/v", releasable: true, want: "0.4.0"},
		{value: "apps/v1/v0.4.0", prefix: "apps/v1/v", releasable: true, want: "0.4.0"},
		{value: "0.4.0", prefix: "apps/v1/v", releasable: true, want: "0.4.0"},
		{value: "vv0.4.0", prefix: "apps/v1/v", releasable: true},
		{value: "apps/v1/vv0.4.0", prefix: "apps/v1/v", releasable: true},
		{value: "v1.2.3", prefix: "release-", releasable: true},
		{value: "v1.2.3", prefix: "v", want: "1.2.3"},
		{value: "v1.2.3", prefix: "release-v"},
		{value: "v1.2.3", prefix: "pkg-name/v"},
		{value: "v1.2.3", prefix: "dev"},
		{value: "v1.2.3", prefix: ""},
	} {
		got, err := version.ParseGiven(tc.value, tc.prefix, tc.releasable)
		switch {
		case tc.want == "" && err == nil:
			t.Errorf("ParseGiven(%q, %q, %v) = %v, want a rejection", tc.value, tc.prefix, tc.releasable, got)
		case tc.want != "" && (err != nil || got.String("") != tc.want):
			t.Errorf("ParseGiven(%q, %q, %v) = %v, %v, want %s", tc.value, tc.prefix, tc.releasable, got, err, tc.want)
		}
	}
}

func TestSemVer_GreaterThan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    version.SemVer
		b    version.SemVer
		want bool
	}{
		{name: "greater major", a: version.SemVer{Major: 2}, b: version.SemVer{Major: 1, Minor: 9, Patch: 9}, want: true},
		{name: "greater minor", a: version.SemVer{Major: 1, Minor: 3}, b: version.SemVer{Major: 1, Minor: 2, Patch: 9}, want: true},
		{name: "greater patch", a: version.SemVer{Major: 1, Minor: 2, Patch: 4}, b: version.SemVer{Major: 1, Minor: 2, Patch: 3}, want: true},
		{name: "equal is not greater", a: version.SemVer{Major: 1, Minor: 2, Patch: 3}, b: version.SemVer{Major: 1, Minor: 2, Patch: 3}, want: false},
		{name: "less is not greater", a: version.SemVer{Major: 1, Minor: 2, Patch: 2}, b: version.SemVer{Major: 1, Minor: 2, Patch: 3}, want: false},
		{name: "numeric not lexical", a: version.SemVer{Major: 10}, b: version.SemVer{Major: 9, Minor: 9, Patch: 9}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.a.GreaterThan(tt.b); got != tt.want {
				t.Errorf("%+v.GreaterThan(%+v) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestSemVer_String_FormatsWithPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		version version.SemVer
		prefix  string
		want    string
	}{
		{
			name:    "default v prefix",
			version: version.SemVer{Major: 0, Minor: 0, Patch: 1},
			prefix:  "v",
			want:    "v0.0.1",
		},
		{
			name:    "empty prefix yields bare semver",
			version: version.SemVer{Major: 0, Minor: 0, Patch: 1},
			prefix:  "",
			want:    "0.0.1",
		},
		{
			name:    "double-digit segments and component prefix",
			version: version.SemVer{Major: 10, Minor: 12, Patch: 3},
			prefix:  "pkg-name/v",
			want:    "pkg-name/v10.12.3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.version.String(tt.prefix)
			if got != tt.want {
				t.Errorf("SemVer%+v.String(%q) = %q, want %q", tt.version, tt.prefix, got, tt.want)
			}
		})
	}
}

func TestBreakingCallsFor_ReadsTheStepByComparingTheVersions(t *testing.T) {
	t.Parallel()

	v := func(major, minor, patch int) version.SemVer {
		return version.SemVer{Major: major, Minor: minor, Patch: patch}
	}
	tests := []struct {
		name       string
		prev, next version.SemVer
		calls      version.SemVer
		short      bool
	}{
		{name: "a minor from 1.0.0 calls for the next major", prev: v(1, 1, 2), next: v(1, 2, 0), calls: v(2, 0, 0), short: true},
		{name: "a patch from 1.0.0 calls for the next major", prev: v(1, 2, 3), next: v(1, 2, 4), calls: v(2, 0, 0), short: true},
		{name: "a major falls short of nothing", prev: v(1, 9, 0), next: v(2, 0, 0)},
		{name: "a minor below 1.0.0 falls short of nothing", prev: v(0, 6, 0), next: v(0, 7, 0)},
		{name: "a patch below 1.0.0 calls for the next minor", prev: v(0, 6, 0), next: v(0, 6, 1), calls: v(0, 7, 0), short: true},
		{name: "1.0.0 from below it is a major", prev: v(0, 9, 4), next: v(1, 0, 0)},
		{name: "a set version jumping minors from 1.0.0 calls for the next major", prev: v(1, 2, 3), next: v(1, 5, 0), calls: v(2, 0, 0), short: true},
		{name: "a set version jumping majors falls short of nothing", prev: v(1, 2, 3), next: v(3, 0, 0)},
		{name: "a set version jumping patches below 1.0.0 calls for the next minor", prev: v(0, 6, 1), next: v(0, 6, 9), calls: v(0, 7, 0), short: true},
		{name: "a set version jumping minors below 1.0.0 falls short of nothing", prev: v(0, 6, 1), next: v(0, 9, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			calls, short := version.BreakingCallsFor(tt.prev, tt.next)
			if calls != tt.calls || short != tt.short {
				t.Errorf("BreakingCallsFor(%v, %v) = %v, %v, want %v, %v", tt.prev, tt.next, calls, short, tt.calls, tt.short)
			}
		})
	}
}

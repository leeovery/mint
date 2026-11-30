package main

import (
	"context"
	"strings"
	"testing"

	"mint/internal/runner"
	"mint/internal/version"
)

// --from-preview ships the preview's notes, so a flag that would ship other notes, or
// none, beside it is a usage error, whichever order they come in.
func TestParseReleaseFlags_FromPreviewBesideAFlagThatChangesTheNotes_IsAUsageError(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--from-preview", "--dry-run"}, "can't combine --from-preview with --dry-run"},
		{[]string{"-d", "--from-preview"}, "can't combine --from-preview with --dry-run"},
		{[]string{"--from-preview", "--notes-file", "notes.md"}, "can't combine --from-preview with --notes-file"},
		{[]string{"--notes-file", "", "--from-preview"}, "can't combine --from-preview with --notes-file"},
		{[]string{"--from-preview", "--no-ai"}, "can't combine --from-preview with --no-ai"},
	} {
		_, err := parseReleaseFlags(tc.args)
		if err == nil {
			t.Errorf("parseReleaseFlags(%q) returned nil error, want %q", tc.args, tc.want)
			continue
		}
		if err.Error() != tc.want {
			t.Errorf("parseReleaseFlags(%q) error = %q, want %q", tc.args, err.Error(), tc.want)
		}
	}
}

func TestRunRelease_FromPreviewBesideAFlagThatChangesTheNotes_ExitsWithTheUsageCode(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"--from-preview", "--dry-run"},
		{"--from-preview", "--notes-file", "notes.md"},
		{"--from-preview", "--no-ai"},
	} {
		f := runner.NewFakeRunner()
		if code := runRelease(context.Background(), f, args); code != usageExitCode {
			t.Errorf("mint release %s exited %d, want the usage error %d", strings.Join(args, " "), code, usageExitCode)
		}
		if n := len(f.Invocations()); n != 0 {
			t.Errorf("mint release %s ran %d commands, want none", strings.Join(args, " "), n)
		}
	}
}

// The version is part of what the preview is keyed on, so the flags that pick it
// combine with --from-preview as they do with any release.
func TestParseReleaseFlags_FromPreviewWithTheVersionFlags_ReachesTheEngine(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args       []string
		bump       version.Bump
		setVersion string
	}{
		{args: []string{"--from-preview"}, bump: version.BumpPatch},
		{args: []string{"-m", "--from-preview", "-y"}, bump: version.BumpMinor},
		{args: []string{"--from-preview", "--set-version", "2.0.0"}, setVersion: "2.0.0"},
	} {
		flags, err := parseReleaseFlags(tc.args)
		if err != nil {
			t.Fatalf("parseReleaseFlags(%q) returned unexpected error: %v", tc.args, err)
		}
		opts := flags.ReleaseOptions()
		if !opts.FromPreview || opts.Bump != tc.bump || opts.SetVersion != tc.setVersion {
			t.Errorf("parseReleaseFlags(%q) options = FromPreview %v, bump %v, set-version %q; want FromPreview with bump %v, set-version %q",
				tc.args, opts.FromPreview, opts.Bump, opts.SetVersion, tc.bump, tc.setVersion)
		}
	}
}

package main

// --part on mint release and mint release regenerate: it parses wherever it stands,
// last included, as the release shim passes it after the person's own arguments; a
// shim's invocation still routes regenerate to its subcommand; and regenerate starts
// part resolution from the folder it names.

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mint/internal/fsutil"
	"mint/internal/notescache"
	"mint/internal/presenter/presentertest"
	"mint/internal/runner"
	"mint/internal/version"
)

func TestParseReleaseFlags_Part(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args []string
		want releaseFlags
	}{
		{name: "last, as the shim passes it", args: []string{"--minor", "--part", "x"}, want: releaseFlags{Bump: version.BumpMinor, Part: "x"}},
		{name: "first", args: []string{"--part", "apps/v1", "-y"}, want: releaseFlags{Part: "apps/v1", Yes: true}},
		{name: "joined by =", args: []string{"--part=apps/v1", "-d"}, want: releaseFlags{Part: "apps/v1", DryRun: true}},
		{name: "absent", args: []string{"-m"}, want: releaseFlags{Bump: version.BumpMinor}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseReleaseFlags(tc.args)
			if err != nil {
				t.Fatalf("parseReleaseFlags(%q) returned error: %v", tc.args, err)
			}
			if got != tc.want {
				t.Errorf("parseReleaseFlags(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
			if opts := got.ReleaseOptions(); opts.Part != tc.want.Part {
				t.Errorf("ReleaseOptions().Part = %q, want %q", opts.Part, tc.want.Part)
			}
		})
	}
}

func TestParseRegenerateFlags_Part(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		args        []string
		wantVersion string
		wantAll     bool
		wantTarget  regenerateTarget
	}{
		{name: "after the version, as the shim passes it", args: []string{"0.3.1", "--part", "x"}, wantVersion: "0.3.1"},
		{name: "before the version", args: []string{"--part", "x", "0.3.1"}, wantVersion: "0.3.1"},
		{name: "after --all and a target", args: []string{"--all", "--target", "changelog", "--part", "x"}, wantAll: true, wantTarget: targetChangelog},
		{name: "joined by =", args: []string{"0.3.1", "--part=x"}, wantVersion: "0.3.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseRegenerateFlags(tc.args)
			if err != nil {
				t.Fatalf("parseRegenerateFlags(%q) returned error: %v", tc.args, err)
			}
			if got.Part != "x" || got.Version != tc.wantVersion || got.All != tc.wantAll || got.Target != tc.wantTarget {
				t.Errorf("parseRegenerateFlags(%q) = %+v, want Part x, Version %q, All %v, Target %v", tc.args, got, tc.wantVersion, tc.wantAll, tc.wantTarget)
			}
		})
	}
}

// The shim runs `mint release "$@" --part <its folder>`: whatever the person passes,
// regenerate still routes to its subcommand, the flag reaching its parser.
func TestClassifyCommand_ShimInvocations(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args     []string
		wantKind commandKind
		wantRest []string
	}{
		{[]string{"release", "--minor", "--part", "x"}, commandRelease, []string{"--minor", "--part", "x"}},
		{[]string{"release", "regenerate", "0.3.1", "--part", "x"}, commandRegenerate, []string{"0.3.1", "--part", "x"}},
		{[]string{"release", "regenerate", "--all", "--target", "changelog", "--part", "x"}, commandRegenerate, []string{"--all", "--target", "changelog", "--part", "x"}},
		{[]string{"release", "--part", "x"}, commandRelease, []string{"--part", "x"}},
	} {
		kind, rest := classifyCommand(tc.args)
		if kind != tc.wantKind || !slices.Equal(rest, tc.wantRest) {
			t.Errorf("classifyCommand(%q) = %v %q, want %v %q", tc.args, kind, rest, tc.wantKind, tc.wantRest)
		}
	}
}

// --help before a trailing --part, as `./release --help` runs, prints the usage and
// exits 0, running nothing. NOT t.Parallel(): it swaps the process-global os.Stdout.
func TestRunVerb_HelpBeforePart_PrintsUsageAndExitsZero(t *testing.T) {
	for _, tc := range []struct {
		name  string
		run   func() int
		usage string
	}{
		{"release", func() int {
			return runRelease(context.Background(), runner.NewFakeRunner(), []string{"--help", "--part", "x"})
		}, releaseUsage},
		{"regenerate", func() int { return runRegenerate(context.Background(), []string{"--help", "--part", "x"}) }, regenerateUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _ := captureStdStreams(t)
			if code := tc.run(); code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}
			if got := stdout(); got != tc.usage {
				t.Errorf("stdout = %q, want the usage text", got)
			}
		})
	}
}

// regenerate starts part resolution at the --part folder: git reads that folder's root
// and prefix, then checks it is in the repo mint runs in, then lists the parts, and
// the part it finds is the one whose config loads. NOT t.Parallel(): it swaps the
// process-global os.Stdout/os.Stderr.
func TestRegenerate_PartFlag_ResolvesThePartItNames(t *testing.T) {
	root := partRepo(t, map[string]string{"apps/v1": "[commit]\n"})
	start := filepath.Join(root, "apps", "v1")
	f := runner.NewFakeRunner()
	f.SeedCall("git", []string{"-C", start, "rev-parse", "--show-toplevel", "--show-prefix"}, gitOut(root+"\napps/v1/\n"))
	f.SeedCall("git", []string{"rev-parse", "--show-toplevel"}, gitOut(root+"\n"))
	f.SeedCall("git", partsRead(root), gitOut("apps/v1/.mint.toml\x00"))
	rec := &presentertest.RecordingPresenter{}
	req := parseRegenArgs(t, "1.4.0", "--target", "release", "--part", start)
	_, stderr := captureStdStreams(t)

	if code := regenerate(t.Context(), rec, f, req, notescache.NewChunkNotes(t.TempDir())); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}

	if got := stderr(); !strings.HasPrefix(got, "mint: invalid apps/v1/.mint.toml: [commit] is not valid in a part") {
		t.Errorf("stderr = %q, want the part's config refused, proving apps/v1 resolved", got)
	}
	want := [][]string{
		{"-C", start, "rev-parse", "--show-toplevel", "--show-prefix"},
		{"rev-parse", "--show-toplevel"},
		partsRead(root),
	}
	if got := f.Invocations(); !slices.EqualFunc(got, want, func(inv runner.Invocation, args []string) bool {
		return inv.Name == "git" && slices.Equal(inv.Args, args)
	}) {
		t.Errorf("commands ran = %+v, want part resolution from --part %q", got, want)
	}
}

// A regenerate of a part, of one version or of --all, names its project after the repo
// and the part's folder, and its header the part's folder.
func TestRegenerate_InAPart_NamesThePart(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"one version", []string{"apps/v1/v1.4.0", "--source", "release", "--target", "release", "-y"}},
		{"--all", []string{"--all", "--source", "release", "--target", "release", "-y"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := partRepo(t, map[string]string{"apps/v1": ""})
			f := runner.NewFakeRunner()
			seedPartReads(f, root, "apps/v1/", "apps/v1/.mint.toml")
			f.SeedSequence("git",
				gitOut("origin/main\n"),                    // symbolic-ref --short refs/remotes/origin/HEAD
				gitOut("apps/v1/v1.3.0\napps/v1/v1.4.0\n"), // tag --list
				runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("no origin remote")}, // remote get-url origin
			)
			rec := &presentertest.RecordingPresenter{}

			regenerate(t.Context(), rec, f, parseRegenArgs(t, tc.args...), notescache.NewChunkNotes(t.TempDir()))

			at := slices.IndexFunc(rec.Events, func(ev presentertest.Event) bool { return ev.Kind == presentertest.KindRunStarted })
			if at < 0 {
				t.Fatalf("kinds = %v, want the run opened", rec.Kinds())
			}
			opened := rec.Events[at].RunStarted
			if want := filepath.Base(root) + "/apps/v1"; opened.Project != want {
				t.Errorf("Project = %q, want %q", opened.Project, want)
			}
			if want := fsutil.HomeRelative(filepath.Join(root, "apps", "v1"), homeDir()); opened.Header.Where != want {
				t.Errorf("Where = %q, want %q", opened.Header.Where, want)
			}
		})
	}
}

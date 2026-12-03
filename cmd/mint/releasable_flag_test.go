package main

// --releasable on mint release and mint release regenerate: it parses wherever it stands,
// first included, as the release shim passes it ahead of the person's own arguments,
// whose own --releasable wins; a shim's invocation still routes regenerate to its
// subcommand; and regenerate starts releasable resolution from the folder it names.

import (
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

func TestParseReleaseFlags_Releasable(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args []string
		want releaseFlags
	}{
		{name: "last, as the shim passes it", args: []string{"--minor", "--releasable", "x"}, want: releaseFlags{Bump: version.BumpMinor, Releasable: "x"}},
		{name: "first", args: []string{"--releasable", "apps/v1", "-y"}, want: releaseFlags{Releasable: "apps/v1", Yes: true}},
		{name: "joined by =", args: []string{"--releasable=apps/v1", "-d"}, want: releaseFlags{Releasable: "apps/v1", DryRun: true}},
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
			if opts := got.ReleaseOptions(); opts.Releasable != tc.want.Releasable {
				t.Errorf("ReleaseOptions().Releasable = %q, want %q", opts.Releasable, tc.want.Releasable)
			}
		})
	}
}

func TestParseRegenerateFlags_Releasable(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		args        []string
		wantVersion string
		wantAll     bool
		wantTarget  regenerateTarget
	}{
		{name: "after the version, as the shim passes it", args: []string{"0.3.1", "--releasable", "x"}, wantVersion: "0.3.1"},
		{name: "before the version", args: []string{"--releasable", "x", "0.3.1"}, wantVersion: "0.3.1"},
		{name: "after --all and a target", args: []string{"--all", "--target", "changelog", "--releasable", "x"}, wantAll: true, wantTarget: targetChangelog},
		{name: "joined by =", args: []string{"0.3.1", "--releasable=x"}, wantVersion: "0.3.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseRegenerateFlags(tc.args)
			if err != nil {
				t.Fatalf("parseRegenerateFlags(%q) returned error: %v", tc.args, err)
			}
			if got.Releasable != "x" || got.Version != tc.wantVersion || got.All != tc.wantAll || got.Target != tc.wantTarget {
				t.Errorf("parseRegenerateFlags(%q) = %+v, want Releasable x, Version %q, All %v, Target %v", tc.args, got, tc.wantVersion, tc.wantAll, tc.wantTarget)
			}
			if run := regenerateRunFlags(got); run.ReleasableFlag != "x" {
				t.Errorf("regenerateRunFlags(%q).ReleasableFlag = %q, want x, as given, for the commands the run prints", tc.args, run.ReleasableFlag)
			}
		})
	}
}

// shimArgs is mint's args as the release shim in folder d runs it, given args: its own
// --releasable first, then the person's.
func shimArgs(args ...string) []string {
	return append([]string{"release", "--releasable", "d"}, args...)
}

// Every shape the person gives the shim routes to its verb, the shim's --releasable
// reaching that verb's parser; a --releasable of the person's own, after it, wins.
func TestShimInvocations_RouteAndParse(t *testing.T) {
	t.Parallel()

	releases := []struct {
		name string
		args []string
		want releaseFlags
	}{
		{name: "no args", args: shimArgs(), want: releaseFlags{Releasable: "d"}},
		{name: "-m -y", args: shimArgs("-m", "-y"), want: releaseFlags{Bump: version.BumpMinor, Yes: true, Releasable: "d"}},
		{name: "--dry-run", args: shimArgs("--dry-run"), want: releaseFlags{DryRun: true, Releasable: "d"}},
		{name: "the person's --releasable", args: shimArgs("--releasable", "../v2", "-m", "-y"), want: releaseFlags{Bump: version.BumpMinor, Yes: true, Releasable: "../v2"}},
	}
	for _, tc := range releases {
		kind, rest := classifyCommand(tc.args)
		if kind != commandRelease {
			t.Errorf("%s: classifyCommand(%q) = %v, want release", tc.name, tc.args, kind)
			continue
		}
		got, err := parseReleaseFlags(rest)
		if err != nil || got != tc.want {
			t.Errorf("%s: parseReleaseFlags(%q) = %+v, %v, want %+v", tc.name, rest, got, err, tc.want)
		}
	}

	regenerates := []struct {
		name string
		args []string
		want regenerateRequest
	}{
		{name: "regenerate <v>", args: shimArgs("regenerate", "0.3.1"), want: regenerateRequest{Version: "0.3.1", Releasable: "d"}},
		{name: "regenerate --all", args: shimArgs("regenerate", "--all", "--target", "changelog"), want: regenerateRequest{All: true, Target: targetChangelog, Releasable: "d"}},
		{name: "regenerate -- <v>", args: shimArgs("regenerate", "--", "1.4.0"), want: regenerateRequest{Version: "1.4.0", Releasable: "d"}},
		{name: "--releasable=DIR", args: []string{"release", "--releasable=d", "regenerate", "--all"}, want: regenerateRequest{All: true, Releasable: "d"}},
		{name: "the person's --releasable", args: shimArgs("regenerate", "0.3.1", "--releasable", "x"), want: regenerateRequest{Version: "0.3.1", Releasable: "x"}},
		{name: "the person's --releasable ahead of regenerate", args: shimArgs("--releasable=x", "regenerate", "0.3.1"), want: regenerateRequest{Version: "0.3.1", Releasable: "x"}},
	}
	for _, tc := range regenerates {
		kind, rest := classifyCommand(tc.args)
		if kind != commandRegenerate {
			t.Errorf("%s: classifyCommand(%q) = %v, want regenerate", tc.name, tc.args, kind)
			continue
		}
		got, err := parseRegenerateFlags(rest)
		if err != nil || got != tc.want {
			t.Errorf("%s: parseRegenerateFlags(%q) = %+v, %v, want %+v", tc.name, rest, got, err, tc.want)
		}
	}
}

// A flag left without its value takes the next token's place, as the flag package
// always has, and a value given ahead of the shim's --releasable can't swallow it: the
// person's error is the flag package's own.
func TestShimInvocations_AFlagWithNoValueIsTheParsersError(t *testing.T) {
	t.Parallel()

	_, rest := classifyCommand(shimArgs("--set-version"))
	_, err := parseReleaseFlags(rest)
	if err == nil || err.Error() != "flag needs an argument: -set-version" {
		t.Errorf("err = %v, want the flag package's own %q", err, "flag needs an argument: -set-version")
	}
}

// Everything after `--` is a positional, so anything beyond the one version is refused,
// never dropped.
func TestParseRegenerateFlags_ArgumentsAfterDoubleDashBeyondTheVersionAreRefused(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"--releasable", "d", "--", "1.4.0", "1.5.0"},
		{"--releasable", "d", "--", "1.4.0", "--all"},
	} {
		_, err := parseRegenerateFlags(args)
		if want := "unexpected argument " + args[4] + " (regenerate takes at most one version)"; err == nil || err.Error() != want {
			t.Errorf("parseRegenerateFlags(%q) err = %v, want %q", args, err, want)
		}
	}
}

// `./release --help`, the shim's --releasable ahead of it, prints the usage and exits 0,
// running nothing. NOT t.Parallel(): it swaps the process-global os.Stdout.
func TestRunVerb_HelpAfterTheShimsReleasable_PrintsUsageAndExitsZero(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string
		usage string
	}{
		{"release", shimArgs("--help"), releaseUsage},
		{"regenerate", shimArgs("regenerate", "--help"), regenerateUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _ := captureStdStreams(t)
			if code := run(tc.args); code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}
			if got := stdout(); got != tc.usage {
				t.Errorf("stdout = %q, want the usage text", got)
			}
		})
	}
}

// A --releasable folder git refuses to read for a reason of its own prints the line
// naming the folder, git's stderr verbatim beneath it. NOT t.Parallel(): it swaps the
// process-global os.Stdout/os.Stderr.
func TestRegenerate_ReleasableFlagGitRefuses_PrintsGitsStderrBeneath(t *testing.T) {
	start := t.TempDir()
	gitStderr := "fatal: detected dubious ownership in repository at '" + start + "'\n"
	f := runner.NewFakeRunner()
	f.SeedCall("git", []string{"-C", start, "rev-parse", "--show-toplevel", "--show-prefix"}, runner.ScriptedCall{
		Result: runner.Result{ExitCode: 128, Stderr: gitStderr},
		Err:    errors.New("exit status 128"),
	})
	_, stderr := captureStdStreams(t)

	if code := regenerate(t.Context(), &presentertest.RecordingPresenter{}, f, parseRegenArgs(t, "1.4.0", "--releasable", start), notescache.NewChunkNotes(t.TempDir())); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}

	if got, want := stderr(), "mint: git refused to read --releasable "+start+"\n"+gitStderr; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

// regenerate starts releasable resolution at the --releasable folder: git reads that
// folder's root and prefix, then checks it is in the repo mint runs in, then lists the
// releasables, and the releasable it finds is the one whose config loads. NOT
// t.Parallel(): it swaps the process-global os.Stdout/os.Stderr.
func TestRegenerate_ReleasableFlag_ResolvesTheReleasableItNames(t *testing.T) {
	root := releasableRepo(t, map[string]string{"apps/v1": "[commit]\n"})
	start := filepath.Join(root, "apps", "v1")
	f := runner.NewFakeRunner()
	f.SeedCall("git", []string{"-C", start, "rev-parse", "--show-toplevel", "--show-prefix"}, gitOut(root+"\napps/v1/\n"))
	f.SeedCall("git", []string{"rev-parse", "--show-toplevel"}, gitOut(root+"\n"))
	f.SeedCall("git", releasablesRead(root), gitOut("apps/v1/.mint.toml\x00"))
	rec := &presentertest.RecordingPresenter{}
	req := parseRegenArgs(t, "1.4.0", "--target", "release", "--releasable", start)
	_, stderr := captureStdStreams(t)

	if code := regenerate(t.Context(), rec, f, req, notescache.NewChunkNotes(t.TempDir())); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}

	if got := stderr(); !strings.HasPrefix(got, "mint: invalid apps/v1/.mint.toml: [commit] is not valid in a releasable") {
		t.Errorf("stderr = %q, want the releasable's config refused, proving apps/v1 resolved", got)
	}
	want := [][]string{
		{"-C", start, "rev-parse", "--show-toplevel", "--show-prefix"},
		{"rev-parse", "--show-toplevel"},
		releasablesRead(root),
	}
	if got := f.Invocations(); !slices.EqualFunc(got, want, func(inv runner.Invocation, args []string) bool {
		return inv.Name == "git" && slices.Equal(inv.Args, args)
	}) {
		t.Errorf("commands ran = %+v, want releasable resolution from --releasable %q", got, want)
	}
}

// regenerate --all hands the --releasable it was given to the batch, so a version it
// skips names its way to try again with the same --releasable. NOT t.Parallel(): it
// swaps the process-global os.Stdout/os.Stderr.
func TestRegenerateAll_ReleasableFlag_ReachesTheBatchsMoves(t *testing.T) {
	root := releasableRepo(t, map[string]string{"apps/v1": ""})
	start := filepath.Join(root, "apps", "v1")
	f := runner.NewFakeRunner()
	f.SeedCall("git", []string{"-C", start, "rev-parse", "--show-toplevel", "--show-prefix"}, gitOut(root+"\napps/v1/\n"))
	f.SeedCall("git", []string{"rev-parse", "--show-toplevel"}, gitOut(root+"\n"))
	f.SeedCall("git", releasablesRead(root), gitOut("apps/v1/.mint.toml\x00"))
	f.SeedCall("git", []string{"for-each-ref", "--format=%(contents:body)", "refs/tags/apps/v1/v1.4.0"}, gitOut(""))
	f.SeedSequence("git",
		gitOut("origin/main\n"),    // symbolic-ref --short refs/remotes/origin/HEAD
		gitOut("apps/v1/v1.4.0\n"), // tag --list
		runner.ScriptedCall{Result: runner.Result{ExitCode: 1}, Err: errors.New("no origin remote")}, // remote get-url origin
	)
	rec := &presentertest.RecordingPresenter{}
	_, _ = captureStdStreams(t)

	regenerate(t.Context(), rec, f, parseRegenArgs(t, "--all", "--source", "tag", "--target", "release", "-y", "--releasable", start), notescache.NewChunkNotes(t.TempDir()))

	var commands []string
	for _, ev := range rec.Events {
		if ev.Kind == presentertest.KindNextMoves {
			for _, move := range ev.NextMoves.Moves {
				commands = append(commands, move.Command)
			}
		}
	}
	if len(commands) == 0 {
		t.Fatalf("kinds = %v, want the skipped version's next move", rec.Kinds())
	}
	for _, command := range commands {
		if !strings.HasSuffix(command, " --releasable "+start) {
			t.Errorf("next move command = %q, want it to end with --releasable %s", command, start)
		}
	}
}

// A regenerate of a releasable, of one version or of --all, names its project after the
// repo and the releasable's folder, and its header the releasable's folder.
func TestRegenerate_InAReleasable_NamesTheReleasable(t *testing.T) {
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

			root := releasableRepo(t, map[string]string{"apps/v1": ""})
			f := runner.NewFakeRunner()
			seedReleasableReads(f, root, "apps/v1/", "apps/v1/.mint.toml")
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

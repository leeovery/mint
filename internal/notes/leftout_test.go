package notes_test

import (
	"errors"
	"slices"
	"testing"

	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/runner"
)

// The left-out read: the paths a release changed that its diff_exclude lists and Exclude
// answers leave out of the notes, read in one name-only diff of the releasable's folder
// and matched to the exclusions here, as git matches them.

// leftOutArgs is the left-out read of diffRange, its folder's pathspec last.
func leftOutArgs(diffRange, folder string) []string {
	return []string{"diff", "--name-only", "--no-renames", "--no-color", "-z", diffRange, "--", folder}
}

func TestLeftOut_ReadsTheReleasablesFolderOnceAndNamesWhatTheExclusionsLeaveOut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		releasable gitrepo.Releasable
		folder     string
		changed    []string
		want       []string
	}{
		{
			name:       "a repo released whole reads . at its root",
			releasable: gitrepo.Releasable{Root: releasableRoot},
			folder:     ".",
			changed:    []string{".github/workflows/build.yml", "src/main.go", "docs/guide.md", "vendor/lib/a.go"},
			want:       []string{".github/workflows/build.yml", "docs/guide.md", "vendor/lib/a.go"},
		},
		{
			name:       "a releasable reads its folder, literal from the root, and names paths from it",
			releasable: gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"},
			folder:     ":(top,literal)apps/v1",
			changed:    []string{"apps/v1/.github/workflows/build.yml", "apps/v1/src/main.go", "apps/v1/docs/guide.md", "apps/v1/vendor/lib/a.go"},
			want:       []string{".github/workflows/build.yml", "docs/guide.md", "vendor/lib/a.go"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := runner.NewFakeRunner()
			f.SeedCall("git", leftOutArgs("v1.1.2..HEAD", tt.folder), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields(tt.changed...)}})
			a := notes.NewAssembler(f, tt.releasable, notes.ExcludeConfig{Globs: []string{".github/", "*.md"}})
			a.Exclude("vendor/")

			got, err := a.LeftOut(t.Context(), "v1.1.2")
			if err != nil {
				t.Fatalf("LeftOut returned unexpected error: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("left out = %q, want %q", got, tt.want)
			}
			calls := f.Invocations()
			if len(calls) != 1 || calls[0].Dir != releasableRoot || !slices.Equal(calls[0].Args, leftOutArgs("v1.1.2..HEAD", tt.folder)) {
				t.Errorf("git calls = %+v, want the one left-out read at the root", calls)
			}
		})
	}
}

func TestLeftOut_NeverNamesTheBookkeepingTheBuiltInsLeaveOut(t *testing.T) {
	t.Parallel()

	embedded := notes.ExcludeConfig{Globs: []string{"*"}, VersionFile: "VERSION", VersionPattern: `v(\d+\.\d+\.\d+)`}
	tests := []struct {
		name    string
		exclude notes.ExcludeConfig
		// released reads a range up to a release's tag, holding mint's version write, as
		// regenerate does, where false reads the forward path's, lastTag..HEAD.
		released bool
		want     []string
	}{
		{
			name:    "a glob covering the changelog, the config and the release shim",
			exclude: notes.ExcludeConfig{Globs: []string{"*"}},
			want:    []string{"docs/guide.md", "VERSION"},
		},
		{
			name:    "a plain-mode version file on the forward path",
			exclude: notes.ExcludeConfig{Globs: []string{"*"}, VersionFile: "VERSION"},
			want:    []string{"docs/guide.md"},
		},
		{
			name:     "a plain-mode version file over a release's range",
			exclude:  notes.ExcludeConfig{Globs: []string{"*"}, VersionFile: "VERSION"},
			released: true,
			want:     []string{"docs/guide.md"},
		},
		{
			name:    "an embedded-mode version file on the forward path, the person's change and listed",
			exclude: embedded,
			want:    []string{"docs/guide.md", "VERSION"},
		},
		{
			name:     "an embedded-mode version file over a release's range, whose change is the version write",
			exclude:  embedded,
			released: true,
			want:     []string{"docs/guide.md"},
		},
		{
			name:     "a version file holding glob characters, matched as its own name",
			exclude:  notes.ExcludeConfig{Globs: []string{"*"}, VersionFile: "[V]ERSION"},
			released: true,
			want:     []string{"docs/guide.md", "VERSION"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			changed := runner.ScriptedCall{Result: runner.Result{Stdout: nulFields("CHANGELOG.md", ".mint.toml", "release", "docs/guide.md", "VERSION")}}
			f := runner.NewFakeRunner()
			f.SeedCall("git", leftOutArgs("v1.1.2..HEAD", "."), changed)
			f.SeedCall("git", leftOutArgs("v1.1.2..v1.2.0", "."), changed)
			a := notes.NewAssembler(f, gitrepo.Releasable{Root: releasableRoot}, tt.exclude)

			read := func() ([]string, error) { return a.LeftOut(t.Context(), "v1.1.2") }
			if tt.released {
				read = func() ([]string, error) { return a.LeftOutOfRelease(t.Context(), "v1.1.2..v1.2.0") }
			}
			got, err := read()
			if err != nil {
				t.Fatalf("left-out read returned unexpected error: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("left out = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLeftOut_WithNoExclusionsReadsNothing(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	a := notes.NewAssembler(f, gitrepo.Releasable{Root: releasableRoot}, notes.ExcludeConfig{VersionFile: "VERSION"})

	got, err := a.LeftOut(t.Context(), "v1.1.2")
	if err != nil || got != nil {
		t.Errorf("LeftOut = %q, %v, want nothing and no error", got, err)
	}
	if calls := f.Invocations(); len(calls) != 0 {
		t.Errorf("git calls = %+v, want none: only the built-ins leave anything out", calls)
	}
}

func TestLeftOut_AFailedReadIsAnError(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	failed := errors.New("exit status 128")
	f.SeedCall("git", leftOutArgs("v1.1.2..HEAD", "."), runner.ScriptedCall{Result: runner.Result{Stderr: "fatal: bad revision\n", ExitCode: 128}, Err: failed})
	a := notes.NewAssembler(f, gitrepo.Releasable{Root: releasableRoot}, notes.ExcludeConfig{Globs: []string{".github/"}})

	got, err := a.LeftOut(t.Context(), "v1.1.2")
	if !errors.Is(err, failed) || got != nil {
		t.Errorf("LeftOut = %q, %v, want no paths and the read's error", got, err)
	}
}

// A releasable's version file is named from its folder, as its config names it.
func TestLeftOut_NeverNamesAReleasablesVersionFile(t *testing.T) {
	t.Parallel()

	f := runner.NewFakeRunner()
	f.SeedCall("git", leftOutArgs("apps/v1/v1.1.2..apps/v1/v1.2.0", ":(top,literal)apps/v1"), runner.ScriptedCall{Result: runner.Result{Stdout: nulFields("apps/v1/VERSION", "apps/v1/docs/VERSION")}})
	a := notes.NewAssembler(f, gitrepo.Releasable{Root: releasableRoot, Dir: "apps/v1"}, notes.ExcludeConfig{Globs: []string{"*"}, VersionFile: "VERSION", VersionPattern: `(\d+\.\d+\.\d+)`})

	got, err := a.LeftOutOfRelease(t.Context(), "apps/v1/v1.1.2..apps/v1/v1.2.0")
	if err != nil {
		t.Fatalf("LeftOutOfRelease returned unexpected error: %v", err)
	}
	if want := []string{"docs/VERSION"}; !slices.Equal(got, want) {
		t.Errorf("left out = %q, want %q", got, want)
	}
}

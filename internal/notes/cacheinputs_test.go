package notes_test

import (
	"testing"

	"mint/internal/ai"
	"mint/internal/config"
	"mint/internal/notes"
	"mint/internal/runner"
)

const (
	keyedDiff     = "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-a\n+b\n"
	keyedSubjects = "Add feature\n"
)

// keyedPath is one notes path: the tree's git reads and the AI's answer that take it.
type keyedPath struct {
	name      string
	state     notes.SelectState
	rel       config.Release
	transport *recordingTransport
	git       []runner.ScriptedCall
	kind      notes.Kind
	want      notes.CacheInputs
}

func gitOut(stdout string) runner.ScriptedCall {
	return runner.ScriptedCall{Result: runner.Result{Stdout: stdout}}
}

// keyedPaths are the paths a dry run can show, each with the inputs it is keyed on: a
// first release on neither the diff nor the instructions, an empty diff on the diff
// alone, and --no-ai, the AI's and its fallback on both.
func keyedPaths() []keyedPath {
	keyed := notes.CacheInputs{Cacheable: true, Diff: keyedDiff, Instructions: notes.DefaultPrompt}
	changeMap := []runner.ScriptedCall{gitOut("M\ta.go\n"), gitOut("1\t1\ta.go\n")}
	return []keyedPath{
		{
			name:  "first release",
			state: notes.SelectState{FirstRelease: true},
			kind:  notes.KindFirstRelease,
			want:  notes.CacheInputs{Cacheable: true},
		},
		{
			name:  "empty diff",
			state: notes.SelectState{LastTag: "v1.0.0"},
			git:   []runner.ScriptedCall{gitOut("   \n")},
			kind:  notes.KindDegenerate,
			want:  notes.CacheInputs{Cacheable: true, Diff: "   \n"},
		},
		{
			name:  "--no-ai",
			state: notes.SelectState{LastTag: "v1.0.0", NoAI: true},
			git:   []runner.ScriptedCall{gitOut(keyedDiff), gitOut(keyedSubjects)},
			kind:  notes.KindNoAI,
			want:  keyed,
		},
		{
			name:  "the AI's",
			state: notes.SelectState{LastTag: "v1.0.0"},
			git:   append([]runner.ScriptedCall{gitOut(keyedDiff)}, changeMap...),
			kind:  notes.KindNormalAI,
			want:  keyed,
		},
		{
			name:      "the fallback",
			state:     notes.SelectState{LastTag: "v1.0.0"},
			rel:       config.Release{OnNotesFailure: "fallback"},
			transport: &recordingTransport{err: ai.ErrGenerationFailed},
			git:       append(append([]runner.ScriptedCall{gitOut(keyedDiff)}, changeMap...), gitOut(keyedSubjects)),
			kind:      notes.KindFallback,
			want:      keyed,
		},
	}
}

func TestSelector_CacheInputs_KeyEachPathOnWhatItsBodyComesFrom(t *testing.T) {
	t.Parallel()

	for _, path := range keyedPaths() {
		t.Run(path.name, func(t *testing.T) {
			t.Parallel()

			transport := path.transport
			if transport == nil {
				transport = &recordingTransport{body: "## Notes\n"}
			}
			r := runner.NewFakeRunner()
			r.SeedSequence("git", path.git...)
			sel := newSelector(t, r, transport)

			_, kind, inputs, err := sel.SelectBodyWithCacheInputs(t.Context(), path.state, config.Config{Release: path.rel, MaxPromptBytes: config.DefaultMaxPromptBytes})
			if err != nil {
				t.Fatalf("SelectBodyWithCacheInputs returned unexpected error: %v", err)
			}
			if kind != path.kind {
				t.Errorf("kind = %v, want %v", kind, path.kind)
			}
			if inputs != path.want {
				t.Errorf("inputs = %+v, want %+v", inputs, path.want)
			}
		})
	}
}

// KeyInputs reads, from the tree alone, the inputs each path a dry run takes keyed its
// body on, so the run that binds a preview finds it whichever path wrote it.
func TestKeyInputs_MatchWhatEachPathKeyedItsBodyOn(t *testing.T) {
	t.Parallel()

	for _, path := range keyedPaths() {
		t.Run(path.name, func(t *testing.T) {
			t.Parallel()

			r := runner.NewFakeRunner()
			if len(path.git) > 0 {
				r.SeedSequence("git", path.git[0]) // the diff, the only read
			}
			state := path.state
			state.NoAI = false // the run binding a preview never knows whether it was --no-ai's
			assembler := notes.NewAssembler(r, "/repo", notes.ExcludeConfig{})

			got, err := notes.KeyInputs(t.Context(), assembler, t.TempDir(), state, path.rel)
			if err != nil {
				t.Fatalf("KeyInputs returned unexpected error: %v", err)
			}
			if got != path.want {
				t.Errorf("KeyInputs = %+v, want %+v", got, path.want)
			}
			if n := len(r.Invocations()); n > 1 {
				t.Errorf("KeyInputs ran %d commands, want at most the diff", n)
			}
		})
	}
}

func TestKeyInputs_FailsWhereTheInstructionsDoNotResolve(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.SeedSequence("git", gitOut(keyedDiff))
	assembler := notes.NewAssembler(r, "/repo", notes.ExcludeConfig{})

	_, err := notes.KeyInputs(t.Context(), assembler, t.TempDir(), notes.SelectState{LastTag: "v1.0.0"}, config.Release{Prompt: "missing.md"})
	if err == nil {
		t.Fatal("KeyInputs returned no error for a prompt file that doesn't exist")
	}
}

// A --no-ai body never reads the instructions, so a prompt that doesn't resolve still
// ships it; the body just goes uncached.
func TestSelector_NoAIBodyWhoseInstructionsDoNotResolve_ShipsUncached(t *testing.T) {
	t.Parallel()

	r := runner.NewFakeRunner()
	r.SeedSequence("git", gitOut(keyedDiff), gitOut(keyedSubjects))
	sel := newSelector(t, r, &recordingTransport{body: "never"})

	body, kind, inputs, err := sel.SelectBodyWithCacheInputs(t.Context(), notes.SelectState{LastTag: "v1.0.0", NoAI: true}, config.Config{Release: config.Release{Prompt: "missing.md"}})
	if err != nil {
		t.Fatalf("SelectBodyWithCacheInputs returned unexpected error: %v", err)
	}
	if body != keyedSubjects || kind != notes.KindNoAI {
		t.Errorf("body, kind = %q, %v, want the commit subjects as KindNoAI", body, kind)
	}
	if inputs != (notes.CacheInputs{}) {
		t.Errorf("inputs = %+v, want none", inputs)
	}
}

// TestSelector_CacheInputs_NormalAIPath proves the normal-AI path surfaces the
// EXACT cache-key inputs alongside the body: the post-diff_exclude diff fed to the
// AI and the resolved prompt/context instructions. These feed the dry-run note
// cache key (post-diff_exclude diff + version + prompt/context); the version is
// the caller's, not the selector's.
func TestSelector_CacheInputs_NormalAIPath(t *testing.T) {
	t.Parallel()

	const diff = "diff --git a/auth/login.go b/auth/login.go\n@@ -0,0 +1 @@\n+package auth\n"
	const aiBody = "## TL;DR\n\nShipped the auth package.\n"
	transport := &recordingTransport{body: aiBody}
	r := runner.NewFakeRunner()
	r.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: diff}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "A\tauth/login.go\n"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "20\t0\tauth/login.go\n"}},
	)
	sel := newSelector(t, r, transport)

	state := notes.SelectState{LastTag: "v1.0.0", NoAI: false}
	body, kind, inputs, err := sel.SelectBodyWithCacheInputs(t.Context(), state, config.Config{Release: abortRel(), MaxPromptBytes: config.DefaultMaxPromptBytes})
	if err != nil {
		t.Fatalf("SelectBodyWithCacheInputs returned unexpected error: %v", err)
	}
	if body != aiBody {
		t.Errorf("body = %q, want the AI body %q", body, aiBody)
	}
	if kind != notes.KindNormalAI {
		t.Errorf("kind = %v, want KindNormalAI", kind)
	}
	if !inputs.Cacheable {
		t.Errorf("inputs.Cacheable = false, want true on the normal-AI path")
	}
	// The diff is the post-diff_exclude diff that fed the AI — byte-for-byte the
	// assembled diff, NOT a re-assembled or HEAD-derived value.
	if inputs.Diff != diff {
		t.Errorf("inputs.Diff = %q, want the assembled post-exclusion diff %q", inputs.Diff, diff)
	}
	// The instructions are the resolved prompt (default prompt here, no override/context).
	if inputs.Instructions != notes.DefaultPrompt {
		t.Errorf("inputs.Instructions = %q, want the resolved default prompt", inputs.Instructions)
	}
}

// TestSelector_Reuse_KeyMatch_SkipsAI proves the reuse hook short-circuits the AI on
// the normal-AI path: when the hook reports reused=true, the cached body is returned
// as KindNormalAI and the transport is NEVER called. The hook receives the resolved
// post-exclusion diff and instructions so the engine can recompute the cache key.
func TestSelector_Reuse_KeyMatch_SkipsAI(t *testing.T) {
	t.Parallel()

	const diff = "diff --git a/auth/login.go b/auth/login.go\n@@ -0,0 +1 @@\n+package auth\n"
	const cachedBody = "REUSED previewed body.\n"
	transport := &recordingTransport{body: "must never be returned (AI was called)"}
	r := runner.NewFakeRunner()
	// Only the degenerate-check diff is assembled on reuse — NO Change Map calls, since
	// the AI is skipped.
	r.SeedSequence("git", runner.ScriptedCall{Result: runner.Result{Stdout: diff}})
	sel := newSelector(t, r, transport)

	var gotDiff, gotInstructions string
	reuse := func(d, instr string) (string, bool, error) {
		gotDiff, gotInstructions = d, instr
		return cachedBody, true, nil
	}

	state := notes.SelectState{LastTag: "v1.0.0"}
	body, kind, inputs, err := sel.SelectBodyWithReuse(t.Context(), state, config.Config{Release: abortRel(), MaxPromptBytes: config.DefaultMaxPromptBytes}, reuse)
	if err != nil {
		t.Fatalf("SelectBodyWithReuse returned unexpected error: %v", err)
	}
	if transport.calls() != 0 {
		t.Errorf("transport called %d times, want 0 (a key match must skip the AI)", transport.calls())
	}
	if body != cachedBody {
		t.Errorf("body = %q, want the reused cached body %q", body, cachedBody)
	}
	if kind != notes.KindNormalAI {
		t.Errorf("kind = %v, want KindNormalAI (reuse preserves the AI kind)", kind)
	}
	if !inputs.Cacheable || inputs.Diff != diff {
		t.Errorf("inputs = %+v, want Cacheable with the resolved diff %q", inputs, diff)
	}
	// The hook received the exact cache-key inputs the engine hashes.
	if gotDiff != diff {
		t.Errorf("reuse hook diff = %q, want the post-exclusion diff %q", gotDiff, diff)
	}
	if gotInstructions != notes.DefaultPrompt {
		t.Errorf("reuse hook instructions = %q, want the resolved default prompt", gotInstructions)
	}
}

// TestSelector_Reuse_KeyMiss_Generates proves a reuse miss (reused=false) falls
// through to the AI: the transport IS called and its fresh body is returned, never a
// stale cached one.
func TestSelector_Reuse_KeyMiss_Generates(t *testing.T) {
	t.Parallel()

	const diff = "diff --git a/auth/login.go b/auth/login.go\n@@ -0,0 +1 @@\n+package auth\n"
	const freshBody = "FRESH AI body.\n"
	transport := &recordingTransport{body: freshBody}
	r := runner.NewFakeRunner()
	r.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: diff}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "A\tauth/login.go\n"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "20\t0\tauth/login.go\n"}},
	)
	sel := newSelector(t, r, transport)

	reuse := func(string, string) (string, bool, error) { return "", false, nil } // a miss.

	state := notes.SelectState{LastTag: "v1.0.0"}
	body, kind, _, err := sel.SelectBodyWithReuse(t.Context(), state, config.Config{Release: abortRel(), MaxPromptBytes: config.DefaultMaxPromptBytes}, reuse)
	if err != nil {
		t.Fatalf("SelectBodyWithReuse returned unexpected error: %v", err)
	}
	if transport.calls() != 1 {
		t.Errorf("transport called %d times, want 1 (a miss must regenerate)", transport.calls())
	}
	if body != freshBody {
		t.Errorf("body = %q, want the freshly generated body %q", body, freshBody)
	}
	if kind != notes.KindNormalAI {
		t.Errorf("kind = %v, want KindNormalAI", kind)
	}
}

// TestSelector_Reuse_NilHook_AlwaysGenerates proves a nil reuse hook (the dry-run
// write path) is byte-identical to the always-generate path: the AI is called and the
// cache inputs surface unchanged.
func TestSelector_Reuse_NilHook_AlwaysGenerates(t *testing.T) {
	t.Parallel()

	const diff = "diff --git a/auth/login.go b/auth/login.go\n@@ -0,0 +1 @@\n+package auth\n"
	const aiBody = "## TL;DR\n\nShipped auth.\n"
	transport := &recordingTransport{body: aiBody}
	r := runner.NewFakeRunner()
	r.SeedSequence("git",
		runner.ScriptedCall{Result: runner.Result{Stdout: diff}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "A\tauth/login.go\n"}},
		runner.ScriptedCall{Result: runner.Result{Stdout: "20\t0\tauth/login.go\n"}},
	)
	sel := newSelector(t, r, transport)

	state := notes.SelectState{LastTag: "v1.0.0"}
	body, kind, inputs, err := sel.SelectBodyWithReuse(t.Context(), state, config.Config{Release: abortRel(), MaxPromptBytes: config.DefaultMaxPromptBytes}, nil)
	if err != nil {
		t.Fatalf("SelectBodyWithReuse returned unexpected error: %v", err)
	}
	if transport.calls() != 1 {
		t.Errorf("transport called %d times, want 1 (a nil hook always generates)", transport.calls())
	}
	if body != aiBody {
		t.Errorf("body = %q, want the AI body %q", body, aiBody)
	}
	if kind != notes.KindNormalAI || !inputs.Cacheable || inputs.Diff != diff {
		t.Errorf("kind/inputs = %v/%+v, want KindNormalAI with cacheable diff %q", kind, inputs, diff)
	}
}

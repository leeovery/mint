package notes_test

import (
	"slices"
	"strings"
	"testing"

	"mint/internal/ai"
	"mint/internal/config"
	"mint/internal/notes"
	"mint/internal/runner"
)

const (
	pathDiff     = "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-a\n+b\n"
	pathSubjects = "Add feature\n"
	pathMessage  = "Add feature\n\nExports to CSV."
)

func gitOut(stdout string) runner.ScriptedCall {
	return runner.ScriptedCall{Result: runner.Result{Stdout: stdout}}
}

// Each path surfaces the inputs its body came from: none for a first release, the
// diff for the empty diff's stub and --no-ai's subjects, and the diff, the
// instructions and the commit text for the AI's notes and its fallback, of which only
// the AI's are Cacheable for reuse.
func TestSelector_CacheInputs_AreWhatEachPathsBodyCameFrom(t *testing.T) {
	t.Parallel()

	changeMap := []runner.ScriptedCall{gitOut("M\ta.go\n"), gitOut("1\t1\ta.go\n")}
	aiReads := append([]runner.ScriptedCall{gitOut(pathDiff), gitOut(gitLog(pathMessage))}, changeMap...)
	for _, tc := range []struct {
		name      string
		state     notes.SelectState
		rel       config.Release
		transport *recordingTransport
		git       []runner.ScriptedCall
		kind      notes.Kind
		want      notes.CacheInputs
	}{
		{
			name:  "first release",
			state: notes.SelectState{FirstRelease: true},
			kind:  notes.KindFirstRelease,
		},
		{
			name:  "empty diff",
			state: notes.SelectState{LastTag: "v1.0.0"},
			git:   []runner.ScriptedCall{gitOut("   \n")},
			kind:  notes.KindDegenerate,
			want:  notes.CacheInputs{Diff: "   \n"},
		},
		{
			name:  "--no-ai",
			state: notes.SelectState{LastTag: "v1.0.0", NoAI: true},
			git:   []runner.ScriptedCall{gitOut(pathDiff), gitOut(pathSubjects)},
			kind:  notes.KindNoAI,
			want:  notes.CacheInputs{Diff: pathDiff},
		},
		{
			name:  "the AI's",
			state: notes.SelectState{LastTag: "v1.0.0"},
			git:   aiReads,
			kind:  notes.KindNormalAI,
			want:  notes.CacheInputs{Cacheable: true, Diff: pathDiff, Instructions: notes.DefaultPrompt, CommitText: wantCommitText(pathMessage)},
		},
		{
			name:      "the fallback",
			state:     notes.SelectState{LastTag: "v1.0.0"},
			rel:       config.Release{OnNotesFailure: "fallback"},
			transport: &recordingTransport{err: ai.ErrGenerationFailed},
			git:       append(slices.Clone(aiReads), gitOut(pathSubjects)),
			kind:      notes.KindFallback,
			want:      notes.CacheInputs{Diff: pathDiff, Instructions: notes.DefaultPrompt, CommitText: wantCommitText(pathMessage)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			transport := tc.transport
			if transport == nil {
				transport = &recordingTransport{body: "## Notes\n"}
			}
			r := runner.NewFakeRunner()
			r.SeedSequence("git", tc.git...)
			sel := newSelector(t, r, transport)

			_, kind, inputs, err := sel.SelectBodyWithCacheInputs(t.Context(), tc.state, config.Config{Release: tc.rel, MaxPromptBytes: config.DefaultMaxPromptBytes})
			if err != nil {
				t.Fatalf("SelectBodyWithCacheInputs returned unexpected error: %v", err)
			}
			if kind != tc.kind {
				t.Errorf("kind = %v, want %v", kind, tc.kind)
			}
			if inputs != tc.want {
				t.Errorf("inputs = %+v, want %+v", inputs, tc.want)
			}
		})
	}
}

// TestSelector_CacheInputs_NormalAIPath proves the normal-AI path surfaces the
// EXACT cache-key inputs alongside the body: the post-diff_exclude diff fed to the
// AI, the resolved prompt/context instructions and the commit text its call carried.
// These feed the note cache key (post-diff_exclude diff + commit text + version +
// prompt/context); the version is the caller's, not the selector's.
func TestSelector_CacheInputs_NormalAIPath(t *testing.T) {
	t.Parallel()

	const diff = "diff --git a/auth/login.go b/auth/login.go\n@@ -0,0 +1 @@\n+package auth\n"
	const aiBody = "## TL;DR\n\nShipped the auth package.\n"
	transport := &recordingTransport{body: aiBody}
	const message = "feat: add the auth package\n\nLogin with SSO."
	r := seedNormalPathGitWithLog(t, diff, gitLog(message), "A\tauth/login.go\n", "20\t0\tauth/login.go\n")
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
	// The commit text is the section the AI's call carried, byte for byte.
	if inputs.CommitText != wantCommitText(message) || !strings.Contains(transport.lastPrompt(t), "\n\n"+inputs.CommitText+"\n\n") {
		t.Errorf("inputs.CommitText = %q, want the section the call carried, %q", inputs.CommitText, wantCommitText(message))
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
	// Only the degenerate-check diff and the commit messages are read on reuse — NO
	// Change Map calls, since the AI is skipped.
	const message = "feat: add the auth package"
	r.SeedSequence("git", runner.ScriptedCall{Result: runner.Result{Stdout: diff}}, runner.ScriptedCall{Result: runner.Result{Stdout: gitLog(message)}})
	sel := newSelector(t, r, transport)

	var got notes.CacheInputs
	reuse := func(in notes.CacheInputs) (string, bool, error) {
		got = in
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
	if got.Diff != diff {
		t.Errorf("reuse hook diff = %q, want the post-exclusion diff %q", got.Diff, diff)
	}
	if got.Instructions != notes.DefaultPrompt {
		t.Errorf("reuse hook instructions = %q, want the resolved default prompt", got.Instructions)
	}
	if got.CommitText != wantCommitText(message) {
		t.Errorf("reuse hook commit text = %q, want the commit messages' section", got.CommitText)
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
	r := seedNormalPathGit(t, diff, "A\tauth/login.go\n", "20\t0\tauth/login.go\n")
	sel := newSelector(t, r, transport)

	reuse := func(notes.CacheInputs) (string, bool, error) { return "", false, nil } // a miss.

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
	r := seedNormalPathGit(t, diff, "A\tauth/login.go\n", "20\t0\tauth/login.go\n")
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

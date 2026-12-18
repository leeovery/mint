package engine

// This file is the engine's --autostash escape hatch — the opt-in WIP stash/restore
// that lets a release run from a DIRTY tree. When enabled, mint stashes what the
// clean-tree gate covers (`git stash push --include-untracked` over the releasable's
// folder, the whole working tree for a repo released whole, less the notes file) BEFORE the
// gate, so the gate observes a clean tree, then restores the WIP (`git stash pop`)
// afterward — on success AND on abort/failure.
//
// LOAD-BEARING ORDERING: on a pre-PONR abort the surgical unwind (4-2) runs FIRST,
// returning the repo to its starting commit (plus any kept exclusion answers commit),
// and the pop is layered ON TOP of that. Because the unwind runs inside the spine and
// the pop runs after the spine returns, the unwind-then-pop ordering holds for every
// abort path by construction — popping before the unwind would apply WIP against
// mint's release commits.
//
// NO-WIP NO-OP: `git stash push` with nothing it covers changed saves nothing and
// prints "No local changes to save"; mint detects that and records that NOTHING was
// stashed, so no pop is owed. CONFLICT SAFETY: a conflicting `git stash pop` exits
// non-zero and git leaves the stash entry intact; mint NEVER runs `git stash drop` on
// a conflict — it leaves the stash in place and WARNS so the user can resolve it
// manually. A clean pop drops the stash entry itself (git does this), so mint issues
// no drop.
//
// All stash/pop git ops are MUTATIONS and flow through the lock-resilient git.Mutator
// (4-1): a contended `.git` lock is retried, a provably-stale lock cleared.
//
// DRY-RUN: neither autostashPush nor autostashPop is invoked under --dry-run — the
// caller (Release) gates the whole block on !opts.DryRun. A dry run takes no action, so
// it never reaches the Mutator; the clean-tree gate it would have satisfied is bypassed
// for the DryRun && AutoStash combo so a dirty-tree dry run still previews.

import (
	"context"
	"strings"

	"mint/internal/git"
	"mint/internal/presenter"
	"mint/internal/runner"
)

// noChangesToStash is git's stdout marker for `git stash push` when the tree is clean
// (nothing to stash). It is the no-WIP signal: when the push reports it, mint stashed
// nothing and owes no pop.
const noChangesToStash = "No local changes to save"

// autostashPush runs `git stash push --include-untracked` through the lock-resilient
// Mutator BEFORE the clean-tree gate, returning whether anything was actually stashed.
// A clean tree yields "No local changes to save" (stashed=false) — the no-WIP no-op,
// where no pop is later owed. A push error is also treated as nothing-stashed
// (stashed=false): mint never owes a pop it cannot safely make, and the subsequent
// clean-tree gate still guards correctness (a dirty tree that failed to stash simply
// aborts at the gate as it would without --autostash).
//
// The stash covers scope alone: in a releasable, its folder, so work in progress elsewhere
// in the repo is never stashed and stays as it is. The notes file, scope's KeepOut,
// is left out of the stash and stays in the work tree, staged edits still staged.
// When nothing in scope has changed, git saves nothing and no pop is owed.
func autostashPush(ctx context.Context, deps ReleaseDeps, scope git.Scope) bool {
	args := append([]string{"stash", "push", "--include-untracked"}, scope.Pathspec()...)
	res, err := deps.Mutator.Mutate(ctx, nil, "git", args...)
	if err != nil {
		return false
	}
	return !strings.Contains(res.Stdout, noChangesToStash)
}

// stashTakes reports whether an autostash would take path, a file in the repo at root
// inside the stash's scope: it holds a change against HEAD, staged, unstaged or
// untracked, every untracked file counted, as `stash push --include-untracked` takes
// it whatever status.showUntrackedFiles says. A read that fails reports true, so mint
// never writes a file it can't tell the stash holds.
func stashTakes(ctx context.Context, r runner.CommandRunner, root, path string) bool {
	res, err := r.Run(ctx, "git", "-C", root, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames",
		"--untracked-files=all", "--", git.LiteralPathspec(path))
	return err != nil || len(porcelainEntries(res.Stdout)) > 0
}

// autostashPop restores the WIP with `git stash pop` through the lock-resilient
// Mutator. It is called AFTER the spine returns — on success, on top of the released
// state; on abort, on top of the surgically-unwound state — so the unwind-then-pop
// ordering holds for every abort path by construction.
//
// A clean pop succeeds and git drops the stash entry itself, so mint issues no drop.
// A CONFLICTING pop exits non-zero and git leaves the stash intact; mint NEVER runs
// `git stash drop` — it leaves the stash in place and warns (warnPopConflict) so the
// user's WIP is preserved and they can resolve it manually.
func autostashPop(ctx context.Context, deps ReleaseDeps) {
	// The pop is deferred RECOVERY that restores the user's WIP and must run even when the
	// run aborted because the parent context was cancelled (a SIGINT/SIGTERM pre-PONR
	// abort). Detaching from cancellation with context.WithoutCancel keeps the restoring
	// `git stash pop` from being killed by the same signal that triggered the abort, so
	// the WIP is reapplied (or, on a conflict, preserved + warned) regardless.
	ctx = context.WithoutCancel(ctx)

	if _, err := deps.Mutator.Mutate(ctx, nil, "git", "stash", "pop"); err != nil {
		warnPopConflict(deps.Presenter)
	}
}

// warnPopConflict emits the pop-conflict warning: the restoring `git stash pop` could
// not apply cleanly, so the WIP is left in the stash for manual resolution. It rides
// the existing Warn seam (mirroring warnPublishFailed) — a Warn does not set failure
// state, so a release that otherwise succeeded still reports success; an aborted run
// keeps its abort. The message names `git stash` so the user knows exactly where their
// preserved work lives.
func warnPopConflict(p presenter.Presenter) {
	p.Warn(presenter.Warning{
		Label:   "autostash",
		Message: "could not restore stashed changes cleanly — your work is preserved in git stash; resolve manually",
	})
}

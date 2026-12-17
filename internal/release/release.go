// Package release performs mint's point-of-no-return git step: it creates the
// annotated release tag and pushes it, with the branch's commits in a single atomic
// push, or alone where the release branch takes no pushes. Both git mutations go through the runner.CommandRunner seam so the
// exact argv and the piped tag message are scripted and asserted in tests without
// touching real git.
//
// The tag is always ANNOTATED (`git tag -a … -F -`), never lightweight: the
// annotation body is the single source mint ever reads later (regenerate --source tag
// reads it back, parse-free). The push is the single point of no return: the
// atomic `git push --atomic origin HEAD {tag}`, commits and tag going up together or
// not at all, or `git push origin {tag}`, the tag alone, where the branch takes no
// pushes (push_branch = false). On a successful push the returned Outcome signals that the point of
// no return has been crossed, so the orchestrator knows publish may proceed and
// any later failure is warn-only; on a rejected push the failure surfaces and the
// run stops while still pre-PONR.
//
// This package surfaces failures and stops. The surgical local auto-unwind (delete
// the tag, reset the commits) and lock-resilient git wrapping live in a later phase
// and are deliberately not here — this unit calls the runner directly.
package release

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mint/internal/git"
	"mint/internal/record"
	"mint/internal/runner"
)

// ErrPushRejected is returned (wrapped) when the push ran and exited
// non-zero (the remote rejected it). Callers branch on it with errors.Is to tell
// a ran-and-rejected push apart from a failure that occurred before the push (tag
// creation, or a missing git binary), because the two demand different handling:
// a pre-push failure never reached the remote, whereas a rejected push still did
// not cross the point of no return but failed at the moment of crossing.
var ErrPushRejected = errors.New("push rejected")

// Outcome reports the result of TagAndPush. PointOfNoReturnCrossed is true only
// when the push succeeded: from that instant the tag, and any commits it carried, are
// public, so the orchestrator may publish and must treat any later failure as
// warn-only. It is false on every failure path (tag creation, push rejection,
// missing git), all of which leave the release pre-PONR.
type Outcome struct {
	PointOfNoReturnCrossed bool
}

// Releaser creates the annotated tag and performs the push through the
// injected lock-resilient git Mutator. Both the tag and the push are MUTATIONS, so
// they flow through Mutate (a contended `.git` lock is retried, a stale lock cleared)
// rather than the raw runner. Production wiring passes a Mutator over the os/exec
// runner; tests pass a Mutator over a FakeRunner so the git invocations are scripted
// and asserted.
type Releaser struct {
	mutator *git.Mutator
}

// NewReleaser builds a Releaser that issues its git mutations through m.
func NewReleaser(m *git.Mutator) *Releaser {
	return &Releaser{mutator: m}
}

// TagAndPush creates the annotated release tag at the current HEAD and then pushes
// it: with the branch's commits, atomically, where pushBranch says the release branch
// takes pushes, else alone.
//
// The tag is created with `git tag -a --cleanup=verbatim {tag} -F -`, the message
// piped on stdin: the subject `{commitPrefix} Release {tag}` (e.g. `🌿 Release
// v0.0.1`), a blank line, then the full notes body verbatim, plus one terminating
// "\n" when the body lacks one (see composeTagMessage). -a/-F guarantees an
// annotated tag carrying that body — the single source mint reads later — and
// --cleanup=verbatim keeps git from rewriting it.
//
// The push is the exact form `git push --atomic origin HEAD {tag}` so commits and
// tag go up together or not at all, or `git push origin {tag}` where the branch takes
// no pushes — either way the single point of no return.
//
// On success the returned Outcome has PointOfNoReturnCrossed set, signalling the
// orchestrator may publish. A failure creating the tag surfaces as an error and
// the push is never attempted (still pre-PONR). A rejected push surfaces wrapped in
// ErrPushRejected so the orchestrator can tell it apart from a pre-tag failure and
// stop; this unit never publishes. A missing git binary surfaces matching
// ErrCommandNotFound and is distinct from a ran-and-rejected push.
func (rel *Releaser) TagAndPush(ctx context.Context, tag, commitPrefix, body string, pushBranch bool) (Outcome, error) {
	if err := rel.createAnnotatedTag(ctx, tag, commitPrefix, body); err != nil {
		return Outcome{}, err
	}

	if err := rel.push(ctx, tag, pushBranch); err != nil {
		return Outcome{}, err
	}

	return Outcome{PointOfNoReturnCrossed: true}, nil
}

// createAnnotatedTag runs `git tag -a --cleanup=verbatim {tag} -F -`, piping the
// composed annotation message on stdin so the body is never packed into an argv arg
// (it is long and multiline). --cleanup=verbatim is load-bearing: git's default for
// `git tag` is `strip`, which drops every `#`-led line (Markdown `## ` headings,
// `#123` references), trailing whitespace (two-space line breaks) and repeated blank
// lines, so the annotation would silently diverge from the changelog section and the
// provider release. Verbatim is the only mode that keeps the reviewed body
// byte-identical on every notes route; the one terminating newline composeTagMessage
// guarantees keeps a signed tag's signature on its own line. A non-zero exit (including a missing git binary, which matches
// ErrCommandNotFound) surfaces as-is; it is deliberately NOT wrapped in
// ErrPushRejected because no push has happened yet. git's stderr rides the error as a
// *record.GitError, for the failure to show verbatim.
func (rel *Releaser) createAnnotatedTag(ctx context.Context, tag, commitPrefix, body string) error {
	message := composeTagMessage(tag, commitPrefix, body)
	if res, err := rel.mutator.Mutate(ctx, []byte(message), "git", "tag", "-a", "--cleanup=verbatim", tag, "-F", "-"); err != nil {
		return fmt.Errorf("creating annotated tag %q: %w", tag, record.NewGitError(res.Stderr, err))
	}
	return nil
}

// push runs `git push --atomic origin HEAD {tag}`, sending the commits and the tag
// together, or, where pushBranch is false, `git push origin {tag}`, the tag alone —
// the single point of no return. A missing git binary (ErrCommandNotFound) surfaces
// as an infrastructure failure and is left unwrapped by ErrPushRejected; a
// ran-and-exited-non-zero push (the remote rejected it) is wrapped in ErrPushRejected
// so the caller can distinguish it from a pre-tag failure and stop without
// publishing, git's stderr, the remote's reason, riding it as a *record.GitError.
func (rel *Releaser) push(ctx context.Context, tag string, pushBranch bool) error {
	args, how := []string{"push", "origin", tag}, ""
	if pushBranch {
		args, how = []string{"push", "--atomic", "origin", "HEAD", tag}, " atomically"
	}
	res, err := rel.mutator.Mutate(ctx, nil, "git", args...)
	if err == nil {
		return nil
	}
	if errors.Is(err, runner.ErrCommandNotFound) {
		return fmt.Errorf("pushing tag %q%s: %w", tag, how, err)
	}
	return fmt.Errorf("pushing tag %q%s: %w: %w", tag, how, ErrPushRejected, record.NewGitError(res.Stderr, err))
}

// composeTagMessage builds the annotation message: subject
// `{commitPrefix} Release {tag}`, a blank line, then the full notes body verbatim,
// newline-terminated. The terminator belongs to the annotation, like the subject and
// the blank line, not to the notes: under --cleanup=verbatim git appends a signed
// tag's signature right after the message's last byte, so an unterminated body would
// fuse with it — `git verify-tag` would find no signature and `%(contents:body)`
// would read the signature back as body.
func composeTagMessage(tag, commitPrefix, body string) string {
	subject := record.BookkeepingSubject(commitPrefix, tag)
	message := subject + "\n\n" + body
	if !strings.HasSuffix(message, "\n") {
		message += "\n"
	}
	return message
}

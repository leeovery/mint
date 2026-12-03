package notes

import (
	"context"

	"mint/internal/gitrepo"
	"mint/internal/runner"
)

// NoAIBody is NoAIBodyForPart for a repo released whole.
func NoAIBody(ctx context.Context, r runner.CommandRunner, lastTag string) (string, error) {
	return NoAIBodyForPart(ctx, r, gitrepo.Part{}, lastTag)
}

// NoAIBodyForPart produces the notes body for a DELIBERATE --no-ai skip. Unlike the
// normal AI path, --no-ai is not a failure: it never calls the AI, never consults
// on_notes_failure, and NEVER aborts — it simply returns a body.
//
// The body comes from the SHARED non-AI body selector (resolveFallbackBody), the
// SAME builder on_notes_failure=fallback uses, so the two paths can never drift:
//
//   - the commit-subject list since the last tag (`git log --format=%s`), of the
//     commits that touch part;
//   - else (no subject left once mint's answers commits are out) the maintenance-release body, so the tag
//     body is never empty.
//
// CONTRACT — NO AI, NO ABORT: this file imports nothing AI-related (no internal/ai),
// so there is structurally no transport to reach. The only error it can return is a
// GENUINE git failure surfaced by the selector — the no-AI policy itself never
// produces an error. on_notes_failure is deliberately NOT consulted: it governs only
// the normal AI path.
func NoAIBodyForPart(ctx context.Context, r runner.CommandRunner, part gitrepo.Part, lastTag string) (string, error) {
	return resolveFallbackBody(ctx, r, part, lastTag)
}

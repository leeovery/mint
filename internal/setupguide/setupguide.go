// Package setupguide holds the embedded AI setup guide that `mint setup`
// prints. It is a PURE string emitter: the single exported Guide() returns the
// version-matched static body and performs NO filesystem, git, or stdout IO —
// writing the string to a terminal (and the help/dispatch wiring) lives in the
// `mint setup` cmd-layer tasks, never here. The package deliberately takes no
// presenter dependency (CLAUDE.md seam 3 leaves the emission surface to the
// write site).
//
// Why emit the guide from the binary at all: the instructions are version-
// matched to the installed mint, so an old mint emits old-but-correct guidance
// and there is no N-versions doc maintenance — the same anti-drift discipline
// initgen follows against the schema. The guide is SELF-CONTAINED: it carries
// everything an agent needs to understand mint across its surfaces, advise the
// user, and configure it for the project, with NO pointer to mint's README or any
// external doc — the README is the human surface and can lag the installed binary,
// whereas this guide is version-matched, so sending the agent there would defeat
// the embedding. It teaches: what mint does (the command surface, the commit
// model, the AI transport), mint's pipeline/hook model, where config goes in a repo
// with releasables, the etiquette of proposing
// changes, the minimalism rule, handling an existing .mint.toml, the section the
// agent writes in the repo's CLAUDE.md or AGENTS.md (who releases the repo, and a
// pointer to `mint agent`), and the ordered inspect-and-map procedure whose real
// work is investigating the project and fitting mint to it. The guide is
// re-runnable: in a repo an older mint set up, the agent checks what is already
// done and does only what is missing or stale, so a repo is brought up to a new
// mint's setup by running it again. mint itself never prompts, and never edits the
// agent file; the agent runs the natural-language session.
//
// Each required section is preceded by a STABLE, greppable marker (an HTML
// comment in the `<!-- mint:section:NAME -->` namespace that cannot collide
// incidentally with prose), emitted on its own line immediately before its
// section. A structural test greps these marker CONSTANTS — not body prose — so
// a wording change inside a section never breaks the test and removing a marker
// always does.
//
// The config-reference section is assembled from configReferenceSection(): it
// authors the marker and the framing line, then splices in the rendered
// key·level·default·description table (renderConfigReference(), sourced from the
// config-metadata source of truth). Guide() composes one finished string so
// callers never re-assemble the parts.
package setupguide

import (
	"strconv"
	"strings"
	"time"

	"mint/internal/agentguide"
	"mint/internal/config"
)

// Section markers. Each is a fixed HTML-comment anchor in the
// `<!-- mint:section:NAME -->` namespace, decoupled from the section prose so
// the structural test keys on these constants rather than representative text.
// Every marker is emitted on its own line immediately before its section.
const (
	// MarkerOverview precedes the "what mint does" overview — the command surface
	// (no flags), the commit model, and the AI transport — so the agent holds the
	// whole tool before the procedure, with no external README to consult.
	MarkerOverview = "<!-- mint:section:overview -->"
	// MarkerPipeline precedes mint's pipeline/stage model (the ordered stages,
	// where each hook fires, the PONR, and the release-shim role mention).
	MarkerPipeline = "<!-- mint:section:pipeline -->"
	// MarkerReleasables precedes the releasables section: where config and the shim go in a
	// repo whose folders release on their own.
	MarkerReleasables = "<!-- mint:section:releasables -->"
	// MarkerEtiquette precedes the AI etiquette rules for proposing and
	// confirming changes.
	MarkerEtiquette = "<!-- mint:section:etiquette -->"
	// MarkerMinimalism precedes the minimalism rule (only set what varies).
	MarkerMinimalism = "<!-- mint:section:minimalism -->"
	// MarkerExistingConfig precedes the existing-`.mint.toml` / upgrade branch.
	MarkerExistingConfig = "<!-- mint:section:existing-config -->"
	// MarkerAgentFile precedes the agent-file section: the section the agent writes
	// in the repo's CLAUDE.md or AGENTS.md, recording who releases the repo and
	// pointing its agents at `mint agent`.
	MarkerAgentFile = "<!-- mint:section:agent-file -->"
	// MarkerConfigReference precedes the config reference: the framing line plus
	// the key·level·default·description table rendered from the config-metadata
	// source of truth, spliced in via configReferenceSection().
	MarkerConfigReference = "<!-- mint:section:config-reference -->"
)

// Guide returns the embedded setup-guide body as one static, version-matched
// string. It performs NO IO. The body carries every required section, each
// preceded by its stable marker, and threads the ordered inspect-and-map
// procedure through the marked sections. The config-reference section is
// composed from configReferenceSection() so the rendered table has a single,
// stable splice point.
func Guide() string {
	return strings.Join([]string{
		header(),
		overview(),
		procedure(),
		pipelineSection(),
		releasablesSection(),
		etiquetteSection(),
		minimalismSection(),
		existingConfigSection(),
		agentFileSection(),
		configReferenceSection(),
	}, "\n\n")
}

// header introduces the guide and frames the agent's role: a knowledgeable
// collaborator, not a magic one-shot configurer (the cross-cutting principle).
func header() string {
	return `# mint setup — AI-assisted configuration guide

You are configuring mint (an AI tool for cutting releases and writing commits)
for this project. mint never prompts; YOU run the setup conversation. Act as a
knowledgeable collaborator, not an auto-configurer: explain mint's model,
propose a fit, flag anything uncertain, and never silently drop or clobber the
user's release process. The honest outcome of this conversation may legitimately
be "mint fits cleanly", "your process needs a small adaptation", or "mint isn't
the right tool here" — surface whichever is true rather than forcing a mapping.

mint ships sensible defaults compiled into the binary, so the whole .mint.toml
is OPTIONAL. Your job is to add only the keys this project has a concrete reason
to set, after inspecting what the project actually does and confirming each
change with the user.

Run again in a repo mint already serves, this guide brings it up to this mint's
setup: check what is already done, keep it, and do only what is missing or out
of date. A repo an older mint set up may lack a step this guide now has.`
}

// overview carries the "what mint does" orientation so the agent holds the whole
// tool from THIS guide alone — the command surface (deliberately flag-free: you
// configure files, not flags), the commit model (the [commit] half of the tool,
// which the release-only pipeline section does not cover), and the AI transport
// (the stdin/stdout contract plus the timeout/retry/failure behaviour that the
// ai_command / timeout / on_notes_failure keys configure). It is the content the
// pre-self-contained guide delegated to mint's README; emitting it here is what
// removes the only reason the agent had to reach for an external, possibly-stale
// doc. The release one-liner stays short and defers to the pipeline section to
// avoid restating (and drifting from) the stage model. Every shipped default the
// transport paragraph states is spliced from its config constant, never
// hand-typed, so the prose cannot disagree with the config reference, which
// derives from the same constants.
func overview() string {
	return MarkerOverview + `
## What mint does

mint is a CLI with a small command surface. Two verbs are AI-driven and are what
you actually configure; the rest are here so you can advise the user on the whole
tool. You configure FILES, not flags — nothing in this guide depends on a
command's flags.

- ` + "`mint release`" + ` — cut a release: preflight gates, AI release notes reviewed at
  a gate, the annotated tag, one push (the branch and the tag atomically, or
  the tag alone where [release].push_branch = false), then the provider
  release, with the three hook phases bracketing the core. The full stage model
  and where each hook fires is the pipeline section below.
- ` + "`mint release regenerate`" + ` — rewrite the notes for an EXISTING release (the
  provider release body, CHANGELOG.md, or both), sourced from a fresh diff, the
  tag annotation, the published release, or a finished notes file. It rides on
  the same [release] config, except that it never reads on_notes_failure or
  diff_keep and runs no hooks and no exclusion check.
- ` + "`mint commit`" + ` — mint an AI Conventional-Commits message from the
  would-be-committed diff, review it at a gate, then create the commit (see the
  commit model below).
- ` + "`mint init`" + ` — scaffold a minimal .mint.toml plus the release shim in the
  folder it runs in: the repo root, or a releasable's folder (idempotent; --force
  overwrites).
- ` + "`mint setup`" + ` — emit THIS guide.
- ` + "`mint agent`" + ` — emit the guides an agent reads before using mint in a
  repo: ` + "`mint agent release`" + ` for releasing and ` + "`mint agent commit`" + ` for
  committing. The agent-file section below points the repo's agents at them.
- ` + "`mint version`" + ` — print mint's own version.

### The commit model

So you can configure [commit] well: mint computes the would-be-committed diff
READ-ONLY, generates the message, and shows it at a review gate. NOTHING is
staged or committed until the user accepts — a decline leaves the index
byte-for-byte untouched. On accept mint commits, and pushes ONLY when the user
asked it to. Shape it with [commit].context (inject guidance into the default
prompt) or [commit].prompt (replace the prompt wholesale), plus the shared or
[commit] ai_command and timeout.

### The AI transport

Both AI verbs call out through ai_command: any executable that reads the finished
prompt on STDIN and writes the message body to STDOUT — mint owns the prompt, the
command is just transport, so a non-Claude CLI honouring that contract works just
as well. The shipped default is ` + "`" + config.DefaultAICommand + "`" + `.
It runs claude lean: no CLAUDE.md files, no Claude Code system prompt, no tools,
so a call carries mint's prompt and nothing else. Conventions the user keeps in
CLAUDE.md for notes or commit messages belong in [release] / [commit] context or
prompt. The transport applies a per-attempt timeout (seconds; default ` + wholeSeconds(config.DefaultReleaseTimeout) + ` for
release, ` + wholeSeconds(config.DefaultCommitTimeout) + ` for commit; 0 means unbounded), retries bad or empty output exactly
once, and treats a timeout as FATAL — reported at once, never retried. Every call
mint makes is capped by max_prompt_bytes (shared top level only; default ` + strconv.Itoa(config.DefaultMaxPromptBytes) + `
bytes of composed prompt: instructions, Change Map, the release's commit messages,
diff and closing reminder; the AI tool's own overhead sits outside it). The commit
messages take at most a quarter of the cap: past it the calls carry their subjects
alone, and past that none. Release notes whose single prompt would be over the cap
skip the single call: the diff's files are packed in path order into chunk calls
that each fit the cap, each carrying the instructions, the whole-release Change Map
and the commit messages, then one merge call, carrying the same, writes the
release's notes from every chunk's notes. Chunking has no setting and asks nothing. A commit prompt over the
cap opens the editor instead on an attended run, and fails loud on an unattended
one. When a release-notes call fails with output and does
not time out, mint asks the model, in one more call through ai_command, whether
that call was too big for it. A single call or chunk call it was too big for is
re-sent in smaller parts, up to three halvings per call, and when that writes the
notes mint suggests a lower max_prompt_bytes. A release's notes still unwritten follow
[release].on_notes_failure: abort loud, where an attended release is offered the
commit-subject list, writing the notes in the editor, or an abort, and an
unattended one stops with next moves fitted to the cause, or fall back to the
commit-subject list, the one non-AI body (the maintenance-release body when no
subject is left). Regenerate never reads on_notes_failure and never ships the
commit-subject list on its own. A failed commit call drops an attended run to
the user's editor (git's editor chain) and fails an unattended one loud.
If you pin a slower model for a verb, raise that verb's timeout in the SAME table —
mint does not auto-bump it.`
}

// wholeSeconds renders d in the integer seconds a timeout key takes — the form
// the config reference's Default cells use (config/metadata.go's seconds), so
// the transport paragraph and the reference state a shipped timeout alike.
func wholeSeconds(d time.Duration) string {
	return strconv.Itoa(int(d / time.Second))
}

// procedure emits the ordered inspect-and-map flow. Step 1 (cwd-confirm) is the
// in-instructions safety net that replaces mint setup's missing cwd guard;
// step 2 (learn mint) points the agent ONLY at this guide's own sections — never
// an external README — so the guide stays self-contained and version-matched;
// step 3 (read the config reference) is an explicit early step BEFORE any
// inspect/edit, pointing at the embedded config-reference section in this same
// output. Steps 7 (the ./release shim, through mint init and never --force) and 8
// (the agent file's section) are the ones a repo an older mint set up may lack,
// so a re-run checks them as it checks the config. The numbered steps thread
// through the marked sections that follow.
func procedure() string {
	return `## Setup procedure (follow in order)

1. Confirm the working directory is the intended repo root BEFORE inspecting or
   writing anything. mint setup runs anywhere (it is a pure text emitter with no
   repo guard), so verify with the user that you are in the project you mean to
   configure — this is your safety net. ` + "`mint init`" + ` (run later, if needed)
   is the loud-fail backstop: it refuses to run outside a git work tree.
2. Learn mint from THIS guide. It is self-contained and version-matched to the
   installed binary: the overview above, the pipeline/hook model, the config
   reference, and the etiquette and minimalism rules below carry everything you
   need to understand mint, advise the user, and configure it — you never need to
   fetch anything external. Internalise mint's minimalist philosophy: only set
   what varies from the compiled defaults.
3. Read the config reference NOW — before any inspect or edit. It is the
   config-reference section embedded further down in THIS output. Internalise the
   key · level · default · description table so that, when you inspect the
   project, you already know each key's real default and can judge "is the
   default fine here?" against it. Do not guess defaults or restate them from
   illustrative examples elsewhere.
4. Inspect the project and map findings to config:
   - existing release process / scripts -> mint's hooks (the centrepiece — see
     the pipeline/hook model below);
   - noise only release notes should skip -> [release].diff_exclude, and
     what neither verb should read (lockfiles, build output) -> the shared
     diff_exclude (see diff_exclude scope below);
   - a version file the release bumps -> version_file / version_pattern;
   - a release branch that takes changes only by pull request (an org ruleset or
     branch protection that blocks pushes but lets tags through) ->
     [release].push_branch = false, with [release].changelog = false and no
     version_file, as mint refuses it beside either: a release then makes no
     commit on the branch and pushes its tag alone, publishing as usual. Its
     pre_tag hook must leave nothing in the releasable's folder that git would
     commit, writing its outputs where git ignores: whatever it leaves fails
     the release;
   - the AI model the project wants per verb -> ai_command. Ask in natural
     language which model each verb should use. SAME model for both verbs ->
     write the shared top-level ai_command. DIFFERENT models -> write
     [release].ai_command and [commit].ai_command as per-verb overrides. A
     non-Claude command is fine: ai_command is any executable that takes the
     prompt on stdin and returns the message on stdout. An ai_command you
     write replaces the shipped default WHOLE, lean flags included: one that
     names only a model drops them, so every call it serves carries CLAUDE.md
     files and Claude Code's system prompt again. To change only the model,
     copy the shipped default (the AI transport section above names it) and
     edit its ` + "`--model`" + ` value.
   - provider / release_branch -> ONLY if mint's auto-detection would be wrong;
   - folders the project releases on their own (a monorepo's app, service or
     library, each with its own versions) -> one releasable each, configured in its
     own folder (see the releasables section below).
5. Propose -> explain -> approve. Present the proposed config, explain each
   activated key's project-specific reason, and get the user's approval per the
   etiquette rules below. Nothing is written before this.
6. Sanity-check. mint's schema is strict: an unknown, renamed, or mistyped key
   fails loudly at the next mint run (DisallowUnknownFields), so a stale key
   never passes silently. After writing, do a natural "verify the config loads"
   step to confirm the file is accepted: run a mint command that reads the
   config (release, regenerate or commit). mint init, setup, agent and version
   never read it, so they cannot confirm it.
7. Check the repo has the ./release shim. Where it is missing, tell the user
   what ` + "`mint init`" + ` will write: the shim, and a .mint.toml with no settings
   where there is none. With their yes, run ` + "`mint init`" + `: it writes only what
   is missing, and leaves a .mint.toml that is there alone. Never pass --force:
   the shim and the config are the project's once written. In a repo with
   releasables, check each releasable's folder, and run mint init there.
8. Give the repo's agent file its "` + agentguide.SectionHeading + `" section, as the
   agent-file section below says.

Then tell the user what you set up, what was already in place, and who
releases the repo. Name the files you wrote or changed (.mint.toml, ./release,
the agent file), and say they need committing before the next release, since a
release refuses a tree that isn't clean.`
}

// pipelineSection carries mint's pipeline/stage model — the ordered stages and
// which hook fires where — plus the release shim's role, and that a step needing
// the terminal before mint starts goes in the shim, not a hook. This
// content is drift-sensitive: it must match the engine. Hook-detection guidance
// (best-fit mapping, never silently skip, pre_tag-as-array widens what fits) is
// woven in here because it depends on the model.
func pipelineSection() string {
	return MarkerPipeline + `
## mint's pipeline / stage model

A release runs these stages in order, with the three hook phases bracketing the
core:

    preflight -> pre_tag -> notes -> tag + push (PONR) -> publish -> post_release

- preflight runs after the user confirms the version and mint's own gates pass
  (clean tree, right branch, tag free, remote in sync, and gh signed in when
  publishing), and before anything is committed. Its failure ABORTS the
  release.
- pre_tag runs AFTER preflight and BEFORE the notes, so the notes are written
  from the tree its artifacts leave. It also runs before the changelog and
  version file are updated: in the tree a pre_tag step sees, the changelog has
  no entry for this release and the version file still holds the previous
  version (the new version reaches the hook as MINT_NEW_VERSION in its
  environment). It accepts a single command OR an ARRAY of commands run in
  order — so a linear multi-step build/test sequence (e.g. install -> build ->
  test) maps cleanly onto a pre_tag array. Whatever pre_tag leaves in the tree
  (git-ignored files aside) is committed as "chore(release): pre-tag artifacts
  for {tag}", so its artifacts are in the notes diff unless diff_exclude covers
  them. A pre_tag build runs before anyone reviews the notes: declining at the
  review gate unwinds the commit mint made of its artifacts. Where
  [release].push_branch = false there is no artifacts commit: whatever pre_tag
  leaves that git would commit fails the release, naming the files and leaving
  them as they are.
- notes generates the AI release notes from the diff, reviewed at a gate. Every
  call also carries the messages of the commits the diff reads, as the account of
  why each change was made; the diff decides what shipped, and mint leaves its own
  commits out of them. First comes the exclusion check: mint asks the AI
  which changed paths do not belong in release notes. An attended release pauses on each suggestion (exclude or
  keep) and records the answers itself, appending them to [release].diff_exclude
  and [release].diff_keep in .mint.toml and committing .mint.toml alone as
  "chore(release): release-notes path answers for {tag}"; an unattended release
  only prints the suggestions. Keep the entries mint recorded: they are the
  user's answers. In that same commit mint itself drops a [release] entry once it
  matches no file at HEAD or at the last tag; the shared and [commit] lists it
  never touches. Where [release].push_branch = false, mint commits none of
  this: the answers apply to that release's notes, and once the run is over an
  attended release asks whether to write them, a yes writing them to
  .mint.toml uncommitted and a no showing each changed [release] key whole,
  which replaces that key, never added beside it (a key set twice stops
  .mint.toml loading).
  The changelog and version file are then updated and committed, before the
  tag.
- tag + push is the POINT OF NO RETURN (PONR): the annotated tag and the branch
  go up together in one ` + "`git push --atomic`" + `, or, where
  [release].push_branch = false, the tag alone. Everything before it is
  unwindable; nothing after it is. The one exception: after an abort or failure
  before the push, the exclusion check's committed answers stay: their commit is
  re-committed on the starting commit, and where git ignores an untracked
  .mint.toml, their uncommitted write is left in place.
- publish creates the provider (e.g. GitHub) release.
- post_release runs AFTER the push lands, whether or not a provider release was
  created (notifications, downstream triggers). Its failure only warns.

Every hook takes a single command or an array of commands, run in order through
sh -c from the releasable's folder (the repo root for a repo released whole) and
stopping at the first failure. Each gets MINT_NEW_VERSION,
MINT_PREVIOUS_VERSION, MINT_VERSION_TAG, MINT_BUMP (patch, minor, major or
explicit), MINT_DRY_RUN and MINT_RELEASABLE (the releasable's folder from the
repo root, such as apps/web, or . for a repo released whole) in its environment,
and, when
--notes-file is given, MINT_NOTES_FILE, the notes file's absolute path: a hook
that refuses untracked files leaves that one out, as mint's clean-tree check
does. A dry run runs no hooks.

The release shim: ` + "`./release`" + ` is the small executable wrapper mint init drops
beside the .mint.toml it writes; it invokes mint release so the project keeps a
familiar ./release entry point, passing --releasable with its own folder ahead
of the arguments it is given, so it releases that folder's releasable from
anywhere in its repo, and a --releasable passed to it overrides its own. mint
init creates it — you do not write it by hand — and it is then the project's:
mint never reads it again, and mint init leaves it alone unless run with
--force. A step that must ask in the user's terminal before mint starts, such
as unlocking the keychain a pre_tag signing step needs, goes in the shim above
its exec line, never in a hook: hooks run with no terminal to ask on.

Mapping an existing release process onto these hooks is the centrepiece of
setup:
- Propose a best-fit mapping and FLAG it to the user. Never silently skip a
  step: if it is in the customer's release script, it is important.
- When a step does not fit a hook slot, surface it HONESTLY rather than papering
  over it. The right answer may be an adaptation to the process, or recognising
  that mint is not suitable for this project — both are acceptable outcomes.
- Explain mint's model clearly (the stages above and where each hook slots in)
  so a technical user can collaborate on a workaround, an adaptation, or a clean
  fit. You facilitate that conversation; you do not force a mapping.
- pre_tag-as-array widens what fits. The genuinely unmappable cases narrow to:
  needing a step where mint has no hook, a non-linear pipeline, or a
  mid-pipeline approval gate.`
}

// releasablesSection carries where config goes in a repo whose folders release on their
// own, so an agent setting mint up in a monorepo puts each releasable's .mint.toml and
// shim in the releasable's folder, keeps [commit] at the root, and writes paths relative
// to the releasable. The tag it shows is built from config.DefaultTagPrefix, so the
// prose cannot disagree with what mint tags.
func releasablesSection() string {
	return MarkerReleasables + `
## A repo with releasables

Where one repo holds several things released on their own, such as an app and
the service behind it, each one is a RELEASABLE: a folder holding its own
.mint.toml. mint finds the releasable by walking up from where it runs, or from
--releasable DIR, to the nearest folder holding a .mint.toml below the repo
root; with none below the root, the repo is released whole. A releasable's
release reads and writes only its folder: its notes, CHANGELOG.md, version
file, clean-tree check and pre_tag artifacts, and its hooks run there.

Set up a repo with releasables like this:

- Put each releasable's .mint.toml AND its release shim in the releasable's
  folder: run mint init in that folder, which writes both there. Never put a
  releasable's config at the repo root. mint init refuses a folder inside a
  releasable or holding one, and one whose tag prefix another releasable
  already uses (its folder's default, or the tag_prefix its .mint.toml already
  sets). When it makes the repo's first releasable it warns that the repo root
  no longer releases on its own: tell the user that before running it. It also
  warns where the releasable's tag prefix can't form a tag, such as a folder
  name with a space in it: set that releasable's [release].tag_prefix to one
  git can tag with. At the root of a repo with releasables, mint init writes
  the .mint.toml alone, as the root never releases there.
- Every path in a releasable's .mint.toml is relative to the releasable's
  folder: version_file, [release].prompt, [release].context when it names a
  file, and the diff_exclude and diff_keep globs. An absolute path, one with a
  .. segment, or one written from the repo root, starting with the
  releasable's own folder, fails at load; where the folder holds a folder of
  its own name, as an Xcode project's Ferry/Ferry/ does, Ferry/… means that
  folder and loads.
  A releasable never reads the root's .mint.toml, so a releasable sets every
  key it needs itself.
- A releasable tags its releases with its folder, ` + "`" + config.DefaultTagPrefix("apps/web") + "1.4.0`" + `
  for apps/web, unless its [release].tag_prefix says otherwise. Two
  releasables must not share a prefix: mint refuses to release either.
- [commit] never goes in a releasable's .mint.toml, which mint refuses: commits
  cover the whole repo, and mint commit reads only the root's .mint.toml. Where
  the project configures commits, that file holds [commit] and the shared keys
  commit reads. It is optional, and once the repo tracks a releasable the root
  never releases.
- A releasable can't sit inside another releasable. Hooks that worked from the
  repo root now run in the releasable's folder: rewrite a relative path in them,
  or read the releasable's folder from MINT_RELEASABLE.
- Commit each releasable's .mint.toml and shim: mint knows the repo's
  releasables from the .mint.toml files git tracks.`
}

// etiquetteSection carries the AI etiquette rules: ask interactively
// (AI-agnostic), confirm comfort and state exactly what changes before writing,
// never remove without explicit permission, and surface diff_exclude inside the
// confirmation.
func etiquetteSection() string {
	return MarkerEtiquette + `
## Etiquette — how to propose and confirm changes

- Ask interactively. If you are Claude, use your Ask-User tool; otherwise, if
  you have ANY tool for asking the user questions, use it. Do not configure
  silently.
- Before writing anything, confirm the user is comfortable and state EXACTLY
  what you are about to change or update — which keys, which values, and why.
- Never remove anything without explicit permission. Removing or overwriting a
  key the user already has is always the user's call.
- Surface the diff_exclude patterns you are proposing INSIDE this interactive
  confirmation — the right set is project-specific, so the user signs off on it.

### diff_exclude scope

diff_exclude is for NOISE: tracked paths whose changes say nothing about what
the software does. It has three levels, and each verb's list adds to the shared
one rather than replacing it:

- [release].diff_exclude keeps paths out of the release-notes diff only, so
  commit messages still read them. Release-notes noise goes here: TRACKED
  process / meta / doc files that churn but are not user-facing release
  content, such as .workflows/, .claude/, other agent directories, and docs/.
- [commit].diff_exclude keeps paths out of the commit-message diff only, so
  release notes still read them. It is for paths that are noise in a commit
  message but belong in release notes.
- The shared top-level diff_exclude keeps paths out of every verb's AI diff.
  Keep it for what neither release notes nor commit messages should read, such
  as lockfiles and tracked build output.
- [release].diff_keep lists paths the exclusion check never asks about on
  their own. Where the project ships a file that reads as tooling, such as a
  reusable workflow other repos call (on: workflow_call), a GitHub Action's
  action.yml, or a skill, prompt or template it exists to share, list it
  there, and surface it in the confirmation step.
- .gitignore'd paths (node_modules, vendor, build output) are already absent
  from the diff — do not list them.
- The right set is project-specific, so propose patterns and surface them in the
  confirmation step above rather than assuming a default — mint ships none.`
}

// minimalismSection carries the "only set what varies" rule, reconciled to the
// post-strip empty-body file: add a key only to set a non-default value, omit it
// otherwise (defaults are compiled in and apply regardless), justify every
// activated key at the confirmation step, and read real defaults from the config
// reference rather than guessing or restating them (DRY).
func minimalismSection() string {
	return MarkerMinimalism + `
## Minimalism — only set what varies

- Add (activate) a key ONLY to set a value that differs from mint's compiled
  default. If the default is fine, OMIT the key entirely. Omitting is NOT
  skipping or disabling: mint's defaults are compiled into the binary and apply
  whether or not the key appears in the file. The whole .mint.toml is optional,
  and mint init leaves it with an empty body for exactly this reason — you add
  only the keys you have a concrete project reason to set.
- For EVERY key you do activate, state the project-specific reason at the
  confirmation step, so over-configuration is visible (each active key carries a
  justification) rather than silent. A thorough agent that populates every
  inferable key hands back a bloated file and defeats mint's good-defaults
  design — resist that.
- Judge "is the default fine?" against the REAL default from the config-
  reference table (the default column), never a guess and never an illustrative
  example value seen elsewhere. Read defaults from that table; this guide does
  not restate them (DRY).`
}

// existingConfigSection carries the existing-`.mint.toml` / upgrade branch:
// never silently overwrite, offer work-with-existing vs start-fresh-reusing-
// values, and the config upgrade/migration capability (detect removed/renamed
// keys that would fail DisallowUnknownFields, values that no longer fit, new
// keys worth considering) — setup doubles as upgrade-my-config-to-this-version.
func existingConfigSection() string {
	return MarkerExistingConfig + `
## Existing .mint.toml — diff, discuss, upgrade

Re-running setup on an already-configured repo is a likely motion. mint's own
generator is strictly non-clobbering (mint init skips an existing file unless
--force); carry the same instinct:

- If a .mint.toml already exists, bring it into context and DISCUSS it — never
  silently overwrite. Surface what is there and ask.
- Offer the choice: work WITH the existing config (targeted, key-by-key,
  reviewed changes) OR start fresh reusing the existing values to build a clean
  current file. It is always the user's call; nothing is removed without
  explicit permission.
- Config upgrade / migration: you hold the current canonical reference (the
  config-reference table below) plus the user's file, so you can bring an old
  config current. Detect:
  - removed or renamed keys that would otherwise fail DisallowUnknownFields
    loudly at the next mint run;
  - values that no longer fit the current schema;
  - new keys worth considering for this project.
  Setup therefore doubles as "upgrade my config to this mint version."
- The config is not the whole of it: a repo an older mint set up may lack the
  ./release shim (step 7) or the agent file's section (step 8). Check both.
- In a repo with releasables, each releasable's .mint.toml is a config of its own:
  bring each one into context the same way, and the root's too where there is
  one.
- A shim an older mint init wrote passes no --releasable, so moved into a
  releasable's folder it releases the releasable mint finds from where it is
  run: from the repo root, where most runs start, it is refused. With the
  user's yes, either delete it and run mint init in the releasable's folder,
  which writes the shim alone where the .mint.toml is already there (never
  --force, which also overwrites that .mint.toml), or change its last line to
  ` + "`exec mint release --releasable \"$(dirname \"$0\")\" \"$@\"`" + `.`
}

// agentFileSection carries the section the agent writes in the repo's CLAUDE.md
// or AGENTS.md: who releases the repo, recorded once from the person's answer (the
// person alone where ./release asks in a terminal before mint starts), and
// a pointer to `mint agent release`, which carries the flags and the flow so the
// agent file never goes stale as mint changes. It is written to be re-run: an
// existing section keeps its recorded choice and is brought up to the template's
// wording with the person's yes, and other text about releasing with mint is
// offered for removal, never removed unasked. mint never edits the file itself.
// The heading is agentguide.SectionHeading, the name the agent guides send their
// reader to.
func agentFileSection() string {
	return MarkerAgentFile + `
## The agent file — who releases, and where agents learn mint

An agent working in this repo later should never have to guess how it releases.
Give it two things in the repo's agent file: who releases the repo, and that
` + "`mint agent release`" + ` tells it how. Put no flags or steps in the file: mint agent
prints those from the installed mint, so they never go stale. mint itself never
edits the agent file; you do, with the user agreeing. The file calls the user
"the person", as mint agent does.

1. Find the agent file: CLAUDE.md or AGENTS.md, whichever the repo keeps. If it
   keeps both, or neither, ask the user which.
2. Look for the section headed "## ` + agentguide.SectionHeading + `". Where it is there, it
   records who releases: keep that choice unless the user asks to change it.
   Where it is not, first read ./release, as it stands or as this setup leaves
   it. Where it asks for something in a terminal before mint starts, such as the
   keychain unlock the pipeline section puts there, only the user can release:
   propose the user's line, and say why. Otherwise read what the file already
   says about releasing. Where it already says who releases, such as "only
   release when I ask", put that to the user as the proposed answer. Otherwise
   ask the user who should release this repo from now on:
   - the user (the default): the agent says when a release is due, hands over
     the command, and releases only when asked;
   - the agent, once the user approves the version and notes it shows them;
   - the agent, on its own.
3. Write the section from the template below, with the line for that choice.
   Where a section is there and its wording differs from the template, show the
   user the difference and ask before changing it: they may have worded it on
   purpose.
4. Other text in the file about releasing with mint, such as the release
   command, its flags or its steps, goes stale as mint changes. Offer to take it
   out, as the section and mint agent cover it. Never remove it without the
   user's yes.

The section:

    ## ` + agentguide.SectionHeading + `

    This repo releases with mint: ` + "`./release`" + ` runs ` + "`mint release`" + ` with the
    flags you pass. Run ` + "`mint agent release`" + ` before releasing or suggesting a
    release, and ` + "`mint agent`" + ` for mint's other guides.

    <the line for who releases>

In a repo with releasables there is no ./release at the root: in the
section's first sentence, name the releasables' shims in its place, such as
"apps/web/release runs mint release for apps/web with the flags you pass".

The line for who releases, by the user's answer:

- The user: "The person releases this repo. When changes worth releasing have
  landed, say so and hand over the release command. Release only when the
  person asks you to."
- The agent, once approved: "You release this repo once the person approves.
  When changes worth releasing have landed, preview the release, show the person
  the version and the notes, and release on their yes."
- The agent, on its own: "You release this repo. When changes worth releasing
  have landed, release it."`
}

// configReferenceSection emits the config-reference marker plus the intro
// framing line, then splices in the rendered key·level·default·description table
// (renderConfigReference()) so the finished section lands under the marker. The
// prose-authoring framing here hand-writes NO config key metadata — the table is
// the only metadata carrier and it reads the SoT, so the SoT stays the single
// source.
func configReferenceSection() string {
	return MarkerConfigReference + `
## Config reference

Every mint config key, its level (top-level shared, [release], [release.hooks],
or [commit]), its real compiled default, and a one-line meaning. Read the
default column to judge whether a key needs setting at all (see Minimalism).

` + renderConfigReference()
}

// renderConfigReference renders the key·level·default·description table that
// lands inside the config-reference section, sourced ENTIRELY from the
// config-metadata source of truth (config.MetadataRows()).
//
// The render performs ZERO metadata logic — it iterates the SoT rows in SoT
// order and copies each row's columns through verbatim:
//   - Key: the TOML key name as-is.
//   - Level: row.Level.String() (the canonical TOML form — [release],
//     [release.hooks], [commit], or the empty shared form). Because a blank
//     markdown cell would be ambiguous to the reading agent, the empty shared
//     form is surfaced as "top-level" (NOT "shared", which the Default column
//     already uses for the inherit token — see LevelCell); the rendered value
//     stays DRIVEN by MetadataLevel.String() (the placeholder applies only when
//     String() is empty), so level identity remains single-sourced in config.
//   - Default: row.Default carried VERBATIM — blank stays blank, "auto" stays
//     "auto", "[]" stays "[]", "shared" stays "shared". An empty default is
//     emitted as a single space so the markdown cell is well-formed without
//     changing the SoT token. No re-defaulting, no re-typing.
//   - Description: row.Description as-is.
//
// The dual-level ai_command/timeout keys are NOT collapsed: each (level, key)
// pair the SoT carries renders as its own line, so the agent sees the
// same->shared, different->per-verb choice in the reference.
func renderConfigReference() string {
	var b strings.Builder

	b.WriteString("| Key | Level | Default | Description |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	for _, row := range config.MetadataRows() {
		b.WriteString("| ")
		b.WriteString(row.Key)
		b.WriteString(" | ")
		b.WriteString(LevelCell(row.Level))
		b.WriteString(" | ")
		b.WriteString(defaultCell(row.Default))
		b.WriteString(" | ")
		b.WriteString(row.Description)
		b.WriteString(" |\n")
	}

	return strings.TrimRight(b.String(), "\n")
}

// LevelCell renders a row's level column from row.Level.String() (the canonical
// TOML form), surfacing the empty shared form as the "top-level" placeholder so
// the markdown cell is never blank/ambiguous. The placeholder deliberately is
// NOT "shared": the Default column already uses "shared" to mean "inherit the
// shared top-level value" for the per-verb override rows, so a "shared" level
// cell would collide with that token in the same table and read as two
// meanings. The cell stays driven by MetadataLevel.String() — the placeholder
// applies ONLY when it is empty — so the level identity is single-sourced in
// config. This is the ONE place the placeholder string lives; the structural
// test calls it rather than re-deriving it, so a change here flows into the
// test and a drift turns it red.
func LevelCell(level config.MetadataLevel) string {
	if s := level.String(); s != "" {
		return s
	}
	return "top-level"
}

// defaultCell carries the SoT default token verbatim, emitting a single space
// for an empty default so the markdown cell is well-formed. It performs NO
// metadata logic: the SoT already encodes the representation convention (blank /
// auto / [] / shared / scalar), so this never re-defaults or re-types a token.
func defaultCell(def string) string {
	if def == "" {
		return " "
	}
	return def
}

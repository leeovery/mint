# mint

mint as it stands, by area. Each point names the decisions behind it, and an open point names its question; the detail and the reasons stay in the record: `ledger show <id>`.

The decisions came across from Agentic Workflows on 13 Dec 2026, replayed from its event stream. Eight decisions of Lee's restate what the Rail's design and the later units' specs settled, replacing the decisions they overtook. Ten of Claude's, which Lee agreed with the rest of the record, say what was built outside any settled doc, and replace what they overtook too.

## Release

- mint is one Go binary that cuts releases, in place of the release scripts copied across Lee's projects; each project keeps a `release` shim that runs it (D1, D3, D5, D7).
- Every external command runs behind one runner, and every git mutation retries a held lock and clears a stale one (D4, D102).
- Its commands are `mint <verb>`: `release` with its `regenerate`, `commit`, `init`, `setup`, `agent` and `version` (D9, D153, D918).
- A release runs in order: the version, preflight, the `pre_tag` hook, the notes and their review, record, the atomic tag and push, then publish and `post_release` (D13, D913).
- An attended release asks twice: the version first, then whether to release with the notes; `-y` accepts both (D913, D112, D113).
- The version comes from the highest strict `X.Y.Z` tag under `tag_prefix`, `0.0.0` with none; `-p`, the default, `-m` and `-M` bump it, and `--set-version` sets a higher one (D17, D18, D20, D21, D24, D25, D26, D28).
- Preflight fetches tags, then checks the tree is clean, the branch is the release branch, the tag is free here and on origin, the branch is in sync with origin, and gh is signed in when publishing, all before anything changes (D19, D32, D35, D36, D39, D40, D41).
- `--autostash` stashes other work before the run and restores it after, failures included (D37, D38).
- Hooks are shell commands in `[release.hooks]`, at `preflight`, `pre_tag` and `post_release`, run with `sh -c` in the releasable's folder; `pre_tag`'s leftovers are committed as its artifacts; a failure before the push aborts, after it warns (D44, D45, D47, D49, D50, D916).
- An interrupted hook gets SIGTERM and up to 60 seconds before SIGKILL, and a second Ctrl-C forces it (D916).
- Record writes the version file and the changelog section, newest on top, in one bookkeeping commit the annotated tag points at, and makes no empty commit (D30, D91, D93, D94, D99, D100, D101).
- The atomic push is the one point of no return. Before it, an unwind takes back only what mint made, keeping every change of the user's and the exclusion check's answers commit; after it, mint only warns (D15, D16, D103, D915, D624).
- The tag is the record of what shipped and is never rewritten; the changelog and the GitHub release are projections a regenerate can rewrite (D87, D88, D90, D129, D130).
- Publishing goes through a provider driver, GitHub's alone so far; an unknown or undetected provider warns and the release goes out tag and push only (D105, D106, D107, D108, D109).
- A dry run asks nothing, runs no hook and changes nothing. `--from-preview` ships exactly the notes it showed, or refuses; a real run offers notes cached for the same diff, commit text, version and prompt (D121, D122, D914, D926 (Claude's call)).
- `mint release regenerate` rewrites a released version's notes on the GitHub release, the changelog or both, from a source: fresh, the tag, the release, or a notes file. `--all` runs every version oldest first, skipping one it can't regenerate (D133, D143, D144, D912, D736).
- A folder of a monorepo with its own `.mint.toml` is a releasable, released on its own with its own tags, notes, changelog and hooks (D917).
- `.mint.toml` is optional and strict: shared keys at the top, a table for each verb, every default compiled in (D160, D162, D163, D404, D910).
- mint's own releases are signed, notarised and shipped through press from Lee's Mac (D919).
- Open: where a regenerated version's missing changelog section goes (Q166); plain's heal line after a failed publish (Q167); a publish that hits GitHub's rate limit (Q168); checking `version_pattern` at load (Q169); what a failed `pre_tag` leaves in the tree (Q190); plain's `--all` summary ahead of the changelog push (Q192).

## Notes

- One notes body serves the tag, the changelog and the GitHub release, byte for byte (D52, D363, D232).
- The notes come from the diff since the last release, by path, with exclusions taken out (D53, D55, D63), and the commit text over the same range as the account of what each change was for, the diff deciding what shipped (D922). Every call carries it after the Change Map, at most a quarter of the cap, mint's own commits left out (D923 (Claude's call), D924 (Claude's call), D925 (Claude's call)).
- The body comes from the first that applies: `--notes-file`, `Initial release.`, the maintenance line for an empty diff, the commit-subject list under `--no-ai`, then the AI (D908, D640).
- The default format is headline-first: a one-sentence headline where one body of work leads, then sections in a fixed order from 💥 Breaking to 🔒 Security, a bullet for each change users meet (D906, D815, D827, D853, D857, D864).
- A release with nothing users meet gets one maintenance line (D868).
- The Change Map rides in every call as a check on coverage, never a ranking (D906, D877).
- `[release].context` adds to mint's prompt, and `[release].prompt` replaces it (D85, D839).
- Every call's prompt is capped by `max_prompt_bytes`. A release over it is written in parts and merged, at most four calls at once, a part the model finds too large halved (D907, D572, D578, D645, D652, D683).
- Before the AI writes, an exclusion check asks it which changed paths don't belong in the notes, and at a terminal asks about each; the answers go into `[release]`'s `diff_exclude` or `diff_keep`, committed (D598, D599, D611, D614, D615, D620, D920).
- Exclusions are git pathspec globs: release notes leave out the shared and `[release]` lists, `CHANGELOG.md`, `.mint.toml`, the `release` shim but never a folder of that name, and a plain `version_file`, and nothing else (D591, D60, D595, D910, D928, D929 (Claude's call)).
- When the AI fails, mint asks it whether the call was too large. Then `on_notes_failure` decides: `abort` offers the commit-subject list, the editor or an abort at a terminal, and next moves otherwise; `fallback` ships the commit-subject list (D661, D671, D703, D704, D705, D907).
- A chunked run that fails saves its finished part notes outside the repo, to release with `--notes-file` (D697, D698, D725).
- At the review gate `r` writes the notes again with a nudge; on chunked notes it runs only the merge again (D117, D761).
- The AI's own output shows under a failure (D504, D510).
- The notes are held to a bar measured on real releases, judged blind, beside the read by eye (D881).
- Open: an agent writing the notes to mint's standard (Q165); plain naming the commit-subject list under `fallback` (Q191); whether the runner and the transport are safe for the chunk calls' concurrent use (Q124).

## Output

- Two modes: pretty at a terminal, plain when piped or under `--plain`, chosen from stdout alone (D171, D175, D176, D177, D179).
- Pretty is the Rail: a header, then stage nodes on a rail between two stations, redrawn live, with questions answered at a keypress and remedies under next (D904).
- A run's time is its work, and a running stage reads against its typical time (D905).
- Plain prints terse lines, never animates, and marks off the notes (D228, D229, D231, D238).
- Narration goes to stdout, failures and warnings to stderr too; a warning is a `!` node on the Rail and a `{label}: WARN - {message}` line in plain; mint exits 0, 1 or 2 (D184, D185, D186, D904).
- The engine emits events to one Presenter, the only output surface, and tests assert the events (D187, D188, D190, D191, D193).
- `-y` skips the questions and keeps the styling; a question with no terminal and no `-y` fails loud (D201, D208).

## Commit

- `mint commit` writes a Conventional Commits message from the diff to be committed, and commits once it's accepted; nothing is staged or committed before (D254, D269, D276, D281, D282).
- `-a` stages tracked changes and `-A` everything, never both; `-p` pushes after (D273, D274, D275, D305).
- It asks `Commit this message?`, with `y`, `n`, `e` and `r`, unless `-y` (D301, D302, D303, D304, D904).
- With no AI message, the editor opens on an empty one: saving accepts, an empty save aborts, and an unattended run fails (D286, D287, D291, D296, D298, D583).
- A repo's first commit is offered `Initial commit` without the AI (D921).
- A failed push keeps the commit and warns with git's own error (D306, D308, D309).
- Its preflight needs only a repo and something to commit (D310, D311, D312, D313).
- `[commit]` has its own `context`, `prompt`, `ai_command`, `timeout` and `diff_exclude` (D317, D910).

## AI

- Every AI call goes through one transport, blind to its content: prompt in, body out, one retry on bad content, a cancel passed straight through (D525, D526, D524, D339).
- `ai_command` and `timeout` resolve each verb's value, then the shared one, then the shipped default (D379, D380, D395).
- The default command is a lean `claude -p --model sonnet`, so no CLAUDE.md reaches mint's calls (D909, D551, D556).
- `ai_command` splits by POSIX quoting, with no shell (D560, D567, D568).
- A release-notes call gets 180 seconds an attempt and a commit-message call 60; `timeout = 0` means no limit (D909, D399).
- Open: whether setup writes a higher timeout for a slow model (Q94).

## Setup

- `mint init` writes a bare `.mint.toml` and the `release` shim, never over a file without `--force`; in a folder below the root it sets up a releasable (D911, D167, D917).
- `mint setup` prints a guide for an AI agent, self-contained and matched to the installed version: the eight-step procedure, the etiquette, the minimalism and the config reference from the metadata table (D435, D439, D444, D459, D465, D918).
- The agent proposes, explains and asks before writing, adds a key only to change a default, and removes nothing without permission (D481, D488, D489, D491, D494).
- `mint setup` asks who releases and has the agent point CLAUDE.md at `mint agent`, which prints the guides for releasing and committing (D918).
- Open: an AI scan for `diff_exclude` during init (Q93); a skill wrapper around the setup guide (Q95).

# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.8.0] - 2026-12-18

✨ Added
- The notes review now points out what the notes may have missed — the paths your exclusions left out when the notes are the maintenance line, and a breaking change listed on a version too small for it, with the version it calls for.
- Aborting a review that lists a breaking change on too small a version offers the release command for the version it calls for as the next move.
- Exclusion suggestions name the first three commits that changed the files they would leave out, oldest first, and how many more there are.
- With `-y`, what the review would have pointed out prints as warnings instead, including for each version of `regenerate --all`.

🔧 Changed
- The exclusion check no longer treats files a project ships for its users, such as a reusable workflow, an action or a template, as tooling to leave out of the notes.
- The setup guide now recommends listing shipped files that read as tooling under `[release].diff_keep`.

## [0.7.0] - 2026-12-18

Where the release branch takes no pushes, the exclusion check's answers can now be written to `.mint.toml` once the run is over.

🔧 Changed
- With `push_branch = false`, an attended run asks at the end whether to write the exclusion check's answers to `.mint.toml` (nothing is committed) — a no, an interrupt, or a changed or autostashed `.mint.toml` shows each changed key whole instead of writing it.
- Keys shown for `.mint.toml` now list a key with several entries one entry per line, so they never run past the terminal edge, and plain output marks them `UNWRITTEN` instead of `LAND`.
- The exclusion check's line under its node now says the answers are not written yet and are asked about at the end, instead of saying they apply to this release only.
- Release notes for very large releases keep every fact when parts are merged, and no longer claim a change reaches "all" or "every" item when it does not.
- The ahead-of-origin refusal under `push_branch = false` now names the setting and no longer tells you to land commits by pull request.

## [0.6.0] - 2026-12-17

✨ Added
- `[release] push_branch = false` for a release branch that takes changes only by pull request — a release makes no commit on the branch and pushes just the tag, then publishes as usual.
- With `push_branch = false`, exclusion-check answers apply to that release only and mint prints each changed `[release]` key at the end, to set by pull request.

🔧 Changed
- With `push_branch = false`, preflight refuses a branch ahead of origin, and a `pre_tag` hook that leaves committable files in the releasable's folder fails the release, naming them.
- The release plan lists `commit bookkeeping` only when the release can record a file — with the changelog off and no version file it reads `plan: tag vX.Y.Z`.
- "1 commit behind/ahead" messages now read in the singular.

🐛 Fixed
- A literal `[release].context` that is very long, or runs on past a file such as `README.md/and more`, no longer fails with "file name too long" — it is read as text.
- A second Ctrl-C right as a hook starts can no longer miss the hook and leave it running.

## [0.5.2] - 2026-12-16

🔧 Changed
- Release notes now leave out the `release` shim that `mint init` writes, whatever steps you've added to it — a shim-only change gets the maintenance line, and a folder named `release` stays in the notes.

## [0.5.1] - 2026-12-14

🔧 Changed
- AI release notes now read only commits that touched files the notes diff covers — commits touching only excluded paths (like tests or tool folders) no longer reach the AI.
- Pull-request merges are read for notes only when they're on the released branch and brought in changes the diff reads, so merge messages are included or dropped consistently.

## [0.5.0] - 2026-12-14

The AI now reads commit messages alongside the diff, so release notes capture why each change was made.

✨ Added
- Release notes are written from the commit messages as well as the diff — the AI sees why each change was made, and leaves out anything a message describes that the code doesn't bear out.
- Commit messages are trimmed to fit a quarter of `max_prompt_bytes`, falling back to subjects alone and then to none, so large releases still work.

🔧 Changed
- Cached notes are now keyed on the commit messages too — rewording a commit means fresh notes are written rather than old ones reused.
- `--from-preview` also checks that commit messages are unchanged since the dry run, and refuses with a clear reason if one changed.

💥 Breaking
- Dry-run previews saved by an older mint are refused by `--from-preview` for AI notes — run the preview again with `--dry-run`.

## [0.4.0] - 2026-12-04

Release one folder of a monorepo on its own, with its own tags, notes, changelog and hooks.

💥 Breaking
- The `release` shim from an older `mint init` passes no `--releasable`, so moved into a releasable's folder it is refused from the repo root — delete it and run `mint init` in that folder (without `--force`), or change its last line to `exec mint release --releasable "$(dirname "$0")" "$@"`.
- Once a repo tracks a `.mint.toml` below the root, the repo root no longer releases on its own — run mint in one of the releasables, or pass `--releasable`.

✨ Added
- Releasables: a folder with its own `.mint.toml` releases alone, tagged `<folder>/vX.Y.Z` (such as `apps/web/v1.4.0`), with its own changelog, version file and hooks.
- `--releasable DIR` on `mint release` and `mint release regenerate` picks the releasable, defaulting to where mint runs; printed rerun and regenerate commands carry it.
- Release notes for a releasable read only its folder, following files moved in or out, and its commit-subject list covers the commits that touched it.
- `mint init` in a subfolder sets up a releasable, refusing nesting and shared tag prefixes and warning when the root stops releasing on its own.
- Hooks run in the releasable's folder and get `MINT_RELEASABLE` set to it (`.` for a repo released whole).
- A releasable's clean-tree check, `--autostash` and `pre_tag` artifact commit cover only its folder, so work elsewhere in the repo never blocks or joins the release.
- A warning names files outside the releasable that change while the `pre_tag` hook runs; mint leaves them untouched.
- Cached notes, dry-run previews, stage timings and saved part notes are kept separately for each releasable.
- In a releasable whose tag prefix ends in `v`, a lone `v` names a version (`v1.4.0` means `apps/web/v1.4.0`) for `--set-version` and `regenerate`.
- A `fresh` regenerate refuses versions tagged before the releasable's folder existed, naming them and pointing to the `tag` or `release` source.
- `mint setup` guide teaches agents how to configure a repo with releasables.

🔧 Changed
- Paths in a releasable's `.mint.toml` (`version_file`, `prompt`, `context`, `diff_exclude`, `diff_keep`) are relative to its folder, and absolute, `..` or repo-root-spelled paths fail at load.
- A `[commit]` table in a releasable's `.mint.toml` is refused; `mint commit` reads only the root's file.
- The release shim now passes `--releasable` with its own folder, so it releases its releasable from anywhere in the repo.
- Exclusion answers are recorded in the releasable's own `.mint.toml`, and messages and next-step hints name that file.

🐛 Fixed
- `mint release regenerate` no longer silently drops arguments after `--`; extra positionals are now a usage error.

## [0.3.0] - 2026-12-01

Release timing estimates: see how long each stage of a release usually takes while it runs.

✨ Added
- Typical stage times on the release rail — a running stage shows its time against how long it usually takes in this repo, and the plan projects the whole run's total.
- Per-repo history of stage times, kept in your user cache directory and built up from your own releases, with no history shown until a stage has run.
- Preflight is timed when a preflight hook runs, with its time shown on success or failure.
- Homebrew formula for installing mint on macOS.

🔧 Changed
- A run's reported time now counts only mint's work — time spent on questions, typed lines and the editor is left out, in release, commit and regenerate runs alike.

🐛 Fixed
- An exclusion check cancelled by an interrupt is no longer treated as an answered check.

## [0.2.10] - 2026-12-01

✨ Added
- `mint agent` prints the guide an AI agent reads before releasing or committing with mint — `mint agent release` and `mint agent commit` cover each, matched to the installed version.
- `mint release --from-preview` ships exactly the notes the last dry run showed — it refuses, saying why, if the code, version, prompt or commits changed since.
- Hooks receive `MINT_NOTES_FILE` with the absolute path of the `--notes-file` — a hook that refuses untracked files can leave it out.

🔧 Changed
- Interrupting a release (Ctrl-C, `kill`, or a closed terminal) now gives a running hook a minute to stop after `SIGTERM` — a second press forces it to stop.
- `mint setup` now asks who should release the repo, records the answer in `CLAUDE.md` or `AGENTS.md` with a pointer to `mint agent`, and checks for the `./release` shim — run it again after upgrading to bring a repo up to date.
- A dry run always has the AI write fresh notes, and cached notes no longer expire — a real run offers the latest cached notes while the diff, version and prompt still match.

## [0.2.9] - 2026-11-15

🔧 Changed

- Attended releases now drop `[release]` `diff_exclude` and `diff_keep` entries in `.mint.toml` that match no file at HEAD or the last tag — the cleanup is committed with the release's path answers and named in a line of output, even when no pause asked anything.

## [0.2.8] - 2026-11-15

🔧 Changed
- Setup guide now says that steps needing the terminal before mint starts, such as unlocking the keychain for a signing step, belong in the `./release` shim rather than a hook, and that mint never rereads the shim and `mint init` leaves it alone unless run with `--force`.

## [0.2.7] - 2026-11-15

🐛 Fixed

- Release sign-in check no longer fails when an unused, inactive GitHub login is broken — it now checks only the account `gh` will actually use.

## [0.2.6] - 2026-11-04

🐛 Fixed

- The rail output now draws a connecting line below a rule, so rows after it no longer run together.

## [0.2.5] - 2026-11-02

🔧 Changed
- Release progress display no longer shows a waiting stage's plan text — waiting stages stay blank, and a dry run reports what a real run would have done at each stage it skipped.
- The "checking for files that don't belong in the notes" step now shows its own progress line while it runs, in both the rail and plain output.

🐛 Fixed
- The point of no return is now marked as crossed when the push starts and taken back if it fails — the progress display no longer shows it crossed after a failed push.
- The progress rail no longer shifts rows up and down as the run advances past the reach of the run.

## [0.2.4] - 2026-11-02

🔧 Changed
- Hook stages in the release plan now show as "pre-tag" and "post-release" in the stage-name column, instead of the raw config keys.

## [0.2.3] - 2026-11-02

🔧 Changed
- The "point of no return" line is now drawn entirely in the accent colour once the run has crossed it, instead of only its marker.

## [0.2.2] - 2026-11-01

Failed releases now back out cleanly without touching your own work.

✨ Added
- `mint commit` on a repo with no commits proposes `Initial commit` at the review gate with no AI call — press `r` to ask the AI for a message instead.
- Clear failure when the commit editor can't be opened — says why there is no message and no editor, and offers ways on (set an editor, or commit with your own message).

🔧 Changed
- Release unwind now restores only what mint wrote or staged (changelog, version file, `pre_tag` artifacts) and keeps every change you made while it ran, staged or not — where you changed a file mint's commits touched, git refuses the reset and mint says what to run.
- Release and changelog-regenerate commits now take only mint's own files — anything else you have staged stays staged and out of the commit.
- Editor commands with quotes, such as `'/path/Sublime Text.app/subl' -w`, are now split like a shell would, with no shell run.
- A commit that lands with the index left behind it now warns with the command to match the index, instead of failing the run.

🐛 Fixed
- Release no longer overwrites changes you make to `CHANGELOG.md`, the version file or `.mint.toml` while it runs — it stops before writing and tells you to commit or stash them.
- `version_file` now matches the file's case as git tracks it on case-insensitive filesystems, so the release commit includes it.
- Ctrl-C during a command mint runs no longer gets misread as that command failing.
- The `r` prompt in plain mode now ends its line properly when input is piped or ended with Ctrl-C/Ctrl-D, so later output no longer joins the prompt row.

## [0.2.1] - 2026-10-30

🔧 Changed
- Exclusion check answers now show as "✓" when excluded or "–" (dimmed) when kept, in place of the question, with the reason shown after the answer.
- While an exclusion question is waiting for your answer, a branch line now joins it to the rail.
- Actions mint took, such as commits made, saved-notes messages and what an unwind undid, now show in the normal colour instead of dimmed.

🐛 Fixed
- Exclusion answers given after their stage has scrolled away now hang under the rail instead of appearing as a separate row.

## [0.2.0] - 2026-10-30

Mint's terminal output is redrawn as a live progress rail that shows every stage of a release, commit or regenerate run as it happens.

✨ Added
- Live "rail" display for `mint release`, `mint commit`, `mint release regenerate` and `mint init` — a header, a start and end station, a node per stage with a spinner and timings, and a plan of upcoming stages with the point of no return marked.
- `mint commit` shows what it will commit up front (files and lines added and removed) and gives staging, commit and push their own rows.
- Single-keypress answers for regenerate's Source and Target questions — press the first letter instead of typing the word.
- A failed or skipped step now lists the exact commands to run next, such as re-releasing with your saved part notes, `--no-ai`, or `on_notes_failure = "fallback"`.
- `mint --version` and `mint version` honour `--plain` to print the bare value.
- When publishing a regenerated release fails after the changelog is pushed, the notes just pushed are saved to a file and a ready-to-run `--notes-file` command is given to retry.

🔧 Changed
- `gh` sign-in is now checked during preflight, before any hook, AI notes or commit, instead of just before tagging.
- The notes exclusion check now says up front how many suggestions it flagged, and a dry run previews each exclusion question without asking it.
- Typing ahead while mint works no longer answers a question it hasn't asked yet.
- The final end-of-run line now says what the run left behind when it stopped short, such as "back where it started · nothing pushed".
- Failures from git and `gh` show their own error output beneath the failed row, including push, tag and commit failures.

🐛 Fixed
- Ctrl-C at a question or typed prompt now ends the run cleanly and says it was interrupted, instead of leaving no explanation.
- A cancelled run no longer reports a missing tag, branch sync or `gh` sign-in during preflight.

## [0.1.2] - 2026-10-28

🔧 Changed
- The post_release hook now shows a live spinner while it runs — long post-release builds, notarization or uploads no longer look stalled, and a failure prints a warning in place of the spinner.

🐛 Fixed
- Empty hook values (`""`, `[]`, or only empty strings) are now treated as an unconfigured hook — no run, no "skipped" report in dry-run, and no stray artifact-commit check for pre_tag.

## [0.1.1] - 2026-10-25

Release notes now open with a one-sentence headline naming the release's main piece of work, followed by fixed sections led by 💥 Breaking.

✨ Added
- Release notes open with a plain one-sentence headline when the release has a main piece of work — omitted for releases of small unrelated changes.
- 💥 Breaking section in the notes for changes that stop existing use working, saying what breaks and what to do instead.

🔧 Changed
- Notes list each change once, in fixed section order, with the changes users meet most at the top of each section.
- Notes cover only what users meet — CI, tests, internal refactors and docs-only edits are left out, and a release with nothing user-facing ships the maintenance line.
- Changes are placed against the previous release — something new stays Added even if it was fixed along the way, and Fixed means it was broken before.
- Big releases write the headline once, in the merge step, from every part's notes rather than per part.
- A part with nothing for the notes now returns a single line saying so instead of an empty reply, and the merge ignores those lines.

## [0.1.0] - 2026-10-21

✨ Added
- Releases too big for one AI call are now written in parts and merged into a single set of notes — no setting needed.
- If the model rejects a call as too large, mint retries it in smaller parts and suggests a `max_prompt_bytes` that works.
- Before writing notes, mint asks the AI which changed files don't belong in them (specs, design docs, test fixtures) and lets you exclude or keep each one, remembering your answers in `.mint.toml`.
- `mint release --notes-file P` and `mint release regenerate --notes-file P` — release with finished notes from a file, no AI involved.
- When the AI fails to write notes, an attended release now offers the commit subjects, writing the notes in your editor, or aborting; unattended runs stop with next-step suggestions.
- Part notes from a failed chunked run are saved to a file you can tidy and release with `--notes-file`.
- `[release].diff_exclude`, `[release].diff_keep` and `[commit].diff_exclude` — exclude paths from release notes or commit messages only, on top of the shared list.
- `max_prompt_bytes` — a per-call size cap on the prompt sent to the AI.
- Regenerating with `r` on chunked notes re-merges the existing part notes instead of rereading the whole diff.
- `ai_command` now understands shell-style quoting, so arguments with spaces or empty values work.
- Dry runs now show where each exclusion question would be asked, and cached notes are reused across runs within an hour.

🔧 Changed
- The default AI command now runs Claude Code in a lean mode with no CLAUDE.md, skills, plugins, hooks, MCP servers or tools — each call carries only mint's prompt.
- The default AI timeout is now 180 seconds for releases and stays 60 for commits.
- Release notes now always exclude `.mint.toml` as well as `CHANGELOG.md`.
- The `pre_tag` hook now runs before the notes are written, so the notes reflect what it produces.
- Commit messages fall back to your editor when the prompt exceeds `max_prompt_bytes`, and the AI's own error output is shown when a call fails.
- The non-AI release body is now always the commit-subject list (or the maintenance-release line when empty), with mint's own answers commits left out.
- Annotated release tags now keep the notes byte-for-byte, including `#` headings and trailing whitespace.
- `mint init`, `release` and `commit` now reject stray positional arguments instead of silently ignoring later flags.
- `mint init` now reports why it stopped when it fails.
- Unwinding a failed or aborted release keeps your exclusion answers committed on the starting commit.
- A `--notes-file` inside the repo is kept out of the clean-tree check, stash and release commits.

🗑️ Removed
- `max_diff_lines` is replaced by `max_prompt_bytes`; setting the old key now fails with a message saying what replaced it.
- `[release].fallback` is removed; hand-written notes go in with `--notes-file`.

🐛 Fixed
- Regenerating with `--all` no longer wipes `CHANGELOG.md` when no tags match the prefix.
- Diffs are no longer corrupted by color or external-diff settings in your git config.
- The regenerate changelog commit no longer sweeps in staged edits to an in-repo notes file.

## [0.0.11] - 2026-06-18

✨ Added

- `--dry-run --autostash` now previews a release against a dirty working tree — the real stash is skipped entirely and the clean-tree gate is bypassed for that combination, so the repo remains byte-for-byte unchanged while the preview still completes.

🔧 Changed

- A dirty-tree dry run without `--autostash` still aborts at the clean-tree gate — the bypass is conditioned on `--dry-run` and `--autostash` together, never `--dry-run` alone.

## [0.0.10] - 2026-06-17

🐛 Fixed

- AI failure output now shows Claude's actual message (e.g. "Prompt is too long") in the failure block instead of a bare generic error.
- Notes failure messages collapse to a single concise phrase instead of rendering the full nested error chain.

## [0.0.9] - 2026-06-17

🔧 Changed

- Commits whose every changed file matches a `diff_exclude` glob now open the editor for a human-written message instead of failing with "nothing to commit" — the excluded files still get committed.
- The empty-staging preflight no longer consults `diff_exclude` — it answers only whether `git commit` would create a commit, leaving exclusion logic solely to the AI diff step.

## [0.0.8] - 2026-06-17

🔧 Changed

- `.mint.toml` trimmed to active settings only, directing readers to `mint setup` for the full key reference — removes the commented-out defaults that duplicated the built-in documentation.
- Added a `pre_tag` hook that runs the full build/vet/test/lint suite before the irreversible tag-and-push, replacing the missing pre-release CI gate.
- `diff_exclude` updated to also ignore `.github` trees in release-notes diffs.

## [0.0.7] - 2026-06-17

✨ Added

- `mint setup` now emits a self-contained overview of every mint command, the commit model, and the AI transport contract — the agent no longer needs to consult the README.

🔧 Changed

- The setup guide no longer refers the configuring agent to mint's README; step 2 of the procedure routes it to the guide's own sections, which are version-matched to the installed binary.

## [0.0.6] - 2026-06-17

✨ Added

- `mint setup` — a new command that prints a version-matched AI-assisted configuration guide to stdout, usable from any directory without a git repo.
- Config-metadata source of truth (`config.MetadataRows()`) — a single in-binary, drift-tested table of every config key, its level, compiled default, and description, enforced against the schema by a bijection test that fails the build on any mismatch.
- `internal/setupguide` package — renders the setup guide from the config-metadata SoT, with stable section markers (`<!-- mint:section:NAME -->`) so structural tests key on anchors rather than prose.
- `internal/configtest` package — a shared test-support seam for indexing the config-metadata SoT by `(level, key)` pair, consumed by both `config_test` and `setupguide_test`.

🔧 Changed

- `mint init` now writes a minimal `.mint.toml` — an empty body plus a short header pointing to the GitHub docs and `mint setup` — instead of the previous commented template with every key shown at its default.
- The README's Configuration section now documents every key in per-key reference tables and describes the minimal generated file rather than reproducing the old annotated template inline.
- `DefaultMaxDiffLines` is now an exported constant so the config-metadata SoT and other derivation sites can reference it without re-typing the literal.

## [0.0.5] - 2026-06-15

✨ Added

- New `--source release` option for `mint release regenerate` — reads the existing published GitHub release body verbatim, making it easy to backfill a `CHANGELOG.md` from releases you already have.

🔧 Changed

- `--reuse` and `--fresh` flags replaced by a single `--source <fresh|tag|release>` flag — `--source tag` is the equivalent of the old `--reuse`, and `fresh` remains the default.
- Source and target axes are now fully independent — any source (`fresh`, `tag`, `release`) can write any target (`release`, `changelog`, `both`); the old constraint that `--reuse` implied `--target release` is removed.
- `--target` is now required with `-y` for every source, not just `fresh`; no source has a safe default surface to guess unattended.
- A skipped version with no recorded changelog section is silently omitted from the rebuilt file rather than aborting the entire batch — fixes a bug where one body-less version in a `--all` run discarded every other regenerated section.
- Post-push publish failure heal message updated to `regenerate --source tag`.

## [0.0.4] - 2026-06-15

✨ Added

- `mint regenerate` now displays the generated notes before the review gate — previously the "Use these notes?" prompt could appear over a blank preview.

🔧 Changed

- The plan block no longer adds a double blank line when it follows the brand header directly — the extra gap is collapsed to a single blank.

🗑️ Removed

- Deleted the internal design handoff document and skills lock file, which were development artifacts no longer needed in the repository.

## [0.0.3] - 2026-06-14

✨ Added

- Per-verb `ai_command` and `timeout` overrides — set `[release].ai_command`, `[release].timeout`, `[commit].ai_command`, or `[commit].timeout` to repoint either key for one verb without affecting the other.
- `timeout` config key (integer seconds) — sets the per-attempt AI deadline at the shared top level or per verb; `0` disables the deadline entirely for operators running slow or local models.

🔧 Changed

- Default `ai_command` is now `claude -p --model sonnet` — the model is pinned so zero-config behaviour is predictable regardless of which model your Claude CLI defaults to.
- Per-attempt AI deadline defaults to 60 seconds and is now configurable; a timeout is fatal and never retried (the single retry covers bad content only).
- Setting `timeout = 0` disables the per-attempt deadline entirely — the AI call runs unbounded, which is a deliberate operator choice that overrides mint's "fail loud, never hang" posture.
- `diff_exclude` default in the scaffold is now shown as `[]` with a descriptive comment; mint's own workflow artifact directories are excluded in the project's own `.mint.toml`.

## [0.0.2] - 2026-06-13

✨ Added
- Confirm the version and bump before any work begins — a real release now opens with a "Release v1.3.2 → v1.4.0 (minor)?" gate that aborts cleanly with nothing to unwind.
- Single-keypress review gates — press y/n/e/r to decide with no Enter, Esc to decline, and Ctrl-C to abort cleanly.
- The release-notes cache is shared across runs and offers to reuse a matching note from a prior dry run, so an unchanged diff skips the AI on the next real run.

🔧 Changed
- The release notes prompt now asks for concise one-line bullets per change with no TL;DR, so changelogs read at a glance.
- Dry runs are pure previews — they show the version, plan, and notes, prompt for nothing, and end with a clear "no changes made" line.
- Review gates now spell out their consequence — accepting the final release gate reads "[y] release", not a vague "accept & proceed".
- Pretty output was redesigned flush-left with a dim gutter for notes, a one-line hotkey bar, animated activity spinners, and per-stage narration of what each step did.
- The note cache now lives under your user cache directory instead of a `.mint/cache` folder inside the repo, so no project is polluted with an in-repo cache.
- A spinner now animates while the AI writes a commit message, with a clear note when it falls back to your editor.

🐛 Fixed
- Failures no longer print twice when stdout and stderr share a terminal.
- A first-time release with an empty cache no longer prints a misleading "diff changed since dry-run preview" notice.
- The AI prompt now repeats the output contract after the diff, stopping the model from prefacing notes or commit messages with stray narration.


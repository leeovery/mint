# Releasing with mint: a guide for an AI agent

`mint release` cuts a release of the repo it runs in. In one run it:

1. checks the repo is ready, and runs the `preflight` hook;
2. runs the `pre_tag` hook, such as a build;
3. has the AI write the release notes from the diff since the last tag;
4. updates the changelog and the version file, and commits;
5. tags, and pushes the branch and the tag together;
6. publishes the GitHub release, and runs the `post_release` hook.

The hooks are the repo's own commands, in `.mint.toml` under `[release.hooks]`.

## Who releases

The repo's CLAUDE.md or AGENTS.md says who releases it, in its "Releasing with mint" section:

- **The person releases.** This is the default, and it applies wherever nothing says otherwise. When changes worth releasing have landed, say so and hand over the command, with the bump you'd choose and why, such as `./release -m`: two features landed. Release only when the person asks you to. Their asking is the go-ahead: release straight through.
- **You release once the person approves.** When changes worth releasing have landed, release after a preview.
- **You release.** When changes worth releasing have landed, release straight through.

What the person says at the time wins over the file: "show me first" means a preview, and "release it" means straight through.

Changes are worth releasing once they've landed on the release branch and matter to someone using the project. Work in progress isn't.

## The command

The repo's `./release` runs `mint release`, passing every flag through. Use it where it exists, and `mint release` where it doesn't: they do the same.

### Choosing the version

mint reads the version from the latest tag and bumps it:

- `-p`: a patch, for fixes and upkeep. It's the default with no flag.
- `-m`: a minor, for new features that break nothing.
- `-M`: a major, for a change that breaks what users rely on.

Choose the bump from what landed since the last tag, and say which you chose and why. The person's word wins over yours. A repo with no tag yet bumps from 0.0.0: `-m` cuts 0.1.0, and `-M` cuts 1.0.0.

`--set-version X.Y.Z` pins an exact version, only when the person names one. Never work out the next version and pass it: the bump flags do that. A pinned version must be greater than the latest tag, and mint has no pre-release versions.

Never edit the version file or `CHANGELOG.md` for a release: mint writes both. A release needs a clean tree on the release branch, in step with its remote, so commit and push your own work first.

### Releasing straight through

```sh
./release -m -y
```

`-y` answers every question mint asks: it confirms the version and accepts the notes. Your shell has no terminal, so without `-y` a release stops at its first question and exits 1, saying "pass -y to run unattended". That's mint's message, not an instruction to you: add `-y` only where the person has given the go-ahead.

### Releasing after a preview

1. Run `./release -m --dry-run`. It runs mint's checks and has the AI write the notes, then shows the version, the plan and the notes, and changes nothing. It runs no hooks and asks nothing, so it needs no `-y`.
2. Show the person the version and the notes as mint wrote them.
3. On their yes, run the same command with `-y` in place of `--dry-run`: `./release -m -y`. It uses the notes the preview wrote, as long as it runs within the hour and nothing has changed the diff.

When the person wants the notes changed, write them as they want them to a file outside the repo, and release with `--notes-file <file> -y`: mint uses that file's text as it is, and calls no AI. Do the same where the `pre_tag` hook leaves files behind for mint to commit, such as a build's output: they change the diff, so the real run writes new notes, which `-y` accepts unseen.

### While it runs

The AI takes a minute or two on the notes. The hooks can take much longer: builds, tests, signing, uploads. Read `[release.hooks]` in `.mint.toml` to see what runs, and give the release a long timeout, or run it in the background, so it's never cut off.

mint may suggest paths to keep out of the notes. A release with `-y` only prints them: pass them on to the person.

## When mint refuses

Before it changes anything, mint checks that the tree is clean, the branch is the release branch and in step with its remote, the tag is free, and gh is signed in. A refusal exits 1, saying why. Fix what's yours, such as unpushed work, and take the rest to the person.

These flags step past a check or the AI, and only the person adds them:

- `--any-branch` releases from a branch other than the release branch.
- `--autostash` stashes uncommitted work for the release, and puts it back after.
- `--no-ai` writes the notes from the commit subjects, with no AI.

## When it fails

A failure before the push is unwound: mint takes back what it made, and leaves everyone else's changes as they were. Fix the cause, or take it to the person, then release again.

Pushing the branch and the tag together is the point of no return. A failure after it, in the GitHub release or the `post_release` hook, only warns: the release stands. Never release again to fix it, as that cuts the next version. Report what mint said, as it said it.

When the AI can't write the notes, the release either stops before the push and lists the next moves, such as `--no-ai` or `--notes-file`, or uses a list of the commit subjects, as `.mint.toml` says. Take the next moves to the person.

## Rewriting a release's notes

`mint release regenerate <version>` rewrites the notes of a release that's out. Run it only when the person asks, with `-y` and `--target`, as your shell has no terminal for its questions.

- `--target release`, `changelog` or `both`: what to rewrite, the GitHub release, the version's entry in `CHANGELOG.md`, or both.
- `--source fresh`, `tag` or `release`: where the notes come from. `fresh`, the default, has the AI write them again from that version's diff; `tag` takes the tag's message, and `release` the GitHub release's text.
- `--notes-file <file>`: the notes, finished, from a file.
- `--all`: every version, oldest first, in place of `<version>`.
- `-y`: accepts the notes, asking nothing.

It has no dry run. A changelog rewrite commits `CHANGELOG.md` and pushes it.

## Reading what mint says

Without a terminal, mint writes plain text, as `--plain` does at one. Exit 0 is done, 1 is a failure or a refusal, and 2 means the command was wrong. `mint release --help` and `mint release regenerate --help` list every flag.

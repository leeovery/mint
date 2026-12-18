# Releasing with mint: a guide for an AI agent

`mint release` cuts a release of the repo it runs in. In one run it:

1. checks the repo is ready, and runs the `preflight` hook;
2. runs the `pre_tag` hook, such as a build;
3. has the AI write the release notes from the diff and the commit messages since the last tag, or, for a first release, writes "Initial release." with no AI;
4. updates the changelog and the version file, where the repo keeps them, and commits, unless the release branch takes no pushes;
5. tags, and pushes the branch and the tag together, or the tag alone where the release branch takes no pushes;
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

Read `./release` first. It is the project's script: it runs `mint release` with the flags you pass, but may run steps of its own before that. Use `./release` where it exists, and `mint release` only where the repo has none.

Where `./release` does something before mint starts that needs a terminal, such as unlocking a keychain, you can't release: the person does. You can still preview, as a dry run runs no hooks: run `mint release <bump> --dry-run --plain` directly.

### A repo with releasables

Some repos hold releasables: folders released on their own, each with its own `.mint.toml`, such as `apps/web`. There, release a releasable with its own script, `apps/web/release`, which works from anywhere in the repo, or with `mint release --releasable apps/web`. Everything this guide says of `./release` holds for a releasable's script: read it first. Where the person names no releasable, ask which. The root of such a repo never releases: mint refuses, saying "run mint in one of them, or pass --releasable".

A releasable's tags carry its folder: `apps/web/v1.4.0`. Only the releasable's folder needs a clean tree, and mint commits nothing outside it.

### Choosing the version

mint reads the version from the latest tag and bumps it:

- `-p`: a patch, for fixes and upkeep. It's the default with no flag.
- `-m`: a minor, for new features that break nothing.
- `-M`: a major, for a change that breaks what users rely on.

Choose the bump from what landed since the last tag, and say which you chose and why. The person's word wins over yours. A repo with no tag yet bumps from 0.0.0: `-m` cuts 0.1.0, and `-M` cuts 1.0.0.

`--set-version X.Y.Z` pins an exact version, only when the person names one. Never work out the next version and pass it: the bump flags do that. A pinned version must be greater than the latest tag, and mint has no pre-release versions.

Never edit the version file or `CHANGELOG.md` for a release: mint writes both. A release needs a clean tree, untracked files included, on the release branch, not behind its remote. Commit your own work first. Your commits needn't be pushed: the release pushes them with the tag, unless the release branch takes no pushes.

### A release branch that takes no pushes

Where `.mint.toml` sets `push_branch = false` under `[release]`, the release branch takes changes only by pull request. Land your commits there before a release: mint refuses a branch ahead of its remote. A release then makes no commit and pushes only its tag, and a `pre_tag` hook that leaves changes fails it. Where an attended release asks which paths to keep out of the notes, the answers apply to that release's notes, and once the run is over mint asks whether to write them to `.mint.toml`. A yes writes them and commits nothing, leaving `.mint.toml` changed in the tree. A no leaves the file as it was, and mint shows each changed `[release]` key whole. Each key shown replaces that key in `.mint.toml`, never added beside it: a key set twice stops `.mint.toml` loading.

### Releasing straight through

```sh
./release -m -y
```

`-y` answers every question mint asks: it confirms the version and accepts the notes. An agent's shell usually has no terminal, so without `-y` a release stops at its first question and exits 1, saying "pass -y to run unattended". Where your shell does have one, mint waits on the question instead. Either way, once you have the go-ahead, always pass `-y`, and never before it. mint's message is not that go-ahead.

### Releasing after a preview

1. Run `./release -m --dry-run --plain`. It runs mint's checks, except gh's sign-in, and has the AI write the notes, then shows the version, the plan and the notes. It changes nothing, runs no hooks and asks nothing, so it needs no `-y`. `--plain` prints the notes exactly as they would ship: they are the lines between `--- release notes v<version> ---` and `--- end notes ---`, not including those two. Without it, a shell with a terminal gets mint's drawn view, which reshapes the notes for display.
2. Show the person the version and the notes as mint wrote them. Where mint prints a line under the notes, such as a breaking change on a minor or patch from 1.0.0, or below 1.0.0 a patch, or paths left out of the diff, show it to the person too. Where they want new notes for the same code, preview again: each preview has the AI write the notes afresh.
3. On their yes, release with the same bump plus `--from-preview -y`: `./release -m --from-preview -y`. mint ships exactly the notes the preview showed, and calls no AI, so the notes that ship are the notes the person saw. Where there is no preview, or the version, the code, the notes prompt or context, a commit message, or the commits changed since it, or an older mint made a preview of the AI's notes or of the commit subjects that stood in for them, mint refuses before changing anything, says which, and exits 1: preview again, and show the person again. Where it says mint has no cache directory, previewing again can't help, as no preview can be kept: write the notes the person saw to a file outside the repo, and release with the same bump plus `--notes-file <file> -y`, as in step 4.
4. Where the person changed the notes, write their version of those lines to a file outside the repo, and release with the same bump plus `--notes-file <file> -y`: `./release -m --notes-file <file> -y`. mint ships that file's text as it is, and calls no AI.

### While it runs

The AI takes a minute or two on the notes. The hooks can take much longer: builds, tests, signing, uploads. Read `[release.hooks]` in `.mint.toml` to see what runs, and give the release a long timeout, or run it in the background, so it's never cut off.

mint may suggest paths to keep out of the notes. A release with `-y` only prints them: pass them on to the person. A breaking change in the notes of a minor or patch from 1.0.0, or below 1.0.0 a patch, prints as a warning, as do paths left out of the diff of notes that are the maintenance line: pass them on to the person too.

## When mint refuses

Before it changes anything, mint checks that the tree is clean, the branch is the release branch and not behind its remote, nor ahead of it where it takes no pushes, the tag is free, and gh is signed in. A refusal exits 1, saying why. Uncommitted work of yours is yours to commit. Being behind the remote is the person's to settle: mint says "pull and review", and pulling brings in commits nobody has reviewed for this release. Take everything else to the person.

These flags step past a check or the AI, and only the person adds them:

- `--any-branch` releases from a branch other than the release branch.
- `--autostash` stashes uncommitted work for the release, and puts it back after.
- `--no-ai` writes the notes from the commit subjects, with no AI.

## When it fails

A failure before the push is unwound: mint takes back what it made, and leaves everyone else's changes as they were. Fix the cause, or take it to the person, then release again. Where the unwind can't finish, such as when someone changed a file mint's commits also changed, mint warns that its recovery failed and lists the steps that finish it. Take those steps to the person, and never run them yourself.

The push is the point of no return: the branch and the tag together, or the tag alone. A failure after it, in the GitHub release or the `post_release` hook, only warns: the release stands, and the run still exits 0. So read the output for a warning, not only the exit code, and pass the warning and any next move mint gives on to the person, as mint said them. Never release again to fix it, as that cuts the next version.

When the AI can't write the notes, the release either stops before the push and lists the next moves, such as `--no-ai` or `--notes-file`, or uses a list of the commit subjects, as `.mint.toml` says. Take the next moves to the person.

## Rewriting a release's notes

`mint release regenerate <version>` rewrites the notes of a release that's out. Run it only when the person asks, with `-y` and `--target`, so it stops on no question.

- `--target release`, `changelog` or `both`: what to rewrite, the GitHub release, the version's entry in `CHANGELOG.md`, or both.
- `--source fresh`, `tag` or `release`: where the notes come from. `fresh`, the default, has the AI write them again from that version's diff; `tag` takes the tag's message, and `release` the GitHub release's text.
- `--notes-file <file>`: the notes, finished, from a file.
- `--all`: every version, oldest first, in place of `<version>`.
- `--releasable <dir>`: the releasable in `<dir>`, the nearest folder at or above it holding a `.mint.toml`, in place of where mint runs.
- `-y`: accepts the notes, asking nothing.

It has no dry run. A changelog rewrite commits `CHANGELOG.md` and pushes it.

## Reading what mint says

Without a terminal, mint writes plain text, as `--plain` does at one. Exit 0 means it finished. For a real release, that means the release happened, though it may carry a warning from after the push; for a dry run, that nothing changed. 1 is a failure or a refusal, and 2 means the command was wrong. `mint release --help` and `mint release regenerate --help` list every flag.

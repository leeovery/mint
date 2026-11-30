# Committing with mint: a guide for an AI agent

`mint commit` has the AI write a Conventional Commits message for the change you're about to commit, then commits it. Write your own commits unless the person asks you to use mint.

## What it commits

- With no flag, what's staged. With nothing staged, it refuses.
- `-a` adds the changes to tracked files, as `git commit -a` does.
- `-A` adds everything, untracked files too, as `git add -A` does.

`-a` takes every change to tracked files, and `-A` every change, the person's included, so use them only when the person asks.

mint stages nothing until the message is accepted, so a refusal or a failure leaves the index as it was.

## Running it

Stage your own files, check that nothing else is staged, then commit them:

```sh
git add <your files>
git diff --cached --name-only
mint commit -y
```

With no flag, mint commits the whole index. Where `git diff --cached --name-only` lists files that aren't yours, ask the person before you commit.

An agent's shell usually has no terminal, so without `-y` mint stops at its review and exits 1. Where your shell does have one, mint waits on the review instead. Either way, once the person has asked you to use mint, always pass `-y`. With `-y` it commits the AI's message as written, unseen: where the person wants to see the message first, write the commit yourself.

`-p` pushes after the commit. When the push fails, the commit stays and mint exits 1 with git's error: fix what git said, and push.

## When it can't

mint stops and exits 1 where it would need a person: the AI fails, the change is too large for one prompt, or every change is excluded from the AI's diff by `diff_exclude`, which leaves the AI nothing to write from. `--no-ai` opens an editor, so it's never for you. Write the commit yourself then.

On a branch with no commits yet, mint commits "Initial commit", with no AI.

## Reading what mint says

Without a terminal, mint writes plain text, as `--plain` does at one. Exit 0 is done, 1 is a failure or a refusal, and 2 means the command was wrong. `mint commit --help` lists every flag.

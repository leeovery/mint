# Glossary

mint's own words, one meaning each.

- **Release:** one version cut by `mint release`: its tag, its notes on every surface, and the commits it makes (D13).
- **Releasable:** a folder that releases on its own: a monorepo's folder holding its own `.mint.toml`, or the whole repo where none is below the root (D917).
- **Shim:** the `release` script a project commits, which runs `mint release` (D5, D7).
- **Point of no return:** the one `git push --atomic` of the branch and tag; before it everything unwinds, after it mint only warns (D15, D16).
- **Unwind:** taking back, before the push, only what mint made in the run (D103, D915).
- **Bookkeeping commit:** the release's one commit of its changelog section and version file, which the tag points at (D99, D100).
- **Hook:** a shell command `.mint.toml` runs at `preflight`, `pre_tag` or `post_release` (D44, D47).
- **Notes:** a release's body, the same bytes in the tag, the changelog and the GitHub release (D52).
- **Headline:** the one sentence above the notes' first section, naming the release's main body of work (D906, D815).
- **Maintenance line:** the notes of a release with no change users meet, or an empty diff (D868, D352).
- **Commit-subject list:** the notes made of the release's commit subjects, for `--no-ai`, `fallback` and the floor's `c` (D908).
- **Change Map:** the summary of where a release's changes landed, in every notes call, a check on coverage (D906, D877).
- **Exclusion check:** the AI call, before the notes, asking which changed paths don't belong in them (D598).
- **Answers commit:** the commit of the exclusion check's answers to `.mint.toml`, the one thing an unwind keeps (D620, D624).
- **Chunked notes:** notes written in parts, one call a part, then merged by one more call (D907, D645).
- **Floor:** where notes the AI couldn't write end up: choices at a terminal, next moves otherwise (D703, D704).
- **Preview:** the notes a dry run showed, which `--from-preview` ships (D914).
- **Source:** where `regenerate` takes a version's notes from: fresh, the tag, the release or a notes file (D912).
- **Target:** what `regenerate` writes: the GitHub release, the changelog, or both (D133).
- **The Rail:** mint's pretty output, each run drawn as a rail of stage nodes between two stations (D904).
- **Plain:** mint's output when piped or under `--plain`: terse lines, no colour or animation (D175, D228).

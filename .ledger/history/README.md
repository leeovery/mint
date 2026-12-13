# History

mint's design documents from before Ledger, as Agentic Workflows left them on its `agentic-workflows-state` branch on 13 Dec 2026, copied word for word. They hold the talk, research and investigation behind the decisions, with every change of mind and dead end. They're frozen: the record check refuses any change to them.

The record is what holds now. Never rely on a history file without checking the record: a point here may since have been replaced or overtaken, and the record says what stands. Much of mint was built after its last Workflows unit, outside Workflows: the Rail, designed in `specs/built/terminal-ui.md`, the release's signing and shipping through press, the preview a dry run keeps, `mint agent`, typical stage times and releasables among them. Each entry replayed from Workflows' event stream names in `said` and `cites` the headings here, or in `specs/built/`, it came from.

Workflows kept the work in units, one folder each. Each unit's spec is in `specs/built/<unit>.md`: the quick fix's is its summary. The rest of each unit is here:

- **`mint-release-tool/`**: the epic mint was first built from. Its four topics are the release tool itself, the CLI's presentation, `mint commit` and the release notes' quality, each with a `brief.md` and its discussion in `log.md`. Its two discovery sessions are in `discovery/`, and the design handoff it started from is in `assets/`.
- **`<unit>/topics/<unit>/log.md`**: every other unit's discussion, or for the notes failure bugfix its investigation, and for token-aware diff sizing the research before it.
- **`<unit>/discovery/session-001.md`**: the discovery session that shaped the unit.
- **`<unit>/seeds/`**: the inbox items a unit was started from.
- **`<unit>/manifest.json`**: Workflows' state for the unit: its type, status, dates and phases.
- **`headline-first-release-notes/`**: also the release notes audit it drew on, in `assets/`, and experiment E1, which ran the notes prompt on 31 real releases, in `topics/headline-first-release-notes/experiments/`: its design, report, rubric, the bodies it judged and the scores.
- **`product/sessions/`**: the one product discovery session Workflows opened, which holds only its header.
- **`inbox/bugs/` and `inbox/ideas/`**: what Workflows' inbox still held. Seven are open questions in the record now; the other four were fixed or built since, and the session file says which.
- **`inbox/archived/`**: inbox items Workflows had already taken up into units.

The record was replayed from Workflows' event stream, `.ledger.jsonl` on the state branch: 903 decisions, 177 findings and 184 questions, each keeping its old id in `origin.was`. The stream's 37 asset events tie an entry to a file here: a decision or finding names the file in its evidence, and a question cites the file's title. Each entry is dated the day its topic's first file entered mint's git history, as the stream dates every event the day Workflows' migration wrote it. Tick's tasks came across to `.tick/tasks.jsonl`. The knowledge records, which Workflows built from the stream, its roadmap and settings stay on the state branch.

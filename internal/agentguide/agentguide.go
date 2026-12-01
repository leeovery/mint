// Package agentguide holds the guides `mint agent` prints: how an AI agent
// working in a repo that releases with mint USES mint, as opposed to
// internal/setupguide, which is how an agent SETS mint up. It is a pure string
// emitter: it performs no filesystem, git or stdout IO, and writing a guide to
// the terminal lives in the cmd layer, as `mint setup`'s does.
//
// The guides ship in the binary for the same reason the setup guide does: they
// match the installed mint, so a repo's CLAUDE.md or AGENTS.md carries only a
// pointer to `mint agent` and who releases the repo, never mint's flags or flow,
// and nothing in it goes stale when mint changes. `mint setup` writes that
// pointer; this package never names a file it would write.
//
// Each topic is its own guide, so an agent about to release reads nothing about
// committing: the bare index names the topics, `release` covers `mint release`
// and `mint release regenerate`, and `commit` covers `mint commit`. The texts
// are embedded markdown rather than Go strings because they are prose dense with
// backticks; the facts they quote from elsewhere in mint are pinned by tripwire
// tests instead of spliced, so a change to any of them turns a test red: each
// verb's flags (in cmd/mint, against its --help), the unattended-gate message,
// the versions a first release cuts, the first release's notes body, the
// behind-remote refusal's "pull and review", and plain's notes delimiters.
package agentguide

import _ "embed"

// The topic names `mint agent <topic>` takes, in the order the index lists them.
const (
	TopicRelease = "release"
	TopicCommit  = "commit"
)

// SectionHeading names the section of a repo's CLAUDE.md or AGENTS.md that says
// who releases it and points at `mint agent`. The setup guide tells the agent to
// write the section under this heading, and to find it there on a later run; the
// agent guides send a reader to it by this name. A test pins that every guide
// naming the section names it alike.
const SectionHeading = "Releasing with mint"

var (
	//go:embed index.md
	index string
	//go:embed release.md
	release string
	//go:embed commit.md
	commit string
)

// Topics returns the topic names in the order the index lists them.
func Topics() []string {
	return []string{TopicRelease, TopicCommit}
}

// Guide returns the guide for topic, or the index for the empty topic, and
// whether the topic exists. An unknown topic returns "" and false, for the cmd
// layer to report as a usage error.
func Guide(topic string) (string, bool) {
	switch topic {
	case "":
		return index, true
	case TopicRelease:
		return release, true
	case TopicCommit:
		return commit, true
	default:
		return "", false
	}
}

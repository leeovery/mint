package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"mint/internal/agentguide"
)

// parseAgentArgs parses the `mint agent [topic]` arguments and returns the topic,
// empty for the index. agent takes no flags beyond the implicit -h/--help: the flag
// set is registered (with its default usage dump discarded) so a help request
// surfaces as flag.ErrHelp, which the cmd layer routes to the curated agentUsage,
// and any other flag is a usage error. Flags may follow the topic as well as lead it
// (`mint agent release --help` asks for help), since stdlib flag stops at the first
// positional, so what follows the topic is parsed again. It takes at most one
// positional, a topic the agentguide package knows; anything else is a usage error,
// so a typo fails loudly rather than printing a guide the agent didn't ask for.
func parseAgentArgs(args []string) (string, error) {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // main prints its own error; suppress flag's default usage dump
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() == 0 {
		return "", nil
	}
	topic := fs.Arg(0)
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		return "", err
	}
	if extra := fs.Args(); len(extra) > 0 {
		return "", fmt.Errorf("agent takes one topic, got %s %s", topic, strings.Join(extra, " "))
	}
	// Guide("") is the index, which only a bare `mint agent` asks for: a topic typed
	// empty is as unknown as a misspelt one.
	if _, ok := agentguide.Guide(topic); topic == "" || !ok {
		return "", fmt.Errorf("unknown agent topic %q (topics: %s)", topic, strings.Join(agentguide.Topics(), ", "))
	}
	return topic, nil
}

// runAgent prints the guide for the topic `mint agent` names, or the index for no
// topic, and returns the process exit code. It shares runSetup's shape: it spawns
// nothing to interrupt and resolves no repo, so it runs from any directory, and it
// writes the guide with a cmd-layer fmt.Fprint to stdout, seam 3's exception for
// curated text, so a pure text emit pulls in no presenter or engine.
func runAgent(args []string, stdout, stderr io.Writer) int {
	topic, err := parseAgentArgs(args)
	if err != nil {
		// -h/--help is a requested action, not a usage error: stdout, exit 0.
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprint(stdout, agentUsage)
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "mint: %v\n", err)
		return usageExitCode
	}

	guide, _ := agentguide.Guide(topic)
	_, _ = fmt.Fprint(stdout, guide)
	return 0
}

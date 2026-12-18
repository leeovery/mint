package engine

import (
	"context"
	"errors"
	"strings"

	"mint/internal/cmdline"
	"mint/internal/config"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter"
	"mint/internal/version"
)

// errFloorAborted is the cause for an abort at the notes floor's choice.
var errFloorAborted = errors.New("aborted at the notes failure")

// attended reports a run at a terminal without -y.
func (d ReleaseDeps) attended() bool {
	return !d.Yes && d.StdinInteractive
}

// asksAtTerminal reports whether the run is offered the notes floor's choice and the
// exclusion check's pauses: it is attended, and a dry run asks nothing.
func (d ReleaseDeps) asksAtTerminal(opts ReleaseOptions) bool {
	return d.attended() && !opts.DryRun
}

// reachesNotesFloor reports whether a notes failure is the notes generation failing,
// which an attended real run answers at the floor's choice and any other run with the
// next moves. A cancel is not a notes failure, and an error notes.ClassifyFailure does
// not know came from outside the generation calls.
func reachesNotesFloor(failure error) bool {
	if errors.Is(failure, context.Canceled) {
		return false
	}
	_, generation := notes.ClassifyFailure(failure)
	return generation
}

// notesFloorMoves are the ways a release that stopped at the floor on failure can
// still go out, then the moves that clear failure's cause. The fallback move shows
// only unattended: at a terminal without -y the real run offers the choice instead of
// stopping. again is the release run again; savedNotes is the path the failed run
// saved its chunk notes to, or ""; releasable is what the run releases, whose
// .mint.toml the fallback goes in.
func (d ReleaseDeps) notesFloorMoves(failure error, cfg config.Config, again rerun, savedNotes string, releasable gitrepo.Releasable) presenter.NextMoves {
	moves := []presenter.NextMove{
		notesFileMove(again, savedNotes),
		{
			Lead:     "Release with the commit-subject list:",
			Command:  again.command + " --no-ai",
			Sentence: "re-run with --no-ai to release with the commit-subject list",
		},
	}
	if !d.attended() {
		moves = append(moves, fallbackMove(releasable))
	}
	return presenter.NextMoves{Stage: "notes", Moves: append(moves, causeMoves(failure, cfg, releasable)...)}
}

// inConfig is where a move setting a key names the file it goes in: in a releasable
// below the root, " in" and the releasable's .mint.toml, as a repo with releasables also
// has a root .mint.toml the releasable never reads; for a repo released whole, nothing,
// leaving the wording it has always had.
func inConfig(releasable gitrepo.Releasable) string {
	if releasable.IsRoot() {
		return ""
	}
	return " in " + releasable.RepoPath(config.FileName)
}

// fallbackMove sets on_notes_failure in releasable's .mint.toml to ship the
// commit-subject list, the move before it, rather than stop: its config line ends the
// rail's lead, where plain's sentence has it mid-way, naming the file only inConfig.
func fallbackMove(releasable gitrepo.Releasable) presenter.NextMove {
	return presenter.NextMove{
		Lead:     "Ship that list whenever the AI fails, under " + releaseTable + " in " + releasable.RepoPath(config.FileName) + ":",
		Command:  `on_notes_failure = "fallback"`,
		Sentence: `set on_notes_failure = "fallback" under ` + releaseTable + inConfig(releasable) + ` to ship the commit-subject list rather than stop`,
	}
}

// regenerateNotesFloorMoves are the ways to put notes on a version already out after
// an unattended regenerate stopped at the floor on failure, again being its regenerate
// run again, then the moves that clear failure's cause. Neither --no-ai nor
// on_notes_failure exists for a regenerate. releasable is what it regenerates.
func regenerateNotesFloorMoves(failure error, cfg config.Config, again rerun, savedNotes string, releasable gitrepo.Releasable) presenter.NextMoves {
	moves := []presenter.NextMove{notesFileMove(again, savedNotes)}
	return presenter.NextMoves{Stage: "notes", Moves: append(moves, causeMoves(failure, cfg, releasable)...)}
}

// rerun is a verb run again, as a next move names it: command carries the run's own
// flags, so pasting it with only the move's change applied runs what the run was
// running, on the same releasable, the same version, branch, stash and dry run.
// releasable is the run's releasableArg, which every other command the run prints carries
// too.
type rerun struct {
	verb, command, releasable string
}

// releasableArg is the --releasable the commands a run prints carry, with its leading
// space: the folder as given, relative to the caller's folder, where the reader pastes
// them, so they find the run's releasable again. A run that found its releasable from the
// folder it ran in needs none, pasted there, and neither does a run on the repo's root, a
// root shim's --releasable ., which leaves a repo released whole printing what it always
// has.
func releasableArg(given string, releasable gitrepo.Releasable) string {
	if given == "" || releasable.IsRoot() {
		return ""
	}
	return " --releasable " + cmdline.Quote(given)
}

// releaseRerun is mint release run again on releasable with the run's own flags: those of
// opts that shape what it releases and from where. -y and --plain are how the run was
// attended and printed, which the reader pasting the move decides afresh.
func releaseRerun(opts ReleaseOptions, releasable gitrepo.Releasable) rerun {
	return releaseRerunPicking(versionFlags(opts), opts, releasable)
}

// releaseRerunPicking is releaseRerun picking its version with versionFlag, with its
// leading space, in place of the run's own version flags.
func releaseRerunPicking(versionFlag string, opts ReleaseOptions, releasable gitrepo.Releasable) rerun {
	command := "mint release" + versionFlag
	for _, flag := range []struct {
		set  bool
		name string
	}{
		{opts.AnyBranch, " --any-branch"},
		{opts.AutoStash, " --autostash"},
		{opts.DryRun, " --dry-run"},
	} {
		if flag.set {
			command += flag.name
		}
	}
	arg := releasableArg(opts.Releasable, releasable)
	return rerun{verb: "release", command: command + arg, releasable: arg}
}

// regenerateRerun is the regenerate of tag to target run again for a --notes-file
// move, which takes the place of the run's source: --notes-file stands in for
// --source, and is refused beside it. releasable is the run's releasableArg.
func regenerateRerun(tag string, target RegenerateTarget, releasable string) rerun {
	return rerun{verb: "regenerate", command: "mint release regenerate " + cmdline.Quote(tag) + " --target " + string(targetChoice(target)) + releasable, releasable: releasable}
}

// versionFlags are the flags that pick opts' version, each with its leading space:
// none for the default patch bump.
func versionFlags(opts ReleaseOptions) string {
	switch {
	case opts.SetVersion != "":
		return " --set-version " + cmdline.Quote(opts.SetVersion)
	case opts.Bump == version.BumpMinor:
		return " -m"
	case opts.Bump == version.BumpMajor:
		return " -M"
	}
	return ""
}

// notesFileMove is the --notes-file route through again: the chunk notes saved at
// savedNotes, once tidied, or with none saved, notes written from scratch. Its
// command ends the move, so it stands apart from the lead.
func notesFileMove(again rerun, savedNotes string) presenter.NextMove {
	if savedNotes == "" {
		return presenter.NextMove{
			Lead:     "Write the notes to a file, then " + again.verb + " with it:",
			Command:  again.command + " --notes-file <file>",
			Sentence: "write the notes to a file and release with " + again.command + " --notes-file <file>",
		}
	}
	command := notesFileCommand(again.command, savedNotes)
	return presenter.NextMove{
		Lead:     "Tidy the saved part notes, then " + again.verb + " with them:",
		Command:  command,
		Sentence: "tidy the saved notes at " + savedNotes + ", filling in any files its marker lists, and release with " + command,
	}
}

// notesFileCommand is base run with --notes-file path. The reader pastes the command
// into a shell, so path is shell-quoted where a byte in it needs it; a saved path shown
// in prose rather than passed stays raw.
func notesFileCommand(base, path string) string {
	return base + " --notes-file " + cmdline.Quote(path)
}

const leanCommandMove = `if ai_command carries a large overhead of its own, use the lean command documented in the README under "The shipped default"`

// causeMoves are the moves that clear failure's cause, each a lead alone: none ends
// in a command. The rail's lead opens on a capital, as every rail lead does; plain's
// sentence keeps the lowercase it has always had. A merge too large gets none: a
// lower cap cuts the release into more parts and does not shrink what the merge holds.
// An OTHER failure leaves the AI's own output to name its cause, adding the lean
// command only where the release runs a command of the repo's own, whose overhead
// alone can overflow the window.
//
// Each move setting a key names releasable's .mint.toml where inConfig does.
func causeMoves(failure error, cfg config.Config, releasable gitrepo.Releasable) []presenter.NextMove {
	leads := causeLeads(failure, cfg, inConfig(releasable))
	moves := make([]presenter.NextMove, len(leads))
	for i, lead := range leads {
		moves[i] = presenter.NextMove{Lead: strings.ToUpper(lead[:1]) + lead[1:], Sentence: lead}
	}
	return moves
}

// causeLeads are causeMoves' sentences, in naming the file a key is set in, or "".
func causeLeads(failure error, cfg config.Config, in string) []string {
	cause, known := notes.ClassifyFailure(failure)
	if !known {
		return nil
	}
	switch cause {
	case notes.CauseNoRoomForDiff:
		return []string{noRoomMove(cfg.Release, in)}
	case notes.CauseMergeTooLarge:
		return nil
	case notes.CauseTooLargeForModel:
		return []string{
			"lower max_prompt_bytes" + in + ", since the model accepts less than the cap",
			leanCommandMove,
			"exclude generated paths with [release].diff_exclude" + in,
		}
	case notes.CauseTimeout:
		return []string{"raise [release].timeout" + in}
	case notes.CauseCommandMissing:
		return []string{"install the AI tool, or set ai_command" + in}
	case notes.CauseGenerationFailed:
		if cfg.AICommandFor(config.VerbRelease) != config.DefaultAICommand {
			return []string{leanCommandMove}
		}
	}
	return nil
}

// noRoomMove names the operator text that leaves a call no room for diff, prompt over
// context since a set prompt replaces context, or with neither set a cap too small for
// mint's own instructions; in names the file each is set in, or is "".
func noRoomMove(rel config.Release, in string) string {
	const leaveRoom = ", which every call carries in full, to leave room for the diff under max_prompt_bytes"
	switch {
	case rel.Prompt != "":
		return "shorten [release].prompt" + in + leaveRoom
	case rel.Context != "":
		return "shorten [release].context" + in + leaveRoom
	}
	return "raise max_prompt_bytes" + in + ", since it is below the fixed part of mint's own instructions"
}

// notesFloorGate is the choice a failed notes generation leaves an attended run.
func notesFloorGate(question string) presenter.Gate {
	return presenter.Gate{
		Question:   question,
		Subject:    "notes",
		AcceptEcho: "aborted",
		Choices: []presenter.GateChoice{
			{Key: presenter.ChoiceCommitSubjects, Action: "use the commit subjects"},
			{Key: presenter.ChoiceEdit, Action: "write in $EDITOR"},
			{Key: presenter.ChoiceAbort, Action: "abort"},
		},
		Default: presenter.ChoiceAbort,
		Stage:   stageNotes,
	}
}

// notesFloor returns the body chosen at gate, the floor's choice, re-presenting it
// when the editor wrote nothing or could not be launched. subjects builds the
// commit-subject list; savedNotes is what the editor opens on: the chunk notes this
// run saved, or "". A way out with no body is an abort, its cause returned for the
// caller to unwind or abort on. A body taken settles the notes stage again, Quiet,
// saying where its notes came from, as a node of its own under the one that failed.
func notesFloor(ctx context.Context, deps ReleaseDeps, gate presenter.Gate, subjects func(context.Context) (string, error), savedNotes string) (string, error) {
	for {
		choice, err := deps.Presenter.Prompt(gate)
		if err != nil {
			return "", surfaceInputClosed(deps.Presenter, gateLabel(gate), gate.Stage, err)
		}
		switch choice {
		case presenter.ChoiceCommitSubjects:
			body, err := subjects(ctx)
			if err != nil {
				surfaceStageFailure(deps.Presenter, "notes", err)
				return "", err
			}
			deps.Presenter.StageSucceeded(presenter.Settled(stageNotes, "the commit-subject list"))
			return body, nil
		case presenter.ChoiceEdit:
			body, err := editBody(ctx, deps.Editor, savedNotes)
			switch {
			case errors.Is(err, ErrEditorReturnToGate):
				continue
			case err != nil:
				surfaceStageFailure(deps.Presenter, "edit", err)
				return "", err
			case strings.TrimSpace(body) == "":
				// Closing the editor empty backs out of it; accepting an empty body would
				// ship an empty tag message, changelog entry and provider release.
				continue
			}
			deps.Presenter.StageSucceeded(presenter.Settled(stageNotes, "written in your editor"))
			return body, nil
		case presenter.ChoiceAbort:
			return "", errFloorAborted
		default:
			err := errUnexpectedChoice(choice)
			surfaceStageFailure(deps.Presenter, "notes", err)
			return "", err
		}
	}
}

// releaseNotesFloor is the floor's choice on a release, its commit subjects those
// since lastTag of the commits the notes read through assembler.
func releaseNotesFloor(ctx context.Context, deps ReleaseDeps, assembler *notes.Assembler, lastTag, savedNotes string) (string, notes.Kind, error) {
	subjects := func(ctx context.Context) (string, error) { return notes.NoAIBody(ctx, assembler, lastTag) }
	body, err := notesFloor(ctx, deps, notesFloorGate("Release without AI notes?"), subjects, savedNotes)
	return body, notes.KindFloor, err
}

// regenerateNotesFloor is the floor's choice on a single-version regenerate, its
// commit subjects those VersionNoAIBody lists over the version's own range, of the
// commits the version's notes read.
func regenerateNotesFloor(ctx context.Context, deps ReleaseDeps, req RegenerateRunRequest, savedNotes string) (string, error) {
	subjects := func(ctx context.Context) (string, error) {
		assembler := notes.NewAssembler(deps.Runner, req.Releasable, notesExcludeConfig(req.Config))
		return notes.VersionNoAIBody(ctx, assembler, req.DiffRange, req.Tag)
	}
	body, err := notesFloor(ctx, deps, notesFloorGate("Regenerate without AI notes?"), subjects, savedNotes)
	if err != nil {
		return "", abort(err)
	}
	return body, nil
}

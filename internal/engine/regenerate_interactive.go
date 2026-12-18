package engine

// This file is the regenerate INTERACTIVE DEFAULT FLOW (task 5-10): the orchestration
// that sits BEFORE the 5-9 write path and resolves the two axes — source then target —
// asking the user via SourceGate / TargetGate whenever the corresponding flag was not
// supplied, then showing the plan summary and delegating to RegenerateWrite (which owns
// the confirm / notes-review gate and the write/push/recovery).
//
// The flow mirrors the spec's "asks source, asks target, shows the plan, confirms":
//
//	resolve source (ask iff unset) → produce body for the source →
//	resolve target (ask iff unset) → RunStarted + ShowPlan →
//	RegenerateWrite (ShowNotes + confirm/review gate + write)
//
// ORTHOGONAL AXES: source and target are independent — ANY source can write ANY target.
// A source resolves from `--source <fresh|tag|release>` or the source prompt; a target
// resolves from --target or the target prompt (release/changelog/both, changelog gated
// by config). A deterministic source (tag, provider release) can target the changelog —
// e.g. building a CHANGELOG.md from existing tag annotations or published release notes —
// not just the provider release.
//
// -y handling mirrors the forward path: the engine calls Prompt at the source, target
// and confirm gates whatever -y holds; the -y SKIP happens INSIDE the presenter, which
// renders the accept echo and returns the gate Default. (Flags pre-fill the
// source/target answers and skip ONLY those questions; the confirm still fires unless
// -y.)
//
// SCOPE: this owns the source/target RESOLUTION + plan + delegation only. Body
// PRODUCTION (5-5 reuse read / 5-6 fresh re-diff+AI) is injected as ProduceBody so the
// flow stays testable with a RecordingPresenter and a FakeRunner without a real AI
// transport or tag read; the confirm/review gate and the write/push/recovery are 5-9's.

import (
	"context"
	"slices"

	"mint/internal/cmdline"
	"mint/internal/config"
	"mint/internal/git"
	"mint/internal/gitrepo"
	"mint/internal/notes"
	"mint/internal/presenter"
	"mint/internal/publish"
	"mint/internal/record"
	"mint/internal/runner"
)

// The Choice keys the source/target gates offer. They are the ASCII enumerated option
// values SourceGate / TargetGate render and parse (case-folded by the presenter), and
// they double as the gate AcceptEcho so a -y log reads "source: fresh (-y)" etc.
const (
	choiceSourceFresh   = presenter.Choice("fresh")
	choiceSourceTag     = presenter.Choice("tag")
	choiceSourceRelease = presenter.Choice("release")

	choiceTargetRelease   = presenter.Choice("release")
	choiceTargetChangelog = presenter.Choice("changelog")
	choiceTargetBoth      = presenter.Choice("both")
)

// OptionalRegenerateSource carries either a flag-supplied RegenerateSource or the
// UNSET state (no source flag), so the interactive flow can distinguish "asked via
// flag" from "ask the user". It mirrors the cmd layer's sourceUnset distinction at the
// engine boundary without overloading RegenerateSource's zero value.
type OptionalRegenerateSource struct {
	// set reports whether a source was supplied (a flag). When false the source is
	// resolved by the source prompt.
	set bool
	// value is the supplied source, meaningful only when set is true.
	value RegenerateSource
}

// SourceOf wraps a flag-supplied source as a present OptionalRegenerateSource.
func SourceOf(s RegenerateSource) OptionalRegenerateSource {
	return OptionalRegenerateSource{set: true, value: s}
}

// SourceUnset is the no-source-flag state — the source is asked interactively.
func SourceUnset() OptionalRegenerateSource {
	return OptionalRegenerateSource{}
}

// OptionalRegenerateTarget carries either a flag-supplied RegenerateTarget or the
// UNSET state (no --target), so the interactive flow can distinguish a supplied target
// from "ask the user" without overloading RegenerateTarget's zero value (which is the
// load-bearing RegenerateTargetRelease).
type OptionalRegenerateTarget struct {
	// set reports whether a --target was supplied. When false the target is resolved
	// by the target prompt — for every source (the axes are orthogonal).
	set bool
	// value is the supplied target, meaningful only when set is true.
	value RegenerateTarget
}

// TargetOf wraps a flag-supplied target as a present OptionalRegenerateTarget.
func TargetOf(t RegenerateTarget) OptionalRegenerateTarget {
	return OptionalRegenerateTarget{set: true, value: t}
}

// TargetUnset is the no-target-flag state — the target is asked interactively (for
// every source; the axes are orthogonal, so no source forces a target).
func TargetUnset() OptionalRegenerateTarget {
	return OptionalRegenerateTarget{}
}

// RegenerateRunRequest carries one version's inputs to RegenerateRun, the
// single-version counterpart of BatchRegenerateRequest.
type RegenerateRunRequest struct {
	// Source is the flag-supplied source or unset (ask the source prompt).
	Source OptionalRegenerateSource
	// Target is the flag-supplied target or unset (ask the target prompt). The axes are
	// orthogonal — the source no longer constrains the target.
	Target OptionalRegenerateTarget
	// Tag is the canonical target tag (e.g. "v1.4.0").
	Tag string
	// VersionKey is the bare x.y.z key used in the changelog header and the notes/plan.
	VersionKey string
	// DiffRange is the version's own range, `{PreviousTag}..{Tag}`, the notes floor's
	// commit subjects are listed over.
	DiffRange string
	// PreviousTag is the tag of the version before Tag, "" for the oldest release: the
	// review reads the version step from it to Tag (notesView).
	PreviousTag string
	// Releasable is the releasable the version was released from, required: its Root is
	// the repo the run reads and writes, a repo released whole being the releasable at
	// its root. A fresh source refuses the run where its folder didn't exist at Tag, the
	// notes floor's subjects list the commits its notes read, the clean-tree check covers
	// its folder, and the run writes its changelog and keeps its chunk notes as its own.
	Releasable gitrepo.Releasable
	// ReleasableFlag is the --releasable folder as given, "" where none was: the commands
	// the run prints carry it (releasableArg).
	ReleasableFlag string
	// Project is the project name shown in the start-of-run header.
	Project string
	// ReleaseBranch is the resolved release branch the preflight on-branch and
	// remote-sync gates check, threaded from the cmd layer's read-only branch
	// resolution. It backs the preflight that runs AFTER the target resolves at the
	// prompt — the cmd layer cannot run that gate set itself because it dispatches
	// before the interactive target is known.
	ReleaseBranch string
	// ChangelogEnabled gates which target options the target prompt offers: when false
	// the changelog/both options are not offerable (the static config check upstream
	// already rejects a flag-supplied changelog/both target).
	ChangelogEnabled bool
	// NotesFile is the --notes-file path, empty when not given. A file inside the repo
	// is left out of the clean-tree check and the changelog commit.
	NotesFile string
	// Supplied is the body ReadNotesFile read from NotesFile at startup, nil when
	// --notes-file was not given. It takes the place of the source: no source question
	// is asked and ProduceBody is never called.
	Supplied *string
	// Config is the loaded config the next moves of a stopped notes failure are fitted
	// to.
	Config config.Config
	// ProduceBody yields the notes body for the RESOLVED source. It is injected so the
	// flow stays testable without a real AI transport / tag read; production wires the
	// reuse read or the fresh re-diff+AI here. A fresh producer reports a chunked run
	// to the sinks of the notes stage it runs inside.
	ProduceBody func(context.Context, RegenerateSource, NotesSinks) (string, error)
	// ProduceRegenerator yields the PER-RUN regenerator the fresh notes-review gate's
	// `r` choice consults. It is invoked once the body is produced, handed run, whose
	// Merged reads the merge inputs ProduceBody's chunked run kept (nil unless a chunked
	// run wrote the body); production returns nil for a reuse source (no review gate) and
	// binds RegenerateFreshRegenerator over run and this version's fresh AI range for a
	// fresh source. When nil (older tests that never reach `r`) no per-run regenerator
	// is supplied.
	ProduceRegenerator func(source RegenerateSource, run RegenRun) Regenerator
}

// RegenerateRun runs the interactive default flow for one resolved version: it asks
// the source (when unset), produces the body for the resolved source, asks the target
// (when unset — the axes are orthogonal, so every source can target any surface), shows
// the start-of-run header + plan summary, then delegates to RegenerateWrite for the
// confirm/review gate
// and the write/push/recovery. It returns whatever RegenerateWrite returns (nil on
// success, an *AbortError on a confirm decline or pre-push failure, nil-with-warn on a
// post-push provider failure), or a surfaced abort on a body-production failure that
// the notes floor's choice, offered only to an attended run, does not answer; a notes
// generation failure that stops an unattended run prints its next moves first.
//
// The run opens with its header ahead of the questions, draws its start station once
// both are answered, and closes with one RunFinished, emitted here: regenerated, or,
// stopped short, declined, failed or unwound, its end saying what the run left behind.
//
// publisher is the provider driver already resolved; RegenerateRunResolving resolves
// it inside the run.
func RegenerateRun(ctx context.Context, deps ReleaseDeps, publisher publish.Publisher, req RegenerateRunRequest) error {
	return RegenerateRunResolving(ctx, deps, req, func(context.Context) (publish.Publisher, error) {
		return publisher, nil
	})
}

// PublisherResolver resolves the provider driver that writes a run's release: nil, with
// no error, for a run that goes on downgraded, having warned why.
type PublisherResolver func(ctx context.Context) (publish.Publisher, error)

// RegenerateRunResolving is RegenerateRun resolving its publisher with resolve once the
// run has opened, ahead of its questions, so a downgrade's warning, or the failure
// that stops the run, is drawn inside it.
func RegenerateRunResolving(ctx context.Context, deps ReleaseDeps, req RegenerateRunRequest, resolve PublisherResolver) error {
	deps = deps.beginRun()
	err := regenerateRun(ctx, deps, resolve, req)
	deps.run.Close(declined(err))
	return err
}

// regenerateRun is RegenerateRunResolving's run; RegenerateRunResolving closes it.
func regenerateRun(ctx context.Context, deps ReleaseDeps, resolve PublisherResolver, req RegenerateRunRequest) error {
	p := deps.Presenter
	releasable := req.Releasable
	header := deps.header(regenerateCommand, releasable)
	deps.run.Open(presenter.RunInfo{Project: req.Project, Header: header})
	publisher, err := resolve(ctx)
	if err != nil {
		return err
	}

	sourceOpt := req.Source
	if req.Supplied != nil {
		sourceOpt = SourceOf(regenerateSourceSupplied)
	}

	// Resolve both axes — source then target — via the shared resolver: a supplied flag
	// skips its question and an unset axis is asked. Both questions are asked
	// back-to-back before any slow work.
	source, target, err := ResolveRegenerateAxes(p, sourceOpt, req.Target, req.ChangelogEnabled)
	if err != nil {
		return err
	}

	// The start station, now the questions are answered; plain's start line follows
	// the preflight, where it has always been.
	release := releaseName(publisher)
	info := presenter.RunInfo{
		Project: req.Project,
		Version: req.VersionKey,
		Tag:     req.Tag,
		Action:  regenerateAction,
		Header:  header,
		Start:   presenter.Station{Name: req.Tag, Detail: sourceLabel(source) + " → " + targetLabel(target, release)},
	}
	station := info
	station.Quiet = true
	deps.run.Start(station)

	// The provider-release source reads the EXISTING release through the Publisher seam,
	// so it is impossible without a resolved provider. A downgraded run (non-github /
	// no-remote origin → nil publisher) that resolved to this source fails loud here —
	// before any work — rather than nil-dereferencing in the body producer. The source
	// can resolve interactively (the source prompt is asked after the publisher is
	// resolved upstream), so the cmd layer cannot pre-check it; this is its home.
	if source == RegenerateSourceRelease && publisher == nil {
		return surface(p, "publish", errReleaseSourceNoPublisher)
	}

	// Preflight the RESOLVED target BEFORE any body production, mutation, or network
	// write. The cmd layer cannot run this gate set for a bare interactive run — the
	// target is targetUnset until the prompt above resolves it — so the gate set is
	// derived from the resolved target HERE: an interactive changelog/both runs the
	// clean-tree + on-branch + remote-sync bucket before committing+pushing, and an
	// interactive release/both runs gh-auth before the provider write. The gh-auth gate
	// also requires a RESOLVED publisher (publisher != nil): a downgraded run (the
	// provider could not be resolved upstream, so a nil publisher is threaded and the
	// provider write is nil-guarded and skipped) does NOT run gh-auth, mirroring the
	// forward spine's `if publisher != nil` guard. A failing applicable gate routes
	// through the same surfaced abort as every other failure.
	var keepOut git.Exclusion
	if target.writesChangelog() {
		if keepOut, err = notesExclusion(ctx, deps.Runner, releasable.Root, req.NotesFile); err != nil {
			return surface(p, regeneratePreflightStage, err)
		}
	}
	gates := regenerateGateSet(target, publisher != nil)
	gates.Scope = git.Scope{Dir: releasable.Dir, KeepOut: keepOut}
	if err := RegeneratePreflight(ctx, deps, req.ReleaseBranch, gates); err != nil {
		return err
	}

	// Plain's start line, with the plan beneath it — both BEFORE the notes stage,
	// mirroring the batch processOneVersion ordering (start line → plan → notes stage).
	// (The spec order still holds: source/target were asked above, the plan shows here,
	// the confirm fires inside RegenerateWrite.)
	p.RunStarted(info)
	p.ShowPlan(regeneratePlan(source, target, req.Tag, release, gates.planned(req.ReleaseBranch)))

	// Produce the body for the resolved source BEFORE the confirm — the notes-review
	// gate (fresh) reviews this body. A production failure aborts before the confirm,
	// unless an attended run takes a body at the notes floor's choice instead.
	// Body production is BLOCKING (a fresh source re-diffs + calls the AI), so narrate
	// it with a blocking StageStarted (spinner), a chunked run's progress while it
	// runs, and a StageSucceeded carrying the engine-measured Elapsed once the body
	// resolves; a failure surfaces a StageFailed and emits no StageSucceeded.
	stage := startNotesStage(p, deps.clock())
	chunkNotes := newChunkNotesKeeper(deps.ChunkNotes, releasable, req.Tag)
	body, err := produceRegenerateBody(ctx, deps.Runner, req, source, chunkNotes.sinks(stage))
	gateSource := source
	if err != nil {
		// on_notes_failure is release's alone: an attended regenerate whose notes
		// generation failed takes a body at the floor's choice, whatever it holds.
		offersChoice := reachesNotesFloor(err) && deps.attended()
		failure := stage.failure(err)
		failure.Recoverable = offersChoice
		p.StageFailed(failure)
		chunkNotes.warnUnsaved(p)
		if !offersChoice {
			if reachesNotesFloor(err) {
				p.NextMoves(regenerateNotesFloorMoves(err, req.Config, regenerateRerun(req.VersionKey, target, releasableArg(req.ReleasableFlag, releasable)), failure.SavedNotes, releasable))
			}
			return abort(err)
		}
		if body, err = regenerateNotesFloor(ctx, deps, req, chunkNotes.saved); err != nil {
			return err
		}
		gateSource = regenerateSourceFloor
	} else {
		stage.read(readFrom(source, release, req.NotesFile))
	}

	regens := stage.regens(func(lowerCap int) { hintLowerCap(p, lowerCap, releasable) })
	var leftOut leftOutRead
	if gateSource == RegenerateSourceFresh && req.DiffRange != "" {
		leftOut = freshLeftOut(deps.Runner, releasable, req.Config, req.DiffRange)
	}
	err = RegenerateWrite(ctx, deps, publisher, RegenerateWriteRequest{
		Source:        gateSource,
		Target:        target,
		Tag:           req.Tag,
		VersionKey:    req.VersionKey,
		Body:          body,
		Regenerator:   produceRegenerator(req.ProduceRegenerator, source, chunkNotes.regenRun(regens)),
		LowerCap:      stage.lowerCap(),
		Releasable:    releasable,
		KeepOut:       keepOut,
		releasableArg: releasableArg(req.ReleasableFlag, releasable),
		regens:        regens,
		chunkNotes:    chunkNotes,
		shortOf:       tagsShortOf(req.PreviousTag, req.Tag, req.Config.Release.TagPrefix),
		leftOut:       leftOut,
	})
	if err != nil {
		return err
	}
	deps.run.Land(presenter.RunResult{
		Project: req.Project,
		Version: req.VersionKey,
		Outcome: presenter.OutcomeRegenerated,
		End:     presenter.Station{Name: req.Tag, Detail: "regenerated"},
	})
	return nil
}

// produceRegenerateBody is the body req's run writes from source: the supplied one, or
// what ProduceBody produces, a fresh source's refused first where the releasable's folder
// didn't exist at the tag its range reads up to. A first release has no range.
func produceRegenerateBody(ctx context.Context, r runner.CommandRunner, req RegenerateRunRequest, source RegenerateSource, sinks NotesSinks) (string, error) {
	if req.Supplied != nil {
		return *req.Supplied, nil
	}
	if source == RegenerateSourceFresh && req.DiffRange != "" {
		if err := requireReleasableAt(ctx, r, req.Releasable, req.Tag); err != nil {
			return "", err
		}
	}
	return req.ProduceBody(ctx, source, sinks)
}

func produceRegenerator(produce func(RegenerateSource, RegenRun) Regenerator, source RegenerateSource, run RegenRun) Regenerator {
	if produce == nil {
		return nil
	}
	return produce(source, run)
}

// regenerateAction is the start-of-run verb word the header renders for a regenerate
// run, the regenerate counterpart of the forward releaseAction, and regenerateCommand
// the command words of the rail's header for a single version.
const (
	regenerateAction  = "regenerating"
	regenerateCommand = "release regenerate"
	// regenerateAllCommand is the header's command words for a --all backfill.
	regenerateAllCommand = regenerateCommand + " --all"
)

// ResolveRegenerateAxes resolves the source-then-target axes interactively, the SHARED
// resolution RegenerateRun's own internals (resolveSource/resolveTarget) perform — exposed
// so the --all batch path can resolve the two axes ONCE up front with the SAME gate idiom
// instead of silently defaulting them. It asks SourceGate when the source is unset, then
// asks TargetGate when the target is unset — for EVERY source (the axes are orthogonal;
// no source forces a target). -y is handled exactly as elsewhere: the engine always calls
// Prompt and the presenter renders the skip+echo and returns the gate default. It returns
// the resolved enums or a surfaced gate abort.
func ResolveRegenerateAxes(p presenter.Presenter, source OptionalRegenerateSource, target OptionalRegenerateTarget, changelogEnabled bool) (RegenerateSource, RegenerateTarget, error) {
	resolvedSource, err := resolveSource(p, source)
	if err != nil {
		return 0, 0, err
	}
	resolvedTarget, err := resolveTarget(p, target, changelogEnabled)
	if err != nil {
		return 0, 0, err
	}
	return resolvedSource, resolvedTarget, nil
}

// resolveSource returns the flag-supplied source unchanged, or asks the source prompt
// (SourceGate, reuse/fresh) when none was supplied. The engine ALWAYS calls Prompt for
// the question when unset — the -y skip+echo happens inside the presenter.
func resolveSource(p presenter.Presenter, opt OptionalRegenerateSource) (RegenerateSource, error) {
	if opt.set {
		return opt.value, nil
	}
	choice, err := ReviewDecision(p, presenter.SourceGate(sourceOptions(), choiceSourceFresh))
	if err != nil {
		return 0, err
	}
	return sourceFromChoice(choice), nil
}

// resolveTarget returns the resolved target: a flag-supplied target is returned
// unchanged; otherwise the target prompt (TargetGate) asks among the offerable surfaces.
// The axes are orthogonal — the source never constrains the target — so the same
// resolution applies to every source. The default offered is release.
func resolveTarget(p presenter.Presenter, opt OptionalRegenerateTarget, changelogEnabled bool) (RegenerateTarget, error) {
	if opt.set {
		return opt.value, nil
	}
	choice, err := ReviewDecision(p, presenter.TargetGate(targetOptions(changelogEnabled), choiceTargetRelease))
	if err != nil {
		return 0, err
	}
	return targetFromChoice(choice), nil
}

// sourceOptions is the ordered source-prompt menu: fresh (the default), then the two
// deterministic reuse-style sources — the tag annotation body and the published release
// body.
func sourceOptions() []presenter.GateChoice {
	return []presenter.GateChoice{
		{Key: choiceSourceFresh, Action: "re-diff + AI"},
		{Key: choiceSourceTag, Action: "tag annotation body"},
		{Key: choiceSourceRelease, Action: "published release body"},
	}
}

// targetOptions is the ordered target-prompt menu: release first (the default), then —
// only when the changelog is enabled — changelog and both. mint never offers a
// changelog surface the project opted out of.
func targetOptions(changelogEnabled bool) []presenter.GateChoice {
	options := []presenter.GateChoice{
		{Key: choiceTargetRelease, Action: "provider release"},
	}
	if changelogEnabled {
		options = append(options,
			presenter.GateChoice{Key: choiceTargetChangelog, Action: "CHANGELOG.md"},
			presenter.GateChoice{Key: choiceTargetBoth, Action: "both"},
		)
	}
	return options
}

// sourceFromChoice maps a source-gate Choice to the engine source enum. The gate
// returns only a declared key; fresh is the default for the (unreachable) other case.
func sourceFromChoice(c presenter.Choice) RegenerateSource {
	switch c {
	case choiceSourceTag:
		return RegenerateSourceTag
	case choiceSourceRelease:
		return RegenerateSourceRelease
	default:
		return RegenerateSourceFresh
	}
}

// targetFromChoice maps a target-gate Choice to the engine target enum. The gate
// returns only a declared key; release is the default for the (unreachable) other case.
func targetFromChoice(c presenter.Choice) RegenerateTarget {
	switch c {
	case choiceTargetChangelog:
		return RegenerateTargetChangelog
	case choiceTargetBoth:
		return RegenerateTargetBoth
	default:
		return RegenerateTargetRelease
	}
}

// regeneratePlan builds the plan shown before the confirm: plain's steps, the source,
// the target surface(s) and the tag, and the rail's stages that write them. Create-vs-
// update is resolved later per version (5-7), so the plan names the surfaces rather
// than the dispatch decision. release names the release the provider surface is. The
// changelog is one node from its rewrite to its push, so the plan marks no point of
// no return inside it. The stages lead with checked, the preflight already passed.
func regeneratePlan(source RegenerateSource, target RegenerateTarget, tag, release string, checked []presenter.PlanStage) presenter.Plan {
	stages := append(slices.Clone(checked),
		presenter.PlanStage{Key: stageNotes, Name: stageNotes, Detail: sourceDetail(source)},
		presenter.PlanStage{Key: stageReview, Name: stageReview, Detail: "the notes before they are written"},
	)
	if target.writesChangelog() {
		stages = append(stages, presenter.PlanStage{Key: stageRecord, Name: record.ChangelogFileName, Detail: "rewritten, committed and pushed"})
	}
	if target.writesProvider() {
		stages = append(stages, presenter.PlanStage{Key: stagePublish, Name: "release", Detail: release})
	}
	return presenter.Plan{Steps: regenerateSteps(source, target, tag), Stages: stages}
}

// regenerateSteps are plain's plan of a regenerate of tag: the source, then each
// surface it writes.
func regenerateSteps(source RegenerateSource, target RegenerateTarget, tag string) []presenter.PlanStep {
	steps := []presenter.PlanStep{{Verb: "source", Target: sourceLabel(source)}}
	if target.writesChangelog() {
		steps = append(steps, presenter.PlanStep{Verb: "changelog", Target: tag})
	}
	if target.writesProvider() {
		steps = append(steps, presenter.PlanStep{Verb: "release", Target: tag})
	}
	return steps
}

// releaseName names the release publisher writes: its driver's own name for it, as
// GitHub's gives, else a provider release, as a run with no driver resolved writes
// none.
func releaseName(publisher publish.Publisher) string {
	if named, ok := publisher.(interface{ ReleaseName() string }); ok {
		return named.ReleaseName()
	}
	return aProviderRelease
}

// writingText is what a stage writing publisher's release says while it runs.
func writingText(publisher publish.Publisher) string {
	return writingRelease(releaseName(publisher))
}

// writingRelease is what a stage writing the release named release says while it runs.
func writingRelease(release string) string {
	return "writing the " + release + "…"
}

// readFrom is where a regenerate from source read its notes, release naming the
// provider's, and notesFile a supplied body's: "" for fresh notes, which are written.
func readFrom(source RegenerateSource, release, notesFile string) string {
	switch source {
	case RegenerateSourceTag:
		return "read from the tag annotation"
	case RegenerateSourceRelease:
		return "read from the " + release
	case regenerateSourceSupplied:
		return notesSource(notes.KindSupplied, notesFile)
	}
	return ""
}

// sourceDetail is what the notes stage of a regenerate from source does.
func sourceDetail(source RegenerateSource) string {
	switch source {
	case RegenerateSourceTag:
		return "from the tag annotation"
	case RegenerateSourceRelease:
		return "from the published release"
	case regenerateSourceSupplied:
		return "from the notes file"
	default:
		return "written by the AI"
	}
}

// targetLabel renders the target surface(s) for the start station, release naming
// the provider's.
func targetLabel(target RegenerateTarget, release string) string {
	switch target {
	case RegenerateTargetChangelog:
		return record.ChangelogFileName
	case RegenerateTargetBoth:
		return record.ChangelogFileName + " + " + release
	default:
		return release
	}
}

// regenerateMoveCommand is mint release regenerate of tag from source, fresh, tag or
// release, to target, as a next move names it: both given, as a regenerate with
// either left out asks for it. -y and --plain are how the run was attended and
// printed, which the reader pasting the move decides afresh. releasable is the run's
// releasableArg.
func regenerateMoveCommand(tag string, source RegenerateSource, target RegenerateTarget, releasable string) string {
	return "mint release regenerate " + cmdline.Quote(tag) + " --source " + sourceLabel(source) + " --target " + string(targetChoice(target)) + releasable
}

// targetChoice is the target prompt's key, and --target's value, for target.
func targetChoice(target RegenerateTarget) presenter.Choice {
	switch target {
	case RegenerateTargetChangelog:
		return choiceTargetChangelog
	case RegenerateTargetBoth:
		return choiceTargetBoth
	default:
		return choiceTargetRelease
	}
}

// sourceLabel renders the source word for the plan summary.
func sourceLabel(source RegenerateSource) string {
	switch source {
	case RegenerateSourceTag:
		return string(choiceSourceTag)
	case RegenerateSourceRelease:
		return string(choiceSourceRelease)
	case regenerateSourceSupplied:
		return "notes file"
	default:
		return string(choiceSourceFresh)
	}
}

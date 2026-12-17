package engine

import (
	"strings"

	"mint/internal/config"
	"mint/internal/hooks"
	"mint/internal/notes"
	"mint/internal/presenter"
	"mint/internal/record"
)

// The plan stage keys: the stage events of a run carry these to fill their nodes.
const (
	stageVersion     = "version"
	stagePreflight   = "preflight"
	stagePreTag      = "pre_tag"
	stageCheck       = "check"
	stageNotes       = "notes"
	stageRecord      = "record"
	stagePush        = "push"
	stagePublish     = "publish"
	stagePostRelease = "post_release"
	// stageReview is a regenerate's notes review, a node of its own there.
	stageReview = "review"
	// stageUnwind is the unwind's node, which no plan lays out.
	stageUnwind = "unwind"
)

// The hook stages' names on the rail: a stage's name is its key everywhere else, but
// a hook's key is its config key, which reads as a key, not a word, in the rail's
// column of stage names. Plain's lines and the prose that names a hook keep the key.
const (
	namePreTag      = "pre-tag"
	namePostRelease = "post-release"
)

// releasePlan is what a release's stages are laid out from, all known once preflight
// has passed.
type releasePlan struct {
	cfg config.Config
	tag string
	// branch is what the atomic push sends with the tag, where the branch takes pushes.
	branch string
	// version and preflight are the details those settled stages showed.
	version, preflight string
	// notes is the notes path the release will take.
	notes notesRoute
}

// stages lays out the release's stages, those already settled included, leaving
// out a hook stage with no hook configured, the check on a path that runs none, and
// publish when the release publishes nothing. The point of no return is the push.
//
// Every stage laid out here ends filled on a real run that reaches its end: a check
// the run skips after all — over a diff with no source changes, or under a keep list
// covering every changed path — is settled quietly saying why, and a publish the
// provider's resolution downgrades is a warning on its node. A dry run fills the
// stages it runs, the check among them, and leaves hollow only those it does not run.
func (r releasePlan) stages() presenter.Plan {
	rel := r.cfg.Release
	stages := []presenter.PlanStage{
		{Key: stageVersion, Name: stageVersion, Detail: r.version},
		{Key: stagePreflight, Name: stagePreflight, Detail: r.preflight},
	}
	if hooks.HasEntries(rel.Hooks.PreTag) {
		stages = append(stages, presenter.PlanStage{Key: stagePreTag, Name: namePreTag, Detail: hookDetail(rel.Hooks.PreTag)})
	}
	if r.notes.checks {
		stages = append(stages, presenter.PlanStage{Key: stageCheck, Name: stageCheck, Detail: "files that don't belong in the notes", Inside: true})
	}
	stages = append(stages,
		presenter.PlanStage{Key: stageNotes, Name: stageNotes, Detail: r.notes.detail},
		presenter.PlanStage{Key: stageRecord, Name: stageRecord, Detail: recordPlanDetail(rel)},
		presenter.PlanStage{Key: stagePush, Name: stagePush, Detail: pushNarration(r.branch, r.tag, rel.PushBranch).plan},
	)
	if rel.Publish {
		stages = append(stages, presenter.PlanStage{Key: stagePublish, Name: stagePublish, Detail: providerRelease(r.cfg)})
	}
	if hooks.HasEntries(rel.Hooks.PostRelease) {
		stages = append(stages, presenter.PlanStage{Key: stagePostRelease, Name: namePostRelease, Detail: hookDetail(rel.Hooks.PostRelease)})
	}
	return presenter.Plan{Stages: stages, PointOfNoReturn: stagePush, Quiet: true}
}

// pushLines is how a release's push is narrated: what it sends to origin.
type pushLines struct {
	// plan is the push stage's detail in the plan, running the text while it runs, and
	// detail and row what plain's line and the rail's row say once it has.
	plan, running, detail, row string
}

// pushNarration is the narration of a push of tag, with branch where pushBranch says
// the release branch takes pushes, atomically, else of the tag alone.
func pushNarration(branch, tag string, pushBranch bool) pushLines {
	if !pushBranch {
		return pushLines{
			plan:    tag + " → origin",
			running: "pushing tag to origin…",
			detail:  tag + " pushed",
			row:     tag + " pushed",
		}
	}
	return pushLines{
		plan:    branch + " + " + tag + " → origin, atomic",
		running: "pushing branch and tag to origin…",
		detail:  "branch + " + tag + " pushed atomically",
		row:     branch + " + " + tag + " pushed atomically",
	}
}

// notesRoute is the notes path a release will take, as far as it is known before the
// notes stage: its plan detail, whether the exclusion check runs on it, and whether it
// ships the preview --from-preview bound. A diff that turns out empty, or a keep list
// covering every path, still skips the check, whose node is then settled saying so.
type notesRoute struct {
	detail string
	checks bool
	bound  bool
}

// previewSource is where a bound preview's notes come from, as the plan and the notes
// stage name it.
const previewSource = "from the preview"

// releaseNotesRoute follows the notes precedence over what it is decided by before
// any diff is read; overridden is a test's injected body, which takes no path, and
// bound a preview --from-preview bound, which takes none of the precedence's.
func releaseNotesRoute(state notes.SelectState, overridden, bound bool) notesRoute {
	switch {
	case overridden:
		return notesRoute{}
	case bound:
		return notesRoute{detail: previewSource, bound: true}
	case state.Supplied != nil:
		return notesRoute{detail: "from the notes file"}
	case state.FirstRelease:
		return notesRoute{detail: "first release"}
	case state.NoAI:
		return notesRoute{detail: "the commit-subject list"}
	default:
		return notesRoute{detail: "written by the AI", checks: true}
	}
}

// aiWrites reports whether the AI writes the notes on this route, the one route the
// exclusion check runs on.
func (r notesRoute) aiWrites() bool { return r.checks }

// settle narrates stage's success over a body of kind, notesFile's for a supplied one:
// a bound preview's names the preview in both modes, as nothing on the run wrote it.
func (r notesRoute) settle(stage *notesStage, kind notes.Kind, notesFile string) {
	if r.bound {
		stage.stage.done(previewSource)
		return
	}
	stage.doneFrom(kind, notesFile)
}

// reviewGate is the review gate for a body of kind on this route: the four-choice
// y/n/e/r gate for the AI's notes the run wrote (the one body with an AI to
// regenerate), and the y/n/e gate for every other — offering `r` there would be
// meaningless (no AI to nudge), would contradict --no-ai, and on a bound preview
// would write notes nobody previewed.
func (r notesRoute) reviewGate(kind notes.Kind) presenter.Gate {
	gate := FirstReleaseReviewGate()
	if kind == notes.KindNormalAI && !r.bound {
		gate = presenter.ReleaseReviewGate()
	}
	gate.Stage = stageNotes
	return gate
}

// hookDetail is a hook's commands as its node shows them, joined as they run: each
// only once the one before it succeeded.
func hookDetail(value config.HookValue) string {
	return strings.Join(hooks.Entries(value), " && ")
}

// recordPlanDetail names the files the record stage will write.
func recordPlanDetail(rel config.Release) string {
	files := recordedFiles(rel)
	if len(files) == 0 {
		return "nothing to record"
	}
	return strings.Join(files, " + ")
}

// recordedFiles is the files the record stage may write, and so the paths the
// bookkeeping commit may hold: with none, the release makes no bookkeeping commit.
func recordedFiles(rel config.Release) []string {
	var files []string
	if rel.Changelog {
		files = append(files, record.ChangelogFileName)
	}
	if rel.VersionFile != "" {
		files = append(files, rel.VersionFile)
	}
	return files
}

// providerRelease names the release a publish writes: GitHub's when the config
// names the provider, since the remote that otherwise decides it is read only once
// the release is recorded.
func providerRelease(cfg config.Config) string {
	if cfg.Release.Provider == "github" {
		return "GitHub release"
	}
	return aProviderRelease
}

// aProviderRelease names the release a publish writes when which provider's is not
// known.
const aProviderRelease = "provider release"

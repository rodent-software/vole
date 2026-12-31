// Package ci validates Vole's CI workflow files and defines the CI schema.
//
//	.vole/workflows/<name>.yaml
//
// The format is deliberately small: jobs of shell steps, filtered by branch. It
// is validated when it is pushed, so a broken workflow fails the push that
// introduced it instead of silently never running — which is the failure mode
// that wastes the most of a person's afternoon.
package ci

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"rodent.software/vole/core/git"
	"rodent.software/vole/core/role"
	"rodent.software/vole/internal/coverage"
)

const (
	// Dir is where workflows live, relative to the repository root.
	Dir = ".vole/workflows"

	MaxFileBytes = 256 << 10
	MaxStepBytes = 64 << 10
	MaxJobs      = 50
	MaxSteps     = 100
	MaxArtifacts = 32
	// MaxNeeds bounds a job's dependency list and MaxInputs its artifact inputs.
	MaxNeeds  = 20
	MaxInputs = 32
	// MaxWorkflowTriggerItems bounds the workflow/job filters on a workflow-run trigger.
	MaxWorkflowTriggerItems = 20
	// MaxLabels bounds runs-on. A job naming more than a handful of labels is
	// describing a specific machine, which is what --repos and the runner role are for.
	MaxLabels = 8
	// MaxEnv and MaxEnvValue bound a job's environment, matching what an image
	// definition may set. An environment is configuration, not a payload.
	MaxEnv      = 64
	MaxEnvValue = 8 << 10
	// MaxArtifactPathBytes bounds one pattern. A declaration is a path, not a
	// manifest: the files it matches are discovered when the job runs.
	MaxArtifactPathBytes = 256
	// MaxNameBytes bounds a display name: a workflow, a job. It is a label on a
	// page, not a sentence.
	MaxNameBytes = 80
	// MaxDescriptionBytes bounds a display description. One sentence a reader can
	// repeat is enough to say what a workflow is for.
	MaxDescriptionBytes = 500
	// MaxPaths bounds the path filters a push trigger may declare. A workflow that
	// needs more than a handful of patterns is describing a directory and should say
	// so with a `**` pattern.
	MaxPaths = 20
	// MaxSchedules bounds the cron entries on one workflow. A schedule is an
	// expectation the runner pool has to meet, not a place to keep a list.
	MaxSchedules = 5
	// MaxDispatchInputs bounds the inputs a manual run may declare. Shared job
	// definitions reuse the same schema and bound for their inputs.
	MaxDispatchInputs = 10
	// MaxDispatchValueBytes bounds one manual input value.
	MaxDispatchValueBytes = 4 << 10
	// MaxFilterAccounts bounds one event filter. A filter naming more accounts than
	// this is describing a roster, which is not what an event trigger is for.
	MaxFilterAccounts = 10
	// NetworkNone and NetworkBridge are the isolation a job may ask for with
	// `network:`. There are two because the container has one switch: a job has the
	// network or it does not. "host" is not a third value, because a job that shares
	// the runner's network is not a container any more.
	NetworkNone   = "none"
	NetworkBridge = "bridge"
	// MaxEventPayloadBytes bounds the event JSON pinned with a run. It is read as
	// data from a mounted file, never interpolated into a step.
	MaxEventPayloadBytes = 64 << 10
	// DefaultTimeout applies to a step that does not set one and whose job has no
	// budget of its own. A hung step must not hold a runner forever.
	DefaultTimeout = 10 * time.Minute
	// MaxTimeout bounds what a step may ask for and what a job may budget. A step
	// that declares nothing inside a job with a budget inherits it, so this is also
	// the longest a single step can effectively run.
	MaxTimeout = 4 * time.Hour
	// MaxRetryAttempts bounds a job's configured retry block: retries are a
	// reliability knob, not a way to loop forever.
	MaxRetryAttempts = 10
	// DefaultRetryBackoff is the delay before the first retry when a job sets
	// retry.max-attempts without choosing a backoff.
	DefaultRetryBackoff = 30 * time.Second
	// MaxRetryBackoff bounds the exponential delay between attempts.
	MaxRetryBackoff = time.Hour
	// Version is the only schema this binary understands.
	Version = 1
)

var (
	jobIDRE    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	branchGlob = regexp.MustCompile(`^[A-Za-z0-9*?\[\]!._/-]+$`)
	// labelRE is a runner label: what a workflow asks for with runs-on and what a
	// runner says it is with --label. Lowercase because a label is an identity, and
	// `Linux` and `linux` being different machines is a support question nobody wants.
	labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	// artifactNameRE is the name a handoff artifact is published and requested under.
	artifactNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	// accountRE is the roster's account-name rule. A filter names a person, so a value
	// that could never be an account name is a typo, not a new kind of filter.
	accountRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)
	// dispatchInputRE is a name that can reach a shell as a variable when a step
	// chooses to export the inputs it reads from the event payload.
	dispatchInputRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,31}$`)
	// secretNameRE is a secret's name and therefore the name of the variable a step
	// reads it as. Upper case only, so one value has one spelling.
	secretNameRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	// pathGlob allows the two wildcards a path filter needs and nothing that could
	// be read as a revision or escape the tree.
	pathGlob = regexp.MustCompile(`^[A-Za-z0-9*?\[\]!._/-]+$`)
	// reservedEnv is what the sandbox itself sets. A job that could replace these
	// could make the container lie about being in CI or move HOME out of the writable
	// path, so they are refused rather than overridden. The event variables are set
	// by the runner from the pinned event, never by the workflow.
	reservedEnv = map[string]bool{
		"CI":                  true,
		"VOLE_CI":             true,
		"VOLE_EVENT":          true,
		"VOLE_EVENT_ACTION":   true,
		"VOLE_EVENT_PATH":     true,
		"VOLE_LIBRARY_ROOT":   true,
		"GIT_TERMINAL_PROMPT": true,
		"HOME":                true,
		"TMPDIR":              true,
		// Set by the runner for a job that acts as a bot, and never by a workflow:
		// they name the run and point git at the credential, and a workflow that
		// could replace them could redirect the push.
		"VOLE_RUN_ID":      true,
		"VOLE_REPO":        true,
		"VOLE_SSH_COMMAND": true,
		"VOLE_KNOWN_HOSTS": true,
	}
)

var (
	changeRequestActions        = []string{"opened", "updated", "ready", "conflicted", "closed", "merged"}
	defaultChangeRequestActions = []string{"opened", "updated", "ready"}
	reviewActions               = []string{"submitted"}
	defaultReviewActions        = []string{"submitted"}
	reviewStates                = []string{"commented", "changes_requested", "approved", "dismissed"}
	issueActions                = []string{"opened", "edited", "assigned", "closed", "reopened"}
	defaultIssueActions         = []string{"opened"}
	commentActions              = []string{"created", "edited", "deleted"}
	defaultCommentActions       = []string{"created"}
	commentKinds                = []string{"comment", "finding"}
	workflowRunActions          = []string{"succeeded", "failed", "canceled"}
	defaultWorkflowRunActions   = []string{"succeeded"}
)

// ValidLabel reports whether s can be a runner label. It is exported so the runner
// refuses a bad --label at startup with the same rule the workflow validator applies:
// a label that can never be stored would otherwise be a machine that silently never
// matches a job.
func ValidLabel(s string) error {
	if !labelRE.MatchString(s) {
		return fmt.Errorf("%q is not a runner label (1-32 characters: lowercase letters, digits, '.', '_' and '-', starting with a letter or digit)", s)
	}
	return nil
}

// ValidNetwork reports whether s is a network mode a job may ask for. It is
// exported for the same reason ValidLabel is: the runner checks the pinned job it
// was handed, and the local run applies the job's request, so all three callers
// have to agree on what the two values mean.
func ValidNetwork(s string) error {
	switch s {
	case NetworkNone, NetworkBridge:
		return nil
	}
	return fmt.Errorf("%q is not a network mode; use %q or %q", s, NetworkNone, NetworkBridge)
}

type Step struct {
	Name string
	Run  string
	// Timeout is the step's own `timeout:`, or zero when it declares none. Zero is
	// not "no limit": StepLimit decides what an undeclared step gets, which is the
	// job's remaining budget or DefaultTimeout.
	Timeout time.Duration
}

// StepLimit is how long one step may run, given what is left of its job's budget
// and the step's own timeout. left is negative when the job declares no budget.
//
// A step that declares a timeout gets it, unless the job's budget runs out first. A
// step that declares nothing gets whatever is left of the budget, so a job that
// says `timeout: 2h` is enough for a single long step, and falls back to
// DefaultTimeout when the job has no budget. A result of zero means the budget is
// spent: the step must not start, and the job has failed.
func BudgetLeft(deadline, now time.Time) time.Duration {
	if deadline.IsZero() {
		return -1
	}
	if left := deadline.Sub(now); left > 0 {
		return left
	}
	return 0
}

func StepLimit(left, own time.Duration) time.Duration {
	if left < 0 {
		if own > 0 {
			return own
		}
		return DefaultTimeout
	}
	if left <= 0 {
		return 0
	}
	if own > 0 && own < left {
		return own
	}
	return left
}

// Artifact declares an output of a job: a path pattern whose matches are uploaded
// when the steps succeed. It is a declaration rather than a step that calls the
// CLI, because a workflow is validated when it is pushed — a typo here fails the
// push, while a shell command would fail at run time, possibly much later.
type Artifact struct {
	// Name makes the declaration an addressable artifact set for handoff. Empty
	// keeps the original run-output behavior. Names are unique in a workflow so a
	// run-triggered input can select one without ambiguity.
	Name string
	Path string
	// Release publishes the matches as artifacts of the tag's release instead of
	// only as this run's outputs. It requires a tag-triggered workflow: a branch run
	// has no tag to attach to.
	Release bool
}

// Input asks for a named artifact published by another job. From names a job in
// the same workflow (which must also be listed in needs) or "run" for the run that
// triggered this workflow through on.workflow-run. Path is where the files are
// materialized in the checkout: a single-file artifact is written at Path, and an
// artifact with several files is extracted under Path preserving their names.
type Input struct {
	Artifact string
	From     string
	Path     string
}

type Job struct {
	ID string
	// Name is the display name from `name:`, or the job ID when the job does not
	// declare one. The ID stays the key a run and a command line use; this is what
	// a reader sees.
	Name string
	// Description is an optional one-line summary of what the job does.
	Description string
	Steps       []Step
	// Platform and Architecture are the guest the job runs in, from `platform:` and
	// `architecture:`. They are required: the scheduler only leases the job to a
	// runner advertising the same pair, and the executor refuses an image whose own
	// guest is different. Platform is one of linux, macos or windows; Architecture
	// is amd64 or arm64.
	Platform     string
	Architecture string
	// Labels are the runner labels this job requires (`runs-on`). They describe a
	// machine or a pool, not a platform: `gpu`, `metal`, or a named runner pool.
	// Empty means any runner of the right platform. A job is only leased to a runner
	// carrying every label here, so this is a filter on machines, not a preference
	// among them.
	Labels []string
	// Network is the isolation the job asks for with `network:`, or empty when the
	// workflow does not say. Empty is not "no network": it is "whatever the runner
	// was started with", which is what every workflow meant before this field existed.
	// A job that asks for NetworkBridge is only leased to a runner that was started
	// able to provide it; a job that asks for NetworkNone gets none even from a runner
	// that could provide bridge. The job decides, so the same workflow behaves the same
	// way on every runner.
	Network string
	// Policy, PolicyFile, PolicyDefinition and PolicySHA are the job's egress
	// policy declaration, if any. Policy is a built-in preset (`closed` or `open`);
	// PolicyFile names a declaration pinned from `.vole/policies`; PolicyDefinition
	// is the exact v1 policy YAML (from a file or declared inline) and PolicySHA
	// its digest. A job with any of these requires a runner that can enforce policy
	// and runs with network: bridge (declared or implied).
	Policy           string
	PolicyFile       string
	PolicyDefinition string
	PolicySHA        string
	// Timeout is the wall clock the job's steps share, from `timeout:`, or zero when
	// the job does not budget one. It is spent by the steps in order: a step that
	// declares its own timeout is still cut short when the budget ends first, and a
	// step that declares none runs with whatever is left. Zero keeps the behaviour a
	// workflow had before the field: each step is bounded only by its own timeout.
	Timeout time.Duration
	// Retry is the job's bounded retry policy, from `retry:`, or nil when the
	// workflow does not ask for automatic retries. MaxAttempts counts the first
	// attempt too; Backoff is the delay before the first retry and doubles for each
	// further retry up to MaxRetryBackoff.
	Retry *Retry
	// Bot names an account the job acts as, or is empty. The account must be a bot
	// account, and the instance issues the run a credential for it, so a step can
	// comment, open a change, or push a branch as that account without a long-lived
	// key in a repository secret. The workflow carries the name only; the credential
	// is minted when the job is leased and dies with the run.
	Bot string
	// Image is "file:<name>" for the PacaFile under .vole/images.
	Image string
	// ImageFile names the PacaFile under .vole/images.
	ImageFile string
	// ImageDefinition is the pinned Pacafile text for an image-file job. It is set
	// when the workflow is validated against the tree, so a queued run keeps the
	// definition it was queued from.
	ImageDefinition string
	// ImageSHA is the digest of ImageDefinition.
	ImageSHA string
	// ImageRepo, ImagePath, and ImageRef name the repository, source path, and
	// exact resolved commit a referenced image-file came from.
	// ImageRequestedRef is the ref the workflow named (a commit SHA or a branch/tag
	// ref); it is empty for local image-file definitions.
	ImageRepo         string
	ImagePath         string
	ImageRef          string
	ImageRequestedRef string
	// ImageError names why this job's cross-repository image reference could not
	// be resolved or validated when a caller kept resolution failures per job
	// (AtWithResolver). The job is skipped when queueing; other jobs in the same
	// workflow still run. Empty for a local image or a resolved reference.
	ImageError string
	// DefinitionError names why this job's shared job definition reference could
	// not be resolved or validated. Like ImageError it skips only this job (and its
	// dependents) when resolution failures are kept per job.
	DefinitionError string
	// Uses is the parsed shared job definition reference on a caller job, before
	// resolution. Empty for an ordinary job or after resolution.
	Uses *JobDefinitionRef
	// With is the caller's literal input map from a `uses:` job.
	With map[string]string
	// SecretMapping maps a shared job definition's declared secret alias to the
	// source secret name in the caller repository. Nil for ordinary jobs.
	SecretMapping map[string]string
	// InputValues are the resolved inputs exposed to the job in the event
	// payload's inputs object. Nil for ordinary jobs.
	InputValues map[string]string
	// SecretSources maps each delivered secret name to the caller-repository
	// secret it reads. Nil for ordinary jobs, where a secret reads itself.
	SecretSources map[string]string
	// JobDefinition is the pinned shared job definition and materialized .vole/
	// tree. Nil when this job does not use a job definition.
	JobDefinition *JobDefinitionPin
	// NameSet says the job declared its own display name, so a call's own name
	// does not replace it.
	NameSet bool
	// Secrets are the repository secrets this job reads, by name. Each name is
	// also the variable a step finds it in, and the workflow carries names only:
	// the instance delivers the values when the job is leased. A declared name the
	// repository has no value for leaves the variable unset, so a secret can be
	// optional and a required one is ${NAME:?} in the step.
	Secrets []string
	// Env is the environment every step of this job runs with, on top of the
	// image's own. It is where a job opts in to things the runner provides but does
	// not decide for it, such as the cache mounted at /cache.
	Env map[string]string
	// Needs names the jobs in this workflow that must succeed before this one may
	// be leased. A job without needs can start immediately.
	Needs []string
	// Inputs are the named artifact sets this job receives before its first step.
	Inputs []Input
	// Concurrency overrides the workflow's concurrency block for this job. A job
	// that needs its own single-flight key, or a protected deployment that must not
	// be superseded, says so here.
	Concurrency *Concurrency
	// Interruptible says whether a newer run may ask this job to stop while it is
	// running. Queued work is always supersedable; a deploy or migration that has
	// started can set interruptible: false so it finishes before the successor runs.
	Interruptible bool
	// Artifacts are the files this job publishes as the run's outputs.
	Artifacts []Artifact
	// Coverage, when set, names the coverage report this job publishes. The server
	// parses it into the run's coverage summary and changed-line view.
	Coverage *Coverage
	// Pages, when set, publishes a directory as the repository's site. It is on the
	// job because a site is a build, and the job is the thing that builds.
	Pages *Pages
}

// SkipError names why this job cannot be queued because a resolved reference was
// inaccessible or invalid. Empty means the job is runnable.
func (j Job) SkipError() string {
	if j.ImageError != "" {
		return j.ImageError
	}
	return j.DefinitionError
}

// Coverage declares one coverage report: a literal file in the checkout and the
// format the server will parse it as.
type Coverage struct {
	Path   string
	Format string
}

// Pages declares a site deploy: one directory, published as the site branch's tree.
// A directory rather than a glob, because "which tree is the site" has to have one
// answer.
type Pages struct {
	Path string
}

// EventTrigger is the action list and event filters for a non-push trigger. An
// absent action list is the trigger's default, which is documented in the
// reference: the common actions, not every action the server can report.
type EventTrigger struct {
	Types []string
	// Mentioned matches an event whose body mentions one of these accounts.
	Mentioned []string
	// RepliedTo matches a comment whose parent comment was written by one of these
	// accounts. It is only meaningful on comment triggers.
	RepliedTo []string
	// Kinds matches a comment whose effective kind is one of these values:
	// "comment" or "finding". It is only meaningful on comment triggers.
	Kinds []string
	// AssignedTo matches an issue event that adds one of these accounts as an
	// assignee. An issue opened with the account already assigned counts.
	AssignedTo []string
	// States matches a submitted review's decision. It is only meaningful on
	// change-request-review triggers.
	States []string
	// Author filters the account that caused the event: the comment author, the
	// issue author, the reviewer, or the maintainer who assigned it. Name is an
	// allowlist; Role is the minimum repository role, which is the ACL filter.
	Author AuthorFilter
	// IncludeSelf lets a comment mention its own author. It is off by default so
	// an agent's reply does not wake itself; a single-account agent that emits an
	// explicit handoff mention can opt in. Replies to the comment's own author
	// never match, because thread replies are addressed to the findings they
	// answer and would otherwise wake the agent that wrote the finding.
	IncludeSelf bool
}

// AuthorFilter is the two things a trigger can say about the event sender. A
// filter with neither field is rejected, so a misspelled author block cannot
// quietly match everybody.
type AuthorFilter struct {
	Names []string
	Role  role.Role
}

// EventContext is what an event trigger is evaluated against. It is data taken
// from the pinned event payload, never from the runner. A zero value is an event
// with no body, no reply and no new assignees, which is what a schedule or a
// manual run carries.
type EventContext struct {
	Kind           string
	Action         string
	Sender         string
	SenderRole     role.Role
	Mentions       []string
	ReplyToAuthor  string
	CommentKind    string
	ReviewState    string
	AssigneesAdded []string
	// Workflow, WorkflowName and Job describe the producer run for workflow_run.
	Workflow     string
	WorkflowName string
	Job          string
	// Combined marks a workflow_run event whose producer is a combined-result
	// check on a candidate ref. A default succeeded trigger does not fire for
	// these runs; a trigger has to ask for succeeded explicitly.
	Combined bool
}

// Schedule is one cron entry. Times are UTC, and the field syntax is the usual
// five fields: minute, hour, day of month, month, day of week.
type Schedule struct {
	Cron string
}

// DispatchInput is one typed input a manual run may carry. The type decides what
// value the server accepts; the workflow step sees the resolved value in the event
// payload, never in an interpolated shell string.
type DispatchInput struct {
	Description string
	Type        string // string, boolean, number, choice
	Required    bool
	Default     string
	DefaultSet  bool
	Options     []string // for type choice
}

// Dispatch declares that a workflow can be run by hand, with typed inputs.
type Dispatch struct {
	Inputs map[string]DispatchInput
}

// WorkflowRunTrigger fires when a job run finishes with one of Types and matches
// the optional workflow and job filters. Succeeded is the default because the
// common use is handing a successful build's artifacts to the next workflow.
type WorkflowRunTrigger struct {
	Types     []string
	Workflows []string
	Jobs      []string
	// SucceededByDefault records that `types` was omitted or empty, so succeeded
	// is only the inherited default. Combined-result success is opt-in so a
	// default artifact handoff does not also run for a candidate merge.
	SucceededByDefault bool
}

type Workflow struct {
	Path string
	// Name is the display name from `name:`, or the workflow file's base name when
	// it does not declare one. The path stays the identity; this is what a reader
	// sees.
	Name string
	// Description is an optional one-line summary of what the workflow is for.
	Description string
	// BlobSHA identifies the exact file contents queued for a run, so a workflow
	// edited after enqueue cannot change what an already-queued job executes.
	BlobSHA  string
	Version  int
	Branches []string
	// Paths and PathsIgnore filter a push by the files it changes. An empty Paths
	// means every path; PathsIgnore removes paths from that set. A push with no
	// changed files matches neither filter.
	Paths       []string
	PathsIgnore []string
	// Tags are the tag patterns that trigger this ci. A tag run is how a
	// release build happens: the tag names what is being released.
	Tags []string
	// ChangeRequest, Issues and Comments are metadata triggers. They are nil when
	// the workflow does not listen to that event.
	ChangeRequest       *EventTrigger
	ChangeRequestReview *EventTrigger
	Issues              *EventTrigger
	Comments            *EventTrigger
	WorkflowsDone       *WorkflowRunTrigger
	Schedules           []Schedule
	Dispatch            *Dispatch
	Concurrency         *Concurrency
	Jobs                []Job
}

// AppliesToTag reports whether this workflow should run for a tag push.
func (w *Workflow) AppliesToTag(tag string) bool {
	return matchRefPatterns(w.Tags, tag, false)
}

// Applies reports whether this workflow should run for a push to branch.
//
// "*" means every branch, including names with slashes. path.Match would treat it
// as one path segment, which silently excluded contributor branches such as
// contrib/<account-name>/fix. Other patterns keep path.Match's one-segment rule, so
// "release/*" does not accidentally become "release/anything/at/all".
//
// A leading ! excludes what an earlier pattern included. The last matching pattern
// wins, so ["*", "!main"] runs everywhere except main.
func (w *Workflow) Applies(branch string) bool {
	return matchRefPatterns(w.Branches, branch, true)
}

// AppliesToPush reports whether this workflow should run for a branch or tag push
// with the given changed paths. Exactly one of branch and tag is expected.
func (w *Workflow) AppliesToPush(branch, tag string, changed []string) bool {
	switch {
	case branch != "" && tag == "":
		if !w.Applies(branch) {
			return false
		}
	case tag != "" && branch == "":
		if !w.AppliesToTag(tag) {
			return false
		}
	default:
		return false
	}
	return w.PathsMatch(changed)
}

// AppliesToEvent reports whether this workflow listens to one non-push event.
func (w *Workflow) AppliesToEvent(ev EventContext) bool {
	var trigger *EventTrigger
	switch ev.Kind {
	case "change_request":
		trigger = w.ChangeRequest
	case "change_request_review":
		trigger = w.ChangeRequestReview
	case "issue":
		trigger = w.Issues
	case "comment":
		trigger = w.Comments
	case "schedule":
		return len(w.Schedules) > 0
	case "workflow_dispatch":
		return w.Dispatch != nil
	case "workflow_run":
		return w.WorkflowsDone != nil && w.WorkflowsDone.matches(ev)
	}
	if trigger == nil || !containsString(trigger.Types, ev.Action) {
		return false
	}
	return trigger.matches(ev)
}

// matches applies a workflow-run trigger to a finished producer run.
func (t *WorkflowRunTrigger) matches(ev EventContext) bool {
	if !containsString(t.Types, ev.Action) {
		return false
	}
	if ev.Combined && ev.Action == "succeeded" && t.SucceededByDefault {
		return false
	}
	if len(t.Jobs) > 0 && !containsString(t.Jobs, ev.Job) {
		return false
	}
	if len(t.Workflows) == 0 {
		return true
	}
	for _, want := range t.Workflows {
		if workflowRefMatches(want, ev.Workflow, ev.WorkflowName) {
			return true
		}
	}
	return false
}

func workflowRefMatches(want, wfPath, name string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	base := path.Base(wfPath)
	stem := strings.TrimSuffix(strings.TrimSuffix(base, ".yaml"), ".yml")
	wantBase := path.Base(want)
	wantStem := strings.TrimSuffix(strings.TrimSuffix(wantBase, ".yaml"), ".yml")
	return want == wfPath || want == name || want == base || want == stem ||
		wantBase == base || wantStem == stem
}

// matches applies the filters to one event. Author and AssignedTo are requirements;
// Mentioned, RepliedTo and Kinds are alternatives, because a comment can address
// someone either by naming them or by answering them, or match a kind such as an
// actionable review finding. A comment never addresses its own author, which keeps
// an agent's reply from waking itself; include-self opts in for a deliberate
// single-account handoff mention. Self-replies stay excluded even with include-self:
// a threaded reply answers a finding and must not re-trigger its author.
func (t *EventTrigger) matches(ev EventContext) bool {
	if len(t.Author.Names) > 0 && !containsString(t.Author.Names, ev.Sender) {
		return false
	}
	if len(t.States) > 0 && !containsString(t.States, ev.ReviewState) {
		return false
	}
	if t.Author.Role != role.None && !ev.SenderRole.AtLeast(t.Author.Role) {
		return false
	}
	if len(t.AssignedTo) > 0 && !containsAny(t.AssignedTo, ev.AssigneesAdded) {
		return false
	}
	if len(t.Mentioned) == 0 && len(t.RepliedTo) == 0 && len(t.Kinds) == 0 {
		return true
	}
	if len(t.Kinds) > 0 && containsString(t.Kinds, ev.CommentKind) {
		return true
	}
	if len(t.Mentioned) > 0 && mentionsAccount(t.Mentioned, ev.Mentions, ev.Sender, t.IncludeSelf) {
		return true
	}
	if len(t.RepliedTo) > 0 && ev.ReplyToAuthor != "" && ev.ReplyToAuthor != ev.Sender &&
		containsString(t.RepliedTo, ev.ReplyToAuthor) {
		return true
	}
	return false
}

// mentionsAccount reports whether names contains one of want. Unless includeSelf
// is set, a name carried by the event's own sender is ignored: a comment is not
// addressed to its author.
func mentionsAccount(want, names []string, sender string, includeSelf bool) bool {
	for _, name := range names {
		if !includeSelf && name == sender {
			continue
		}
		if containsString(want, name) {
			return true
		}
	}
	return false
}

func containsAny(list, want []string) bool {
	for _, value := range want {
		if containsString(list, value) {
			return true
		}
	}
	return false
}

// PathsMatch applies the push path filters to the paths a push changed. An ignored
// path is removed before the allow list is consulted, so an ignored file cannot
// make a workflow run; when every changed path is ignored, nothing runs. A push
// with no changed files matches only a workflow with no path filters.
func (w *Workflow) PathsMatch(changed []string) bool {
	if len(w.Paths) == 0 && len(w.PathsIgnore) == 0 {
		return true
	}
	for _, changedPath := range changed {
		if matchAnyPath(w.PathsIgnore, changedPath) {
			continue
		}
		if len(w.Paths) == 0 || matchAnyPath(w.Paths, changedPath) {
			return true
		}
	}
	return false
}

func matchRefPatterns(patterns []string, name string, starMatchesAll bool) bool {
	matched := false
	for _, raw := range patterns {
		pattern := strings.TrimSpace(raw)
		negated := strings.HasPrefix(pattern, "!")
		if negated {
			pattern = strings.TrimPrefix(pattern, "!")
		}
		if pattern == "" {
			continue
		}
		if starMatchesAll && pattern == "*" {
			matched = !negated
			continue
		}
		if ok, err := path.Match(pattern, name); err == nil && ok {
			matched = !negated
		}
	}
	return matched
}

func matchAnyPath(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if matchPathPattern(pattern, name) {
			return true
		}
	}
	return false
}

// matchPathPattern matches one path pattern. A single * stays inside one segment;
// ** spans zero or more segments, so docs/** covers the directory itself and every
// file under it.
func matchPathPattern(pattern, name string) bool {
	return matchPathSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchPathSegments(pattern, name []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			if matchPathSegments(pattern[1:], name) {
				return true
			}
			if len(name) == 0 {
				return false
			}
			name = name[1:]
			continue
		}
		if len(name) == 0 {
			return false
		}
		if ok, err := path.Match(pattern[0], name[0]); err != nil || !ok {
			return false
		}
		pattern, name = pattern[1:], name[1:]
	}
	return len(name) == 0
}

func containsString(list []string, want string) bool {
	for _, value := range list {
		if value == want {
			return true
		}
	}
	return false
}

type rawStep struct {
	Name    string `yaml:"name"`
	Run     string `yaml:"run"`
	Timeout string `yaml:"timeout"`
}

type rawArtifact struct {
	Name    string `yaml:"name"`
	Path    string `yaml:"path"`
	Release bool   `yaml:"release"`
}

type rawInput struct {
	Artifact string `yaml:"artifact"`
	From     string `yaml:"from"`
	Path     string `yaml:"path"`
}

type rawCoverage struct {
	Path   string `yaml:"path"`
	Format string `yaml:"format"`
}

type rawPages struct {
	Path string `yaml:"path"`
}

// rawEventTrigger accepts `change-request:`, `issue:` and `comment:` as either an
// empty value (all the default actions) or a mapping with a types list and filter
// fields beside it. It rejects unknown keys itself because a custom unmarshaler is
// what makes the two spellings possible, and the outer decoder's KnownFields
// cannot see inside the node.
type rawEventTrigger struct {
	Set         bool
	Types       []string
	Mentioned   *[]string
	RepliedTo   *[]string
	AssignedTo  *[]string
	Kinds       *[]string
	States      *[]string
	IncludeSelf *bool
	Author      *rawAuthorFilter
}

func (t *rawEventTrigger) UnmarshalYAML(node *yaml.Node) error {
	t.Set = true
	if node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expects a mapping like {types: [opened], mentioned: [agent]} or an empty value")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "types":
			if err := value.Decode(&t.Types); err != nil {
				return err
			}
		case "mentioned":
			list, err := decodeAccountList(value)
			if err != nil {
				return fmt.Errorf("mentioned: %w", err)
			}
			t.Mentioned = &list
		case "replied-to":
			list, err := decodeAccountList(value)
			if err != nil {
				return fmt.Errorf("replied-to: %w", err)
			}
			t.RepliedTo = &list
		case "assigned-to":
			list, err := decodeAccountList(value)
			if err != nil {
				return fmt.Errorf("assigned-to: %w", err)
			}
			t.AssignedTo = &list
		case "kinds":
			list, err := decodeAccountList(value)
			if err != nil {
				return fmt.Errorf("kinds: %w", err)
			}
			t.Kinds = &list
		case "states":
			var list []string
			if err := value.Decode(&list); err != nil {
				return fmt.Errorf("states: %w", err)
			}
			t.States = &list
		case "include-self":
			var enabled bool
			if err := value.Decode(&enabled); err != nil {
				return fmt.Errorf("include-self: %w", err)
			}
			t.IncludeSelf = &enabled
		case "author":
			var filter rawAuthorFilter
			if err := value.Decode(&filter); err != nil {
				return fmt.Errorf("author: %w", err)
			}
			t.Author = &filter
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	return nil
}

// rawAuthorFilter accepts the author as one account, a list, or a mapping with
// name and role. The scalar and list forms are shorthand for name only, so the
// common filter stays short.
type rawAuthorFilter struct {
	Names *[]string
	Role  *string
}

func (a *rawAuthorFilter) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag == "!!null" {
		return nil
	}
	switch node.Kind {
	case yaml.ScalarNode, yaml.SequenceNode:
		list, err := decodeAccountList(node)
		if err != nil {
			return err
		}
		a.Names = &list
		return nil
	case yaml.MappingNode:
	default:
		return fmt.Errorf("expects an account, a list of accounts, or a mapping with name and role")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "name":
			list, err := decodeAccountList(value)
			if err != nil {
				return fmt.Errorf("name: %w", err)
			}
			a.Names = &list
		case "role":
			if value.Kind != yaml.ScalarNode {
				return fmt.Errorf("role expects one role")
			}
			var one string
			if err := value.Decode(&one); err != nil {
				return err
			}
			a.Role = &one
		default:
			return fmt.Errorf("field author.%s is not a known key here", key)
		}
	}
	return nil
}

// decodeAccountList accepts one account or a list, the same way runs-on accepts
// one label or a list. A filter written as a scalar is the obvious thing to try.
func decodeAccountList(node *yaml.Node) ([]string, error) {
	if node.Tag == "!!null" {
		return nil, nil
	}
	if node.Kind == yaml.ScalarNode {
		var one string
		if err := node.Decode(&one); err != nil {
			return nil, err
		}
		return []string{one}, nil
	}
	var list []string
	if err := node.Decode(&list); err != nil {
		return nil, err
	}
	return list, nil
}

type rawSchedule struct {
	Cron string `yaml:"cron"`
}

// rawDispatch accepts `workflow-dispatch:` as an empty value or a mapping with
// inputs. The same strict-key rule as rawEventTrigger applies.
type rawDispatch struct {
	Set    bool
	Inputs map[string]rawDispatchInput
}

type rawDispatchInput struct {
	Description string
	Type        string
	Required    bool
	Default     string
	DefaultSet  bool
	Options     []string
}

func (t *rawDispatch) UnmarshalYAML(node *yaml.Node) error {
	t.Set = true
	if node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expects a mapping like {inputs: {...}} or an empty value")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		if key != "inputs" {
			return fmt.Errorf("field %s is not a known key here", key)
		}
		value := node.Content[i+1]
		if value.Tag == "!!null" {
			continue
		}
		if value.Kind != yaml.MappingNode {
			return fmt.Errorf("inputs expects a mapping of names to input definitions")
		}
		t.Inputs = map[string]rawDispatchInput{}
		for j := 0; j < len(value.Content); j += 2 {
			name := value.Content[j].Value
			in, err := decodeDispatchInput(value.Content[j+1])
			if err != nil {
				return fmt.Errorf("inputs.%s: %w", name, err)
			}
			t.Inputs[name] = in
		}
	}
	return nil
}

func decodeDispatchInput(node *yaml.Node) (rawDispatchInput, error) {
	var in rawDispatchInput
	if node.Tag == "!!null" {
		return in, nil
	}
	if node.Kind != yaml.MappingNode {
		return in, fmt.Errorf("expects a mapping of description, type, required, default and options")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "description":
			if err := value.Decode(&in.Description); err != nil {
				return in, err
			}
		case "type":
			if err := value.Decode(&in.Type); err != nil {
				return in, err
			}
		case "required":
			if err := value.Decode(&in.Required); err != nil {
				return in, err
			}
		case "default":
			// The value is kept as the text YAML saw, so a quoted "false" and a bare
			// false both reach the type check as the same string.
			in.Default = value.Value
			in.DefaultSet = true
		case "options":
			if err := value.Decode(&in.Options); err != nil {
				return in, err
			}
		default:
			return in, fmt.Errorf("field %s is not a known key here", key)
		}
	}
	return in, nil
}

// rawWorkflowRun accepts `workflow-run:` as an empty value or a mapping with
// types, workflows and jobs. A custom unmarshaler keeps unknown keys refused, the
// same rule the other event triggers follow.
type rawWorkflowRun struct {
	Set       bool
	Types     *[]string
	Workflows *[]string
	Jobs      *[]string
}

func (t *rawWorkflowRun) UnmarshalYAML(node *yaml.Node) error {
	t.Set = true
	if node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expects a mapping like {workflows: [build], types: [succeeded]} or an empty value")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "types":
			var v []string
			if err := value.Decode(&v); err != nil {
				return err
			}
			t.Types = &v
		case "workflows":
			var v []string
			if err := value.Decode(&v); err != nil {
				return err
			}
			t.Workflows = &v
		case "jobs":
			var v []string
			if err := value.Decode(&v); err != nil {
				return err
			}
			t.Jobs = &v
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	return nil
}

// rawImageFile accepts the original scalar image-file name or the cross-repository
// mapping form. A mapping is checked against its exact known keys here, the same
// strict rule the outer workflow decoder applies.
type rawImageFile struct {
	Set     bool
	Mapping bool
	Local   string
	Repo    string
	Path    string
	Ref     string
}

func (r *rawImageFile) UnmarshalYAML(node *yaml.Node) error {
	r.Set = true
	if node.Tag == "!!null" {
		return nil
	}
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag != "!!str" && node.Tag != "!!int" && node.Tag != "!!float" && node.Tag != "!!bool" {
			return fmt.Errorf("image-file expects a name or a mapping like {repo: factory, path: .vole/images/agent.yaml, ref: <commit>}")
		}
		r.Local = node.Value
		return nil
	case yaml.MappingNode:
		r.Mapping = true
		seen := make(map[string]bool, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i].Value
			value := node.Content[i+1]
			switch key {
			case "repo", "path", "ref":
				if seen[key] {
					return fmt.Errorf("image-file.%s is specified more than once", key)
				}
				seen[key] = true
				if value.Kind != yaml.ScalarNode || value.Tag == "!!null" {
					return fmt.Errorf("image-file.%s expects a string", key)
				}
				text := value.Value
				switch key {
				case "repo":
					r.Repo = text
				case "path":
					r.Path = text
				case "ref":
					r.Ref = text
				}
			default:
				return fmt.Errorf("field %s is not a known key here", key)
			}
		}
		return nil
	}
	return fmt.Errorf("image-file expects a name or a mapping like {repo: factory, path: .vole/images/agent.yaml, ref: <commit>}")
}

// rawJobWith accepts literal scalar values for a caller's `with:` mapping.
// Expressions are not part of the format; mappings, lists and null are refused.
type rawJobWith map[string]string

func (w *rawJobWith) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag == "!!null" {
		*w = nil
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("with expects a mapping of input names to literal values")
	}
	out := map[string]string{}
	for i := 0; i < len(node.Content); i += 2 {
		name := node.Content[i].Value
		if _, dup := out[name]; dup {
			return fmt.Errorf("with.%s is specified more than once", name)
		}
		value := node.Content[i+1]
		if value.Kind != yaml.ScalarNode || value.Tag == "!!null" {
			return fmt.Errorf("with.%s expects a literal string, number or boolean value", name)
		}
		out[name] = value.Value
	}
	*w = out
	return nil
}

// rawJobSecrets accepts the ordinary job's one name or list of secret names, and
// the uses job's alias: SOURCE_SECRET_NAME mapping. The caller job validation
// chooses which shape is legal for the job it belongs to.
type jobSecretShape int

const (
	secretShapeNone jobSecretShape = iota
	secretShapeList
	secretShapeMapping
)

type rawJobSecrets struct {
	Shape      jobSecretShape
	Names      []string
	Mapping    map[string]string
	MappingSet bool
}

func (s *rawJobSecrets) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag == "!!null" {
		return nil
	}
	switch node.Kind {
	case yaml.ScalarNode:
		var one string
		if err := node.Decode(&one); err != nil {
			return err
		}
		s.Shape = secretShapeList
		s.Names = []string{one}
		return nil
	case yaml.SequenceNode:
		var list []string
		if err := node.Decode(&list); err != nil {
			return err
		}
		s.Shape = secretShapeList
		s.Names = list
		return nil
	case yaml.MappingNode:
		s.Shape = secretShapeMapping
		s.Mapping = map[string]string{}
		s.MappingSet = true
		for i := 0; i < len(node.Content); i += 2 {
			alias := node.Content[i].Value
			if _, dup := s.Mapping[alias]; dup {
				return fmt.Errorf("secrets.%s is specified more than once", alias)
			}
			value := node.Content[i+1]
			if value.Kind != yaml.ScalarNode || value.Tag == "!!null" {
				return fmt.Errorf("secrets.%s expects a source secret name", alias)
			}
			var source string
			if err := value.Decode(&source); err != nil {
				return fmt.Errorf("secrets.%s: %w", alias, err)
			}
			s.Mapping[alias] = source
		}
		return nil
	}
	return fmt.Errorf("secrets takes a name, a list of names, or an alias: SOURCE_SECRET_NAME mapping")
}

type rawJob struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	Steps       []rawStep `yaml:"steps"`
	Guest       string    `yaml:"guest"`
	// Platform and Architecture are kept only so the old pair gets a migration
	// message instead of a bare unknown-key error. Nothing reads them as a guest.
	Platform     string    `yaml:"platform"`
	Architecture string    `yaml:"architecture"`
	RunsOn       rawLabels `yaml:"runs-on"`
	Network      string    `yaml:"network"`
	// Policy accepts a preset name, a .vole/policies reference, a mapping with
	// file/preset, or an inline v1 policy document. PolicyFile is the explicit
	// spelling for a file reference. EgressPolicy and NetworkPolicy are aliases
	// accepted for the same declaration.
	Policy        yaml.Node `yaml:"policy"`
	PolicyFile    string    `yaml:"policy-file"`
	EgressPolicy  yaml.Node `yaml:"egress-policy"`
	NetworkPolicy yaml.Node `yaml:"network-policy"`
	// Services is kept only so a workflow that still declares it gets the
	// migration note instead of a bare unknown-key error. Nothing reads it.
	Services      yaml.Node         `yaml:"services"`
	Timeout       string            `yaml:"timeout"`
	Retry         yaml.Node         `yaml:"retry"`
	ActsAs        string            `yaml:"acts-as"`
	Image         string            `yaml:"image"`
	ImageFile     rawImageFile      `yaml:"image-file"`
	Uses          string            `yaml:"uses"`
	With          rawJobWith        `yaml:"with"`
	Needs         rawLabels         `yaml:"needs"`
	Inputs        []rawInput        `yaml:"inputs"`
	Concurrency   yaml.Node         `yaml:"concurrency"`
	Interruptible *bool             `yaml:"interruptible"`
	Artifacts     []rawArtifact     `yaml:"artifacts"`
	Coverage      *rawCoverage      `yaml:"coverage"`
	Pages         *rawPages         `yaml:"pages"`
	Secrets       rawJobSecrets     `yaml:"secrets"`
	Env           map[string]string `yaml:"env"`
}

// rawLabels accepts both spellings of runs-on, because both are the obvious way to
// write it: `runs-on: linux` when there is one label and `runs-on: [linux, arm64]`
// when there are several. Making the scalar a decode error would be a dialect
// difference with no purpose — the dialect is separate from GitHub's already, so it
// should not also fail on the spelling a person guessed.
type rawLabels []string

func (l *rawLabels) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		var s string
		if err := node.Decode(&s); err != nil {
			return err
		}
		*l = []string{s}
		return nil
	case yaml.SequenceNode:
		var v []string
		if err := node.Decode(&v); err != nil {
			return err
		}
		*l = v
		return nil
	}
	return fmt.Errorf("runs-on takes a label or a list of labels (runs-on: linux, or runs-on: [linux, arm64])")
}

type rawWorkflow struct {
	Version     int    `yaml:"version"`
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	On          struct {
		Push                rawPush       `yaml:"push"`
		ChangeRequest       yaml.Node     `yaml:"change-request"`
		ChangeRequestReview yaml.Node     `yaml:"change-request-review"`
		Issue               yaml.Node     `yaml:"issue"`
		Comment             yaml.Node     `yaml:"comment"`
		WorkflowRun         yaml.Node     `yaml:"workflow-run"`
		Schedule            []rawSchedule `yaml:"schedule"`
		WorkflowDispatch    yaml.Node     `yaml:"workflow-dispatch"`
		LegacyWorkflowCall  yaml.Node     `yaml:"workflow-call"`
	} `yaml:"on"`
	Concurrency yaml.Node         `yaml:"concurrency"`
	Jobs        map[string]rawJob `yaml:"jobs"`
}

// rawPush records that the push key was present. A workflow with only event
// triggers must not acquire the ordinary every-branch push default merely because
// it said nothing about branches.
type rawPush struct {
	Set         bool
	Branches    *[]string
	Tags        *[]string
	Paths       *[]string
	PathsIgnore *[]string
}

func (p *rawPush) UnmarshalYAML(node *yaml.Node) error {
	p.Set = true
	if node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("push expects a mapping")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "branches":
			var v []string
			if err := value.Decode(&v); err != nil {
				return err
			}
			p.Branches = &v
		case "tags":
			var v []string
			if err := value.Decode(&v); err != nil {
				return err
			}
			p.Tags = &v
		case "paths":
			var v []string
			if err := value.Decode(&v); err != nil {
				return err
			}
			p.Paths = &v
		case "paths-ignore":
			var v []string
			if err := value.Decode(&v); err != nil {
				return err
			}
			p.PathsIgnore = &v
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	return nil
}

// jobKeyPresence records which keys each job mapping names explicitly. The
// outer decoder already rejects unknown keys; this is how a uses job is told
// apart from an ordinary one and refused keys that are valid on an ordinary job.
func jobKeyPresence(content string) map[string]map[string]bool {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(content), &root); err != nil || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	var jobs *yaml.Node
	for i := 0; i < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "jobs" {
			jobs = doc.Content[i+1]
			break
		}
	}
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return nil
	}
	out := map[string]map[string]bool{}
	for i := 0; i < len(jobs.Content); i += 2 {
		id := jobs.Content[i].Value
		node := jobs.Content[i+1]
		if node.Kind != yaml.MappingNode {
			continue
		}
		keys := map[string]bool{}
		for j := 0; j < len(node.Content); j += 2 {
			keys[node.Content[j].Value] = true
		}
		out[id] = keys
	}
	return out
}

func parseUsesJob(id string, jr rawJob, keys map[string]bool, bad func(string, ...any)) Job {
	job := Job{ID: id, Name: id, Interruptible: true}
	allowed := map[string]bool{"name": true, "uses": true, "with": true, "secrets": true, "acts-as": true}
	var present []string
	for key := range keys {
		present = append(present, key)
	}
	sort.Strings(present)
	for _, key := range present {
		if !allowed[key] {
			bad("jobs.%s.%s: a job using uses may not declare %s; only name, uses, with, secrets and acts-as are allowed", id, key, key)
		}
	}
	if actsAs := strings.TrimSpace(jr.ActsAs); actsAs != "" {
		if !accountRE.MatchString(actsAs) {
			bad("jobs.%s.acts-as: %q is not an account name (2-32 characters: lowercase letters, digits, - and _)", id, actsAs)
		} else {
			job.Bot = actsAs
		}
	}
	if name, problem := displayText("jobs."+id+".name", jr.Name, MaxNameBytes); problem != "" {
		bad("%s", problem)
	} else if name != "" {
		job.Name = name
		job.NameSet = true
	}
	uses := strings.TrimSpace(jr.Uses)
	if uses == "" {
		bad("jobs.%s.uses: a shared job definition reference is required", id)
	} else {
		ref, err := ParseJobDefinitionUse(jr.Uses)
		if err != nil {
			bad("jobs.%s.uses: %v", id, err)
		} else {
			job.Uses = &ref
		}
	}
	if jr.With != nil {
		job.With = make(map[string]string, len(jr.With))
		names := make([]string, 0, len(jr.With))
		for name := range jr.With {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			value := jr.With[name]
			switch {
			case !dispatchInputRE.MatchString(name):
				bad("jobs.%s.with.%s: names are 1-32 characters, letters, digits, _ and -, starting with a letter or _", id, name)
				continue
			case len(value) > MaxDispatchValueBytes:
				bad("jobs.%s.with.%s: %d bytes, limit %d", id, name, len(value), MaxDispatchValueBytes)
				continue
			case strings.ContainsAny(value, "\r\n\x00"):
				bad("jobs.%s.with.%s: must be one line", id, name)
				continue
			}
			job.With[name] = value
		}
	}
	switch jr.Secrets.Shape {
	case secretShapeList:
		bad("jobs.%s.secrets: a job using uses must map secrets as alias: SOURCE_SECRET_NAME", id)
	case secretShapeMapping:
		job.SecretMapping = make(map[string]string, len(jr.Secrets.Mapping))
		aliases := make([]string, 0, len(jr.Secrets.Mapping))
		for alias := range jr.Secrets.Mapping {
			aliases = append(aliases, alias)
		}
		sort.Strings(aliases)
		for _, alias := range aliases {
			source := jr.Secrets.Mapping[alias]
			if err := ValidateSecretName(alias); err != nil {
				bad("jobs.%s.secrets.%s: %v", id, alias, err)
				continue
			}
			if reservedEnv[alias] {
				bad("jobs.%s.secrets.%s: %s is set by the runner, so a secret cannot replace it", id, alias, alias)
				continue
			}
			if err := ValidateSecretName(source); err != nil {
				bad("jobs.%s.secrets.%s: source %v", id, alias, err)
				continue
			}
			if reservedEnv[source] {
				bad("jobs.%s.secrets.%s: source %s is set by the runner, so it cannot be a repository secret", id, alias, source)
				continue
			}
			job.SecretMapping[alias] = source
		}
	}
	return job
}

// Parse validates one workflow file. Every problem is reported, not just the first.
func Parse(file string, content string) (*Workflow, []string) {
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", file, fmt.Sprintf(format, args...)))
	}

	if len(content) > MaxFileBytes {
		bad("file is %d bytes, limit %d", len(content), MaxFileBytes)
		return nil, problems
	}

	var rw rawWorkflow
	dec := yaml.NewDecoder(strings.NewReader(content))
	dec.KnownFields(true)
	if err := dec.Decode(&rw); err != nil {
		if err.Error() == "EOF" {
			bad("file is empty")
			return nil, problems
		}
		bad("%s", tidyYAMLError(err))
		return nil, problems
	}

	jobKeys := jobKeyPresence(content)
	if rw.On.LegacyWorkflowCall.Kind != 0 {
		bad("on.workflow-call: callable workflows were removed; shared job definitions live under %s/ with top-level inputs, secrets and job:", JobDefinitionDir)
	}

	if rw.Version == 0 {
		bad("version is required (currently %d)", Version)
	} else if rw.Version != Version {
		bad("version %d is not supported; this server runs version %d", rw.Version, Version)
	}

	wf := &Workflow{Path: file, Version: rw.Version}
	if name, problem := displayText("name", rw.Name, MaxNameBytes); problem != "" {
		bad("%s", problem)
	} else if name != "" {
		wf.Name = name
	} else {
		// A workflow whose file does not declare a name is still called something:
		// the file's base name is the identity the path already gives it.
		wf.Name = workflowStem(file)
	}
	if desc, problem := displayText("description", rw.Description, MaxDescriptionBytes); problem != "" {
		bad("%s", problem)
	} else {
		wf.Description = desc
	}
	// Tags have no default: a workflow that runs on a tag push has to say so, or a
	// release build would fire on every push.
	if rw.On.Push.Tags != nil {
		for _, tg := range *rw.On.Push.Tags {
			pattern := strings.TrimPrefix(strings.TrimSpace(tg), "!")
			if pattern == "" || !branchGlob.MatchString(tg) || strings.Contains(tg, "..") {
				bad("on.push.tags: %q is not a tag pattern", tg)
			}
			wf.Tags = append(wf.Tags, tg)
		}
	}
	if rw.On.Push.Paths != nil {
		wf.Paths = validPaths(*rw.On.Push.Paths, "on.push.paths", bad)
	}
	if rw.On.Push.PathsIgnore != nil {
		wf.PathsIgnore = validPaths(*rw.On.Push.PathsIgnore, "on.push.paths-ignore", bad)
	}
	if trigger, problem := parseEventNode(&rw.On.ChangeRequest, "on.change-request",
		changeRequestActions, defaultChangeRequestActions, []string{"mentioned", "author"}); problem != "" {
		bad("%s", problem)
	} else {
		wf.ChangeRequest = trigger
	}
	if trigger, problem := parseEventNode(&rw.On.ChangeRequestReview, "on.change-request-review",
		reviewActions, defaultReviewActions, []string{"states", "author"}); problem != "" {
		bad("%s", problem)
	} else {
		wf.ChangeRequestReview = trigger
	}
	if trigger, problem := parseEventNode(&rw.On.Issue, "on.issue",
		issueActions, defaultIssueActions, []string{"mentioned", "assigned-to", "author"}); problem != "" {
		bad("%s", problem)
	} else {
		wf.Issues = trigger
	}
	if trigger, problem := parseEventNode(&rw.On.Comment, "on.comment",
		commentActions, defaultCommentActions, []string{"mentioned", "replied-to", "kinds", "include-self", "author"}); problem != "" {
		bad("%s", problem)
	} else {
		wf.Comments = trigger
	}
	if rw.On.WorkflowRun.Kind != 0 {
		var raw rawWorkflowRun
		if err := raw.UnmarshalYAML(&rw.On.WorkflowRun); err != nil {
			bad("on.workflow-run: %v", err)
		} else if trigger, problems := parseWorkflowRun(raw); len(problems) > 0 {
			for _, problem := range problems {
				bad("%s", problem)
			}
		} else {
			wf.WorkflowsDone = trigger
		}
	}
	if len(rw.On.Schedule) > MaxSchedules {
		bad("on.schedule: %d entries, limit %d", len(rw.On.Schedule), MaxSchedules)
	}
	for i, rs := range rw.On.Schedule {
		cron := strings.TrimSpace(rs.Cron)
		if cron == "" {
			bad("on.schedule[%d]: cron is required", i)
			continue
		}
		if _, err := ParseCron(cron); err != nil {
			bad("on.schedule[%d].cron: %v", i, err)
			continue
		}
		wf.Schedules = append(wf.Schedules, Schedule{Cron: cron})
	}
	if rw.On.WorkflowDispatch.Kind != 0 {
		var raw rawDispatch
		if err := raw.UnmarshalYAML(&rw.On.WorkflowDispatch); err != nil {
			bad("on.workflow-dispatch: %v", err)
		} else if dispatch, problems := parseDispatch(raw); len(problems) > 0 {
			for _, problem := range problems {
				bad("%s", problem)
			}
		} else {
			wf.Dispatch = dispatch
		}
	}
	switch {
	case rw.On.Push.Branches != nil:
		wf.Branches = *rw.On.Push.Branches
	case rw.On.Push.Tags != nil:
		// Tags have no branch default: a workflow that runs on a tag says so.
	case rw.On.Push.Set:
		// An empty push trigger means every branch, as it always has.
		wf.Branches = []string{"*"}
	case wf.ChangeRequest == nil && wf.ChangeRequestReview == nil && wf.Issues == nil && wf.Comments == nil &&
		wf.WorkflowsDone == nil && len(wf.Schedules) == 0 && wf.Dispatch == nil:
		// No trigger at all was declared, so this is an ordinary push ci.
		wf.Branches = []string{"*"}
	}

	for _, b := range wf.Branches {
		pattern := strings.TrimPrefix(strings.TrimSpace(b), "!")
		if pattern == "" || !branchGlob.MatchString(b) || strings.Contains(b, "..") {
			bad("on.push.branches: %q is not a branch pattern", b)
		}
	}

	if rw.Concurrency.Kind != 0 {
		var raw rawConcurrency
		if err := raw.UnmarshalYAML(&rw.Concurrency); err != nil {
			bad("concurrency: %v", err)
		} else {
			wf.Concurrency = parseConcurrency(raw, "concurrency", wf, bad)
		}
	}

	if len(rw.Jobs) == 0 {
		bad("at least one job is required")
	}
	if len(rw.Jobs) > MaxJobs {
		bad("%d jobs, limit %d", len(rw.Jobs), MaxJobs)
	}
	// One site, one publisher: a second job declaring pages would race the first,
	// and the winner would depend on which runner finished last.
	pagesJobs := 0
	ids := make([]string, 0, len(rw.Jobs))
	knownJobs := make(map[string]bool, len(rw.Jobs))
	for id := range rw.Jobs {
		ids = append(ids, id)
		knownJobs[id] = true
	}
	sort.Strings(ids)
	namedArtifacts := map[string]string{}
	for _, id := range ids {
		jr := rw.Jobs[id]
		if !jobIDRE.MatchString(id) {
			bad("jobs.%s: job names are 1-32 characters, lowercase letters, digits, - and _, starting with a letter", id)
		}
		keys := jobKeys[id]
		if keys["uses"] || strings.TrimSpace(jr.Uses) != "" {
			job := parseUsesJob(id, jr, keys, bad)
			wf.Jobs = append(wf.Jobs, job)
			continue
		}
		if keys["with"] || jr.With != nil {
			bad("jobs.%s.with: only a job using uses may declare with", id)
		}
		if len(jr.Steps) == 0 {
			bad("jobs.%s: at least one step is required", id)
			continue
		}
		if len(jr.Steps) > MaxSteps {
			bad("jobs.%s: %d steps, limit %d", id, len(jr.Steps), MaxSteps)
		}
		job := Job{ID: id, Name: id, Interruptible: true}
		if name, problem := displayText("jobs."+id+".name", jr.Name, MaxNameBytes); problem != "" {
			bad("%s", problem)
		} else if name != "" {
			job.Name = name
			job.NameSet = true
		}
		if desc, problem := displayText("jobs."+id+".description", jr.Description, MaxDescriptionBytes); problem != "" {
			bad("%s", problem)
		} else {
			job.Description = desc
		}
		if len(jr.Needs) > MaxNeeds {
			bad("jobs.%s: %d needs, limit %d", id, len(jr.Needs), MaxNeeds)
		}
		seenNeeds := map[string]bool{}
		for _, rawNeed := range jr.Needs {
			need := strings.TrimSpace(rawNeed)
			switch {
			case need == "":
				bad("jobs.%s.needs: an empty dependency names no job", id)
			case need == id:
				bad("jobs.%s.needs: a job cannot need itself", id)
			case !knownJobs[need]:
				bad("jobs.%s.needs: %q is not a job in this workflow", id, need)
			case seenNeeds[need]:
				continue
			default:
				seenNeeds[need] = true
				job.Needs = append(job.Needs, need)
			}
		}
		if jr.Interruptible != nil {
			job.Interruptible = *jr.Interruptible
		}
		if jr.Concurrency.Kind != 0 {
			var raw rawConcurrency
			if err := raw.UnmarshalYAML(&jr.Concurrency); err != nil {
				bad("jobs.%s.concurrency: %v", id, err)
			} else {
				job.Concurrency = parseConcurrency(raw, fmt.Sprintf("jobs.%s.concurrency", id), wf, bad)
			}
		}
		// Every job names the PacaFile it runs from under .vole/images, either by
		// local name or by another repository's image at an immutable commit.
		image := strings.TrimSpace(jr.Image)
		switch {
		case image != "":
			bad("jobs.%s: image was removed; define the image in a PacaFile under .vole/images and use image-file: <name>", id)
		case !jr.ImageFile.Set || (!jr.ImageFile.Mapping && strings.TrimSpace(jr.ImageFile.Local) == ""):
			bad("jobs.%s: image-file is required", id)
		case jr.ImageFile.Mapping:
			repo := strings.TrimSpace(jr.ImageFile.Repo)
			imagePath := strings.TrimSpace(jr.ImageFile.Path)
			ref := strings.TrimSpace(jr.ImageFile.Ref)
			sourceOK := true
			switch repo {
			case "":
				bad("jobs.%s.image-file.repo: a repository name is required", id)
				sourceOK = false
			default:
				if err := ValidateImageRepo(repo); err != nil {
					bad("jobs.%s.image-file.repo: %v", id, err)
					sourceOK = false
				}
			}
			switch imagePath {
			case "":
				bad("jobs.%s.image-file.path: an image path is required", id)
				sourceOK = false
			default:
				if err := ValidateImagePath(imagePath); err != nil {
					bad("jobs.%s.image-file.path: %v", id, err)
					sourceOK = false
				}
			}
			switch ref {
			case "":
				bad("jobs.%s.image-file.ref: a commit ref is required", id)
				sourceOK = false
			default:
				if err := ValidateImageRef(ref); err != nil {
					bad("jobs.%s.image-file.ref: %v", id, err)
					sourceOK = false
				}
			}
			if sourceOK {
				name, err := ImageName(path.Base(imagePath))
				if err != nil {
					bad("jobs.%s.image-file.path: %v", id, err)
				} else {
					job.ImageFile = name
					job.Image = "file:" + name
					job.ImageRepo = repo
					job.ImagePath = imagePath
					job.ImageRef = ref
				}
			}
		default:
			imageFile := strings.TrimSpace(jr.ImageFile.Local)
			if imageFile == "" {
				bad("jobs.%s: image-file is required", id)
			} else if name, err := ImageName(imageFile); err != nil {
				bad("jobs.%s.image-file: %v", id, err)
			} else {
				job.ImageFile = name
				job.Image = "file:" + name
			}
		}
		// The guest is one contract value, <platform>-<arch>, rather than two fields
		// that could be paired wrongly. It is required so a missing guest can never
		// silently mean "any machine", which would put a macOS job on Linux because
		// the author forgot a line. The old pair remains accepted while existing
		// workflow files migrate; a job may not mix the two spellings.
		oldPlatform := strings.TrimSpace(jr.Platform)
		oldArch := strings.TrimSpace(jr.Architecture)
		oldSet := oldPlatform != "" || oldArch != ""
		guestText := strings.TrimSpace(jr.Guest)
		switch {
		case guestText != "" && oldSet:
			bad("jobs.%s: use guest or platform/architecture, not both", id)
		case guestText != "":
			if guest, err := ParseGuestSlug(guestText); err != nil {
				bad("jobs.%s.guest: %v", id, err)
			} else {
				job.Platform = guest.Platform
				job.Architecture = guest.Arch
			}
		case oldSet:
			if err := ValidPlatform(oldPlatform); err != nil {
				bad("jobs.%s.platform: %v", id, err)
			} else if err := ValidArchitecture(oldArch); err != nil {
				bad("jobs.%s.architecture: %v", id, err)
			} else if err := ValidGuest(oldPlatform, oldArch); err != nil {
				bad("jobs.%s: %v", id, err)
			} else {
				job.Platform = oldPlatform
				job.Architecture = oldArch
			}
		default:
			bad("jobs.%s.guest: a guest is required (linux-amd64, linux-arm64, macos-arm64 or windows-amd64)", id)
		}
		// runs-on is validated here rather than at lease time: a label a job asks for and
		// no runner can ever carry leaves the job queued forever, which looks like a busy
		// pool rather than a mistake. A typo fails the push that introduced it.
		if len(jr.RunsOn) > MaxLabels {
			bad("jobs.%s: %d runs-on labels, limit %d", id, len(jr.RunsOn), MaxLabels)
		}
		seenLabels := map[string]bool{}
		for _, raw := range jr.RunsOn {
			label := strings.TrimSpace(raw)
			if label == "" {
				bad("jobs.%s.runs-on: an empty label names no runner", id)
				continue
			}
			if err := ValidLabel(label); err != nil {
				bad("jobs.%s.runs-on: %v", id, err)
				continue
			}
			if PlatformLabel(label) {
				bad("jobs.%s.runs-on: %q is a guest or architecture, not a runner label; write guest: <linux|macos|windows>-<amd64|arm64>, and keep runs-on for machine labels such as gpu", id, label)
				continue
			}
			if seenLabels[label] {
				continue // a repeated label asks for nothing more than one does
			}
			seenLabels[label] = true
			job.Labels = append(job.Labels, label)
		}
		// network is a request, not a machine: a job that needs to reach something
		// outside the container says so, and the queue only hands it to a runner that
		// can keep the promise. It is validated here for the same reason runs-on is: a
		// value no runner can satisfy would leave the job queued forever.
		if network := strings.TrimSpace(jr.Network); network != "" {
			if err := ValidNetwork(network); err != nil {
				bad("jobs.%s.network: %v", id, err)
			} else {
				job.Network = network
			}
		}
		// An egress policy is a per-job declaration. A preset or inline document is
		// validated here; a file reference is resolved and pinned in
		// CheckWithPolicies against .vole/policies. A declared policy implies the
		// bridge/NAT network because Paca cannot filter a network the VM does not
		// have, and combining it with network: none is refused.
		preset, policyFile, policyDoc, declared := parseJobPolicy(id, jr, bad)
		if declared {
			job.Policy, job.PolicyFile = preset, policyFile
			if policyDoc != "" {
				job.PolicyDefinition = policyDoc
				job.PolicySHA = PolicyDigest(policyDoc)
			}
			if job.Network == "" {
				job.Network = NetworkBridge
			}
			if job.Network == NetworkNone {
				bad("jobs.%s.policy: an egress policy requires network: bridge; network: none has no network to filter", id)
			}
		}
		// acts-as names the bot account the job acts as. The name is checked here so
		// a typo fails the push; whether it is a bot account, is active, and may act
		// in this repository is checked when the job is leased, because a roster
		// changes without a push.
		if actsAs := strings.TrimSpace(jr.ActsAs); actsAs != "" {
			if !accountRE.MatchString(actsAs) {
				bad("jobs.%s.acts-as: %q is not an account name (2-32 characters: lowercase letters, digits, - and _)", id, actsAs)
			} else {
				job.Bot = actsAs
			}
		}
		// A job budget is the clock its steps share. It is optional: without one each
		// step is still bounded, which is how every workflow worked before the field.
		if raw := strings.TrimSpace(jr.Timeout); raw != "" {
			d, err := time.ParseDuration(raw)
			switch {
			case err != nil:
				bad("jobs.%s.timeout: %q is not a duration (try 90s, 10m, 2h)", id, raw)
			case d <= 0:
				bad("jobs.%s.timeout: must be positive", id)
			case d > MaxTimeout:
				bad("jobs.%s.timeout: %s exceeds the %s limit", id, d, MaxTimeout)
			default:
				job.Timeout = d
			}
		}
		if jr.Retry.Kind != 0 {
			var raw rawRetry
			if err := raw.UnmarshalYAML(&jr.Retry); err != nil {
				bad("jobs.%s.retry: %v", id, err)
			} else {
				job.Retry = parseRetry(raw, fmt.Sprintf("jobs.%s.retry", id), bad)
			}
		}
		for i, sr := range jr.Steps {
			where := fmt.Sprintf("jobs.%s.steps[%d]", id, i)
			run := strings.TrimSpace(sr.Run)
			if run == "" {
				bad("%s: run is required (this runs a shell command)", where)
				continue
			}
			if len(sr.Run) > MaxStepBytes {
				bad("%s: run is %d bytes, limit %d", where, len(sr.Run), MaxStepBytes)
			}
			step := Step{Name: strings.TrimSpace(sr.Name), Run: run}
			if sr.Timeout != "" {
				d, err := time.ParseDuration(sr.Timeout)
				switch {
				case err != nil:
					bad("%s.timeout: %q is not a duration (try 90s, 10m)", where, sr.Timeout)
				case d <= 0:
					bad("%s.timeout: must be positive", where)
				case d > MaxTimeout:
					bad("%s.timeout: %s exceeds the %s limit", where, d, MaxTimeout)
				case job.Timeout > 0 && d > job.Timeout:
					// The job's budget would end first, so the step could never use the
					// timeout it asked for. That is a mistake, not a preference.
					bad("%s.timeout: %s is longer than the job's timeout %s", where, d, job.Timeout)
				default:
					step.Timeout = d
				}
			}
			if step.Name == "" {
				step.Name = firstLine(run)
			}
			job.Steps = append(job.Steps, step)
		}
		if len(jr.Artifacts) > MaxArtifacts {
			bad("jobs.%s: %d artifact declarations, limit %d", id, len(jr.Artifacts), MaxArtifacts)
		}
		for i, ar := range jr.Artifacts {
			where := fmt.Sprintf("jobs.%s.artifacts[%d]", id, i)
			p := strings.TrimSpace(ar.Path)
			if err := ValidateArtifactPath(p); err != nil {
				bad("%s: %v", where, err)
				continue
			}
			name := strings.TrimSpace(ar.Name)
			if name != "" {
				if err := ValidateArtifactName(name); err != nil {
					bad("%s.name: %v", where, err)
					continue
				}
				if prev, dup := namedArtifacts[name]; dup {
					bad("%s.name: %q is already declared by jobs.%s; named artifacts are unique in a workflow", where, name, prev)
					continue
				}
				namedArtifacts[name] = id
			}
			if ar.Release && len(wf.Tags) == 0 {
				bad("%s: release artifacts need a tag trigger; add on.push.tags so the build "+
					"knows which release it is publishing", where)
				continue
			}
			job.Artifacts = append(job.Artifacts, Artifact{Name: name, Path: p, Release: ar.Release})
		}
		if len(jr.Inputs) > MaxInputs {
			bad("jobs.%s: %d inputs, limit %d", id, len(jr.Inputs), MaxInputs)
		}
		seenInputs := map[string]bool{}
		for i, in := range jr.Inputs {
			where := fmt.Sprintf("jobs.%s.inputs[%d]", id, i)
			artifact := strings.TrimSpace(in.Artifact)
			from := strings.TrimSpace(in.From)
			p := strings.TrimSpace(in.Path)
			ok := true
			if err := ValidateArtifactName(artifact); err != nil {
				bad("%s.artifact: %v", where, err)
				ok = false
			}
			switch {
			case artifact != "" && seenInputs[artifact]:
				bad("%s.artifact: %q is listed twice in this job", where, artifact)
				ok = false
			case artifact != "":
				seenInputs[artifact] = true
			}
			if from == "" {
				bad("%s.from: required; name a job in needs, or `run` for on.workflow-run", where)
				ok = false
			} else if from == "run" {
				if wf.WorkflowsDone == nil {
					bad("%s.from: \"run\" needs an on.workflow-run trigger", where)
					ok = false
				}
			} else if err := ValidateJobID(from); err != nil {
				bad("%s.from: %v", where, err)
				ok = false
			} else if !knownJobs[from] || from == id {
				bad("%s.from: %q is not another job in this workflow", where, from)
				ok = false
			} else if !seenNeeds[from] {
				bad("%s.from: job %q must also be listed in jobs.%s.needs", where, from, id)
				ok = false
			}
			if err := ValidateInputPath(p); err != nil {
				bad("%s.path: %v", where, err)
				ok = false
			}
			if ok {
				job.Inputs = append(job.Inputs, Input{Artifact: artifact, From: from, Path: p})
			}
		}
		// Secrets are names. The value is the instance's, not the workflow's, so a
		// name that is not stored is not a push error: the job runs without that
		// variable and its log says which one was missing.
		if jr.Secrets.Shape == secretShapeMapping {
			bad("jobs.%s.secrets: secrets takes a name or a list of names on a job that does not use uses", id)
		}
		seenSecrets := map[string]bool{}
		for _, raw := range jr.Secrets.Names {
			name := strings.TrimSpace(raw)
			if err := ValidateSecretName(name); err != nil {
				bad("jobs.%s.secrets: %v", id, err)
				continue
			}
			if reservedEnv[name] {
				bad("jobs.%s.secrets: %s is set by the runner, so a secret cannot replace it", id, name)
				continue
			}
			if seenSecrets[name] {
				bad("jobs.%s.secrets: %s is listed twice", id, name)
				continue
			}
			seenSecrets[name] = true
			job.Secrets = append(job.Secrets, name)
		}
		// The job's own environment. The runner sets a small fixed set (CI,
		// VOLE_CI, HOME, TMPDIR, GIT_TERMINAL_PROMPT) that the sandbox depends on,
		// so a workflow cannot replace those: the refusal names the variable rather
		// than letting docker's last-wins rule silently disagree with the sandbox.
		if len(jr.Env) > MaxEnv {
			bad("jobs.%s: %d environment variables, limit %d", id, len(jr.Env), MaxEnv)
		}
		names := make([]string, 0, len(jr.Env))
		for name := range jr.Env {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			value := jr.Env[name]
			switch {
			case !envNameRE.MatchString(name):
				bad("jobs.%s.env: %q is not a variable name (letters, digits and _, not starting with a digit)", id, name)
				continue
			case reservedEnv[name]:
				bad("jobs.%s.env: %s is set by the runner and cannot be replaced", id, name)
				continue
			case strings.ContainsAny(value, "\r\n"):
				bad("jobs.%s.env.%s: the value must be one line", id, name)
				continue
			case len(value) > MaxEnvValue:
				bad("jobs.%s.env.%s: the value is %d bytes, limit %d", id, name, len(value), MaxEnvValue)
				continue
			}
			if job.Env == nil {
				job.Env = map[string]string{}
			}
			job.Env[name] = value
		}
		// services was a container-runtime feature. A Paca VM has no sidecar to
		// start one in, so the key is refused at validation rather than accepted
		// and then refused when a runner picks the job up. The parser keeps the
		// key only to name the migration here.
		if jr.Services.Kind != 0 {
			bad("jobs.%s.services: services are not supported because a Paca VM cannot start a container beside a job; run the server in a step (an embedded database, for example) or build it into the job's image", id)
		}
		if jr.Coverage != nil {
			where := fmt.Sprintf("jobs.%s.coverage", id)
			p := strings.TrimSpace(jr.Coverage.Path)
			format := strings.TrimSpace(jr.Coverage.Format)
			pathOK, formatOK := true, true
			if err := coverage.ValidatePath(p); err != nil {
				bad("%s.path: %v", where, err)
				pathOK = false
			}
			if !coverage.ValidFormat(format) {
				bad("%s.format: %q is not a coverage format; use %q, %q, or %q",
					where, format, coverage.FormatGo, coverage.FormatLCOV, coverage.FormatCobertura)
				formatOK = false
			}
			if pathOK && formatOK {
				job.Coverage = &Coverage{Path: p, Format: format}
			}
		}
		if jr.Pages != nil {
			where := fmt.Sprintf("jobs.%s.pages.path", id)
			p := strings.TrimSpace(jr.Pages.Path)
			if err := ValidatePagesPath(p); err != nil {
				bad("%s: %v", where, err)
			} else {
				job.Pages = &Pages{Path: strings.TrimSuffix(p, "/")}
				if pagesJobs++; pagesJobs > 1 {
					bad("jobs.%s: only one job per workflow may publish the site; two jobs would "+
						"race to be the site's tree", id)
				}
			}
		}
		wf.Jobs = append(wf.Jobs, job)
	}
	validateJobGraph(wf, bad)
	if len(problems) > 0 {
		return nil, problems
	}
	return wf, nil
}

// parseWorkflowRun validates the workflow-run trigger's actions and filters.
func parseWorkflowRun(raw rawWorkflowRun) (*WorkflowRunTrigger, []string) {
	var problems []string
	t := &WorkflowRunTrigger{Types: defaultWorkflowRunActions, SucceededByDefault: true}
	if raw.Types != nil {
		if len(*raw.Types) == 0 {
			t.Types = defaultWorkflowRunActions
		} else {
			t.Types = nil
			t.SucceededByDefault = false
		}
		for _, rawType := range *raw.Types {
			kind := strings.TrimSpace(rawType)
			if !containsString(workflowRunActions, kind) {
				problems = append(problems, fmt.Sprintf("on.workflow-run.types: %q is not a run result; use succeeded, failed or canceled", kind))
				continue
			}
			if !containsString(t.Types, kind) {
				t.Types = append(t.Types, kind)
			}
		}
	}
	appendItems := func(raw *[]string, field string, check func(string) error) []string {
		if raw == nil {
			return nil
		}
		if len(*raw) > MaxWorkflowTriggerItems {
			problems = append(problems, fmt.Sprintf("on.workflow-run.%s: %d entries, limit %d", field, len(*raw), MaxWorkflowTriggerItems))
		}
		seen := map[string]bool{}
		var out []string
		for _, value := range *raw {
			text := strings.TrimSpace(value)
			if err := check(text); err != nil {
				problems = append(problems, fmt.Sprintf("on.workflow-run.%s: %v", field, err))
				continue
			}
			if !seen[text] {
				seen[text] = true
				out = append(out, text)
			}
		}
		return out
	}
	t.Workflows = appendItems(raw.Workflows, "workflows", func(s string) error {
		if s == "" || len(s) > 256 || strings.ContainsAny(s, "\x00\r\n") {
			return fmt.Errorf("%q is not a workflow name or path", s)
		}
		return nil
	})
	t.Jobs = appendItems(raw.Jobs, "jobs", ValidateJobID)
	if len(problems) > 0 {
		return nil, problems
	}
	return t, nil
}

// validateJobGraph checks that dependencies exist, place named inputs on the
// producer job, and contain no cycles.
func validateJobGraph(wf *Workflow, bad func(string, ...any)) {
	jobs := make(map[string]*Job, len(wf.Jobs))
	for i := range wf.Jobs {
		jobs[wf.Jobs[i].ID] = &wf.Jobs[i]
	}
	for i := range wf.Jobs {
		job := &wf.Jobs[i]
		for _, input := range job.Inputs {
			if input.From == "run" {
				continue
			}
			producer := jobs[input.From]
			found := false
			if producer != nil {
				for _, art := range producer.Artifacts {
					if art.Name == input.Artifact {
						found = true
						break
					}
				}
			}
			if !found {
				bad("jobs.%s.inputs: job %s does not declare named artifact %q", job.ID, input.From, input.Artifact)
			}
		}
	}
	// Depth-first cycle check. Visiting tracks the current stack; done avoids
	// re-walking a node already proven acyclic.
	const (
		white = iota
		gray
		black
	)
	state := map[string]int{}
	var visit func(id string) []string
	visit = func(id string) []string {
		state[id] = gray
		for _, need := range jobs[id].Needs {
			if state[need] == gray {
				return []string{id, need}
			}
			if state[need] == white {
				if cycle := visit(need); cycle != nil {
					if cycle[len(cycle)-1] == id {
						return cycle
					}
					return append(cycle, id)
				}
			}
		}
		state[id] = black
		return nil
	}
	ids := make([]string, 0, len(jobs))
	for id := range jobs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if state[id] != white {
			continue
		}
		if cycle := visit(id); cycle != nil {
			bad("jobs: dependency cycle: %s", strings.Join(cycle, " -> "))
			return
		}
	}
}

// Check validates workflow files given as path to contents, e.g. a pushed tree. It
// has no image definitions to resolve, so a workflow that uses local image-file is
// reported as missing its definition. Callers with a tree use CheckWithImages;
// callers that can resolve cross-repository references use CheckWithResolver.
func Check(files map[string]string) ([]*Workflow, []string) {
	return CheckWithImages(files, nil)
}

// CheckWithResolver validates workflows, resolving remote image-file references
// through resolver. Local image definitions still need CheckWithImages.
func CheckWithResolver(files map[string]string, resolver ImageResolver) ([]*Workflow, []string) {
	return checkWithImages(files, nil, resolver, false)
}

// CheckWithImages validates workflows and the .vole/images definitions they
// reference. Every image file is parsed, even when unreferenced, so a broken
// definition fails the push that introduced it rather than a later build.
func CheckWithImages(files, images map[string]string) ([]*Workflow, []string) {
	return checkWithImages(files, images, nil, false)
}

// CheckWithImagesAndResolver is CheckWithImages plus cross-repository image
// resolution. Local definitions stay in images; remote references call resolver.
func CheckWithImagesAndResolver(files, images map[string]string, resolver ImageResolver) ([]*Workflow, []string) {
	return checkWithImages(files, images, resolver, false)
}

// checkOptions tunes how checkWithImages reports cross-repository resolution.
type checkOptions struct {
	allowUnresolvedRemote   bool
	perJobImageErrors       bool
	deferWorkflowInvariants bool
	// policies are the .vole/policies files from the same tree, when the
	// caller has them. CheckWithPolicies supplies them explicitly; At and
	// ValidateTree read them beside the workflows.
	policies map[string]string
}

func checkWithImages(files, images map[string]string, resolver ImageResolver, allowUnresolvedRemote bool) ([]*Workflow, []string) {
	return checkWithImagesOptions(files, images, resolver, checkOptions{allowUnresolvedRemote: allowUnresolvedRemote})
}

// CheckWithPolicies validates workflows, image definitions, and egress policy
// files. Every policy file under .vole/policies is parsed, even when unreferenced,
// so a broken policy fails the push that introduced it rather than a later job.
func CheckWithPolicies(files, images, policies map[string]string) ([]*Workflow, []string) {
	return checkWithImagesOptions(files, images, nil, checkOptions{policies: policies})
}

type libraryImage struct {
	path    string
	content string
	def     *ImageDef
}

func libraryImagesFromFiles(files []LibraryFile) (map[string]libraryImage, []string) {
	byName := map[string]libraryImage{}
	var problems []string
	paths := make([]string, 0, len(files))
	byPath := map[string]LibraryFile{}
	for _, file := range files {
		byPath[file.Path] = file
		if strings.HasPrefix(file.Path, ImageDir+"/") {
			paths = append(paths, file.Path)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		file := byPath[p]
		rel := strings.TrimPrefix(p, ImageDir+"/")
		if strings.Contains(rel, "/") {
			problems = append(problems, fmt.Sprintf(
				"%s: image definitions live directly in %s, not in subdirectories", p, ImageDir))
			continue
		}
		if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
			problems = append(problems, fmt.Sprintf(
				"%s: an image definition must end in .yaml or .yml", p))
			continue
		}
		name, err := ImageName(rel)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		def, probs := ParseImage(p, string(file.Content))
		problems = append(problems, probs...)
		if prev, exists := byName[name]; exists {
			problems = append(problems, fmt.Sprintf(
				"%s: image name %q is already defined by %s", p, name, prev.path))
			continue
		}
		byName[name] = libraryImage{path: p, content: string(file.Content), def: def}
	}
	return byName, problems
}

func resolveLibrarySource(resolver LibraryResolver, repo, ref string) ([]LibraryFile, string, error) {
	if pinned, ok := resolver.(PinnedLibraryResolver); ok {
		res, err := pinned.ResolveLibraryPin(repo, ref)
		if err != nil {
			return nil, "", err
		}
		if err := ValidatePinnedImageRef(res.Commit); err != nil {
			return nil, "", fmt.Errorf("resolver returned an invalid resolved commit for %s: %w", ref, err)
		}
		return res.Files, res.Commit, nil
	}
	files, err := resolver.ResolveLibrary(repo, ref)
	if err != nil {
		return nil, "", err
	}
	parsed, err := ParsePinRef(ref)
	if err != nil {
		return nil, "", err
	}
	if !parsed.IsCommit() {
		return nil, "", fmt.Errorf("resolver cannot report the resolved commit for mutable ref %s", ref)
	}
	return files, ref, nil
}

func resolveImageSource(resolver ImageResolver, repo, imagePath, ref string) (string, string, error) {
	if pinned, ok := resolver.(PinnedImageResolver); ok {
		res, err := pinned.ResolveImagePin(repo, imagePath, ref)
		if err != nil {
			return "", "", err
		}
		if err := ValidatePinnedImageRef(res.Commit); err != nil {
			return "", "", fmt.Errorf("resolver returned an invalid resolved commit for %s: %w", ref, err)
		}
		return res.Content, res.Commit, nil
	}
	content, err := resolver.ResolveImage(repo, imagePath, ref)
	if err != nil {
		return "", "", err
	}
	parsed, err := ParsePinRef(ref)
	if err != nil {
		return "", "", err
	}
	if !parsed.IsCommit() {
		return "", "", fmt.Errorf("resolver cannot report the resolved commit for mutable ref %s", ref)
	}
	return content, ref, nil
}

func resolveJobDefinition(wf *Workflow, job *Job, resolver ImageResolver, opts checkOptions, problem func(string, ...any)) bool {
	source := *job.Uses
	libraryResolver, _ := resolver.(LibraryResolver)
	if libraryResolver == nil {
		if opts.allowUnresolvedRemote {
			return false
		}
		problem("%s: jobs.%s.uses: cannot resolve %s: no repository resolver is configured", wf.Path, job.ID, source)
		return false
	}
	files, resolvedRef, err := resolveLibrarySource(libraryResolver, source.Repo, source.Ref)
	if err != nil {
		problem("%s: jobs.%s.uses: cannot resolve %s: %v", wf.Path, job.ID, source, err)
		return false
	}
	digest, err := ValidateLibraryFiles(files)
	if err != nil {
		problem("%s: jobs.%s.uses: cannot resolve %s: invalid library: %v", wf.Path, job.ID, source, err)
		return false
	}
	var definitionContent string
	found := false
	for _, file := range files {
		if file.Path == source.Path {
			definitionContent = string(file.Content)
			found = true
			break
		}
	}
	if !found {
		problem("%s: jobs.%s.uses: cannot resolve %s: %s does not exist at commit %s", wf.Path, job.ID, source, source.Path, resolvedRef)
		return false
	}
	definition, probs := ParseJobDefinition(source.Path, definitionContent)
	if len(probs) > 0 {
		for _, p := range probs {
			problem("%s: jobs.%s.uses: %s: %s", wf.Path, job.ID, source, p)
		}
		return false
	}
	values, inputProblems := definition.ResolveInputs(job.With)
	if len(inputProblems) > 0 {
		for _, p := range inputProblems {
			problem("%s: jobs.%s.with: %s: %s", wf.Path, job.ID, source, p)
		}
		return false
	}
	aliases := make([]string, 0, len(job.SecretMapping))
	for alias := range job.SecretMapping {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)
	for _, alias := range aliases {
		if _, ok := definition.Secrets[alias]; !ok {
			problem("%s: jobs.%s.secrets.%s: %s is not declared under secrets in %s", wf.Path, job.ID, alias, alias, source)
			return false
		}
	}
	required := make([]string, 0, len(definition.Secrets))
	for name, decl := range definition.Secrets {
		if decl.Required {
			required = append(required, name)
		}
	}
	sort.Strings(required)
	for _, name := range required {
		if _, ok := job.SecretMapping[name]; !ok {
			problem("%s: jobs.%s.secrets.%s: required secret is missing; map %s to a source secret name", wf.Path, job.ID, name, name)
			return false
		}
	}
	libImages, imageProbs := libraryImagesFromFiles(files)
	if len(imageProbs) > 0 {
		for _, p := range imageProbs {
			problem("%s: jobs.%s.uses: %s: %s", wf.Path, job.ID, source, p)
		}
		return false
	}
	effective := definition.Job
	if job.Bot != "" {
		// The caller owns the deployment identity: a shared definition can name
		// a default, but a consumer repository decides which bot account acts
		// for it.
		effective.Bot = job.Bot
	}
	if !resolveDefinitionImage(&effective, source, resolvedRef, libImages, resolver, func(msg string) {
		problem("%s: jobs.%s.uses: %s: %s", wf.Path, job.ID, source, msg)
	}) {
		return false
	}
	effective.ID = job.ID
	switch {
	case job.NameSet:
		effective.Name = job.Name
	case definition.Job.NameSet:
		effective.Name = definition.Job.Name
	default:
		effective.Name = job.ID
	}
	effective.NameSet = job.NameSet || definition.Job.NameSet
	effective.JobDefinition = &JobDefinitionPin{
		Repo: source.Repo, Path: source.Path, Ref: resolvedRef, RequestedRef: source.Ref,
		DefinitionSHA:    GitBlobSHA([]byte(definitionContent)),
		DefinitionDigest: ContentDigest([]byte(definitionContent)),
		Digest:           digest, Files: files,
	}
	effective.InputValues = values
	effective.SecretSources = map[string]string{}
	effective.Secrets = nil
	for _, name := range definition.Job.Secrets {
		if sourceSecret, ok := job.SecretMapping[name]; ok {
			effective.Secrets = append(effective.Secrets, name)
			effective.SecretSources[name] = sourceSecret
		}
	}
	effective.Uses = nil
	effective.With = nil
	effective.SecretMapping = nil
	effective.DefinitionError = ""
	*job = effective
	return true
}

func resolveDefinitionImage(job *Job, source JobDefinitionRef, resolvedSourceRef string, libImages map[string]libraryImage, resolver ImageResolver, problem func(string)) bool {
	if job.ImageRepo != "" {
		imageSource := ImageSource{Repo: job.ImageRepo, Path: job.ImagePath, Ref: job.ImageRef}
		if resolver == nil {
			problem(fmt.Sprintf("cannot resolve image-file %s: no repository resolver is configured", imageSource))
			return false
		}
		content, resolvedCommit, err := resolveImageSource(resolver, imageSource.Repo, imageSource.Path, imageSource.Ref)
		if err != nil {
			problem(fmt.Sprintf("cannot resolve image-file %s: %v", imageSource, err))
			return false
		}
		def, probs := ParseImage(imageSource.Path, content)
		if len(probs) > 0 {
			for _, p := range probs {
				problem(fmt.Sprintf("image-file %s: %s", imageSource, p))
			}
			return false
		}
		if job.Platform != def.Platform.OS || job.Architecture != def.Platform.Arch {
			problem(fmt.Sprintf("platform %s/%s does not match %s, which builds %s/%s",
				job.Platform, job.Architecture, imageSource, def.Platform.OS, def.Platform.Arch))
			return false
		}
		job.ImageDefinition = content
		job.ImageSHA = ImageDigest(content)
		job.ImageRequestedRef = imageSource.Ref
		job.ImageRef = resolvedCommit
		return true
	}
	found, ok := libImages[job.ImageFile]
	if !ok {
		problem(fmt.Sprintf("image-file %q has no %s in library %s", job.ImageFile, ImagePath(job.ImageFile), source))
		return false
	}
	if found.def == nil {
		problem(fmt.Sprintf("image-file %q in library %s is not a valid PacaFile", job.ImageFile, source))
		return false
	}
	if job.Platform != found.def.Platform.OS || job.Architecture != found.def.Platform.Arch {
		problem(fmt.Sprintf("platform %s/%s does not match %s, which builds %s/%s",
			job.Platform, job.Architecture, found.path, found.def.Platform.OS, found.def.Platform.Arch))
		return false
	}
	job.ImageDefinition = found.content
	job.ImageSHA = ImageDigest(found.content)
	job.ImageRepo = source.Repo
	job.ImagePath = found.path
	job.ImageRef = resolvedSourceRef
	job.ImageRequestedRef = source.Ref
	return true
}

func checkWithImagesOptions(files, images map[string]string, resolver ImageResolver, opts checkOptions) ([]*Workflow, []string) {
	var out []*Workflow
	var problems []string

	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var defs []*JobDefinition
	for _, p := range paths {
		if strings.HasPrefix(p, JobDefinitionDir+"/") {
			rel := strings.TrimPrefix(p, JobDefinitionDir+"/")
			if strings.Contains(rel, "/") {
				problems = append(problems, fmt.Sprintf(
					"%s: job definitions live directly in %s, not in subdirectories", p, JobDefinitionDir))
				continue
			}
			if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
				problems = append(problems, fmt.Sprintf(
					"%s: a job definition file must end in .yaml or .yml", p))
				continue
			}
			def, probs := ParseJobDefinition(p, files[p])
			problems = append(problems, probs...)
			if def != nil {
				defs = append(defs, def)
			}
			continue
		}
		if !strings.HasPrefix(p, Dir+"/") {
			continue
		}
		rel := strings.TrimPrefix(p, Dir+"/")
		if strings.Contains(rel, "/") {
			problems = append(problems, fmt.Sprintf(
				"%s: workflows live directly in %s, not in subdirectories", p, Dir))
			continue
		}
		if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
			problems = append(problems, fmt.Sprintf(
				"%s: a workflow file must end in .yaml or .yml", p))
			continue
		}
		wf, probs := Parse(p, files[p])
		problems = append(problems, probs...)
		if wf != nil {
			out = append(out, wf)
		}
	}

	// One name per definition. A go.yaml and a go.yml would make image-file: go
	// ambiguous, which is a mistake better caught here than at build time.
	type foundImage struct {
		path    string
		content string
		def     *ImageDef
	}
	byName := map[string]foundImage{}
	imagePaths := make([]string, 0, len(images))
	for p := range images {
		imagePaths = append(imagePaths, p)
	}
	sort.Strings(imagePaths)
	for _, p := range imagePaths {
		if !strings.HasPrefix(p, ImageDir+"/") {
			continue
		}
		rel := strings.TrimPrefix(p, ImageDir+"/")
		if strings.Contains(rel, "/") {
			problems = append(problems, fmt.Sprintf(
				"%s: image definitions live directly in %s, not in subdirectories", p, ImageDir))
			continue
		}
		if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
			problems = append(problems, fmt.Sprintf(
				"%s: an image definition must end in .yaml or .yml", p))
			continue
		}
		name, err := ImageName(rel)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		def, probs := ParseImage(p, images[p])
		problems = append(problems, probs...)
		if prev, exists := byName[name]; exists {
			problems = append(problems, fmt.Sprintf(
				"%s: image name %q is already defined by %s", p, name, prev.path))
			continue
		}
		// A definition that did not parse is still recorded, so the job that names it
		// reports the parse problem rather than a second, misleading "has no" one.
		byName[name] = foundImage{path: p, content: images[p], def: def}
	}

	type foundPolicy struct {
		path    string
		content string
		ok      bool
	}
	policyByName := map[string]foundPolicy{}
	policyPaths := make([]string, 0, len(opts.policies))
	for p := range opts.policies {
		policyPaths = append(policyPaths, p)
	}
	sort.Strings(policyPaths)
	for _, p := range policyPaths {
		if !strings.HasPrefix(p, PolicyDir+"/") {
			continue
		}
		rel := strings.TrimPrefix(p, PolicyDir+"/")
		if strings.Contains(rel, "/") {
			problems = append(problems, fmt.Sprintf(
				"%s: policy files live directly in %s, not in subdirectories", p, PolicyDir))
			continue
		}
		if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
			problems = append(problems, fmt.Sprintf(
				"%s: a policy file must end in .yaml or .yml", p))
			continue
		}
		name, err := PolicyName(rel)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		validateErr := ValidatePolicy(p, opts.policies[p])
		if validateErr != nil {
			problems = append(problems, validateErr.Error())
		}
		if prev, exists := policyByName[name]; exists {
			problems = append(problems, fmt.Sprintf(
				"%s: policy name %q is already defined by %s", p, name, prev.path))
			continue
		}
		policyByName[name] = foundPolicy{path: p, content: opts.policies[p], ok: validateErr == nil}
	}

	for _, def := range defs {
		job := def.Job
		if job.ImageFile == "" {
			continue
		}
		if job.ImageRepo != "" {
			// Queue-time resolution keeps failures per job. An unused definition
			// with a broken remote image must not fail unrelated workflows; a
			// workflow that uses this definition resolves it in
			// resolveJobDefinition and reports the failure on the calling job.
			if opts.perJobImageErrors {
				continue
			}
			source := ImageSource{Repo: job.ImageRepo, Path: job.ImagePath, Ref: job.ImageRef}
			if resolver == nil {
				if !opts.allowUnresolvedRemote {
					problems = append(problems, fmt.Sprintf(
						"%s: job.image-file: cannot resolve %s: no repository resolver is configured",
						def.Path, source))
				}
				continue
			}
			content, _, err := resolveImageSource(resolver, source.Repo, source.Path, source.Ref)
			if err != nil {
				problems = append(problems, fmt.Sprintf(
					"%s: job.image-file: cannot resolve %s: %v",
					def.Path, source, err))
				continue
			}
			parsed, probs := ParseImage(source.Path, content)
			if len(probs) > 0 {
				for _, p := range probs {
					problems = append(problems, fmt.Sprintf(
						"%s: job.image-file: %s: %s", def.Path, source, p))
				}
				continue
			}
			if job.Platform != parsed.Platform.OS || job.Architecture != parsed.Platform.Arch {
				problems = append(problems, fmt.Sprintf(
					"%s: job: platform %s/%s does not match %s, which builds %s/%s",
					def.Path, job.Platform, job.Architecture, source,
					parsed.Platform.OS, parsed.Platform.Arch))
			}
			continue
		}
		found, ok := byName[job.ImageFile]
		if !ok {
			problems = append(problems, fmt.Sprintf(
				"%s: job.image-file: %q has no %s",
				def.Path, job.ImageFile, ImagePath(job.ImageFile)))
			continue
		}
		if found.def == nil {
			continue
		}
		if job.Platform != found.def.Platform.OS || job.Architecture != found.def.Platform.Arch {
			problems = append(problems, fmt.Sprintf(
				"%s: job: platform %s/%s does not match %s, which builds %s/%s",
				def.Path, job.Platform, job.Architecture, found.path,
				found.def.Platform.OS, found.def.Platform.Arch))
		}
	}

	for _, wf := range out {
		for i := range wf.Jobs {
			job := &wf.Jobs[i]
			if job.Uses != nil {
				definitionProblem := func(format string, args ...any) {
					message := fmt.Sprintf(format, args...)
					if opts.perJobImageErrors {
						if job.DefinitionError == "" {
							job.DefinitionError = message
						} else {
							job.DefinitionError += "; " + message
						}
						return
					}
					problems = append(problems, message)
				}
				resolveJobDefinition(wf, job, resolver, opts, definitionProblem)
				continue
			}
			if job.PolicyFile != "" {
				found, ok := policyByName[job.PolicyFile]
				if !ok {
					problems = append(problems, fmt.Sprintf(
						"%s: jobs.%s.policy-file: %q has no %s",
						wf.Path, job.ID, job.PolicyFile, PolicyPath(job.PolicyFile)))
				} else if found.ok {
					job.PolicyDefinition = found.content
					job.PolicySHA = PolicyDigest(found.content)
				}
			}
			if job.ImageFile == "" {
				continue
			}
			if job.ImageRepo != "" {
				source := ImageSource{Repo: job.ImageRepo, Path: job.ImagePath, Ref: job.ImageRef}
				remoteProblem := func(format string, args ...any) {
					message := fmt.Sprintf(format, args...)
					if opts.perJobImageErrors {
						if job.ImageError == "" {
							job.ImageError = message
						} else {
							job.ImageError += "; " + message
						}
						return
					}
					problems = append(problems, message)
				}
				if resolver == nil {
					if !opts.allowUnresolvedRemote {
						remoteProblem(
							"%s: jobs.%s.image-file: cannot resolve %s: no repository resolver is configured",
							wf.Path, job.ID, source)
					}
					continue
				}
				requestedRef := source.Ref
				content, resolvedCommit, err := resolveImageSource(resolver, source.Repo, source.Path, source.Ref)
				if err != nil {
					remoteProblem(
						"%s: jobs.%s.image-file: cannot resolve %s: %v",
						wf.Path, job.ID, source, err)
					continue
				}
				def, probs := ParseImage(source.Path, content)
				if len(probs) > 0 {
					for _, p := range probs {
						remoteProblem(
							"%s: jobs.%s.image-file: %s: %s", wf.Path, job.ID, source, p)
					}
					continue
				}
				if job.Platform != def.Platform.OS || job.Architecture != def.Platform.Arch {
					remoteProblem(
						"%s: jobs.%s: platform %s/%s does not match %s, which builds %s/%s",
						wf.Path, job.ID, job.Platform, job.Architecture, source,
						def.Platform.OS, def.Platform.Arch)
					continue
				}
				job.ImageDefinition = content
				job.ImageSHA = ImageDigest(content)
				job.ImageRequestedRef = requestedRef
				job.ImageRef = resolvedCommit
				continue
			}
			found, ok := byName[job.ImageFile]
			if !ok {
				problems = append(problems, fmt.Sprintf(
					"%s: jobs.%s.image-file: %q has no %s",
					wf.Path, job.ID, job.ImageFile, ImagePath(job.ImageFile)))
				continue
			}
			if found.def == nil {
				continue
			}
			// A Pacafile builds one guest. Leasing the job to a runner of another
			// platform would build the wrong image on that host, so the pair is checked
			// where the definition is, not after the VM starts.
			if job.Platform != found.def.Platform.OS || job.Architecture != found.def.Platform.Arch {
				problems = append(problems, fmt.Sprintf(
					"%s: jobs.%s: platform %s/%s does not match %s, which builds %s/%s",
					wf.Path, job.ID, job.Platform, job.Architecture, found.path,
					found.def.Platform.OS, found.def.Platform.Arch))
				continue
			}
			job.ImageDefinition = found.content
			job.ImageSHA = ImageDigest(found.content)
		}
		// Propagate resolution failures to dependent jobs before checking the
		// workflow-wide invariants: a job that will never run must not claim the
		// site publisher or a named artifact from a job that can still run.
		propagateImageErrors(wf)
		if opts.deferWorkflowInvariants {
			continue
		}
		validateResolvedWorkflow(wf, opts, &problems, nil)
		// A job skipped by a workflow-wide conflict also skips its dependents.
		propagateImageErrors(wf)
	}
	return out, problems
}

// parseJobPolicy reads one job's policy declaration from whichever spelling it
// used. It reports whether a policy was declared at all; errors are added to bad.
func parseJobPolicy(id string, jr rawJob, bad func(string, ...any)) (preset, file, document string, declared bool) {
	var sources []struct {
		name string
		node yaml.Node
	}
	for _, candidate := range []struct {
		name string
		node yaml.Node
	}{
		{"policy", jr.Policy},
		{"egress-policy", jr.EgressPolicy},
		{"network-policy", jr.NetworkPolicy},
	} {
		if candidate.node.Kind != 0 {
			sources = append(sources, struct {
				name string
				node yaml.Node
			}{candidate.name, candidate.node})
		}
	}
	policyFile := strings.TrimSpace(jr.PolicyFile)
	count := len(sources)
	if policyFile != "" {
		count++
	}
	if count == 0 {
		return "", "", "", false
	}
	if count > 1 {
		bad("jobs.%s: declare the egress policy once, using either policy or policy-file", id)
		return "", "", "", true
	}
	if policyFile != "" {
		name, err := PolicyName(policyFile)
		if err != nil {
			bad("jobs.%s.policy-file: %v", id, err)
			return "", "", "", true
		}
		return "", name, "", true
	}
	field := sources[0].name
	node := &sources[0].node
	where := "jobs." + id + "." + field
	if node.Tag == "!!null" {
		bad("%s: name a preset (closed or open), a policy file, or a rules mapping", where)
		return "", "", "", true
	}
	switch node.Kind {
	case yaml.ScalarNode:
		value := strings.TrimSpace(node.Value)
		if value == "" {
			bad("%s: name a preset (closed or open), a policy file, or a rules mapping", where)
			return "", "", "", true
		}
		if IsPolicyPreset(value) {
			return value, "", "", true
		}
		name, err := PolicyName(value)
		if err != nil {
			bad("%s: %v (or use the closed/open preset)", where, err)
			return "", "", "", true
		}
		return "", name, "", true
	case yaml.MappingNode:
		// A small wrapper mapping can name a preset or file explicitly; anything
		// else is an inline v1 policy document.
		wrapper := map[string]string{}
		onlyWrapper := true
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i].Value
			if key != "preset" && key != "file" {
				onlyWrapper = false
				break
			}
			wrapper[key] = strings.TrimSpace(node.Content[i+1].Value)
		}
		if onlyWrapper {
			if wrapper["preset"] != "" && wrapper["file"] != "" {
				bad("%s: give preset or file, not both", where)
				return "", "", "", true
			}
			if preset := wrapper["preset"]; preset != "" {
				if !IsPolicyPreset(preset) {
					bad("%s.preset: %q is not a policy preset; use %q or %q", where, preset, PolicyClosed, PolicyOpen)
					return "", "", "", true
				}
				return preset, "", "", true
			}
			if file := wrapper["file"]; file != "" {
				name, err := PolicyName(file)
				if err != nil {
					bad("%s.file: %v", where, err)
					return "", "", "", true
				}
				return "", name, "", true
			}
			bad("%s: the mapping needs preset, file, or policy rules", where)
			return "", "", "", true
		}
		encoded, err := encodePolicyNode(node)
		if err != nil {
			bad("%s: %v", where, err)
			return "", "", "", true
		}
		if err := ValidatePolicy(where, encoded); err != nil {
			bad("%v", err)
			return "", "", "", true
		}
		return "", "", encoded, true
	default:
		bad("%s: name a preset (closed or open), a policy file, or a rules mapping", where)
		return "", "", "", true
	}
}

func encodePolicyNode(node *yaml.Node) (string, error) {
	var value any
	if err := node.Decode(&value); err != nil {
		return "", err
	}
	data, err := yaml.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// validateResolvedWorkflow re-checks the workflow-wide invariants Parse enforces
// across jobs after shared job definitions have been substituted. A definition can bring
// its own pages declaration or named artifacts, which only becomes visible once
// resolution replaces the caller placeholder, so this runs after every job in
// the workflow has been resolved. With per-job errors a conflicting caller job
// is skipped (and its dependents propagated) instead of suppressing unrelated
// jobs.
func validateResolvedWorkflow(wf *Workflow, opts checkOptions, problems *[]string, skipped map[string]bool) {
	order := make([]int, len(wf.Jobs))
	for i := range wf.Jobs {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return wf.Jobs[order[i]].ID < wf.Jobs[order[j]].ID
	})
	pagesJob := ""
	namedArtifacts := map[string]string{}
	for _, idx := range order {
		job := &wf.Jobs[idx]
		if job.SkipError() != "" || skipped[job.ID] {
			continue
		}
		problem := func(format string, args ...any) {
			message := wf.Path + ": " + fmt.Sprintf(format, args...)
			if opts.perJobImageErrors {
				if job.DefinitionError == "" {
					job.DefinitionError = message
				} else {
					job.DefinitionError += "; " + message
				}
				return
			}
			*problems = append(*problems, message)
		}
		if job.Pages != nil {
			if pagesJob == "" {
				pagesJob = job.ID
			} else {
				problem("jobs.%s: only one job per workflow may publish the site; two jobs would "+
					"race to be the site's tree", job.ID)
			}
		}
		for i, art := range job.Artifacts {
			if art.Name == "" {
				continue
			}
			if prev, dup := namedArtifacts[art.Name]; dup {
				problem("jobs.%s.artifacts[%d].name: %q is already declared by jobs.%s; named artifacts are unique in a workflow",
					job.ID, i, art.Name, prev)
				continue
			}
			namedArtifacts[art.Name] = job.ID
		}
	}
}

// propagateImageErrors marks every job that depends, directly or transitively,
// on a job skipped because a cross-repository image or shared job definition could
// not be resolved. A skipped job has no run record, so a queued dependent would
// wait forever for a dependency that will never succeed.
func propagateImageErrors(wf *Workflow) {
	propagateImageErrorsSkipping(wf, nil)
}

func propagateImageErrorsSkipping(wf *Workflow, skipped map[string]bool) {
	jobs := make(map[string]*Job, len(wf.Jobs))
	for i := range wf.Jobs {
		jobs[wf.Jobs[i].ID] = &wf.Jobs[i]
	}
	for changed := true; changed; {
		changed = false
		for i := range wf.Jobs {
			job := &wf.Jobs[i]
			if job.SkipError() != "" || skipped[job.ID] {
				continue
			}
			for _, need := range job.Needs {
				dep := jobs[need]
				if dep == nil || dep.SkipError() == "" {
					continue
				}
				message := fmt.Sprintf(
					"%s: jobs.%s: cannot run because dependency %s was skipped: %s",
					wf.Path, job.ID, need, dep.SkipError())
				if dep.ImageError != "" {
					job.ImageError = message
				} else {
					job.DefinitionError = message
				}
				changed = true
				break
			}
		}
	}
}

// ValidateWorkflowInvariants re-checks the workflow-wide invariants Parse enforces
// across jobs after shared job definitions have been substituted. Jobs already skipped in
// skipped, or carrying a SkipError, do not claim pages or named artifacts. With
// per-job errors a conflicting job is marked DefinitionError and its dependents are
// propagated, so unrelated jobs in the same workflow still run.
func ValidateWorkflowInvariants(wf *Workflow, skipped map[string]bool) {
	var problems []string
	validateResolvedWorkflow(wf, checkOptions{perJobImageErrors: true}, &problems, skipped)
	propagateImageErrorsSkipping(wf, skipped)
}

// validPaths trims and validates a path-filter list. Path filters cannot climb out
// of the tree, and they cannot be empty: a pattern that matches nothing would leave
// a workflow permanently silent.
func validPaths(list []string, where string, bad func(string, ...any)) []string {
	if len(list) > MaxPaths {
		bad("%s: %d patterns, limit %d", where, len(list), MaxPaths)
	}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		p := strings.TrimSpace(raw)
		switch {
		case p == "":
			bad("%s: an empty pattern matches no path", where)
			continue
		case strings.HasPrefix(p, "/"):
			bad("%s: %q must be relative to the repository root", where, p)
			continue
		case strings.Contains(p, ".."):
			bad("%s: %q must not contain ..", where, p)
			continue
		case !pathGlob.MatchString(p):
			bad("%s: %q is not a path pattern", where, p)
			continue
		}
		out = append(out, p)
	}
	return out
}

// parseEventNode handles an event key written as an empty value (`issue:`) or as a
// mapping. The outer decoder skips a null into a struct field, so the key is read
// as a yaml.Node and absence (Kind 0) stays different from "present and empty".
func parseEventNode(node *yaml.Node, where string, allowed, defaults, allowedFilters []string) (*EventTrigger, string) {
	if node.Kind == 0 {
		return nil, ""
	}
	var raw rawEventTrigger
	if err := raw.UnmarshalYAML(node); err != nil {
		return nil, fmt.Sprintf("%s: %v", where, err)
	}
	return parseEventTrigger(raw, where, allowed, defaults, allowedFilters)
}

func parseEventTrigger(raw rawEventTrigger, where string, allowed, defaults, allowedFilters []string) (*EventTrigger, string) {
	if !raw.Set {
		return nil, ""
	}
	types := raw.Types
	if len(types) == 0 {
		types = defaults
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(types))
	for _, value := range types {
		action := strings.TrimSpace(value)
		if !containsString(allowed, action) {
			return nil, fmt.Sprintf("%s.types: %q is not an action (%s)", where, value, strings.Join(allowed, ", "))
		}
		if seen[action] {
			continue
		}
		seen[action] = true
		out = append(out, action)
	}
	trigger := &EventTrigger{Types: out}
	for _, filter := range []struct {
		name   string
		values *[]string
		dest   *[]string
	}{
		{"mentioned", raw.Mentioned, &trigger.Mentioned},
		{"replied-to", raw.RepliedTo, &trigger.RepliedTo},
		{"assigned-to", raw.AssignedTo, &trigger.AssignedTo},
	} {
		if filter.values == nil {
			continue
		}
		if !containsString(allowedFilters, filter.name) {
			return nil, fmt.Sprintf("%s.%s is not available on this trigger", where, filter.name)
		}
		names, problem := parseAccountFilter(where+"."+filter.name, *filter.values)
		if problem != "" {
			return nil, problem
		}
		*filter.dest = names
	}
	if raw.Kinds != nil {
		if !containsString(allowedFilters, "kinds") {
			return nil, fmt.Sprintf("%s.kinds is not available on this trigger", where)
		}
		kinds, problem := parseCommentKindFilter(where+".kinds", *raw.Kinds)
		if problem != "" {
			return nil, problem
		}
		trigger.Kinds = kinds
	}
	if raw.States != nil {
		if !containsString(allowedFilters, "states") {
			return nil, fmt.Sprintf("%s.states is not available on this trigger", where)
		}
		states, problem := parseReviewStateFilter(where+".states", *raw.States)
		if problem != "" {
			return nil, problem
		}
		trigger.States = states
	}
	if raw.IncludeSelf != nil {
		if !containsString(allowedFilters, "include-self") {
			return nil, fmt.Sprintf("%s.include-self is not available on this trigger", where)
		}
		trigger.IncludeSelf = *raw.IncludeSelf
	}
	if raw.Author != nil {
		if !containsString(allowedFilters, "author") {
			return nil, fmt.Sprintf("%s.author is not available on this trigger", where)
		}
		if raw.Author.Names != nil {
			names, problem := parseAccountFilter(where+".author.name", *raw.Author.Names)
			if problem != "" {
				return nil, problem
			}
			trigger.Author.Names = names
		}
		if raw.Author.Role != nil {
			parsed, err := role.Parse(*raw.Author.Role)
			if err != nil {
				return nil, fmt.Sprintf("%s.author.role: %v", where, err)
			}
			if parsed == role.None {
				return nil, fmt.Sprintf("%s.author.role: use reader, contributor, runner, maintainer or admin", where)
			}
			trigger.Author.Role = parsed
		}
		if len(trigger.Author.Names) == 0 && trigger.Author.Role == role.None {
			return nil, fmt.Sprintf("%s.author: give name, role, or both", where)
		}
	}
	return trigger, ""
}

func parseCommentKindFilter(where string, values []string) ([]string, string) {
	if len(values) == 0 {
		return nil, fmt.Sprintf("%s: needs at least one comment kind", where)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		kind := strings.TrimSpace(raw)
		if !containsString(commentKinds, kind) {
			return nil, fmt.Sprintf("%s: %q is not a comment kind (%s)", where, raw, strings.Join(commentKinds, ", "))
		}
		if seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
	}
	return out, ""
}

func parseAccountFilter(where string, values []string) ([]string, string) {
	if len(values) == 0 {
		return nil, fmt.Sprintf("%s: needs at least one account", where)
	}
	if len(values) > MaxFilterAccounts {
		return nil, fmt.Sprintf("%s: %d accounts, limit %d", where, len(values), MaxFilterAccounts)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if name == "" {
			return nil, fmt.Sprintf("%s: an empty account name is not a filter", where)
		}
		if !accountRE.MatchString(name) {
			return nil, fmt.Sprintf("%s: %q is not an account name (2-32 characters: lowercase letters, digits, - and _)", where, raw)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out, ""
}

func parseDispatch(raw rawDispatch) (*Dispatch, []string) {
	inputs, problems := parseInputMap("on.workflow-dispatch.inputs", raw.Inputs)
	if len(problems) > 0 {
		return nil, problems
	}
	return &Dispatch{Inputs: inputs}, nil
}

func parseInputMap(prefix string, raw map[string]rawDispatchInput) (map[string]DispatchInput, []string) {
	var problems []string
	inputs := map[string]DispatchInput{}
	if len(raw) > MaxDispatchInputs {
		problems = append(problems, fmt.Sprintf("%s: %d inputs, limit %d",
			prefix, len(raw), MaxDispatchInputs))
	}
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		where := prefix + "." + name
		rawInput := raw[name]
		if !dispatchInputRE.MatchString(name) {
			problems = append(problems, fmt.Sprintf("%s: names are 1-32 characters, letters, digits, _ and -, starting with a letter or _", where))
			continue
		}
		inputType := strings.TrimSpace(rawInput.Type)
		if inputType == "" {
			inputType = "string"
		}
		switch inputType {
		case "string", "boolean", "number", "choice":
		default:
			problems = append(problems, fmt.Sprintf("%s.type: %q is not a type (string, boolean, number, choice)", where, inputType))
			continue
		}
		description := strings.TrimSpace(rawInput.Description)
		if len(description) > MaxDescriptionBytes {
			problems = append(problems, fmt.Sprintf("%s.description: %d bytes, limit %d", where, len(description), MaxDescriptionBytes))
		}
		if strings.ContainsFunc(description, func(r rune) bool {
			return r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029'
		}) {
			problems = append(problems, fmt.Sprintf("%s.description: must be one line of text", where))
		}
		defaultValue := strings.TrimSpace(rawInput.Default)
		if rawInput.DefaultSet && len(defaultValue) > MaxDispatchValueBytes {
			problems = append(problems, fmt.Sprintf("%s.default: %d bytes, limit %d", where, len(defaultValue), MaxDispatchValueBytes))
		}
		options := make([]string, 0, len(rawInput.Options))
		seenOptions := map[string]bool{}
		for _, option := range rawInput.Options {
			option = strings.TrimSpace(option)
			if option == "" {
				problems = append(problems, fmt.Sprintf("%s.options: an empty choice is not a value", where))
				continue
			}
			if seenOptions[option] {
				continue
			}
			seenOptions[option] = true
			options = append(options, option)
		}
		if inputType == "choice" {
			if len(options) == 0 {
				problems = append(problems, fmt.Sprintf("%s.options: a choice needs at least one option", where))
			}
			if rawInput.DefaultSet && !seenOptions[defaultValue] {
				problems = append(problems, fmt.Sprintf("%s.default: %q is not one of the options", where, defaultValue))
			}
		} else if len(options) > 0 {
			problems = append(problems, fmt.Sprintf("%s.options: only a choice input takes options", where))
		}
		if rawInput.DefaultSet {
			if problem := validDispatchValue(inputType, defaultValue, options); problem != "" {
				problems = append(problems, fmt.Sprintf("%s.default: %s", where, problem))
			}
		}
		inputs[name] = DispatchInput{
			Description: description,
			Type:        inputType,
			Required:    rawInput.Required,
			Default:     defaultValue,
			DefaultSet:  rawInput.DefaultSet,
			Options:     options,
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return inputs, nil
}

// ResolveDispatchInputs applies the declared types, defaults and required flags to
// a manual run's values. It returns the values a step should see; an optional input
// with no value is absent rather than an empty string, so a step can tell "not set"
// from "set to empty".
func (w *Workflow) ResolveDispatchInputs(given map[string]string) (map[string]string, []string) {
	if w.Dispatch == nil {
		return nil, []string{"this workflow has no workflow-dispatch trigger"}
	}
	return resolveInputValues(w.Dispatch.Inputs, given)
}

func resolveInputValues(declared map[string]DispatchInput, given map[string]string) (map[string]string, []string) {
	var problems []string
	for name := range given {
		if _, ok := declared[name]; !ok {
			problems = append(problems, fmt.Sprintf("%q is not a declared input", name))
		}
	}
	names := make([]string, 0, len(declared))
	for name := range declared {
		names = append(names, name)
	}
	sort.Strings(names)
	values := map[string]string{}
	for _, name := range names {
		decl := declared[name]
		value, givenValue := given[name]
		if !givenValue {
			if !decl.DefaultSet {
				if decl.Required {
					problems = append(problems, fmt.Sprintf("%s is required", name))
				}
				continue
			}
			value = decl.Default
		}
		if len(value) > MaxDispatchValueBytes {
			problems = append(problems, fmt.Sprintf("%s: %d bytes, limit %d", name, len(value), MaxDispatchValueBytes))
			continue
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			problems = append(problems, fmt.Sprintf("%s: must be one line", name))
			continue
		}
		if problem := validDispatchValue(decl.Type, value, decl.Options); problem != "" {
			problems = append(problems, fmt.Sprintf("%s: %s", name, problem))
			continue
		}
		values[name] = value
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return values, nil
}

func validDispatchValue(kind, value string, options []string) string {
	switch kind {
	case "boolean":
		if _, err := strconv.ParseBool(value); err != nil {
			return fmt.Sprintf("%q is not true or false", value)
		}
	case "number":
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return fmt.Sprintf("%q is not a number", value)
		}
	case "choice":
		if !containsString(options, value) {
			return fmt.Sprintf("%q is not one of %s", value, strings.Join(options, ", "))
		}
	}
	return ""
}

// Cron is one parsed five-field schedule. The fields are minute, hour, day of
// month, month, and day of week, in UTC. It supports *, lists, ranges, and a step
// on * or a range. Names and @shorthands are not part of the format.
type Cron struct {
	minute, hour, dayOfMonth, month, dayOfWeek uint64
	dayOfMonthAny, dayOfWeekAny                bool
}

// ParseCron parses one schedule expression.
func ParseCron(spec string) (*Cron, error) {
	fields := strings.Fields(spec)
	if len(fields) != 5 {
		return nil, fmt.Errorf("%q needs 5 fields (minute hour day month weekday)", spec)
	}
	c := &Cron{}
	var err error
	if c.minute, _, err = parseCronField(fields[0], 0, 59, false); err != nil {
		return nil, fmt.Errorf("minute: %w", err)
	}
	if c.hour, _, err = parseCronField(fields[1], 0, 23, false); err != nil {
		return nil, fmt.Errorf("hour: %w", err)
	}
	if c.dayOfMonth, c.dayOfMonthAny, err = parseCronField(fields[2], 1, 31, false); err != nil {
		return nil, fmt.Errorf("day of month: %w", err)
	}
	if c.month, _, err = parseCronField(fields[3], 1, 12, false); err != nil {
		return nil, fmt.Errorf("month: %w", err)
	}
	if c.dayOfWeek, c.dayOfWeekAny, err = parseCronField(fields[4], 0, 7, true); err != nil {
		return nil, fmt.Errorf("day of week: %w", err)
	}
	// Sunday is both 0 and 7. Normalising here means a schedule that says 7 and
	// one that says 0 cannot disagree about the same day.
	if c.dayOfWeek&(1<<7) != 0 {
		c.dayOfWeek |= 1
		c.dayOfWeek &^= 1 << 7
	}
	return c, nil
}

// Matches reports whether t falls in this schedule's minute, hour, and date.
func (c *Cron) Matches(t time.Time) bool {
	if c.minute&(1<<uint(t.Minute())) == 0 || c.hour&(1<<uint(t.Hour())) == 0 ||
		c.month&(1<<uint(int(t.Month()))) == 0 {
		return false
	}
	dayOfMonth := c.dayOfMonth&(1<<uint(t.Day())) != 0
	dayOfWeek := c.dayOfWeek&(1<<uint(int(t.Weekday()))) != 0
	// Cron's odd rule: when both date fields are restricted, either one may match.
	if c.dayOfMonthAny || c.dayOfWeekAny {
		return dayOfMonth && dayOfWeek
	}
	return dayOfMonth || dayOfWeek
}

func parseCronField(field string, min, max int, allowSeven bool) (uint64, bool, error) {
	var mask uint64
	any := false
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, false, fmt.Errorf("empty list entry")
		}
		original := part
		step := 1
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return 0, false, fmt.Errorf("%q has an invalid step", original)
			}
			step = n
			part = part[:i]
		}
		start, end := min, max
		switch {
		case part == "*":
			if step == 1 {
				any = true
			}
		case strings.Contains(part, "-"):
			bounds := strings.SplitN(part, "-", 2)
			var err error
			if start, err = strconv.Atoi(bounds[0]); err != nil {
				return 0, false, fmt.Errorf("%q is not a range", original)
			}
			if end, err = strconv.Atoi(bounds[1]); err != nil {
				return 0, false, fmt.Errorf("%q is not a range", original)
			}
		default:
			if step != 1 {
				return 0, false, fmt.Errorf("%q needs a range or * before /%d", original, step)
			}
			n, err := strconv.Atoi(part)
			if err != nil {
				return 0, false, fmt.Errorf("%q is not a number", original)
			}
			start, end = n, n
		}
		if start < min || end > max || start > end {
			return 0, false, fmt.Errorf("%q is outside %d-%d", original, min, max)
		}
		for n := start; n <= end; n += step {
			if allowSeven && n == 7 {
				mask |= 1 << 7
				continue
			}
			mask |= 1 << uint(n)
		}
	}
	return mask, any, nil
}

// tidyYAMLError drops the Go type name yaml.v3 leaks into its messages, which
// means nothing to someone editing a ci.
func tidyYAMLError(err error) string {
	msg := err.Error()
	msg = strings.ReplaceAll(msg, "yaml: unmarshal errors:\n  ", "")
	for _, suffix := range []string{
		" not found in type ci.rawJob",
		" not found in type ci.rawStep",
		" not found in type ci.rawWorkflow",
		" not found in type ci.raw",
	} {
		msg = strings.ReplaceAll(msg, suffix, " is not a known key here")
	}
	msg = strings.ReplaceAll(msg, "yaml: ", "")
	return strings.TrimSpace(msg)
}

// displayText trims a display name or description and reports why it cannot be
// shown on a page. An absent value is not a problem: the caller supplies the
// default, such as the job ID.
func displayText(where, value string, max int) (text, problem string) {
	text = strings.TrimSpace(value)
	switch {
	case text == "":
		return "", ""
	case len(text) > max:
		return "", fmt.Sprintf("%s: %d bytes, limit %d", where, len(text), max)
	case strings.ContainsFunc(text, func(r rune) bool {
		return r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029'
	}):
		return "", fmt.Sprintf("%s: must be one line of text", where)
	}
	return text, ""
}

// workflowStem is the display name a workflow gets when it declares none: the
// file's base name without its .yaml or .yml extension.
func workflowStem(file string) string {
	base := file
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	return strings.TrimSuffix(strings.TrimSuffix(base, ".yaml"), ".yml")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len(s) > 60 {
		s = s[:57] + "..."
	}
	return s
}

// At loads and validates the workflows in a git tree, with the blob id of each
// file so a run can be pinned to the version it was queued from. Cross-repository
// references are left unresolved because a git handle alone has no access to other
// repositories; callers that can resolve them use AtWithResolver.
func At(g *git.Repo, commit string) ([]*Workflow, []string) {
	return at(g, commit, nil, checkOptions{allowUnresolvedRemote: true})
}

// AtWithResolver is At plus resolution of cross-repository image references.
// Resolution failures are kept on the affected job's ImageError rather than
// returned as tree-wide problems, so one inaccessible or broken remote reference
// skips that job without suppressing unrelated jobs or workflows.
func AtWithResolver(g *git.Repo, commit string, resolver ImageResolver) ([]*Workflow, []string) {
	return at(g, commit, resolver, checkOptions{perJobImageErrors: true})
}

// AtWithResolverDeferred is AtWithResolver except workflow-wide invariant
// validation is deferred until the caller knows which jobs runtime resolution
// (such as a call's event payload limit) will skip. Call ValidateWorkflowInvariants
// once those skips are known. Resolution failures and their dependents are already
// propagated.
func AtWithResolverDeferred(g *git.Repo, commit string, resolver ImageResolver) ([]*Workflow, []string) {
	return at(g, commit, resolver, checkOptions{perJobImageErrors: true, deferWorkflowInvariants: true})
}

func at(g *git.Repo, commit string, resolver ImageResolver, opts checkOptions) ([]*Workflow, []string) {
	if commit == "" || commit == git.ZeroSHA {
		return nil, nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return nil, []string{fmt.Sprintf("cannot read %s: %v", Dir, err)}
	}
	files := map[string]string{}
	images := map[string]string{}
	policies := map[string]string{}
	shas := map[string]string{}
	for _, e := range blobs {
		switch {
		case strings.HasPrefix(e.Name, Dir+"/"), strings.HasPrefix(e.Name, JobDefinitionDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return nil, []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			files[e.Name] = string(data)
			shas[e.Name] = e.SHA
		case strings.HasPrefix(e.Name, ImageDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return nil, []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			images[e.Name] = string(data)
		case strings.HasPrefix(e.Name, PolicyDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return nil, []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			policies[e.Name] = string(data)
		}
	}
	opts.policies = policies
	wfs, problems := checkWithImagesOptions(files, images, resolver, opts)
	for _, wf := range wfs {
		wf.BlobSHA = shas[wf.Path]
	}
	return wfs, problems
}

// ValidateTree checks the workflows and shared job definitions in a git tree.
// Called from pre-receive, so a bad file fails the push that introduced it. Cross-repository references are
// syntax-checked here but resolved when the job is queued, because pre-receive has
// no reliable repository access or actor context.
func ValidateTree(g *git.Repo, commit string) []string {
	if commit == "" || commit == git.ZeroSHA {
		return nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return []string{fmt.Sprintf("cannot read %s: %v", Dir, err)}
	}
	files := map[string]string{}
	images := map[string]string{}
	policies := map[string]string{}
	for _, e := range blobs {
		switch {
		case strings.HasPrefix(e.Name, Dir+"/"), strings.HasPrefix(e.Name, JobDefinitionDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			files[e.Name] = string(data)
		case strings.HasPrefix(e.Name, ImageDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			images[e.Name] = string(data)
		case strings.HasPrefix(e.Name, PolicyDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			policies[e.Name] = string(data)
		}
	}
	_, problems := checkWithImagesOptions(files, images, nil, checkOptions{allowUnresolvedRemote: true, policies: policies})
	return problems
}

// CheckDir validates the workflows in a working tree, for `vole workflow check`.
func CheckDir(root string) ([]*Workflow, []string, error) {
	return CheckDirWithResolver(root, nil)
}

// CheckDirWithResolver validates the workflows and shared job definitions in a
// working tree and resolves cross-repository references when resolver is available.
func CheckDirWithResolver(root string, resolver ImageResolver) ([]*Workflow, []string, error) {
	read := func(dir string, into map[string]string) error {
		return filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir)), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".yaml") && !strings.HasSuffix(d.Name(), ".yml") {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				rel = p
			}
			into[filepath.ToSlash(rel)] = string(data)
			return nil
		})
	}
	files := map[string]string{}
	images := map[string]string{}
	policies := map[string]string{}
	if err := read(Dir, files); err != nil {
		return nil, nil, err
	}
	if err := read(JobDefinitionDir, files); err != nil {
		return nil, nil, err
	}
	if err := read(ImageDir, images); err != nil {
		return nil, nil, err
	}
	if err := read(PolicyDir, policies); err != nil {
		return nil, nil, err
	}
	wfs, problems := checkWithImagesOptions(files, images, resolver, checkOptions{policies: policies})
	return wfs, problems, nil
}

func parseReviewStateFilter(where string, values []string) ([]string, string) {
	if len(values) == 0 {
		return nil, fmt.Sprintf("%s: needs at least one review state", where)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		state := strings.TrimSpace(raw)
		if !containsString(reviewStates, state) {
			return nil, fmt.Sprintf("%s: %q is not a review state (%s)", where, raw, strings.Join(reviewStates, ", "))
		}
		if seen[state] {
			continue
		}
		seen[state] = true
		out = append(out, state)
	}
	return out, ""
}

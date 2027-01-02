// Package agent implements the Vole CI agent.
//
// A runner connects to the instance over SSH with the key its account pushes
// with, leases one job at a time, and gives the job a disposable checkout. Steps
// run in a container built from the image the workflow names, or from a pinned
// .vole/images definition; the runner's key and trusted Git cache stay outside.
// The runner streams the log while the job runs, uploads artifacts, and sends the
// attempt to the server with its finish message. This package is the agent;
// argument parsing and the CLI's messages stay in cmd/vole.
package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"rodent.software/vole/ci"
	jobcache "rodent.software/vole/ci/cache"
	"rodent.software/vole/ci/execute"
	"rodent.software/vole/ci/redact"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/client"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/internal/coverage"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// leaseWait is how long an idle runner parks on the lease before asking again. It is
// below the 60-second cap the server applies and long enough that a quiet pool is
// invisible in the queue's load.
const leaseWait = 25 * time.Second

// cacheTrimInterval is how often the runner bounds the job cache between jobs. A
// namespace that is past the cap while a job has it mounted is skipped and taken on
// a later pass, so a longer gap costs disk, not correctness.
const cacheTrimInterval = 5 * time.Minute

// reconcileInterval is how often a running runner looks for guests and build
// leftovers that no active slot owns, so a hung cleanup or a killed predecessor
// does not leave a VM consuming host memory until the next service restart.
const reconcileInterval = time.Minute

// How long a slot waits before dialling again after its session failed, and the cap
// that keeps a revoked key from filling the journal while still picking a long
// outage up promptly.
const (
	reconnectDelay = 2 * time.Second
	reconnectMax   = 30 * time.Second
)

// The two ways a lease ends mid-job are reported by execute.ErrLeaseLost and
// execute.ErrCanceled, because an executor is what has to stop when one of them
// happens. There is nothing to report for the first; the attempt is still worth
// reporting for the second, since a canceled run has a story and the partial log and
// step timings are it.

// errStopped says this slot was asked to stop while it held no job. The session was
// hung up so a parked lease would answer instead of sitting out its wait, and nothing
// is lost: a slot that holds no job holds no work.
var errStopped = errors.New("the runner is stopping")

// refusedJob says the instance handed this runner a job whose shape this runner does
// not accept. Reconnecting would ask the same instance the same question, so the
// error stops every slot and the process says why: a runner that kept looping would
// lease the same job again and refuse it again.
type refusedJob struct{ err error }

func (r refusedJob) Error() string { return r.err.Error() }
func (r refusedJob) Unwrap() error { return r.err }

type runnerStep struct {
	Name    string `json:"name"`
	Run     string `json:"run"`
	Timeout string `json:"timeout"`
}

type runnerJob struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
	SHA  string `json:"sha"`
	// Attempt is which try at this job this is. The record lives under it, so the
	// runner has to know the number it is reporting.
	Attempt int `json:"attempt"`
	// Ref, WorkflowSHA and StepsSHA are part of what this runner signs when the
	// attempt ends: the exact revision, the exact workflow file, and the digest of
	// the steps that were pinned when the job was queued.
	Ref         string       `json:"ref"`
	WorkflowSHA string       `json:"workflow_sha"`
	StepsSHA    string       `json:"steps_sha"`
	Branch      string       `json:"branch"`
	Workflow    string       `json:"workflow"`
	Job         string       `json:"job"`
	Steps       []runnerStep `json:"steps"`
	// Trigger and EventPayload are the pinned event that requested this run. The
	// runner writes the payload into a file and sets VOLE_EVENT, VOLE_EVENT_ACTION
	// and VOLE_EVENT_PATH; it is data, never an interpolated command.
	Trigger       string `json:"trigger,omitempty"`
	TriggerAction string `json:"trigger_action,omitempty"`
	EventPayload  string `json:"event_payload,omitempty"`
	// Network is the isolation the job asked for with `network:`, or empty when the
	// workflow did not say. The runner applies it to the container it starts, so the
	// job's request decides and the machine's default is what an unspecified job gets.
	Network string `json:"network,omitempty"`
	// Policy, PolicyFile, PolicyDefinition and PolicySHA are the job's pinned egress
	// policy declaration. The runner validates it, refuses it when the machine cannot
	// enforce policy, and passes the pinned document or preset to Paca.
	Policy           string `json:"policy,omitempty"`
	PolicyFile       string `json:"policy_file,omitempty"`
	PolicyDefinition string `json:"policy_definition,omitempty"`
	PolicySHA        string `json:"policy_sha,omitempty"`
	// Timeout is the job's budget as a duration string, or empty when it has none.
	// The runner starts the clock with the first step and cuts every later step short
	// when the budget runs out.
	Timeout string `json:"timeout,omitempty"`
	// Bot is the account this job acts as, and Credential is the key it may act with.
	// The key is written into the run directory and is valid until the run ends.
	Bot        string            `json:"bot,omitempty"`
	Credential *runnerCredential `json:"credential,omitempty"`
	// CredentialError means the job asked for an account it cannot act as. The runner
	// fails the job before the container starts rather than running it without a key.
	CredentialError string `json:"credential_error,omitempty"`
	// HostKey is the instance's public host key line, so the job can verify the host
	// it pushes to without scanning it.
	HostKey string `json:"host_key,omitempty"`
	// Image is "file:<name>" for a PacaFile under .vole/images. ImageDefinition
	// is the pinned recipe and ImageSHA its digest; the runner builds it locally.
	Image             string `json:"image"`
	ImageFile         string `json:"image_file,omitempty"`
	ImageDefinition   string `json:"image_definition,omitempty"`
	ImageSHA          string `json:"image_sha,omitempty"`
	ImageRepo         string `json:"image_repo,omitempty"`
	ImagePath         string `json:"image_path,omitempty"`
	ImageRef          string `json:"image_ref,omitempty"`
	ImageRequestedRef string `json:"image_requested_ref,omitempty"`
	// Library provenance and pinned .vole/ files for a job from a shared definition.
	LibraryRepo           string           `json:"library_repo,omitempty"`
	LibraryPath           string           `json:"library_path,omitempty"`
	LibraryRef            string           `json:"library_ref,omitempty"`
	LibraryRequestedRef   string           `json:"library_requested_ref,omitempty"`
	LibraryWorkflowSHA    string           `json:"library_workflow_sha,omitempty"`
	LibraryWorkflowDigest string           `json:"library_workflow_digest,omitempty"`
	LibraryDigest         string           `json:"library_digest,omitempty"`
	LibraryFiles          []ci.LibraryFile `json:"library_files,omitempty"`
	// Platform and Architecture are the guest the run declared. The runner refuses
	// a pair it does not advertise, and the executor checks the image's own guest
	// against it before a VM starts.
	Platform     string `json:"platform"`
	Architecture string `json:"architecture"`
	// Env is the job's declared environment, pinned when the run was queued.
	Env map[string]string `json:"env,omitempty"`
	// Secrets are the declared secrets this repository has, and Missing are the
	// names it declared that it does not. A missing one leaves its variable unset and
	// gets a line in the log; it is not a failure, because a workflow is allowed an
	// optional secret.
	Secrets map[string]runnerSecret `json:"secrets,omitempty"`
	Missing []runnerSecretIssue     `json:"missing_secrets,omitempty"`
	// Artifacts are path patterns, expanded in the checkout after the steps pass.
	Artifacts     []string             `json:"artifacts,omitempty"`
	ArtifactDecls []runnerArtifactDecl `json:"artifact_decls,omitempty"`
	// Inputs are the pinned artifact sets materialized before the first step.
	// InputError is a resolution failure the runner reports as a setup failure.
	Inputs     []runnerInput `json:"inputs,omitempty"`
	InputError string        `json:"input_error,omitempty"`
	// Coverage is the pinned report path and format, or empty when the job
	// declares none.
	CoveragePath   string `json:"coverage_path,omitempty"`
	CoverageFormat string `json:"coverage_format,omitempty"`
	// Tag is set for a tag-triggered run; TagAnnotated says whether it carries
	// notes, which is what makes it a release. ReleaseArtifacts are the patterns
	// that also publish to that release.
	Tag              string   `json:"tag,omitempty"`
	TagAnnotated     bool     `json:"tag_annotated,omitempty"`
	ReleaseArtifacts []string `json:"release_artifacts,omitempty"`
	// Pages is the site deploy this run performs, if any.
	Pages *runnerPages `json:"pages,omitempty"`
}

// runnerCredential is the private half of a run's key, delivered once.
type runnerCredential struct {
	PrivateKey  string `json:"private_key"`
	Fingerprint string `json:"fingerprint"`
}

// runnerSecret is one delivered value and the version it came from. The version is
// what the attempt record reports, so a result says which value ran without
// carrying it.
type runnerSecret struct {
	Version int    `json:"version"`
	Value   string `json:"value"`
	Source  string `json:"source,omitempty"`
}

// runnerSecretIssue is a declared secret the instance could not supply. Reason is
// empty when the only reason is that nobody has stored that name.
type runnerSecretIssue struct {
	Name   string `json:"name"`
	Source string `json:"source,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type runnerPages struct {
	Path string `json:"path"`
	Ref  string `json:"ref"`
}

type runnerArtifact struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
	Mode uint32 `json:"mode,omitempty"`
}

type runnerArtifactDecl struct {
	Name    string `json:"name,omitempty"`
	Path    string `json:"path"`
	Release bool   `json:"release,omitempty"`
}

type runnerArtifactSet struct {
	Name  string
	Files []runnerArtifact
}

type runnerInputFile struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
	Mode uint32 `json:"mode,omitempty"`
}

type runnerInput struct {
	Artifact        string            `json:"artifact"`
	Path            string            `json:"path"`
	ProducerRun     string            `json:"producer_run"`
	ProducerAttempt int               `json:"producer_attempt"`
	ProducerJob     string            `json:"producer_job,omitempty"`
	Digest          string            `json:"digest"`
	Files           []runnerInputFile `json:"files"`
}

// runnerLogChunk is one piece of an attempt's log. Offset is where it starts in
// the attempt's file, so the server can refuse a gap or a duplicate.
type runnerLogChunk struct {
	Attempt int    `json:"attempt"`
	Offset  int64  `json:"offset"`
	Data    []byte `json:"data"`
}

// runnerRequest is the wire. A finish carries the attempt's record: the runner
// no longer publishes it to Git, and this channel is what the server checks and
// stores.
type runnerRequest struct {
	Op  string `json:"op"`
	Run string `json:"run"`
	// Record is the attempt's result, sent with finish.
	Record *runs.Record `json:"record,omitempty"`
	// Log is one chunk of the attempt's log, sent while the job runs.
	Log *runnerLogChunk `json:"log,omitempty"`
	// Step is one live step transition. The finish record still carries the
	// authoritative step results; these events only make the running attempt
	// readable before it finishes.
	Step *runs.StepEvent `json:"step,omitempty"`
	// Repos is the --repos filter, sent with every lease. The server intersects it
	// with what the account's role grants, so it can only narrow.
	Repos []string `json:"repos,omitempty"`
	// Labels are what this machine is, sent with every lease so the server can match
	// them against the runs-on a job asked for.
	Labels []string `json:"labels,omitempty"`
	// Guests are the platform/architecture pairs this runner can execute, sent with
	// every lease so the server only hands it a job whose platform and architecture
	// it advertises.
	Guests []string `json:"guests,omitempty"`
	// Network is the network this machine can give, sent with every lease so the
	// server can match it against a job's `network:`. A runner started without
	// --network bridge says none, which is the truth: it cannot provide one.
	Network string `json:"network,omitempty"`
	// Policy reports that this machine can enforce a host-side egress policy. A job
	// that declares a policy is only leased to a runner that can enforce one.
	Policy bool `json:"policy,omitempty"`
	// Version is the binary version, and Host/HostPlatform name the machine, sent
	// with ping and leases so the admin page can tell sessions apart and spot an
	// old runner.
	Version      string `json:"version,omitempty"`
	Host         string `json:"host,omitempty"`
	HostPlatform string `json:"host_platform,omitempty"`
	// Wait is how many seconds an idle lease may park before answering "nothing to
	// do"; the server caps it. It is what makes an idle runner cost a parked channel
	// rather than a query every couple of seconds.
	Wait int `json:"wait,omitempty"`
}

type runnerReply struct {
	Op    string     `json:"op"`
	Error string     `json:"error,omitempty"`
	Run   *runnerJob `json:"run,omitempty"`
	OK    bool       `json:"ok"`
	Lease int        `json:"lease,omitempty"`
	// The account name this session authenticated as, so a runner can say whose
	// results it reports.
	Name string `json:"name,omitempty"`
	// Repos are the repositories this account may run jobs for. A runner answers the
	// "ping" with these so a --repos filter can be checked against them at startup:
	// a filter that matches nothing would otherwise look exactly like a quiet instance.
	Repos []string `json:"repos,omitempty"`
	// LogSize is how much of the log the server has after a log chunk.
	LogSize int64 `json:"log_size,omitempty"`
	// Cancel names the account that asked this run to stop. It rides the heartbeat
	// reply: empty means keep going, and a server that does not send it is one this
	// runner keeps working against, exactly as before.
	Cancel string `json:"cancel,omitempty"`
}

// Options configure one runner process.
type Options struct {
	// Remote is the instance's SSH URL, e.g. ssh://git@host:2222.
	Remote string
	// Dir is where checkouts are cached. Empty means the user cache directory.
	Dir string
	// Repos narrows this runner to the named repositories. The server intersects
	// it with the account's runner role, so it can only subtract.
	Repos []string
	// Labels describe the machine. A job is only leased to a runner carrying every
	// label the job asked for with runs-on.
	Labels []string
	// Guests are the platform/architecture pairs this runner advertises, such as
	// linux/arm64. Empty derives them from what the executor can boot; a non-empty
	// list is the operator's deliberate restriction or expansion of that set.
	Guests []string
	// Once runs one job per slot and exits, which is what a scheduled runner wants.
	Once bool
	// Jobs is how many jobs one process may run at once, one per session. Zero or
	// negative means one. Each slot holds its own VM, so the machine has to carry
	// this many times what --memory and the rest allow.
	Jobs int
	// Executor is accepted for compatibility with older runner commands. Vole
	// runs every job on Paca now; the only accepted value is "paca", and the
	// empty value means the same thing.
	Executor string
	// Network is the default a job gets when its workflow does not name one:
	// none (the default) or bridge.
	Network string
	// Policies are operator-level egress policy layers (Paca preset names or host
	// policy file paths) applied to every networked job this runner takes. They layer
	// with the job's own policy and cannot be widened by it. Empty leaves the
	// pre-policy behavior.
	Policies []string
	// Version is the binary version this runner reports to the instance. The CLI
	// fills it from `vole version`; an empty value leaves the instance saying it
	// does not know rather than claiming a version.
	Version string
	// Memory and CPUs are optional VM limits. Empty leaves Paca's image defaults.
	Memory string
	CPUs   string
	// DiskReserve is how much free space the runner insists on keeping under Dir. A
	// job that takes the filesystem below it is stopped, because a job tree is a host
	// bind mount with no quota and the machine is shared. Zero disables the check.
	DiskReserve int64

	// NoCache turns off the per-repository cache that lets a job reuse downloads
	// and compiled output between runs. A runner without one is slower and has
	// nothing to poison, which is the trade.
	NoCache bool
	// CacheMaxBytes caps that cache. Zero means the default; see ci/cache.
	CacheMaxBytes int64

	// GitCacheMaxBytes caps the saved checkouts of the repositories this runner has
	// built. A job clones from the saved checkout instead of downloading the history
	// again, so the cap trades disk for network. Negative means the default, and zero
	// keeps every checkout; see DefaultGitCacheBytes and gitcache.go.
	GitCacheMaxBytes int64

	// ImageMaxAge bounds Paca's image storage by age. Images no run uses that are
	// older than this are pruned at startup and on the cache trimmer's beat; zero
	// keeps every image.
	ImageMaxAge time.Duration
}

// Run leases and executes CI jobs until the context ends, a slot is told to stop,
// or (with Once) every slot has handled one job.
//
// Everything that belongs to the process happens here, once: the directories, the
// cache bounds, the leftovers of a killed predecessor, and the connections. The
// slots then share all of it and differ in nothing but their session, which is what
// lets --jobs run several jobs on one machine without each of them repeating the
// startup work or racing it.
func Run(ctx context.Context, opts Options) error {
	if opts.Remote == "" {
		return errors.New("--remote is required, e.g. --remote ssh://git@example.com:2222")
	}
	// Everything below is one process's work, so one cancellation covers it: the
	// cache trimmer and the slots stop together when a slot fails for a reason the
	// others cannot fix.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cache := opts.Dir
	if cache == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			base = os.TempDir()
		}
		cache = filepath.Join(base, "vole-runner")
	}
	cache, err := filepath.Abs(cache)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return err
	}

	box, err := newRunnerBox(opts, cache)
	if err != nil {
		return err
	}
	// The backend being installed is not the backend being able to execute. Probe
	// before anything is leased: a machine that cannot execute is not a degraded
	// runner, and an attempt spent proving it is a commit blamed for the machine's
	// problem.
	if err := box.exec.Probe(ctx); err != nil {
		return err
	}
	cleanupJobTrees(cache)
	// What a killed predecessor left behind belongs to the backend: it knows how to
	// name and find its own work, and this is the only place that has to say so.
	if err := box.exec.Reconcile(ctx); err != nil {
		return err
	}
	go func() {
		ticker := time.NewTicker(reconcileInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := box.exec.Reconcile(ctx); err != nil {
					fmt.Fprintf(os.Stderr, "vole runner: reconciling stale guests: %v\n", err)
				}
			}
		}
	}()
	// Bound the saved checkouts before work starts, the same way the job cache is
	// bound below: a runner whose disk filled up while it was not watching should
	// not start by failing a job.
	gitCacheMax := opts.GitCacheMaxBytes
	if gitCacheMax < 0 {
		gitCacheMax = DefaultGitCacheBytes
	}
	maintainTrustedCaches(cache, gitCacheMax, "")
	// Image storage lives in the runtime, not under cache, so it is bounded through
	// the runtime's own prune. Do it before the first lease for the reason the caches
	// above are bounded here: a host that filled up while nobody was watching should
	// reclaim before it fails a job, not after.
	imageTrim := newImageTrimmer(box.exec, opts.ImageMaxAge)
	if imageTrim.enabled() {
		imageTrim.trim(ctx)
		go imageTrim.loop(ctx)
	}

	// The directory is mounted whether or not it is reused: an image that sets
	// GOCACHE=/cache/go-build must work under --no-cache too, and a non-root job
	// cannot create /cache in the image's own (root-owned) tree.
	cacheRoot := filepath.Join(cache, "cache")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return fmt.Errorf("prepare the job cache: %w", err)
	}
	cacheMax := opts.CacheMaxBytes
	if cacheMax <= 0 {
		cacheMax = jobcache.DefaultBytes
	}
	if opts.NoCache {
		// Nothing survives, so nothing needs bounding; empty what a killed runner
		// left behind.
		_ = jobcache.Clear(cacheRoot)
	} else {
		if removed, err := jobcache.Trim(cacheRoot, cacheMax); err == nil && removed > 0 {
			// A killed runner leaves whatever the last job wrote; bound it before work
			// starts rather than after the disk is full.
			fmt.Fprintf(os.Stderr, "vole runner: trimmed %s from the job cache\n", format.Bytes(removed))
		}
		// Bound it between jobs too, but on its own beat rather than at the end of
		// every job: eviction is whole-namespace and passes over a namespace a job
		// has mounted, so it is a disk-pressure check rather than the last step of a
		// build.
		go trimJobCache(ctx, cacheRoot, cacheMax)
	}

	// A label has to be one the workflow validator would accept, or the machine would
	// advertise something no job can ask for — a typo with no symptom at all.
	for _, label := range opts.Labels {
		if err := ci.ValidLabel(label); err != nil {
			return fmt.Errorf("--label %w", err)
		}
		if ci.PlatformLabel(label) {
			return fmt.Errorf("--label %q: platform and architecture are not labels; use --guest %s/<amd64|arm64> and keep --label for machine labels such as gpu", label, ci.NormalizePlatform(label))
		}
	}
	if len(box.guests) == 0 {
		return fmt.Errorf("this runner advertises no guest platform/architecture pair; pass --guest <platform>/<arch> (for example linux/arm64) if this machine can run one")
	}

	jobs := opts.Jobs
	if jobs < 1 {
		jobs = 1
	}

	// One session per slot, all connected before the first lease: a slot that cannot
	// reach the instance is a startup failure, not a job that fails later and less
	// clearly.
	slots := make([]*slot, 0, jobs)
	for i := 0; i < jobs; i++ {
		sl := &slot{opts: opts, cache: cache, box: box, cacheRoot: cacheRoot, gitCacheMax: gitCacheMax}
		if err := sl.connect(); err != nil {
			closeSlots(slots)
			return err
		}
		// --repos narrows the account's grant. Check it against the grant now: a filter
		// that matches nothing is indistinguishable from a quiet instance, so it would
		// idle forever while looking healthy — cheaper to find at startup than after a
		// build that never arrives. Every slot gets the same answer, so it is asked
		// once.
		if i == 0 {
			if err := checkRepoFilter(opts.Repos, sl.who); err != nil {
				sl.close()
				closeSlots(slots)
				return err
			}
		}
		slots = append(slots, sl)
	}

	if opts.NoCache {
		fmt.Fprintf(os.Stderr, "vole runner: job cache in %s, emptied after every job\n", cacheRoot)
	} else {
		fmt.Fprintf(os.Stderr, "vole runner: job cache in %s, capped at %s\n",
			cacheRoot, format.Bytes(cacheMax))
	}
	fmt.Fprintf(os.Stderr, "vole runner: %s\n", slots[0].describe(jobs))
	fmt.Fprintf(os.Stderr, "vole runner: jobs run in Paca guests on %s\n", box.caps.Backend)
	if box.caps.Root {
		fmt.Fprintln(os.Stderr, "vole runner: warning: jobs run as root in their VM, so a job can "+
			"rewrite its own image; the VM is discarded when the job ends")
	}

	// The slots share a process, so a failure one of them cannot fix — a job this
	// runner refuses to execute — stops them all rather than leaving the process
	// half-alive with an answer nobody is going to change.
	var (
		wg      sync.WaitGroup
		stopMu  sync.Mutex
		stopErr error
	)
	halt := func(err error) {
		stopMu.Lock()
		if stopErr == nil {
			stopErr = err
		}
		stopMu.Unlock()
		cancel()
	}
	for _, sl := range slots {
		wg.Add(1)
		go func(sl *slot) {
			defer wg.Done()
			if err := sl.run(ctx); err != nil {
				halt(err)
			}
		}(sl)
	}
	wg.Wait()
	return stopErr
}

// slot is one worker: one session, at most one job at a time. --jobs N is N of
// these. They share the process, the cache root and the saved checkouts, and
// differ only in the session they lease on, because a lease is answered on the
// channel that asked for it.
type slot struct {
	opts        Options
	cache       string
	box         runnerBox
	cacheRoot   string
	gitCacheMax int64
	// sess is this slot's connection, nil between a failure and the reconnect.
	sess *runnerSession
	// who is the account the current session authenticated as. The answer is what
	// the runner reports its results under, so a session without one is not a
	// session yet.
	who runnerReply
}

// connect dials this slot's session and asks who the instance thinks it is.
func (sl *slot) connect() error {
	sess, err := dialRunner(sl.opts.Remote)
	if err != nil {
		return err
	}
	guests, network := ci.GuestStrings(sl.box.guests), sl.box.cfg.Network
	policy := sl.box.capabilityPolicy()
	host, _ := os.Hostname()
	hostPlatform := runtime.GOOS + "/" + runtime.GOARCH
	// Announce what this slot can take with the identity query, so the admin page
	// shows the real capabilities and build from the moment it connects, even if
	// the first thing it does is take a job and stay busy.
	who, err := sess.call(runnerRequest{
		Op: "ping", Repos: sl.opts.Repos, Labels: sl.opts.Labels, Guests: guests, Network: network, Policy: policy,
		Version: sl.opts.Version, Host: host, HostPlatform: hostPlatform,
	})
	if err != nil {
		sess.close()
		return err
	}
	if who.Error != "" {
		sess.close()
		return errors.New(who.Error)
	}
	sess.name = who.Name
	sess.repos, sess.labels = sl.opts.Repos, sl.opts.Labels
	sess.guests, sess.network, sess.policy = guests, network, policy
	sess.version, sess.host, sess.hostPlatform = sl.opts.Version, host, hostPlatform
	sess.cacheRoot, sess.cacheReuse = sl.cacheRoot, !sl.opts.NoCache
	sess.diskRoot, sess.diskReserve = sl.cache, sl.opts.DiskReserve
	sl.sess, sl.who = sess, who
	return nil
}

// close ends this slot's session, if it has one.
func (sl *slot) close() {
	if sl.sess != nil {
		sl.sess.close()
		sl.sess = nil
	}
}

// describe is the line the runner prints when it starts work, because "why is
// nothing running" is answered by reading what it says it will take.
func (sl *slot) describe(jobs int) string {
	return sl.sess.describe(sl.who.Name, jobs)
}

// run keeps this slot working until the context ends. A lost connection is the
// slot's problem rather than the runner's: it reconnects and carries on, so one
// flaky link does not take the other slots' jobs with it, and the job that was
// running is requeued when its lease expires. A refused job is the exception — see
// refusedJob — because reconnecting would ask the same instance the same question.
func (sl *slot) run(ctx context.Context) error {
	defer sl.close()
	delay := reconnectDelay
	for {
		if err := ctx.Err(); err != nil {
			return nil //nolint:nilerr // cancellation is a clean slot stop
		}
		if sl.sess == nil {
			if err := sl.connect(); err != nil {
				if sl.opts.Once {
					// A one-shot runner is a process per job: the scheduler decides
					// whether to try again, not a loop here.
					return err
				}
				fmt.Fprintf(os.Stderr, "vole runner: %v; retrying in %s\n", err, delay)
				if !sleep(ctx, delay) {
					return nil
				}
				delay = nextDelay(delay)
				continue
			}
			delay = reconnectDelay
		}
		err := sl.serve(ctx)
		sl.close()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			// Stopping: the session went away because it was hung up, or a job
			// finished after another slot stopped the runner. Either way this slot is
			// done, and there is nothing to reconnect to.
			return nil
		}
		var refused refusedJob
		if errors.As(err, &refused) || sl.opts.Once {
			return err
		}
		fmt.Fprintf(os.Stderr, "vole runner: %v; reconnecting in %s\n", err, delay)
		if !sleep(ctx, delay) {
			return nil
		}
		delay = nextDelay(delay)
	}
}

// serve leases and runs jobs on this slot's session until something fails.
func (sl *slot) serve(ctx context.Context) error {
	s := sl.sess
	for {
		// A slot that has been told to stop does not lease again. A job it is
		// already running finishes and reports, which is what "stop" means here:
		// throwing away a finished build would only hand the same work to somebody
		// else.
		if err := ctx.Err(); err != nil {
			return nil //nolint:nilerr // cancellation is a clean slot stop
		}
		// A resident runner parks on the server's lease: the reply arrives when work
		// is queued, not on a fixed beat, so an idle slot costs one open channel
		// instead of a query every couple of seconds. A one-shot runner asks once and
		// leaves.
		req := runnerRequest{
			Op: "lease", Repos: s.repos, Labels: s.labels, Guests: s.guests, Network: s.network, Policy: s.policy,
			Version: s.version, Host: s.host, HostPlatform: s.hostPlatform,
		}
		if !sl.opts.Once {
			req.Wait = int(leaseWait.Seconds())
		}
		rep, err := s.lease(ctx, req)
		if err != nil {
			return err
		}
		if rep.Error != "" {
			return errors.New(rep.Error)
		}
		if rep.Run == nil {
			if sl.opts.Once {
				return nil
			}
			// Either the wait expired with nothing to do, or the server answered at
			// once because it is older than this client and ignores `wait`. The sleep
			// keeps the second case at a polite two requests per second instead of a
			// spin.
			if !sleep(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		// The job came over the channel, and the runner is the party that acts on it:
		// every field it builds a path or a command from is checked before the
		// checkout, the container or the cache sees it.
		if err := validateJob(rep.Run); err != nil {
			return refusedJob{err}
		}
		lease := time.Duration(rep.Lease) * time.Second
		if lease <= 0 {
			lease = 60 * time.Second
		}
		s.run(ctx, sl.opts.Remote, sl.cache, rep.Run, lease, sl.box)
		if sl.opts.Once {
			// This process is done; the next one bounds the cache at startup instead,
			// before it leases anything.
			return nil
		}
		// Tidy between jobs, never during one: the checkout this runner just used is
		// the one the next job is most likely to want, so it is passed over as active.
		maintainTrustedCaches(sl.cache, sl.gitCacheMax, rep.Run.Repo)
	}
}

// lease asks for a job and returns when the server answers or the runner is stopping.
// A resident runner parks on this call for up to leaseWait, and a shutdown that had
// to sit out the park would be half a minute of nothing happening.
//
// The reply is read by the session's decoder, which cannot be interrupted from
// inside it; ending the connection is what unblocks it, and that costs nothing here
// because a slot parked on a lease is holding no job.
func (s *runnerSession) lease(ctx context.Context, req runnerRequest) (runnerReply, error) {
	type answer struct {
		rep runnerReply
		err error
	}
	done := make(chan answer, 1)
	go func() {
		rep, err := s.call(req)
		done <- answer{rep, err}
	}()
	select {
	case a := <-done:
		return a.rep, a.err
	case <-ctx.Done():
		s.hangup()
		return runnerReply{}, errStopped
	}
}

// hangup ends the connection from outside the session's lock: taking the lock would
// wait for the goroutine that holds it, which is the one parked on the read.
func (s *runnerSession) hangup() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(syscall.SIGTERM)
	}
}

func closeSlots(slots []*slot) {
	for _, sl := range slots {
		sl.close()
	}
}

// sleep waits for d or until the context ends, and reports whether the wait
// finished.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// nextDelay doubles the wait between reconnects, up to reconnectMax: a revoked key
// should not fill the journal, and a long outage should still be picked up promptly.
func nextDelay(d time.Duration) time.Duration {
	if d *= 2; d > reconnectMax {
		return reconnectMax
	}
	return d
}

// ---------- connection ----------

type runnerSession struct {
	cmd *exec.Cmd
	in  *bufio.Writer
	out *bufio.Reader
	enc *json.Encoder
	dec *json.Decoder
	mu  sync.Mutex
	// name is the account the server resolved from the connection. A record
	// names it, and the gate refuses a record whose signer is not the pusher.
	name string
	// repos is the --repos filter, sent with every lease. It is what the operator
	// asked for, not the effective list: the server intersects it with the grant on
	// each request, so a role edit takes effect without a restart.
	repos []string
	// cacheRoot is where this runner keeps the caches it mounts into jobs. cacheReuse
	// says whether a job keeps what the last one wrote; with --no-cache the directory
	// is still mounted and emptied instead, so an image that points at /cache works
	// either way. The cap and the trimmer live in Run: a cache is bounded on the
	// runner's own beat, not per job.
	cacheRoot  string
	cacheReuse bool
	// labels is what this machine is (--label). A job is only given to a runner that
	// carries every label the job asked for, so an unlabelled runner only sees jobs
	// that ask for nothing.
	labels []string
	// guests is the platform/architecture set this runner advertised when it
	// connected. It is what the server matches a job's platform and architecture
	// against before a lease, and it is sent with every request.
	guests []string
	// network is the network this runner can give, sent with every lease so the server
	// only hands it a job whose `network:` it can satisfy.
	network string
	// policy is whether this runner can enforce a host-side egress policy, sent with
	// every lease so a job that declares a policy waits for a capable machine.
	policy bool
	// version, host, and hostPlatform are what the admin page uses to tell this
	// runner apart from the others sharing its account.
	version, host, hostPlatform string
	// diskRoot is the filesystem a job's tree is written to, and diskReserve is how
	// much of it must stay free. Together they are the only bound on a job tree: it is
	// a host bind mount, so the runtime cannot quota it.
	diskRoot    string
	diskReserve int64
}

// describe is the one line a runner prints when it starts work, because "why is
// nothing running" is answered by reading what it says it will take. Both filters are
// named when they are set and omitted when they are not, so the common case stays one
// short line.
func (s *runnerSession) describe(name string, jobs int) string {
	out := "connected as " + name
	if len(s.guests) > 0 {
		out += ", taking " + strings.Join(s.guests, ", ") + " jobs"
	}
	if len(s.labels) > 0 {
		out += ", asking for " + strings.Join(s.labels, ", ")
	}
	if len(s.repos) > 0 {
		out += ", only in " + strings.Join(s.repos, ", ")
	}
	if s.network == ci.NetworkBridge {
		out += ", able to give a job the network"
	}
	if s.policy {
		out += ", able to enforce an egress policy"
	}
	if jobs > 1 {
		out += fmt.Sprintf(", running %d jobs at a time", jobs)
	}
	return out + "; waiting for work"
}

// checkRepoFilter refuses a --repos filter that can never match. A name the server
// did not grant is dropped by the intersection rather than refused — an operator may
// reasonably name a repository before it exists — but a filter whose names are *all*
// outside the grant is a typo or a permissions problem, and it would otherwise present
// as a runner that connected happily and never did anything.
func checkRepoFilter(asked []string, who runnerReply) error {
	if len(asked) == 0 {
		if len(who.Repos) == 0 {
			// Not an error: a role nobody has granted yet is a normal state, and it
			// takes effect without a restart. Say so instead of idling silently.
			fmt.Fprintf(os.Stderr, "vole runner: %s may not run jobs for any repository yet; "+
				"waiting (an admin grants it with `vole admin acl set-role <repo> %s runner`)\n",
				who.Name, who.Name)
		}
		return nil
	}
	granted := make(map[string]bool, len(who.Repos))
	for _, r := range who.Repos {
		granted[r] = true
	}
	for _, r := range asked {
		if granted[r] {
			return nil
		}
	}
	allowed := "none"
	if len(who.Repos) > 0 {
		allowed = strings.Join(who.Repos, ", ")
	}
	return fmt.Errorf("--repos %s matches nothing %s may run (allowed: %s); "+
		"a runner can only narrow what its account is allowed",
		strings.Join(asked, ", "), who.Name, allowed)
}

func dialRunner(remote string) (*runnerSession, error) {
	u, err := url.Parse(remote)
	if err != nil {
		return nil, fmt.Errorf("%q is not an ssh URL: %w", remote, err)
	}
	if u.Scheme != "ssh" || u.Hostname() == "" {
		return nil, fmt.Errorf("%q is not an ssh URL (expected ssh://user@host:port)", remote)
	}
	user := u.User.Username()
	if user == "" {
		user = "git"
	}
	cmd := client.SSHCommand(user+"@"+u.Hostname(), u.Port(), "vole-runner")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh: %w", err)
	}
	s := &runnerSession{cmd: cmd, in: bufio.NewWriter(stdin), out: bufio.NewReader(stdout)}
	s.enc = json.NewEncoder(s.in)
	s.dec = json.NewDecoder(s.out)
	return s, nil
}

func (s *runnerSession) call(req runnerRequest) (runnerReply, error) {
	var rep runnerReply
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enc.Encode(req); err != nil {
		return rep, fmt.Errorf("connection lost: %w", err)
	}
	if err := s.in.Flush(); err != nil {
		return rep, fmt.Errorf("connection lost: %w", err)
	}
	if err := s.dec.Decode(&rep); err != nil {
		return rep, fmt.Errorf("connection lost: %w", err)
	}
	return rep, nil
}

// heartbeat renews the lease and asks whether a maintainer has stopped the run. It
// is for the places that are not a running command: a command heartbeats on its own
// ticker while it runs, and this is what keeps the lease across the steps that are
// too short to have one. A broken connection answers false, so an attempt that can
// no longer reach the instance stops instead of working without a lease.
func (s *runnerSession) heartbeat(runID string) bool {
	rep, err := s.call(runnerRequest{Op: "heartbeat", Run: runID})
	if err != nil {
		return false
	}
	return rep.OK
}

// step sends one live step transition. It is best effort: the finish record still
// carries the authoritative result, so a server that refuses the update does not
// change what the job did. An older server answers "unknown op", which is why this
// does not abort the job.
func (s *runnerSession) step(job *runnerJob, ev runs.StepEvent) {
	rep, err := s.call(runnerRequest{Op: "step", Run: job.ID, Step: &ev})
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: step update for %s: %v\n", job.ID, err)
		return
	}
	if rep.Error != "" {
		fmt.Fprintf(os.Stderr, "vole runner: step update for %s: %s\n", job.ID, rep.Error)
	}
}

func stepEventFor(job *runnerJob, number int, status string, result runs.StepResult) runs.StepEvent {
	return runs.StepEvent{
		Attempt: job.Attempt, Number: number, Name: result.Name, Status: status,
		Started: result.Started, Finished: result.Finished, Exit: result.Exit,
		LogOffset: result.LogOffset, LogSize: result.LogSize,
	}
}

// setupEventFor is the setup step's live transition. The setup step is number 0,
// which no workflow step can be, so the page can tell the runner's own work from a
// step the workflow declared.
func setupEventFor(job *runnerJob, status string, result runs.StepResult) runs.StepEvent {
	return stepEventFor(job, 0, status, result)
}

func (s *runnerSession) close() {
	s.mu.Lock()
	_ = s.enc.Encode(runnerRequest{Op: "bye"})
	_ = s.in.Flush()
	s.mu.Unlock()
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	_ = s.cmd.Wait()
}

// ---------- execution ----------

// run executes a leased job and reports the outcome. A lost lease ends the job
// without reporting a result: another runner owns it now.
func (s *runnerSession) run(ctx context.Context, remote, cache string, job *runnerJob, lease time.Duration, box runnerBox) {
	log, err := newSpool(MaxLogBytes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: %v\n", err)
		return
	}
	defer log.Close()
	// The values are masked as the log is written, so neither the file the streamer
	// sends nor the instance's copy ever holds one. Errors the runner itself prints
	// go through the same mask: an instance error or a runtime message is not
	// supposed to contain a value, and this is what makes that true rather than
	// assumed.
	mask := redact.New(secretValues(job))
	log.SetMask(mask)
	stream := s.startLogStream(job, log)
	defer stream.stop()
	// The setup step starts with the job, so the time a reader sees is the machine's
	// own work: the checkout, the image build or pull, the environment, and the files
	// the job runs with. It is recorded like a workflow step, with its own log range,
	// and a failure before the first step lands in it rather than in a card beside the
	// duration. The timer starts before the checkout, but the live event waits until
	// there is a checkout to report from.
	setup := runs.StepResult{Name: runs.SetupStepName, Started: time.Now().UTC()}
	setupOpen := false
	beginSetup := func() {
		setupOpen = true
		s.step(job, runs.StepEvent{
			Attempt: job.Attempt, Number: 0, Name: runs.SetupStepName,
			Status: runs.StatusRunning, Started: setup.Started, LogOffset: setup.LogOffset,
		})
	}
	// endSetup closes the setup step once. Flushing first keeps the range's end where
	// the setup output ended, and the first workflow step's header lands after it, so
	// the two ranges never overlap.
	endSetup := func(status string, exit int) {
		if !setupOpen {
			return
		}
		setupOpen = false
		log.Flush()
		setup.Finished = time.Now().UTC()
		setup.Exit = exit
		setup.LogSize = log.Len() - setup.LogOffset
		s.step(job, setupEventFor(job, status, setup))
	}
	co, err := prepareWorktree(remote, cache, job.Repo, job.SHA, job.ID, job.Attempt)
	if err != nil {
		// No checkout means no branch to commit a record to, so there is nothing to
		// report: the lease expires and the queue gives the job to a runner that can.
		fmt.Fprintf(os.Stderr, "vole runner: cannot prepare a checkout of %s at %s: %v\n",
			job.Repo, format.SHA(job.SHA), err)
		return
	}
	defer co.cleanup()
	beginSetup()
	// report sends the attempt and its setup step. Every finish path goes through
	// here so a successful setup is not lost when a later step decides the result.
	report := func(out attemptOutcome) {
		out.Setup = &setup
		s.finish(remote, co, job, log, stream, out, box)
	}
	paths := ci.PathsFor(job.Platform)
	// The cache is held from here until after the container is gone, so eviction
	// cannot take a namespace this job has mounted. The lock is taken before the
	// container starts and released after it stops: the other order would leave a
	// window where the tree is up for eviction but the job can still write to it.
	cacheMounts, releaseCache := s.cacheFor(job)
	defer releaseCache()
	if job.Image == "" {
		// A run queued before images were required has no environment to start.
		// Fail it with a record rather than guessing at the host.
		const noImage = "this run has no image; re-queue it from a workflow that declares image or image-file"
		fmt.Fprintf(log, "\n%s\n", noImage)
		endSetup(runs.StatusFailed, 1)
		report(attemptOutcome{Exit: 1, Failure: runs.FailureSetup, Message: noImage})
		return
	}
	// The sandbox is created by the executor, which is what a second backend
	// replaces. Until one exists there is nothing to stop, and every failure path
	// below stops "the sandbox" without asking whether it was started.
	jobBox := execute.Nothing()
	libraryDir := ""
	defer func() {
		jobBox.Stop()
		if libraryDir != "" {
			_ = ci.RemoveLibrary(libraryDir)
		}
	}()
	// The steps that ran, so a failure after them keeps what did run and a failure
	// before them can say that nothing did.
	var steps []runs.StepResult
	fail := func(format string, args ...any) {
		stopSandbox(jobBox)
		msg := mask.String(fmt.Sprintf(format, args...))
		fmt.Fprintf(os.Stderr, "vole runner: %s\n", msg)
		fmt.Fprintf(log, "\n%s\n", msg)
		endSetup(runs.StatusFailed, 1)
		out := attemptOutcome{Exit: 1, Steps: steps}
		if len(steps) == 0 {
			// Nothing was tested. The attempt stopped in the runner's own setup (the
			// image build, the container, the network) or in a definition the workflow
			// got wrong; either way the commit is not what failed, so the record says
			// where it stopped and why.
			out.Failure = runs.FailureSetup
			out.Message = failureLine(msg)
		}
		report(out)
	}
	// A job that asked to act as an account it cannot act as is broken as written, not
	// degraded: fail it before the image is pulled and say why.
	if job.CredentialError != "" {
		fail("%s", job.CredentialError)
		return
	}
	if job.InputError != "" {
		fail("%s", job.InputError)
		return
	}
	fmt.Fprintf(log, "=== %s · %s · %s @ %s\n", job.Repo, job.Job, job.Branch, format.SHA(job.SHA))
	if len(job.Inputs) > 0 {
		if err := s.materializeInputs(remote, job, co.Work, job.Inputs, lease, log); err != nil {
			fail("%s", err)
			return
		}
	}
	// The job's network request is resolved before anything runs, so a runner that was
	// handed a job it cannot isolate refuses it instead of leaking the network into a
	// job that asked for none, or starving a job that asked for one.
	network, err := box.networkFor(job)
	if err != nil {
		fail("%s", err)
		return
	}
	// The job's egress policy is validated and resolved before the image is touched,
	// for the same reason the network is: a job whose policy is invalid or cannot be
	// enforced must fail clearly rather than fall back to unrestricted NAT.
	policies, err := box.policiesFor(job, network)
	if err != nil {
		fail("%s", err)
		return
	}
	// The platform contract is checked before the image is touched. A job the
	// scheduler should not have handed this runner is refused with the pair it
	// wanted and the pairs this runner offers, not a boot failure later.
	guest, err := box.guestFor(job)
	if err != nil {
		fail("%s", err)
		return
	}
	if guest.IsZero() {
		fmt.Fprintf(log, "environment: %s via %s, network %s\n", job.Image, box.caps.Backend, network)
	} else {
		fmt.Fprintf(log, "environment: %s via %s, guest %s, network %s\n", job.Image, box.caps.Backend, guest, network)
	}
	envName := jobName(box, job)
	if len(policies) > 0 {
		fmt.Fprintf(log, "network policy: %s; decisions: paca network log %s (network.jsonl in the run directory)\n",
			box.policyDescription(job), envName)
	}
	if job.ImageRepo != "" {
		fmt.Fprintf(log, "image source: %s (sha256 %s)\n",
			ci.PinProvenance(job.ImageRepo+":"+job.ImagePath, job.ImageRequestedRef, job.ImageRef), job.ImageSHA)
	}
	if job.LibraryRepo != "" {
		fmt.Fprintf(log, "job definition source: %s (definition blob %s sha256 %s; files sha256 %s, %d file(s))\n",
			ci.PinProvenance(job.LibraryRepo+"/"+job.LibraryPath, job.LibraryRequestedRef, job.LibraryRef),
			job.LibraryWorkflowSHA, job.LibraryWorkflowDigest, job.LibraryDigest, len(job.LibraryFiles))
		secretNames := make([]string, 0, len(job.Secrets))
		for name := range job.Secrets {
			secretNames = append(secretNames, name)
		}
		sort.Strings(secretNames)
		for _, name := range secretNames {
			if source := job.Secrets[name].Source; source != "" {
				fmt.Fprintf(log, "secret %s <- %s\n", name, source)
			}
		}
	}
	// A declared secret the repository does not have is not a failure: the variable
	// is left unset and the log says which one, because a workflow is allowed an
	// optional secret and a required one is ${NAME:?} in the step.
	for _, issue := range job.Missing {
		label := issue.Name
		if issue.Source != "" {
			label += " (source " + issue.Source + ")"
		}
		if issue.Reason != "" {
			fmt.Fprintf(log, "vole: %s cannot be read (%s), so this job runs without it.\n",
				label, issue.Reason)
			continue
		}
		fmt.Fprintf(log, "vole: %s is not set for this repository, so this job runs without it.\n", label)
	}

	// The image is prepared through the executor, which holds it in use from before it
	// is resolved until the job's environment is up: a prune pass takes the same guard
	// exclusively, so an image this job is about to run cannot disappear between the
	// two. A running job already protects its image from the runtime's own prune; this
	// closes the gap before one exists.
	wanted := execute.Image{
		File:         job.ImageFile,
		Definition:   job.ImageDefinition,
		Digest:       job.ImageSHA,
		Platform:     job.Platform,
		Architecture: job.Architecture,
	}
	if job.ImageFile == "" {
		// An image-file job also carries a `file:` reference in Image; it is the
		// definition that runs, so only a direct-image job names a reference.
		wanted.Ref = job.Image
	}
	image, releaseImages, err := box.exec.Prepare(ctx, wanted, log, jobRunner{s: s, runID: job.ID, lease: lease})
	if err != nil {
		if releaseImages != nil {
			releaseImages()
		}
		if errors.Is(err, execute.ErrLeaseLost) {
			fmt.Fprintf(os.Stderr, "vole runner: lease lost while building %s; stopping\n", job.Image)
			return
		}
		if errors.Is(err, execute.ErrCanceled) {
			// The build was stopped on a heartbeat, and the log already says why. The
			// attempt still has a story: report it with the work that did happen.
			endSetup(runs.StatusCanceled, 1)
			report(attemptOutcome{Exit: 1})
			return
		}
		fail("%s", err)
		return
	}
	// A job from a shared definition gets its pinned library .vole/ tree as a read-only
	// directory. The caller checkout stays /workspace; the library is separate so
	// a job cannot rewrite the scripts it was handed.
	if job.LibraryRepo != "" {
		libraryDir = filepath.Join(filepath.Dir(co.Work), "library-"+job.ID+"-"+fmt.Sprint(job.Attempt))
		if err := ci.MaterializeLibrary(libraryDir, job.LibraryFiles); err != nil {
			_ = ci.RemoveLibrary(libraryDir)
			libraryDir = ""
			fail("cannot prepare the job definition library: %s", err)
			return
		}
	}
	// The run directory is mounted at the guest's run path for the pinned event
	// payload and the run credential. Both arrive as files rather than as
	// interpolated commands: a large issue body cannot make an argument oversized,
	// and a credential never becomes an argument at all. Secrets are separate:
	// Vole renders them to a private host file outside this share and Paca mounts
	// it read-only at the guest's secrets path.
	shares := cacheMounts
	env := job.Env
	runDir := ""
	if job.EventPayload != "" || job.Credential != nil {
		runDir = filepath.Join(filepath.Dir(co.Work), "run-"+job.ID+"-"+fmt.Sprint(job.Attempt))
		if err := os.MkdirAll(runDir, 0o700); err != nil {
			fail("cannot prepare the run directory: %s", err)
			return
		}
		defer os.RemoveAll(runDir)
		shares = append(shares, execute.Share{Host: runDir, Path: paths.Run})
	}
	if job.EventPayload != "" {
		if err := os.WriteFile(filepath.Join(runDir, "event.json"), []byte(job.EventPayload), 0o600); err != nil {
			fail("cannot write the event payload: %s", err)
			return
		}
		env = make(map[string]string, len(job.Env)+3)
		for name, value := range job.Env {
			env[name] = value
		}
		env["VOLE_EVENT"] = job.Trigger
		env["VOLE_EVENT_ACTION"] = job.TriggerAction
		env["VOLE_EVENT_PATH"] = paths.Event
	}
	if job.LibraryRepo != "" {
		copied := make(map[string]string, len(env)+2)
		for name, value := range env {
			copied[name] = value
		}
		copied["VOLE_LIBRARY_ROOT"] = paths.Library
		copied["VOLE_LIBRARY_COMMIT"] = job.LibraryRef
		env = copied
		shares = append(shares, execute.Share{Host: libraryDir, Path: paths.Library, ReadOnly: true})
	}
	secretsFile := ""
	secretsSource := ""
	secretsDir := ""
	if len(job.Secrets) > 0 {
		script, err := secretsScript(job.Secrets, job.Platform)
		if err != nil {
			fail("%s", err)
			return
		}
		// The host file is private and outside the guest's run path. Paca resolves it at
		// create time and stages its own read-only copy, so Vole removes this one
		// as soon as Start returns (and on every earlier failure path).
		secretsDir, err = os.MkdirTemp(filepath.Dir(co.Work), "secrets-"+job.ID+"-"+fmt.Sprint(job.Attempt)+"-")
		if err != nil {
			fail("cannot prepare the secrets: %s", err)
			return
		}
		defer func() {
			if secretsDir != "" {
				_ = os.RemoveAll(secretsDir)
			}
		}()
		if err := os.Chmod(secretsDir, 0o700); err != nil {
			fail("cannot prepare the secrets: %s", err)
			return
		}
		secretsSource = filepath.Join(secretsDir, "secrets.env")
		if err := os.WriteFile(secretsSource, script, 0o600); err != nil {
			fail("cannot prepare the secrets: %s", err)
			return
		}
		secretsFile = paths.Secrets
	}
	if job.Credential != nil {
		// The key is a file, not a value in the environment, so `git push` finds it by
		// path and no step has to interpolate it. The known_hosts entry comes from the
		// lease: the job cannot scan the host without trusting whatever answers.
		if env, err = withCredentialEnv(env, remote, job); err != nil {
			fail("%s", err)
			return
		}
		if err := os.WriteFile(filepath.Join(runDir, "id_bot"), []byte(job.Credential.PrivateKey), 0o600); err != nil {
			fail("cannot write the run credential: %s", err)
			return
		}
		known, err := knownHostsLine(remote, job.HostKey)
		if err != nil {
			fail("%s", err)
			return
		}
		if err := os.WriteFile(filepath.Join(runDir, "known_hosts"), []byte(known), 0o644); err != nil {
			fail("cannot write the known_hosts entry: %s", err)
			return
		}
		fmt.Fprintf(log, "acting as %s for this run\n", job.Bot)
	}
	if s.cacheRoot != "" && !s.cacheReuse {
		defer func() {
			// The namespace is held exclusively for this job and this defer runs before
			// the lock is released, so nothing else is inside it while it is emptied.
			// Only the cache share: the run directory is the job's own and is removed
			// by the defer above.
			for _, m := range cacheMounts {
				_ = os.RemoveAll(m.Host)
			}
		}()
	}
	// The executor starts everything the attempt needs — the network and the job
	// itself — because what those are is a property of the backend and not of the
	// workflow.
	started, err := box.exec.Start(ctx, execute.Spec{
		Name:          envName,
		Image:         image,
		Work:          execute.Share{Host: co.Work, Path: paths.Work},
		Shares:        shares,
		Env:           env,
		SecretsFile:   secretsFile,
		SecretsSource: secretsSource,
		Network:       network,
		Policies:      policies,
		Memory:        box.cfg.Memory,
		CPUs:          box.cfg.CPUs,
		Labels:        box.labels(job),
		Runner:        jobRunner{s: s, runID: job.ID, lease: lease},
	})
	if secretsDir != "" {
		// Paca has staged its own copy once Start returns; the host source is no
		// longer needed whether the create succeeded or failed.
		_ = os.RemoveAll(secretsDir)
		secretsDir = ""
	}
	if started != nil {
		jobBox = started
	}
	if err != nil {
		if errors.Is(err, execute.ErrLeaseLost) {
			fmt.Fprintf(os.Stderr, "vole runner: lease lost while starting %s; stopping\n", job.Image)
			return
		}
		if errors.Is(err, execute.ErrCanceled) {
			endSetup(runs.StatusCanceled, 1)
			report(attemptOutcome{Exit: 1})
			return
		}
		fail("%s", err)
		return
	}
	// The container now holds the image itself, so the prune pass may run again.
	releaseImages()

	// The setup is done and the environment is up. Close the step before the first
	// workflow step's header so the step list says how long the machine took.
	endSetup(runs.StatusSuccess, 0)

	steps = make([]runs.StepResult, 0, len(job.Steps))
	// The job's budget starts with its first step. An image build has its own cap, so a
	// slow pull must not eat the time the steps were given.
	var deadline time.Time
	if d, err := time.ParseDuration(job.Timeout); err == nil && d > 0 {
		deadline = time.Now().Add(d)
	}
	for i, step := range job.Steps {
		// The step's section of the log starts at its header, so a reader can open
		// one step without holding the image build that ran before it. The live
		// event goes first so a page knows the range before the bytes reach it.
		logStart := log.Len()
		started := time.Now().UTC()
		s.step(job, runs.StepEvent{
			Attempt: job.Attempt, Number: i + 1, Name: step.Name, Status: runs.StatusRunning,
			Started: started, LogOffset: logStart,
		})
		fmt.Fprintf(log, "\n--- %s\n", step.Name)
		own, _ := time.ParseDuration(step.Timeout)
		limit := ci.StepLimit(ci.BudgetLeft(deadline, time.Now()), own)
		code, lost, canceled := 0, false, false
		if limit <= 0 {
			// The budget is spent, so the step must not start. Reporting it as a failed
			// step keeps the record the same shape as any other failure.
			fmt.Fprintf(log, "\nthe job's %s budget ran out before this step\n", job.Timeout)
			code = 1
		} else {
			// Renew before the step, not only during it: a step heartbeats while it runs,
			// but its ticker starts with the step. Steps that each finish inside one
			// interval never heartbeat at all, so an attempt whose steps add up to more
			// than the lease expires between two of them and the next heartbeat arrives
			// to find the queue has already given the job away.
			if !s.heartbeat(job.ID) {
				fmt.Fprintf(os.Stderr, "vole runner: lease lost before %q; stopping\n", step.Name)
				return
			}
			code, lost, canceled = s.execStep(job.ID, jobBox, step, limit, lease, log)
		}
		// The mask holds back a few bytes so a value split across writes is caught;
		// flushing here keeps this step's byte range its own.
		log.Flush()
		result := runs.StepResult{
			Name: step.Name, Started: started, Finished: time.Now().UTC(), Exit: code,
			LogOffset: logStart, LogSize: log.Len() - logStart,
		}
		if lost {
			fmt.Fprintf(os.Stderr, "vole runner: lease lost while running %q; stopping\n", step.Name)
			return // no finish: the queue already gave it to somebody else
		}
		if canceled {
			// The heartbeat said a maintainer asked the run to stop, and runCommand
			// already wrote the line to the log. Keep the partial attempt: the log and
			// the timings are what a reader asks for first after "what had it done".
			s.step(job, stepEventFor(job, i+1, runs.StatusCanceled, result))
			steps = append(steps, result)
			stopSandbox(jobBox)
			report(attemptOutcome{Exit: code, Steps: steps})
			return
		}
		if code != 0 {
			fmt.Fprintf(log, "\nstep %q exited %d\n", step.Name, code)
			result.LogSize = log.Len() - logStart
			result.Finished = time.Now().UTC()
			s.step(job, stepEventFor(job, i+1, runs.StatusFailed, result))
			steps = append(steps, result)
			stopSandbox(jobBox)
			report(attemptOutcome{Exit: code, Steps: steps})
			return
		}
		s.step(job, stepEventFor(job, i+1, runs.StatusSuccess, result))
		steps = append(steps, result)
	}
	// The steps are done. A guest that copied the tree in has to return it before
	// the runner reads artifacts; a bind-mounted container has nothing to do.
	if err := jobBox.CopyOut(ctx); err != nil {
		if errors.Is(err, execute.ErrLeaseLost) {
			fmt.Fprintf(os.Stderr, "vole runner: lease lost while copying the job tree back; stopping\n")
			return
		}
		if errors.Is(err, execute.ErrCanceled) {
			stopSandbox(jobBox)
			report(attemptOutcome{Exit: 1, Steps: steps})
			return
		}
		fail("could not copy the job tree back: %v", err)
		return
	}
	// Stop the environment before reading artifacts or deploying a site, so a
	// process the workflow left in the background cannot change the files while the
	// runner is publishing them.
	jobBox.StopJob()
	published, err := publishArtifacts(remote, co.Work, job, log)
	if err != nil {
		fail("%s", err)
		return
	}
	arts, releaseArts := published.All, published.Release
	cov, err := publishCoverage(remote, co.Work, job, log)
	if err != nil {
		fail("%s", err)
		return
	}
	if len(releaseArts) > 0 {
		// The pointers ride the record's push, but a declaration that cannot name a
		// release is a mistake worth failing on before the push rather than after it.
		if err := checkReleaseJob(job); err != nil {
			fail("%s", err)
			return
		}
	}
	if err := publishSite(remote, co, job, log); err != nil {
		fail("%s", err)
		return
	}
	report(attemptOutcome{
		Steps: steps, Artifacts: arts, ReleaseArtifacts: releaseArts,
		ArtifactSets: published.Sets, Coverage: cov,
	})
}

// cacheFor returns the mount for one job's cache and the lock that keeps eviction
// off the namespace until release is called. The release function is always
// non-nil, so a caller can defer it without asking whether there is a cache: a
// runner with none returns no mounts and a no-op release.
//
// It sets no environment: a job opts in by pointing its own variables at Mount. The
// namespace separates repositories from each other, and contributor branches from
// everything else: a cache is shared mutable state, and a branch nobody has vouched
// for must not be able to seed the one a protected branch builds into.
func (s *runnerSession) cacheFor(job *runnerJob) ([]execute.Share, func()) {
	if s.cacheRoot == "" {
		return nil, func() {}
	}
	// A contributor branch is untrusted code, and a cache is shared mutable state:
	// one contributor's branch must not be able to seed another's cache or the one a
	// protected branch builds into. Namespacing by account means a contributor's
	// cache follows them across their branches and nobody else can write it.
	trust := access.TrustNamespace(job.Ref)
	ns := jobcache.Namespace(s.cacheRoot, job.Repo, trust, jobcache.ImageKey(job.ImageSHA, job.Image))
	// Take the lock before creating the directory, so an eviction between the two
	// cannot remove what this job has just made. The shared lock is what lets two
	// jobs of the same repository run at once while eviction passes over both;
	// --no-cache takes it exclusively, because emptying the namespace afterwards must
	// not land on somebody else's build.
	var release func()
	var err error
	if s.cacheReuse {
		release, err = jobcache.Lock(s.cacheRoot, ns)
	} else {
		release, err = jobcache.LockExclusive(s.cacheRoot, ns)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: cannot lock a cache for %s: %v\n", job.Repo, err)
		return nil, func() {}
	}
	if err := os.MkdirAll(ns, 0o755); err != nil {
		release()
		fmt.Fprintf(os.Stderr, "vole runner: cannot prepare a cache for %s: %v\n", job.Repo, err)
		return nil, func() {}
	}
	return []execute.Share{{Host: ns, Path: ci.PathsFor(job.Platform).Cache}}, release
}

// trimJobCache bounds the job cache until the runner stops. Each pass skips a
// namespace a job has mounted; the next pass tries again, so the cap is a bound on
// what the runner keeps rather than a promise about the moment a job ends.
func trimJobCache(ctx context.Context, root string, max int64) {
	t := time.NewTicker(cacheTrimInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if removed, err := jobcache.Trim(root, max); err == nil && removed > 0 {
				fmt.Fprintf(os.Stderr, "vole runner: trimmed %s from the job cache\n", format.Bytes(removed))
			}
		}
	}
}

// attemptOutcome is what the runner has to say about a finished attempt: the exit
// code, the steps that ran, what it published, and — when the attempt stopped before
// its first step — where it stopped and the runner's own reason. A setup failure is
// not a verdict about the commit, so it is carried apart from the exit code rather
// than folded into it.
type attemptOutcome struct {
	Exit             int
	Setup            *runs.StepResult
	Steps            []runs.StepResult
	Artifacts        []runnerArtifact
	ReleaseArtifacts []runnerArtifact
	ArtifactSets     []runnerArtifactSet
	Coverage         *runs.CoverageRef
	// Failure is empty when a step decided the result, or runs.FailureSetup when no
	// step ever started. Message is the one-line reason that goes with it, already
	// masked.
	Failure string
	Message string
}

// failureLine is the one line a record keeps for a failure that never reached a
// step. The message is already masked, so this only makes it display text: one line,
// bounded to what a record accepts.
func failureLine(msg string) string {
	line := strings.Join(strings.Fields(msg), " ")
	if len(line) > runs.MaxFailureMessage {
		line = strings.ToValidUTF8(line[:runs.MaxFailureMessage], "")
	}
	return line
}

// finish uploads this attempt's log, sends its record to the server with the
// finish message, and then attaches any release pointers the build published.
//
// The bytes go in first, the same rule artifacts follow: a record is a set of
// pointers, and the server refuses one whose log or artifact is not in the store.
// The record is not a commit; the server stores it with the run's result in one
// transaction. A tagged build's release pointers are product metadata and are pushed
// afterwards, so a release cannot exist without the build that produced it.
//
// A log that cannot be stored does not lose the result: the record then names no log
// and the failure is reported on stderr rather than swallowed. A record the server
// does not accept is not reported at all.
func (s *runnerSession) finish(remote string, co checkout, job *runnerJob, log *spool, stream *logStream, out attemptOutcome, box runnerBox) {
	if err := log.seal(); err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: could not seal the log for %s: %v\n", job.ID, err)
	}
	streamErr := stream.drain()
	if streamErr != nil {
		fmt.Fprintf(os.Stderr, "vole runner: log stream for %s failed: %v\n", job.ID, streamErr)
		// The step ranges describe bytes the server does not have. Keep the timings,
		// which are still true, and drop the claims about the log.
		for i := range out.Steps {
			out.Steps[i].LogOffset, out.Steps[i].LogSize = 0, 0
		}
		if out.Setup != nil {
			out.Setup.LogOffset, out.Setup.LogSize = 0, 0
		}
	}
	artifacts := make([]runs.Artifact, 0, len(out.Artifacts))
	for _, a := range out.Artifacts {
		artifacts = append(artifacts, runs.Artifact{Name: a.Name, OID: a.OID, Size: a.Size, Mode: a.Mode})
	}
	sets := make([]runs.ArtifactSet, 0, len(out.ArtifactSets))
	for _, set := range out.ArtifactSets {
		files := make([]runs.Artifact, 0, len(set.Files))
		for _, f := range set.Files {
			files = append(files, runs.Artifact{Name: f.Name, OID: f.OID, Size: f.Size, Mode: f.Mode})
		}
		sets = append(sets, runs.ArtifactSet{Name: set.Name, Files: files})
	}
	rec := runs.Record{
		RunID: job.ID, Attempt: job.Attempt, Repo: job.Repo, Ref: job.Ref, SHA: job.SHA,
		Workflow: job.Workflow, WorkflowSHA: job.WorkflowSHA, Job: job.Job,
		StepsSHA: job.StepsSHA, Exit: out.Exit, Finished: time.Now().UTC(),
		Signer: s.name, Steps: out.Steps, Artifacts: artifacts, ArtifactSets: sets,
		Coverage: out.Coverage, Setup: out.Setup,
		Failure: out.Failure, FailureMessage: out.Message,
		// The machine this attempt ran on. The runner binary's own build target,
		// which is the honest thing it can say: a live probe would add a subprocess
		// and a platform quirk for a fact the binary already knows.
		OS: runtime.GOOS, Arch: runtime.GOARCH,
	}
	rec.Image, rec.ImageFile, rec.ImageSHA = job.Image, job.ImageFile, job.ImageSHA
	rec.ImageRepo, rec.ImagePath, rec.ImageRef, rec.ImageRequestedRef = job.ImageRepo, job.ImagePath, job.ImageRef, job.ImageRequestedRef
	rec.LibraryRepo, rec.LibraryPath, rec.LibraryRef, rec.LibraryRequestedRef = job.LibraryRepo, job.LibraryPath, job.LibraryRef, job.LibraryRequestedRef
	rec.LibraryWorkflowSHA, rec.LibraryWorkflowDigest, rec.LibraryDigest = job.LibraryWorkflowSHA, job.LibraryWorkflowDigest, job.LibraryDigest
	rec.Runtime = box.caps.Backend
	// The record says which version of each secret the job ran with, never the value.
	// The names are sorted so the same attempt reported twice produces the same bytes.
	for name, delivered := range job.Secrets {
		rec.Secrets = append(rec.Secrets, runs.SecretRef{Name: name, Version: delivered.Version, Source: delivered.Source})
	}
	sort.Slice(rec.Secrets, func(i, j int) bool { return rec.Secrets[i].Name < rec.Secrets[j].Name })
	if streamErr == nil {
		rec.LogSize = log.Len()
	}

	// Keep the lease through the report: the record is checked against it, and a
	// slow upload must not turn a finished job into one that expired mid-report.
	if rep, err := s.call(runnerRequest{Op: "heartbeat", Run: job.ID}); err != nil {
		// The channel is gone, so there is no way to send the record. The queue
		// will hand the job to another runner after the lease expires.
		fmt.Fprintf(os.Stderr, "vole runner: lost the connection while finishing %s: %v\n", job.ID, err)
		return
	} else if rep.Error != "" {
		// The server could not answer for the lease, so there is no evidence that
		// it is still ours. A record sent now would be a guess.
		fmt.Fprintf(os.Stderr, "vole runner: cannot renew the lease for %s: %s\n", job.ID, rep.Error)
		return
	} else if !rep.OK {
		// The lease expired while the last step was running. The queue may not
		// have given the job to anyone else yet, and this attempt has a real
		// result. Send it: the server accepts it only while this is still the
		// attempt the run is on, and refuses it once another runner leases the job.
		fmt.Fprintf(os.Stderr, "vole runner: the lease for %s expired before the result was reported; sending it anyway\n", job.ID)
	}

	// The record goes to the server on the same channel that holds the lease. If
	// this call is lost after the server stored the record, the retry sends the
	// same bytes and the server answers ok again; a run record is append-only.
	rep, err := s.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec})
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "vole runner: connection lost while reporting %s; the result was not stored\n", job.ID)
		return
	case rep.Error != "":
		fmt.Fprintf(os.Stderr, "vole runner: %s\n", rep.Error)
		return
	case !rep.OK:
		fmt.Fprintf(os.Stderr, "vole runner: the lease for %s moved; the result was not stored\n", job.ID)
		return
	}

	// The result is stored. A tagged build's release pointers are product metadata
	// and still live on the branch; attach them only after the record, so a release
	// cannot exist without the build that produced it.
	if len(out.ReleaseArtifacts) > 0 {
		if err := publishReleases(remote, co, job, out.ReleaseArtifacts, log); err != nil {
			fmt.Fprintf(os.Stderr, "vole runner: could not attach %d artifact(s) to %s: %v\n",
				len(out.ReleaseArtifacts), job.Tag, err)
			fmt.Fprintf(log, "\nrelease: could not attach %d artifact(s) to %s: %v\n",
				len(out.ReleaseArtifacts), job.Tag, err)
		}
	}
}

// publishReleases attaches a tagged build's release pointers to the metadata
// branch. The run record is already in the database, so a failure here loses the
// release attachment, not the result; the operator can attach it again with
// `vole release attach`.
//
// The branch is pushed once, and a lost race against somebody else's issue is
// re-applied on the new tip the same way every other metadata write is. The
// runner's trusted cache is used, never the job tree: the workflow may have edited
// the job tree's .git, and a push from there could run a hook the workflow wrote.
func publishReleases(remote string, co checkout, job *runnerJob, rel []runnerArtifact, log io.Writer) error {
	url, err := client.RepoURL(remote, job.Repo)
	if err != nil {
		return err
	}
	// Opening the branch fetches into the trusted cache and the write adds objects to
	// it. Hold the cache's lock so a repack or a deletion in another runner process
	// cannot move the object store while this reads and writes it.
	unlock, err := co.lock()
	if err != nil {
		return err
	}
	defer unlock()
	c, err := client.OpenBranch(co.GitDir, url, strings.TrimPrefix(metadata.Ref, "refs/heads/"), "vole-runner")
	if err != nil {
		return err
	}
	arts := make([]metadata.Artifact, 0, len(rel))
	for _, a := range rel {
		arts = append(arts, metadata.Artifact{Name: a.Name, OID: a.OID, Size: a.Size})
	}
	message := fmt.Sprintf("release: attach %d artifact(s) to %s from run %s", len(arts), job.Tag, job.ID)
	write := func() error {
		return metadata.WriteReleasePointers(c.Repo, metadata.Ref, job.Tag, arts, message, c.Author)
	}
	if err := write(); err != nil {
		return err
	}
	if err := c.CommitAndPush(false, write); err != nil {
		return err
	}
	fmt.Fprintf(log, "\nrelease: attached %d artifact(s) to %s\n", len(arts), job.Tag)
	return nil
}

// checkReleaseJob refuses a workflow that publishes to a release it cannot name. It
// runs before the push so the refusal lands in the job's log, where somebody will see
// it, rather than as a push error after a successful build.
func checkReleaseJob(job *runnerJob) error {
	if job.Tag == "" {
		return fmt.Errorf("this job declares release artifacts but ran on a branch; a release " +
			"is built by a tag push (add on.push.tags and push a tag)")
	}
	if !job.TagAnnotated {
		return fmt.Errorf("%s is a lightweight tag; a release needs an annotated tag with notes "+
			"(git tag -a %s -F notes.md)", job.Tag, job.Tag)
	}
	return nil
}

// publishedArtifacts is what one successful attempt published: all flat run
// artifacts, the subset that also belongs to the release, and named artifact sets
// for handoff.
type publishedArtifacts struct {
	All     []runnerArtifact
	Release []runnerArtifact
	Sets    []runnerArtifactSet
}

// publishArtifacts expands the job's declared outputs in the checkout and uploads
// what they match through the same SSH object transfer git-lfs uses. The bytes go
// in before the finish, so the server can refuse a claim it cannot serve.
func publishArtifacts(remote, work string, job *runnerJob, log io.Writer) (publishedArtifacts, error) {
	decls := job.ArtifactDecls
	if len(decls) == 0 {
		release := map[string]bool{}
		for _, p := range job.ReleaseArtifacts {
			release[p] = true
		}
		for _, p := range job.Artifacts {
			decls = append(decls, runnerArtifactDecl{Path: p, Release: release[p]})
		}
	}
	if len(decls) == 0 {
		return publishedArtifacts{}, nil
	}
	files, err := collectArtifactDecls(work, decls)
	if err != nil {
		return publishedArtifacts{}, err
	}
	if err := checkArtifactLimits(work, files); err != nil {
		return publishedArtifacts{}, err
	}
	url, err := client.RepoURL(remote, job.Repo)
	if err != nil {
		return publishedArtifacts{}, err
	}
	tx, err := client.DialTransfer(url, "upload")
	if err != nil {
		return publishedArtifacts{}, fmt.Errorf("connect to publish %d artifact(s): %w", len(files), err)
	}
	defer tx.Close()

	out := publishedArtifacts{All: make([]runnerArtifact, 0, len(files))}
	sets := map[string][]runnerArtifact{}
	for _, f := range files {
		ptr, err := tx.Upload(filepath.Join(work, filepath.FromSlash(f.Path)))
		if err != nil {
			return publishedArtifacts{}, fmt.Errorf("upload %s: %w", f.Path, err)
		}
		art := runnerArtifact{Name: f.Name, OID: ptr.OID, Size: ptr.Size, Mode: f.Mode}
		fmt.Fprintf(log, "\nartifact %s (%s) sha256:%s\n", f.Name, format.Bytes(ptr.Size), ptr.OID)
		out.All = append(out.All, art)
		if f.Release {
			out.Release = append(out.Release, art)
		}
		if f.Set != "" {
			sets[f.Set] = append(sets[f.Set], art)
		}
	}
	names := make([]string, 0, len(sets))
	for name := range sets {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out.Sets = append(out.Sets, runnerArtifactSet{Name: name, Files: sets[name]})
		fmt.Fprintf(log, "artifact set %s (%d file(s))\n", name, len(sets[name]))
	}
	return out, nil
}

// publishCoverage uploads the declared coverage report through the same object
// transfer artifacts use. The server parses the stored bytes; the runner only
// checks that the exact declared file exists and is a regular file within the
// report size bound.
func publishCoverage(remote, work string, job *runnerJob, log io.Writer) (*runs.CoverageRef, error) {
	if job.CoveragePath == "" {
		return nil, nil
	}
	if job.CoverageFormat == "" {
		return nil, fmt.Errorf("coverage report %q has no format", job.CoveragePath)
	}
	full := filepath.Join(work, filepath.FromSlash(job.CoveragePath))
	info, err := os.Lstat(full)
	if err != nil {
		return nil, fmt.Errorf("coverage report %q was not produced: %w", job.CoveragePath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("coverage report %q is not a regular file", job.CoveragePath)
	}
	if info.Size() <= 0 || info.Size() > coverage.MaxReportBytes {
		return nil, fmt.Errorf("coverage report %q is %d bytes; the limit is %d",
			job.CoveragePath, info.Size(), coverage.MaxReportBytes)
	}
	url, err := client.RepoURL(remote, job.Repo)
	if err != nil {
		return nil, err
	}
	tx, err := client.DialTransfer(url, "upload")
	if err != nil {
		return nil, fmt.Errorf("connect to publish coverage: %w", err)
	}
	defer tx.Close()
	ptr, err := tx.Upload(full)
	if err != nil {
		return nil, fmt.Errorf("upload coverage report %s: %w", job.CoveragePath, err)
	}
	fmt.Fprintf(log, "\ncoverage %s (%s) sha256:%s\n", job.CoveragePath, format.Bytes(ptr.Size), ptr.OID)
	return &runs.CoverageRef{Path: job.CoveragePath, Format: job.CoverageFormat, OID: ptr.OID, Size: ptr.Size}, nil
}

// publishSite deploys the job's declared directory as the repository's site, using
// the same snapshot code the pages CLI uses.
//
// The staleness check first: a site is a snapshot, so a run that finishes after a
// newer commit has landed would quietly revert the site to an older build. Refusing
// is the honest outcome — the log says why, and the job fails instead of publishing
// a stale tree that nobody notices for a week.
func publishSite(remote string, co checkout, job *runnerJob, log io.Writer) error {
	if job.Pages == nil || job.Pages.Path == "" {
		return nil
	}
	url, err := client.RepoURL(remote, job.Repo)
	if err != nil {
		return err
	}
	// The snapshot is committed and pushed from the trusted cache, which this runner
	// shares with any other process given the same --dir. Take its lock, as the
	// release push and the maintenance pass do.
	unlock, err := co.lock()
	if err != nil {
		return err
	}
	defer unlock()
	tip, err := client.LSRemote(co.GitDir, url, "refs/heads/"+job.Branch)
	if err != nil {
		return fmt.Errorf("check %s before deploying the site: %w", job.Branch, err)
	}
	switch {
	case tip == "":
		return fmt.Errorf("%s no longer exists, so there is no site to deploy to", job.Branch)
	case tip != job.SHA:
		return fmt.Errorf("this run built %s but %s is at %s now; the site was not deployed",
			format.SHA(job.SHA), job.Branch, format.SHA(tip))
	}

	c, err := client.OpenBranch(co.GitDir, url, job.Pages.Ref, "vole-runner")
	if err != nil {
		return err
	}
	dir := filepath.Join(co.Work, filepath.FromSlash(job.Pages.Path))
	msg := fmt.Sprintf("site: %s from run %s (%s)", job.Branch, format.SHA(job.SHA), job.ID)
	if len(msg) > 200 {
		msg = fmt.Sprintf("site: %s from run %s", job.Branch, job.ID)
	}
	diff, files, deployed, err := client.DeploySite(c, dir, msg, false)
	if err != nil {
		return err
	}
	if deployed {
		fileWord := "files"
		if files == 1 {
			fileWord = "file"
		}
		fmt.Fprintf(log, "\nsite: published %d %s to %s (%s)\n", files, fileWord, job.Pages.Ref, diff)
	} else {
		fmt.Fprintf(log, "\nsite: %s already matches %s\n", job.Pages.Ref, job.Pages.Path)
	}
	return nil
}

// checkArtifactLimits bounds what one run may publish. An artifact set is uploaded
// into the instance's object store, so a job choosing its size is a job choosing
// the instance's disk.
func checkArtifactLimits(work string, files []artifactFile) error {
	if len(files) > MaxRunArtifactFiles {
		return fmt.Errorf("this run publishes %d artifact files, limit %d; narrow the patterns",
			len(files), MaxRunArtifactFiles)
	}
	var total int64
	for _, f := range files {
		info, err := os.Stat(filepath.Join(work, filepath.FromSlash(f.Path)))
		if err != nil {
			continue
		}
		total += info.Size()
	}
	if total > MaxRunArtifactBytes {
		return fmt.Errorf("this run publishes %s of artifacts, limit %s; narrow the patterns",
			format.Bytes(total), format.Bytes(MaxRunArtifactBytes))
	}
	return nil
}

// artifactFile is one matched output. Pattern is the declaration that matched it,
// Set is the named artifact set it belongs to (empty for the original flat run
// outputs), Release says it also attaches to the tag's release, and Mode is the
// executable-bit-bearing permission recorded in a named manifest.
type artifactFile struct {
	Path    string // slash-separated, relative to the checkout
	Name    string // slash-separated published path
	Pattern string // the declaration that matched
	Set     string
	Release bool
	Mode    uint32
}

// collectArtifactFiles expands path patterns against a checkout. It is the legacy
// flat-output wrapper around collectArtifactDecls; existing callers and tests keep
// their pattern-only shape, while publishArtifacts uses full declarations.
func collectArtifactFiles(root string, patterns []string) ([]artifactFile, error) {
	decls := make([]runnerArtifactDecl, 0, len(patterns))
	for _, p := range patterns {
		decls = append(decls, runnerArtifactDecl{Path: p})
	}
	return collectArtifactDecls(root, decls)
}

// collectArtifactDecls expands named and unnamed artifact declarations in one walk.
// A pattern that matches nothing is an error: a build that stopped producing a file
// is the failure a declaration is supposed to catch. Two files resolving to the same
// published path are refused, and .git/non-regular files are never published.
func collectArtifactDecls(root string, decls []runnerArtifactDecl) ([]artifactFile, error) {
	patterns := make([]string, len(decls))
	dirs := make([]string, len(decls))
	for i, decl := range decls {
		patterns[i] = decl.Path
		if strings.ContainsAny(decl.Path, "*?[") {
			continue
		}
		clean := path.Clean(decl.Path)
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(clean))); err == nil && info.IsDir() {
			dirs[i] = clean
		}
	}

	matched := make([]int, len(patterns))
	var files []artifactFile
	byName := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for i, pat := range patterns {
			var name string
			if dir := dirs[i]; dir != "" {
				if !strings.HasPrefix(rel, dir+"/") {
					continue
				}
				name = strings.TrimPrefix(rel, dir+"/")
			} else {
				if ok, err := path.Match(pat, rel); err != nil || !ok {
					continue
				}
				name = artifactTarget(pat, rel)
			}
			matched[i]++
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil // a symlink or device: not an artifact
			}
			if err := metadata.ValidArtifactPath(name); err != nil {
				return fmt.Errorf("artifact %s would be published as %q: %w", rel, name, err)
			}
			if prev, dup := byName[name]; dup {
				return fmt.Errorf("two files would be published as %q (%s and %s); rename one "+
					"or narrow the patterns", name, prev, rel)
			}
			byName[name] = rel
			files = append(files, artifactFile{
				Path: rel, Name: name, Pattern: pat, Set: decls[i].Name,
				Release: decls[i].Release, Mode: uint32(info.Mode().Perm()) & 0o777,
			})
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, n := range matched {
		if n == 0 {
			return nil, fmt.Errorf("artifact pattern %q matched nothing in the checkout", patterns[i])
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

// artifactTarget is the path a glob declaration publishes a matched file under.
// It is the file path relative to the segments before the declaration's first
// glob, so every existing flat pattern keeps its base name:
//
//	dist/*        -> vole.deb
//	dist/apt/*    -> Packages
//	dist/*/*      -> apt/Packages
//	dist/apt/Packages -> Packages (a literal pattern names one file)
//
// A directory declaration is handled before this: its matches are relative to
// the directory itself, so `dist` publishes `apt/Packages` and `dist/apt`
// publishes `Packages`. A glob with a wildcard in its first segment is rooted at
// the checkout, which is what its matches describe.
func artifactTarget(pattern, file string) string {
	segments := strings.Split(pattern, "/")
	root := ""
	globbed := false
	for i, segment := range segments {
		if strings.ContainsAny(segment, "*?[") {
			root = strings.Join(segments[:i], "/")
			globbed = true
			break
		}
	}
	if !globbed {
		return path.Base(file)
	}
	if root == "" {
		return file
	}
	return strings.TrimPrefix(file, root+"/")
}

// execStep runs one shell step, heartbeating while it works. It returns the exit
// code, whether the lease was lost, and whether a maintainer asked the run to stop.
func (s *runnerSession) execStep(runID string, sandbox execute.Sandbox, step runnerStep, limit time.Duration, lease time.Duration, out io.Writer) (int, bool, bool) {
	// limit is already resolved: the step's own timeout, or what is left of the job's
	// budget. The caller never passes zero.
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	cmd := sandbox.Exec(ctx, step.Run)
	code, lost, canceled := s.runCommand(ctx, cmd, runID, lease, sandbox.Stop, out)
	if canceled {
		return code, false, true
	}
	if ctx.Err() == context.DeadlineExceeded {
		// The heartbeat will have extended the lease this far; report the timeout as
		// a failure rather than leaving the job hanging.
		// What is left of a budget is rarely a round number; a reader wants the promise,
		// not the microseconds the bookkeeping cost.
		fmt.Fprintf(out, "\nstep timed out after %s\n", limit.Round(time.Millisecond))
		return 1, lost, false
	}
	return code, lost, false
}

// heartbeatInterval is how often a running command checks the lease and asks
// whether it should stop. The interval is a third of the lease so a live job
// renews before expiry, capped so a long lease (used for slow steps) does not
// delay cancellation or lease-loss detection by minutes.
const maxHeartbeatInterval = 10 * time.Second

func heartbeatInterval(lease time.Duration) time.Duration {
	interval := lease / 3
	if interval > maxHeartbeatInterval {
		interval = maxHeartbeatInterval
	}
	if interval < time.Second {
		interval = time.Second
	}
	return interval
}

// jobRunner is the lease, as an executor sees it.
//
// An executor performs operations the runner cannot measure: a build, a pull of a
// large image, a boot. This is what those operations use to stay alive, and it is
// why an executor never needs to know how a heartbeat is sent.
type jobRunner struct {
	s     *runnerSession
	runID string
	lease time.Duration
}

// Run implements execute.Runner: the command runs with the lease kept alive, the
// disk checked, and a cancellation turned into a killed process group.
func (r jobRunner) Run(ctx context.Context, cmd *exec.Cmd, out io.Writer) (int, bool, bool) {
	return r.s.runCommand(ctx, cmd, r.runID, r.lease, nil, out)
}

// Beat implements execute.Runner by waiting one lease interval and asking. It is
// the waiter's version of the ticker inside runCommand: a backend waiting on
// another slot's build has no command of its own to run.
func (r jobRunner) Beat(out io.Writer) (bool, bool) {
	time.Sleep(heartbeatInterval(r.lease))
	rep, err := r.s.call(runnerRequest{Op: "heartbeat", Run: r.runID})
	if err != nil || !rep.OK {
		return false, false
	}
	if rep.Cancel != "" {
		fmt.Fprintf(out, "\nthe run was canceled by %s; stopping\n", rep.Cancel)
		return false, true
	}
	return true, false
}

// stopSandbox ends the job and then the environment. It is idempotent, because
// the failure paths call it early and a deferred call follows.
func stopSandbox(sandbox execute.Sandbox) {
	if sandbox == nil {
		return
	}
	sandbox.StopJob()
	sandbox.Stop()
}

// runCommand starts one host-side command and heartbeats while it runs. It is used
// for a guest exec and for building a custom image; onTimeout is what closes the
// sandbox when the command runs out of time. A stop request from the server rides a
// heartbeat, so the command is killed the same way a timeout kills it; the difference
// is that the caller reports the partial attempt instead of a failure.
func (s *runnerSession) runCommand(ctx context.Context, cmd *exec.Cmd, runID string, lease time.Duration, onTimeout func(), out io.Writer) (code int, lost bool, canceled bool) {
	// Own process group: a command that spawns children must not outlive its timeout.
	newProcessGroup(cmd)
	cmd.Stdout, cmd.Stderr = out, out

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(out, "cannot start: %v\n", err)
		return 1, false, false
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()

	tick := time.NewTicker(heartbeatInterval(lease))
	defer tick.Stop()
	// The disk is checked on its own beat, not the heartbeat's: a build that writes
	// gigabytes a second must not get a whole lease interval to do it.
	disk := time.NewTicker(time.Second)
	defer disk.Stop()

	stop := func() {
		if onTimeout != nil {
			onTimeout()
		}
		if cmd.Process != nil {
			if err := terminateProcessGroup(cmd); err != nil {
				_ = killProcessGroup(cmd)
			} else {
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					_ = killProcessGroup(cmd)
				}
			}
		}
		// Wait for the copy goroutines before the caller closes the log.
		<-done
	}

	for {
		select {
		case <-done:
			err := waitErr
			if err == nil {
				return 0, false, false
			}
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return ee.ExitCode(), false, false
			}
			fmt.Fprintf(out, "\n%v\n", err)
			return 1, false, false
		case <-ctx.Done():
			stop()
			return 1, false, false
		case <-disk.C:
			free, low, err := diskLow(s.diskRoot, s.diskReserve)
			if err != nil {
				// One failed check is worth saying once; a stat on a directory that
				// vanished would otherwise fill the log with the same line.
				fmt.Fprintf(out, "\ncannot check the runner's free space: %v\n", err)
				disk.Stop()
				continue
			}
			if low {
				fmt.Fprintf(out, "\nthe runner has %s free, below its %s reserve; stopping the job "+
					"so the machine does not fill (--disk-reserve)\n",
					format.Bytes(free), format.Bytes(s.diskReserve))
				stop()
				return 1, false, false
			}
		case <-tick.C:
			rep, err := s.call(runnerRequest{Op: "heartbeat", Run: runID})
			if err != nil || !rep.OK {
				stop()
				return 1, true, false
			}
			if rep.Cancel != "" {
				fmt.Fprintf(out, "\nthe run was canceled by %s; stopping\n", rep.Cancel)
				stop()
				return 1, false, true
			}
		}
	}
}

// secretValues is what the log has to redact: the values this job was actually
// given, not the names it asked for.
func secretValues(job *runnerJob) []string {
	values := make([]string, 0, len(job.Secrets)+1)
	for _, delivered := range job.Secrets {
		values = append(values, delivered.Value)
	}
	// The run credential is a secret in the same sense: short-lived and scoped, but a
	// step that cats the key should not leave it in the log the instance keeps.
	if job.Credential != nil && job.Credential.PrivateKey != "" {
		values = append(values, job.Credential.PrivateKey)
	}
	return values
}

// secretsScript renders a job's delivered values as the file every step sources.
// The rendering lives in ci/execute because every backend that runs shell steps
// sources the same file, so a local run writes exactly the same file a runner does.
func secretsScript(secrets map[string]runnerSecret, platform string) ([]byte, error) {
	values := make(map[string]string, len(secrets))
	for name, delivered := range secrets {
		values[name] = delivered.Value
	}
	return execute.SecretsEnvFor(platform, values)
}

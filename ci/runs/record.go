package runs

// A finished attempt's record. It is the wire format the runner sends with finish
// and the value the database stores in run_attempts; there is no file format to
// keep in step with it.

import (
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/id"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/internal/coverage"
	"rodent.software/vole/metadata"
)

// StepResult is what one step did inside an attempt: when it ran, how long it took,
// how it exited, and where its output starts in the attempt's log. The log is one
// object per attempt, so a step's log is a byte range in it rather than a second
// upload.
type StepResult struct {
	Name     string
	Started  time.Time
	Finished time.Time
	Exit     int
	// LogOffset and LogSize locate the step's output in the attempt's log. A
	// zero LogSize means no output was captured for this step.
	LogOffset int64
	LogSize   int64
}

// Duration is how long the step took, zero when the record did not capture timing.
func (s StepResult) Duration() time.Duration {
	if s.Started.IsZero() || s.Finished.IsZero() || s.Finished.Before(s.Started) {
		return 0
	}
	return s.Finished.Sub(s.Started)
}

// StepEvent is one live step transition, sent while an attempt is running. The
// final record still carries the authoritative StepResult list; this is what lets
// a page show a step as running before the attempt has finished. Status is one of
// running, success, failed, or canceled.
type StepEvent struct {
	Attempt   int       `json:"attempt"`
	Number    int       `json:"number"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Started   time.Time `json:"started"`
	Finished  time.Time `json:"finished,omitempty"`
	Exit      int       `json:"exit,omitempty"`
	LogOffset int64     `json:"log_offset,omitempty"`
	LogSize   int64     `json:"log_size,omitempty"`
}

// Duration is how long the step has been running, or how long it took once it has
// finished. A running step is measured to now so a page does not show a stale zero.
func (s StepEvent) Duration() time.Duration {
	if s.Started.IsZero() {
		return 0
	}
	end := s.Finished
	if end.IsZero() {
		end = time.Now().UTC()
	}
	if end.Before(s.Started) {
		return 0
	}
	return end.Sub(s.Started)
}

// FailureSetup is a record whose attempt ended before the job's first step ran: the
// runner could not build the image, prepare the tree, or start the container, or the
// machine refused the network the job asked for. It is not a verdict about the
// commit, because nothing in it was tested.
const FailureSetup = "setup"

// SetupStepName is the runner's own work shown as the first row of a run's step
// list: the checkout, the image build or pull, the environment, and the files the
// job runs with. It is a step for the reader's sake and for the clock, not a step
// the workflow declared, so it is stored as step 0 and never consumes a workflow
// step number. A record written before setup was recorded has no Setup at all.
const SetupStepName = "Set up runner"

// MaxFailureMessage bounds the one line a record keeps for a failure. It is display
// text beside a status, not a second log.
const MaxFailureMessage = 300

// Record is one finished attempt: what ran, what came of it, who says so.
type Record struct {
	RunID       string
	Attempt     int
	Repo        string
	Ref         string
	SHA         string
	Workflow    string
	WorkflowSHA string
	Job         string
	// StepsSHA is the digest of the steps pinned when the job was queued, so the
	// record covers what was actually run and not merely which file it came from.
	StepsSHA string
	Exit     int
	// Finished is the runner's own time for the end of the attempt. The queue's row
	// carries the server's time as well; they are different facts and both are kept.
	Finished time.Time
	// Signer names the account that reported this. The finish handler compares it to
	// the account that opened the SSH channel, so a record cannot be re-attributed.
	Signer string
	// OS and Arch name the machine the runner ran the job on: the operating system
	// and architecture its binary was built for. They are what lets a result say
	// which kind of machine produced it rather than only which job it was.
	OS   string
	Arch string
	// Image, ImageFile, and ImageSHA name the environment the steps ran in.
	// Image is a Paca image reference or "file:<name>"; ImageFile and ImageSHA
	// are set for a definition under .vole/images. Runtime is the executor backend.
	Image     string
	ImageFile string
	ImageSHA  string
	// ImageRepo, ImagePath, and ImageRef are the provenance of a referenced image.
	// ImageRef is the resolved commit; ImageRequestedRef is the mutable ref from the
	// workflow, omitted when the source was already an exact commit. They are empty
	// for a local .vole/images definition, so older records keep the same digest
	// bytes.
	ImageRepo         string `json:"image_repo,omitempty"`
	ImagePath         string `json:"image_path,omitempty"`
	ImageRef          string `json:"image_ref,omitempty"`
	ImageRequestedRef string `json:"image_requested_ref,omitempty"`
	// LibraryRepo, LibraryPath, LibraryRef, and the definition/files digests pin
	// the shared job definition library the job ran against. LibraryRef is the
	// resolved commit and LibraryRequestedRef is the ref the caller named. They are
	// empty for ordinary jobs, keeping their record bytes unchanged; the field and
	// JSON names stay as they were so existing run records remain readable.
	LibraryRepo           string `json:"library_repo,omitempty"`
	LibraryPath           string `json:"library_path,omitempty"`
	LibraryRef            string `json:"library_ref,omitempty"`
	LibraryRequestedRef   string `json:"library_requested_ref,omitempty"`
	LibraryWorkflowSHA    string `json:"library_workflow_sha,omitempty"`
	LibraryWorkflowDigest string `json:"library_workflow_digest,omitempty"`
	LibraryDigest         string `json:"library_digest,omitempty"`
	Runtime               string
	// Secrets are the secrets the job actually ran with, and which version of each.
	// The value is never part of a record: this says which value a result used, not
	// what it was.
	Secrets []SecretRef
	// LogSize is how many bytes the attempt's log holds. Zero means no log.
	LogSize int64
	// Setup is the runner's own work before the first workflow step, when the runner
	// recorded it. It is step 0 in the stored attempt: it has its own timing and log
	// range, and a setup failure carries the runner's reason here rather than in a
	// card beside the duration.
	Setup *StepResult
	// Steps are the steps that ran, in order.
	Steps []StepResult
	// Artifacts are the files the attempt published.
	Artifacts []Artifact
	// ArtifactSets are named handoff artifact sets published by the attempt. Their
	// files are also present in Artifacts; a set records the grouping and name.
	ArtifactSets []ArtifactSet `json:"artifact_sets,omitempty"`
	// Coverage is the raw coverage report the attempt published, or nil when the
	// job declared none. The server parses the pointed object into the run's
	// coverage summary; the pointer stays in the record as the evidence.
	Coverage *CoverageRef
	// Failure says where the attempt stopped when no step decided the result.
	// FailureSetup means it ended before the job's first step, so the record carries
	// no evidence about the commit. Empty when a step decided the outcome.
	Failure string
	// FailureMessage is the runner's own one-line explanation of a Failure, masked the
	// same way its log is. It is what a run page shows instead of making a reader open
	// the log to learn that the machine, not the test, was the problem.
	FailureMessage string
}

// SecretRef names one secret an attempt ran with, and the version of its value.
type SecretRef struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	// Source names the caller-repository secret a shared job definition alias read,
	// when it differs from Name or the job used a shared definition. Empty for
	// ordinary jobs, preserving their record bytes.
	Source string `json:"source,omitempty"`
}

// CoverageRef names the raw coverage report an attempt published. Path and Format
// mirror the job's pinned declaration; OID and Size name the object in the store.
type CoverageRef struct {
	Path   string `json:"path"`
	Format string `json:"format"`
	OID    string `json:"oid"`
	Size   int64  `json:"size"`
}

// Validate refuses a record that could not be stored as it stands. The runner will
// not send one it cannot read, and the server checks it again before storing.
func (r Record) Validate() error {
	switch {
	case !id.Valid(r.RunID):
		return fmt.Errorf("runs: %q is not a run id", r.RunID)
	case r.Attempt < 1:
		return fmt.Errorf("runs: attempt %d is not a number", r.Attempt)
	case strings.TrimSpace(r.Repo) == "":
		return fmt.Errorf("runs: a record must name the repository it ran in")
	case strings.TrimSpace(r.Ref) == "" || strings.TrimSpace(r.SHA) == "":
		return fmt.Errorf("runs: a record must name the ref and the commit it ran on")
	case strings.TrimSpace(r.Workflow) == "" || strings.TrimSpace(r.Job) == "":
		return fmt.Errorf("runs: a record must name the workflow job")
	case strings.TrimSpace(r.StepsSHA) == "":
		return fmt.Errorf("runs: a record must name the steps it ran")
	case strings.TrimSpace(r.Signer) == "":
		return fmt.Errorf("runs: a record must name the account that reported it")
	case r.Finished.IsZero():
		return fmt.Errorf("runs: a record must say when the attempt ended")
	case r.ImageFile != "" && r.Image == "":
		return fmt.Errorf("runs: a custom image must name its image")
	case r.Failure != "" && r.Failure != FailureSetup:
		return fmt.Errorf("runs: %q is not a failure origin", r.Failure)
	case r.Failure == "" && r.FailureMessage != "":
		return fmt.Errorf("runs: a failure message needs a failure origin")
	case r.Failure == FailureSetup && len(r.Steps) > 0:
		return fmt.Errorf("runs: an attempt that ran a step cannot have failed before the first")
	case len(r.FailureMessage) > MaxFailureMessage:
		return fmt.Errorf("runs: the failure message is longer than %d bytes", MaxFailureMessage)
	case r.FailureMessage != "" && metadata.ValidText(r.FailureMessage) != nil:
		return fmt.Errorf("runs: the failure message is not one line of text")
	}
	if r.ImageRepo != "" || r.ImagePath != "" || r.ImageRef != "" || r.ImageRequestedRef != "" {
		if _, err := ci.ValidatePinnedImageSource(r.ImageRepo, r.ImagePath, r.ImageRef); err != nil {
			return fmt.Errorf("runs: image source: %w", err)
		}
		if r.ImageRequestedRef != "" {
			if _, err := ci.ParsePinRef(r.ImageRequestedRef); err != nil {
				return fmt.Errorf("runs: requested image ref: %w", err)
			}
		}
	}
	librarySet := r.LibraryRepo != "" || r.LibraryPath != "" || r.LibraryRef != "" || r.LibraryRequestedRef != "" ||
		r.LibraryWorkflowSHA != "" || r.LibraryWorkflowDigest != "" || r.LibraryDigest != ""
	if librarySet {
		// A run queued before shared job definitions moved to .vole/jobs records
		// the legacy .vole/workflows path; accept both here and let the store's
		// check against the queued row prevent a forged or mismatched path.
		if _, err := ci.ValidateJobDefinitionSourceLegacy(r.LibraryRepo, r.LibraryPath, r.LibraryRef); err != nil {
			return fmt.Errorf("runs: job definition source: %w", err)
		}
		if r.LibraryRequestedRef != "" {
			if _, err := ci.ParsePinRef(r.LibraryRequestedRef); err != nil {
				return fmt.Errorf("runs: requested job definition ref: %w", err)
			}
		}
		if !ci.ValidObjectID(r.LibraryWorkflowSHA) {
			return fmt.Errorf("runs: job definition revision %q is not a blob id", r.LibraryWorkflowSHA)
		}
		if len(r.LibraryWorkflowDigest) != 64 || !isHexDigest(r.LibraryWorkflowDigest) {
			return fmt.Errorf("runs: job definition digest %q is not a sha256 digest", r.LibraryWorkflowDigest)
		}
		if len(r.LibraryDigest) != 64 || !isHexDigest(r.LibraryDigest) {
			return fmt.Errorf("runs: library files digest %q is not a sha256 digest", r.LibraryDigest)
		}
	}
	var previousEnd int64
	if setup := r.Setup; setup != nil {
		switch {
		case setup.Name != SetupStepName:
			return fmt.Errorf("runs: the setup step is named %q", setup.Name)
		case setup.Started.IsZero() || setup.Finished.IsZero():
			return fmt.Errorf("runs: the setup step has no start or finish time")
		case setup.Finished.Before(setup.Started):
			return fmt.Errorf("runs: the setup step finished before it started")
		case setup.LogOffset < 0 || setup.LogSize < 0:
			return fmt.Errorf("runs: the setup step has a negative log range")
		case setup.LogSize > 0 && r.LogSize == 0:
			return fmt.Errorf("runs: the setup step names log bytes but the record has no log")
		case setup.LogSize > 0 && setup.LogOffset+setup.LogSize > r.LogSize:
			return fmt.Errorf("runs: the setup step log range is past the end of the log")
		case setup.Exit == 0 && r.Failure == FailureSetup:
			return fmt.Errorf("runs: a setup failure cannot have a successful setup step")
		}
		if setup.LogSize > 0 {
			previousEnd = setup.LogOffset + setup.LogSize
		}
	}
	for i, step := range r.Steps {
		where := fmt.Sprintf("step %d", i+1)
		switch {
		case strings.TrimSpace(step.Name) == "":
			return fmt.Errorf("runs: %s has no name", where)
		case metadata.ValidText(step.Name) != nil:
			return fmt.Errorf("runs: %s name is not one line of text", where)
		case step.Started.IsZero() || step.Finished.IsZero():
			return fmt.Errorf("runs: %s has no start or finish time", where)
		case step.Finished.Before(step.Started):
			return fmt.Errorf("runs: %s finished before it started", where)
		case step.LogOffset < 0 || step.LogSize < 0:
			return fmt.Errorf("runs: %s has a negative log range", where)
		case step.LogSize > 0 && r.LogSize == 0:
			return fmt.Errorf("runs: %s names log bytes but the record has no log", where)
		case step.LogSize > 0 && step.LogOffset < previousEnd:
			return fmt.Errorf("runs: %s overlaps the step before it", where)
		case step.LogSize > 0 && step.LogOffset+step.LogSize > r.LogSize:
			return fmt.Errorf("runs: %s log range is past the end of the log", where)
		}
		if step.LogSize > 0 {
			previousEnd = step.LogOffset + step.LogSize
		}
	}
	seenSecret := map[string]bool{}
	for _, ref := range r.Secrets {
		if err := ci.ValidateSecretName(ref.Name); err != nil {
			return fmt.Errorf("runs: %w", err)
		}
		if seenSecret[ref.Name] {
			return fmt.Errorf("runs: the record names %s twice", ref.Name)
		}
		seenSecret[ref.Name] = true
		if ref.Version < 1 {
			return fmt.Errorf("runs: secret %s has no version", ref.Name)
		}
		if ref.Source != "" {
			if err := ci.ValidateSecretName(ref.Source); err != nil {
				return fmt.Errorf("runs: secret %s source: %w", ref.Name, err)
			}
		}
	}
	if c := r.Coverage; c != nil {
		if err := coverage.ValidatePath(c.Path); err != nil {
			return fmt.Errorf("runs: coverage path: %w", err)
		}
		if !coverage.ValidFormat(c.Format) {
			return fmt.Errorf("runs: %q is not a coverage format", c.Format)
		}
		if !lfs.ValidOID(c.OID) {
			return fmt.Errorf("runs: coverage report %q is not a sha256 object id", c.OID)
		}
		if c.Size <= 0 || c.Size > coverage.MaxReportBytes {
			return fmt.Errorf("runs: coverage report size %d is outside 1..%d", c.Size, coverage.MaxReportBytes)
		}
	}
	seen := map[string]bool{}
	for _, a := range r.Artifacts {
		if err := ValidArtifactPath(a.Name); err != nil {
			return fmt.Errorf("runs: %w", err)
		}
		if seen[a.Name] {
			return fmt.Errorf("runs: two artifacts are named %q", a.Name)
		}
		seen[a.Name] = true
		if !lfs.ValidOID(a.OID) {
			return fmt.Errorf("runs: artifact %q names %q, which is not a sha256 object id", a.Name, a.OID)
		}
		if a.Mode > 0o777 {
			return fmt.Errorf("runs: artifact %q has an invalid mode %#o", a.Name, a.Mode)
		}
	}
	setNames := map[string]bool{}
	for _, set := range r.ArtifactSets {
		if !ValidArtifactName(set.Name) {
			return fmt.Errorf("runs: %q is not a named artifact", set.Name)
		}
		if setNames[set.Name] {
			return fmt.Errorf("runs: two artifact sets are named %q", set.Name)
		}
		setNames[set.Name] = true
		if len(set.Files) == 0 {
			return fmt.Errorf("runs: artifact set %q has no files", set.Name)
		}
		for _, f := range set.Files {
			if err := ValidArtifactPath(f.Name); err != nil {
				return fmt.Errorf("runs: artifact set %q: %w", set.Name, err)
			}
			if !seen[f.Name] {
				return fmt.Errorf("runs: artifact set %q names %q, which is not in the run artifacts", set.Name, f.Name)
			}
		}
	}
	return nil
}

// StatusOf is what an exit code means. A canceled or requeue-failed run has no
// record at all: nothing finished it, so there is nobody to attribute a result to.
func StatusOf(exit int) string {
	if exit == 0 {
		return StatusSuccess
	}
	return StatusFailed
}

// StatusOfRecord is what one finished attempt means for its run. A setup failure is
// StatusError rather than StatusFailed: the job never ran, so the attempt is not
// evidence against the commit and a required check must not read it as one.
func StatusOfRecord(r Record) string {
	if r.Failure != "" {
		return StatusError
	}
	return StatusOf(r.Exit)
}

func isHexDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

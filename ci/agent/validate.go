package agent

// Validation of a leased job.
//
// A job arrives from the instance over SSH. The server validated the workflow when
// it was pushed, but the runner is the party that acts on the job, and the
// channel is a trust boundary: a compromised or buggy instance, or a MITM that
// got past a loose host-key check, would otherwise be able to name a repository
// outside the cache, point the worktree at a commit that is not a commit, or aim
// a site deploy at a directory above the checkout. So every field the runner
// builds a path or a command out of is checked again here, before any of it is
// used.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/coverage"
)

// validateJob reports every reason a leased job must not be run. It is called
// before the checkout, the container, the cache mount and the artifact patterns
// exist, so a refusal costs nothing but the message.
func validateJob(job *runnerJob) error {
	if job == nil {
		return errors.New("the lease carried no job")
	}
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	if !id.Valid(job.ID) {
		add("run id %q is not a run id", job.ID)
	}
	if err := repo.ValidateName(job.Repo); err != nil {
		add("repository %q: %v", job.Repo, err)
	}
	if job.Attempt < 1 {
		add("attempt %d is not a positive attempt number", job.Attempt)
	}
	if !ci.ValidObjectID(job.SHA) {
		add("commit %q is not a commit id", job.SHA)
	}
	if !ci.ValidRef(job.Ref) {
		add("ref %q is not a branch or tag", job.Ref)
	}
	if job.Branch != "" && !ci.ValidRefName(job.Branch) {
		add("branch %q is not a branch name", job.Branch)
	}
	if job.Tag != "" && !ci.ValidRefName(job.Tag) {
		add("tag %q is not a tag name", job.Tag)
	}
	if job.WorkflowSHA != "" && !ci.ValidObjectID(job.WorkflowSHA) {
		add("workflow revision %q is not a commit id", job.WorkflowSHA)
	}
	if job.StepsSHA != "" && !isDigest(job.StepsSHA) {
		add("steps digest %q is not a digest", job.StepsSHA)
	}
	for _, field := range []struct{ name, value string }{
		{"workflow", job.Workflow},
		{"job", job.Job},
	} {
		if field.value == "" || len(field.value) > 256 || strings.ContainsAny(field.value, "\x00\r\n") {
			add("%s name %q is not a name", field.name, field.value)
		}
	}
	switch job.Trigger {
	case "", "push", "change_request", "change_request_review", "issue", "comment", "schedule", "workflow_dispatch", "workflow_run":
	default:
		add("trigger %q is not an event this runner understands", job.Trigger)
	}
	if job.TriggerAction != "" && (len(job.TriggerAction) > 64 || strings.ContainsAny(job.TriggerAction, "\x00\r\n")) {
		add("trigger action %q is not one line of text", job.TriggerAction)
	}
	if job.Timeout != "" {
		d, err := time.ParseDuration(job.Timeout)
		if err != nil || d <= 0 || d > ci.MaxTimeout {
			add("timeout %q is not a duration between 0 and %s", job.Timeout, ci.MaxTimeout)
		}
	}
	// A pair is all or nothing. A run queued before platform selection existed has
	// neither, and stays runnable; a run that names one without the other is a bug in
	// whoever queued it and cannot be matched against a runner safely.
	if job.Platform == "" && job.Architecture == "" {
		// legacy run
	} else if err := ci.ValidPlatform(job.Platform); err != nil {
		add("platform: %v", err)
	} else if err := ci.ValidArchitecture(job.Architecture); err != nil {
		add("architecture: %v", err)
	} else if err := ci.ValidGuest(job.Platform, job.Architecture); err != nil {
		add("guest: %v", err)
	}
	if job.EventPayload != "" {
		switch {
		case len(job.EventPayload) > ci.MaxEventPayloadBytes:
			add("event payload is %d bytes, limit %d", len(job.EventPayload), ci.MaxEventPayloadBytes)
		case !json.Valid([]byte(job.EventPayload)):
			add("event payload is not JSON")
		}
	}
	if ci.HasPolicyDeclaration(job.Policy, job.PolicyFile, job.PolicyDefinition) || job.PolicySHA != "" {
		if err := ci.ValidatePolicyDeclaration(job.Policy, job.PolicyFile, job.PolicyDefinition, job.PolicySHA); err != nil {
			add("policy: %v", err)
		}
		if job.Network == ci.NetworkNone {
			add("policy: an egress policy requires network bridge, not network none")
		}
	}

	librarySet := job.LibraryRepo != "" || job.LibraryPath != "" || job.LibraryRef != "" || job.LibraryRequestedRef != "" ||
		job.LibraryWorkflowSHA != "" || job.LibraryWorkflowDigest != "" || job.LibraryDigest != "" || len(job.LibraryFiles) > 0
	if librarySet {
		// A job queued before shared job definitions moved to .vole/jobs still
		// carries the legacy .vole/workflows path; accept it while pinning every
		// file and digest the same way.
		if _, err := ci.ValidateJobDefinitionSourceLegacy(job.LibraryRepo, job.LibraryPath, job.LibraryRef); err != nil {
			add("job definition source: %v", err)
		} else {
			if job.LibraryRequestedRef != "" {
				if _, err := ci.ParsePinRef(job.LibraryRequestedRef); err != nil {
					add("job definition requested ref: %v", err)
				}
			}
			if !ci.ValidObjectID(job.LibraryWorkflowSHA) {
				add("job definition revision %q is not a blob id", job.LibraryWorkflowSHA)
			}
			if !isDigest(job.LibraryWorkflowDigest) {
				add("job definition digest %q is not a sha256 digest", job.LibraryWorkflowDigest)
			}
			digest, err := ci.ValidateLibraryFiles(job.LibraryFiles)
			if err != nil {
				add("library files: %v", err)
			} else if digest != job.LibraryDigest {
				add("library files digest %q does not match %q", job.LibraryDigest, digest)
			}
			found := false
			for _, file := range job.LibraryFiles {
				if file.Path != job.LibraryPath {
					continue
				}
				found = true
				if ci.ContentDigest(file.Content) != job.LibraryWorkflowDigest {
					add("job definition digest does not match the pinned definition file")
				}
				if ci.GitBlobSHA(file.Content) != job.LibraryWorkflowSHA {
					add("job definition revision does not match the pinned definition file")
				}
				break
			}
			if !found {
				add("job definition %q is missing from the pinned files", job.LibraryPath)
			}
		}
	}
	if job.Image == "" {
		add("the job names no image")
	} else if name, ok := strings.CutPrefix(job.Image, "file:"); ok {
		// An image-file definition is named, not pathed: the runner resolves the name
		// under .vole/images itself, so a name with a slash or a dot-dot could not
		// reach outside the checkout and is refused anyway.
		if _, err := ci.ImageName(name); err != nil {
			add("image: %v", err)
		}
		if job.ImageFile != name {
			add("image file %q disagrees with the image reference %q", job.ImageFile, job.Image)
		}
		if !isDigest(job.ImageSHA) {
			add("image file %q has no pinned digest", job.ImageFile)
		}
		if job.ImageDefinition != "" && ci.ImageDigest(job.ImageDefinition) != job.ImageSHA {
			add("image file %q has a definition that does not match its pinned digest", job.ImageFile)
		}
		if job.ImageRepo != "" || job.ImagePath != "" || job.ImageRef != "" || job.ImageRequestedRef != "" {
			if _, err := ci.ValidatePinnedImageSource(job.ImageRepo, job.ImagePath, job.ImageRef); err != nil {
				add("image source: %v", err)
			} else if job.ImageRequestedRef != "" {
				if _, err := ci.ParsePinRef(job.ImageRequestedRef); err != nil {
					add("image requested ref: %v", err)
				}
			}
		}
	} else {
		add("image %q is not a file: definition; Vole builds every image from .vole/images", job.Image)
	}

	if len(job.Steps) > ci.MaxSteps {
		add("%d steps, limit %d", len(job.Steps), ci.MaxSteps)
	}
	for i, step := range job.Steps {
		if strings.TrimSpace(step.Name) == "" || len(step.Name) > 256 ||
			strings.ContainsAny(step.Name, "\x00\r\n") {
			add("steps[%d]: name %q is not a name", i, step.Name)
		}
		if strings.TrimSpace(step.Run) == "" || len(step.Run) > ci.MaxStepBytes {
			add("steps[%d]: script is empty or longer than %d bytes", i, ci.MaxStepBytes)
		}
		if step.Timeout != "" {
			d, err := time.ParseDuration(step.Timeout)
			if err != nil || d <= 0 || d > ci.MaxTimeout {
				add("steps[%d]: timeout %q is not a duration between 0 and %s", i, step.Timeout, ci.MaxTimeout)
			}
		}
	}

	for i, pattern := range job.Artifacts {
		if err := ci.ValidateArtifactPath(pattern); err != nil {
			add("artifacts[%d]: %v", i, err)
		}
	}
	if len(job.ArtifactDecls) > ci.MaxArtifacts {
		add("%d artifact declarations, limit %d", len(job.ArtifactDecls), ci.MaxArtifacts)
	}
	seenSetNames := map[string]bool{}
	for i, decl := range job.ArtifactDecls {
		if err := ci.ValidateArtifactPath(decl.Path); err != nil {
			add("artifact_decls[%d].path: %v", i, err)
		}
		if decl.Name != "" {
			if err := ci.ValidateArtifactName(decl.Name); err != nil {
				add("artifact_decls[%d].name: %v", i, err)
			}
			if seenSetNames[decl.Name] {
				add("artifact_decls[%d].name: %q is repeated", i, decl.Name)
			}
			seenSetNames[decl.Name] = true
		}
	}
	if job.InputError != "" && (len(job.InputError) > 1024 || strings.ContainsAny(job.InputError, "\x00\r\n")) {
		add("input error is not one bounded line of text")
	}
	seenInputs := map[string]bool{}
	for i, input := range job.Inputs {
		where := fmt.Sprintf("inputs[%d]", i)
		if err := ci.ValidateArtifactName(input.Artifact); err != nil {
			add("%s.artifact: %v", where, err)
		} else if seenInputs[input.Artifact] {
			add("%s.artifact: %q is repeated", where, input.Artifact)
		}
		seenInputs[input.Artifact] = true
		if err := ci.ValidateInputPath(input.Path); err != nil {
			add("%s.path: %v", where, err)
		}
		if !id.Valid(input.ProducerRun) {
			add("%s.producer_run: %q is not a run id", where, input.ProducerRun)
		}
		if input.ProducerAttempt < 1 {
			add("%s.producer_attempt: %d is not a positive attempt", where, input.ProducerAttempt)
		}
		if !isDigest(input.Digest) {
			add("%s.digest: %q is not a digest", where, input.Digest)
		}
		if len(input.Files) == 0 || len(input.Files) > MaxRunArtifactFiles {
			add("%s: %d files is outside 1..%d", where, len(input.Files), MaxRunArtifactFiles)
		}
		var total int64
		seenFiles := map[string]bool{}
		for j, f := range input.Files {
			fwhere := fmt.Sprintf("%s.files[%d]", where, j)
			if err := runs.ValidArtifactPath(f.Name); err != nil {
				add("%s.name: %v", fwhere, err)
			} else if seenFiles[f.Name] {
				add("%s.name: %q is repeated", fwhere, f.Name)
			}
			seenFiles[f.Name] = true
			if !lfs.ValidOID(f.OID) {
				add("%s.oid: %q is not a sha256 object id", fwhere, f.OID)
			}
			if f.Size < 0 {
				add("%s.size: %d is negative", fwhere, f.Size)
			}
			total += f.Size
			if f.Mode > 0o777 {
				add("%s.mode: %#o is not a file mode", fwhere, f.Mode)
			}
		}
		if total > MaxRunArtifactBytes {
			add("%s: %d bytes of files exceeds the %d limit", where, total, MaxRunArtifactBytes)
		}
	}
	for i, pattern := range job.ReleaseArtifacts {
		if err := ci.ValidateArtifactPath(pattern); err != nil {
			add("release_artifacts[%d]: %v", i, err)
		}
	}
	switch {
	case job.CoveragePath == "" && job.CoverageFormat == "":
	case job.CoveragePath == "":
		add("coverage: format %q was declared without a report path", job.CoverageFormat)
	case job.CoverageFormat == "":
		add("coverage: report %q has no format", job.CoveragePath)
	default:
		if err := coverage.ValidatePath(job.CoveragePath); err != nil {
			add("coverage.path: %v", err)
		}
		if !coverage.ValidFormat(job.CoverageFormat) {
			add("coverage.format: %q is not a coverage format", job.CoverageFormat)
		}
	}
	if job.Pages != nil {
		if err := ci.ValidatePagesPath(job.Pages.Path); err != nil {
			add("pages: %v", err)
		}
		if job.Pages.Ref != "" && !ci.ValidRefName(job.Pages.Ref) {
			add("pages: ref %q is not a branch name", job.Pages.Ref)
		}
	}

	if len(job.Env) > ci.MaxEnv {
		add("%d environment variables, limit %d", len(job.Env), ci.MaxEnv)
	}
	for name, value := range job.Env {
		if !ci.ValidEnvName(name) {
			add("env: %q is not a variable name", name)
			continue
		}
		if ci.ReservedEnvName(name) {
			add("env: %s is set by the runner and cannot be replaced", name)
			continue
		}
		if len(value) > ci.MaxEnvValue || strings.ContainsAny(value, "\r\n\x00") {
			add("env.%s: the value is too long or not one line", name)
		}
	}

	// The values are written into a file the step's shell sources and then into the
	// step's environment, so the runner checks what it is about to write rather than
	// trusting the instance to have checked it. A name that could not be a variable,
	// or a value that no process environment can carry, is refused before the
	// checkout exists.
	for name, delivered := range job.Secrets {
		if err := ci.ValidateSecretName(name); err != nil {
			add("secret: %v", err)
			continue
		}
		switch {
		case ci.ReservedEnvName(name):
			add("secret %s would replace a variable the runner sets", name)
		case delivered.Version < 1:
			add("secret %s has no version", name)
		case strings.ContainsRune(delivered.Value, 0):
			add("secret %s contains a NUL byte", name)
		case len(name)+1+len(delivered.Value) > ci.MaxSecretBytes:
			add("secret %s is larger than one environment variable can hold", name)
		}
		if delivered.Source != "" {
			if err := ci.ValidateSecretName(delivered.Source); err != nil {
				add("secret %s source: %v", name, err)
			}
		}
	}
	for _, issue := range job.Missing {
		if ci.ValidateSecretName(issue.Name) != nil || strings.ContainsAny(issue.Reason, "\x00\r\n") {
			add("missing secret %q is not a name the runner can report", issue.Name)
		}
		if issue.Source != "" {
			if err := ci.ValidateSecretName(issue.Source); err != nil {
				add("missing secret %s source: %v", issue.Name, err)
			}
		}
	}

	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("refusing job %s from the instance: %s", job.ID, strings.Join(problems, "; "))
}

// isDigest reports whether s is a hex SHA-256 digest, which is what the step
// digest the instance sends is.
func isDigest(s string) bool {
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

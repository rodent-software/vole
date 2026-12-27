package ssh

// Artifact handoff resolution for leased jobs.
//
// The declarations were validated and pinned when the run was queued. At lease
// time the server resolves each declaration to one exact producer artifact set,
// checks its trust namespace and success, stores the pins, and sends the immutable
// file manifest to the runner. A retry of the consumer reuses the pins.

import (
	"fmt"
	"strings"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/access"
)

func (s *Server) resolveInputs(run *runs.Run) ([]runnerInput, string) {
	if len(run.Inputs) == 0 {
		return nil, ""
	}
	existing, err := s.cfg.Runs.PinnedInputs(run.ID)
	if err != nil {
		return nil, fmt.Sprintf("cannot read pinned artifact inputs: %v", err)
	}
	pins := make(map[string]runs.InputPin, len(existing))
	for _, pin := range existing {
		pins[pin.Artifact] = pin
	}
	var pending []runs.InputPin
	for _, decl := range run.Inputs {
		if _, ok := pins[decl.Artifact]; ok {
			continue
		}
		pin, err := s.resolveOneInput(run, decl)
		if err != nil {
			return nil, err.Error()
		}
		pins[decl.Artifact] = pin
		pending = append(pending, pin)
	}
	if len(pending) > 0 {
		if err := s.cfg.Runs.PinInputs(run.ID, pending); err != nil {
			return nil, fmt.Sprintf("cannot pin artifact inputs: %v", err)
		}
	}
	inputs := make([]runnerInput, 0, len(run.Inputs))
	for _, decl := range run.Inputs {
		pin, ok := pins[decl.Artifact]
		if !ok {
			return nil, fmt.Sprintf("artifact input %q was not resolved", decl.Artifact)
		}
		set, err := s.cfg.Runs.ArtifactSetAt(run.Repo, pin.ProducerRun, pin.ProducerAttempt, pin.Artifact)
		if err != nil {
			return nil, fmt.Sprintf("cannot read pinned artifact %q: %v", pin.Artifact, err)
		}
		if set == nil {
			return nil, fmt.Sprintf("pinned artifact %q from run %s attempt %d is missing",
				pin.Artifact, pin.ProducerRun, pin.ProducerAttempt)
		}
		if set.Digest != pin.Digest {
			return nil, fmt.Sprintf("pinned artifact %q digest changed", pin.Artifact)
		}
		input := runnerInput{
			Artifact: pin.Artifact, Path: pin.Path,
			ProducerRun: pin.ProducerRun, ProducerAttempt: pin.ProducerAttempt,
			ProducerJob: pin.ProducerJob, Digest: pin.Digest,
		}
		for _, f := range set.Files {
			input.Files = append(input.Files, runnerInputFile{
				Name: f.Name, OID: f.OID, Size: f.Size, Mode: f.Mode,
			})
		}
		inputs = append(inputs, input)
	}
	return inputs, ""
}

func (s *Server) resolveOneInput(run *runs.Run, decl runs.Input) (runs.InputPin, error) {
	var producer *runs.Run
	var err error
	switch decl.From {
	case "run":
		if run.TriggerRunID == "" {
			return runs.InputPin{}, fmt.Errorf("artifact input %q asks for the triggering run, but this run has no workflow-run producer", decl.Artifact)
		}
		producer, err = s.cfg.Runs.Get(run.TriggerRunID)
		if err != nil {
			return runs.InputPin{}, fmt.Errorf("cannot read the triggering run: %w", err)
		}
		if producer == nil {
			return runs.InputPin{}, fmt.Errorf("the triggering run %s no longer exists", run.TriggerRunID)
		}
	default:
		producer, err = s.cfg.Runs.JobRun(run.Repo, run.Ref, run.SHA, run.Workflow, run.Occurrence, decl.From)
		if err != nil {
			return runs.InputPin{}, fmt.Errorf("cannot read producer job %q: %w", decl.From, err)
		}
		if producer == nil {
			return runs.InputPin{}, fmt.Errorf("producer job %q has no run for this workflow occurrence", decl.From)
		}
	}
	if producer.Repo != run.Repo {
		return runs.InputPin{}, fmt.Errorf("artifact input %q comes from another repository", decl.Artifact)
	}
	if producer.SHA != run.SHA {
		return runs.InputPin{}, fmt.Errorf("artifact input %q comes from commit %s, not this run's commit %s",
			decl.Artifact, producer.SHA, run.SHA)
	}
	if producer.Status != runs.StatusSuccess {
		return runs.InputPin{}, fmt.Errorf("artifact input %q comes from run %s, which is %s, not a successful producer",
			decl.Artifact, producer.ID, producer.Status)
	}
	if access.TrustNamespace(producer.Ref) != access.TrustNamespace(run.Ref) {
		return runs.InputPin{}, fmt.Errorf("artifact input %q would cross trust namespaces (%s -> %s)",
			decl.Artifact, access.TrustNamespace(producer.Ref), access.TrustNamespace(run.Ref))
	}
	if decl.From != "run" && producer.Job != decl.From {
		return runs.InputPin{}, fmt.Errorf("artifact input %q names job %q but resolved run %s is job %q",
			decl.Artifact, decl.From, producer.ID, producer.Job)
	}
	set, err := s.cfg.Runs.LatestArtifactSet(run.Repo, producer.ID, decl.Artifact)
	if err != nil {
		return runs.InputPin{}, fmt.Errorf("cannot read artifact %q from run %s: %w", decl.Artifact, producer.ID, err)
	}
	if set == nil {
		return runs.InputPin{}, fmt.Errorf("run %s (%s) published no artifact named %q",
			producer.ID, strings.TrimSpace(producer.Job), decl.Artifact)
	}
	return runs.InputPin{
		Artifact: decl.Artifact, From: decl.From, Path: decl.Path,
		ProducerRun: producer.ID, ProducerAttempt: set.Attempt,
		ProducerJob: producer.Job, Digest: set.Digest,
	}, nil
}

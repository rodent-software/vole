package runs

import (
	"strings"
	"testing"
	"time"

	voleid "rodent.software/vole/core/id"
)

func leasedRun(t *testing.T, s *Store, repo, owner string) *Run {
	t.Helper()
	now := time.Now().UTC()
	id, err := voleid.New(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(run(id, repo, now), nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: owner, Repos: []string{repo}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	return leased
}

func recordFor(r *Run, signer string, exit int, now time.Time) Record {
	return Record{
		RunID: r.ID, Attempt: r.Attempts, Repo: r.Repo, Ref: r.Ref, SHA: r.SHA,
		Workflow: r.Workflow, WorkflowSHA: r.WorkflowSHA, Job: r.Job,
		StepsSHA: r.StepsSHA, Exit: exit, Finished: now, Signer: signer,
		Steps: []StepResult{{
			Name: "build", Started: now, Finished: now.Add(time.Millisecond), Exit: exit,
		}},
	}
}

func TestRecordAttemptStoresOneAppendOnlyResult(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	rec := recordFor(leased, "runner", 0, now)
	ok, err := s.RecordAttempt(leased.ID, "runner", rec, now)
	if err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	got, err := s.Get(leased.ID)
	if err != nil || got.Status != StatusSuccess || got.ExitCode != 0 {
		t.Fatalf("run = %+v, %v", got, err)
	}
	stored, err := s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil {
		t.Fatalf("attempt = %+v, %v", stored, err)
	}
	if stored.Signer != "runner" || stored.SHA != leased.SHA || len(stored.Steps) != 1 ||
		stored.Steps[0].Duration() <= 0 {
		t.Fatalf("stored attempt = %+v", stored)
	}
	if att, err := s.Attestation(leased.ID); err != nil || att == nil || att.Signer != "runner" {
		t.Fatalf("attestation = %+v, %v", att, err)
	}

	// A retry after a lost reply is the same bytes and is accepted.
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("retry = %v, %v", ok, err)
	}

	// Different bytes for the same attempt are a rewrite of evidence, not a result.
	changed := rec
	changed.Exit = 1
	if ok, err := s.RecordAttempt(leased.ID, "runner", changed, now); err != nil || ok {
		t.Fatalf("a rewritten attempt was accepted: %v, %v", ok, err)
	}
	stored, err = s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil || stored.Exit != 0 {
		t.Fatalf("the stored attempt changed: %+v, %v", stored, err)
	}
}

func TestRecordAttemptRefusesAnotherJob(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	rec := recordFor(leased, "runner", 0, now)
	rec.SHA = strings.Repeat("ff", 20)
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err == nil || ok {
		t.Fatalf("a record for another commit was accepted: %v, %v", ok, err)
	}
	if got, _ := s.Get(leased.ID); got.Status != StatusRunning {
		t.Fatalf("a refused record changed the run: %+v", got)
	}
}

// A runner whose lease expires while its last step is still running may finish
// before anybody else leases the job. That result is the real one: storing it
// avoids a second attempt for work that already succeeded.
func TestRecordAttemptAcceptsALateFinishBeforeAnotherLease(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	leased := leasedRun(t, s, "demo", "runner-a")
	at := time.Now().UTC().Add(2 * time.Minute)
	if back, _, _, err := s.RequeueExpired(at); err != nil || back != 1 {
		t.Fatalf("requeued %d, err %v", back, err)
	}
	rec := recordFor(leased, "runner-a", 0, at)
	ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, at)
	if err != nil || !ok {
		t.Fatalf("a late finish was refused: %v, %v", ok, err)
	}
	got, err := s.Get(leased.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusSuccess || got.Attempts != 1 {
		t.Fatalf("run = %+v, want a successful first attempt", got)
	}
	if stored, err := s.Attempt(leased.ID, 1); err != nil || stored == nil || stored.Exit != 0 {
		t.Fatalf("attempt = %+v, %v", stored, err)
	}
}

// The window closes when another runner leases the job: the old runner's attempt
// is no longer the run's current attempt, so its late record must not win.
func TestRecordAttemptRefusesALateFinishAfterAnotherLease(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	leased := leasedRun(t, s, "demo", "runner-a")
	at := time.Now().UTC().Add(2 * time.Minute)
	if _, _, _, err := s.RequeueExpired(at); err != nil {
		t.Fatal(err)
	}
	again, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute}, at)
	if err != nil || again == nil || again.Attempts != 2 {
		t.Fatalf("second lease = %+v, %v", again, err)
	}
	rec := recordFor(leased, "runner-a", 0, at)
	if ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, at); err != nil || ok {
		t.Fatalf("a record for an overtaken attempt was accepted: %v, %v", ok, err)
	}
	got, _ := s.Get(leased.ID)
	if got.Status != StatusRunning || got.Attempts != 2 {
		t.Fatalf("run = %+v, want the second attempt still running", got)
	}
	if stored, _ := s.Attempt(leased.ID, 1); stored != nil {
		t.Fatalf("the overtaken attempt was stored: %+v", stored)
	}
}

// Only the runner that held the attempt may report it late. The owner stays on the
// queued row for exactly that reason.
func TestRecordAttemptRefusesALateFinishFromAStranger(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	leased := leasedRun(t, s, "demo", "runner-a")
	at := time.Now().UTC().Add(2 * time.Minute)
	if _, _, _, err := s.RequeueExpired(at); err != nil {
		t.Fatal(err)
	}
	rec := recordFor(leased, "runner-b", 0, at)
	if ok, err := s.RecordAttempt(leased.ID, "runner-b", rec, at); err != nil || ok {
		t.Fatalf("a stranger reported the waiting attempt: %v, %v", ok, err)
	}
	if got, _ := s.Get(leased.ID); got.Status != StatusQueued || got.Attempts != 1 {
		t.Fatalf("run = %+v, want the first attempt still queued", got)
	}
}

func TestARecordNamesOnlyTheSecretsItRanWith(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()

	queued := run(mustID(t), "demo", now)
	queued.Secrets = []string{"DEPLOY_KEY", "NOT_SET"}
	if _, err := s.Enqueue(queued, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	if got := strings.Join(leased.Secrets, ","); got != "DEPLOY_KEY,NOT_SET" {
		t.Fatalf("the lease does not carry the pinned names: %q", got)
	}

	// Fewer than declared is normal: NOT_SET was not stored, so the job ran without it.
	rec := recordFor(leased, "runner", 0, now)
	rec.Secrets = []SecretRef{{Name: "DEPLOY_KEY", Version: 3}}
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	stored, err := s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil {
		t.Fatalf("attempt: %v", err)
	}
	if len(stored.Secrets) != 1 || stored.Secrets[0].Name != "DEPLOY_KEY" || stored.Secrets[0].Version != 3 {
		t.Fatalf("stored secrets = %+v", stored.Secrets)
	}

	// A name the job never declared would let a runner claim it ran with a value it
	// was not given.
	second := freshLeased(t, s, now, "second")
	bad := recordFor(second, "runner", 0, now)
	bad.Secrets = []SecretRef{{Name: "OTHER_KEY", Version: 1}}
	if _, err := s.RecordAttempt(second.ID, "runner", bad, now); err == nil {
		t.Fatal("a record for a secret the job did not declare was stored")
	} else if !strings.Contains(err.Error(), "was not a secret this run declared") {
		t.Fatalf("error = %v", err)
	}

	// And a version has to be a version.
	third := freshLeased(t, s, now, "third")
	noVersion := recordFor(third, "runner", 0, now)
	noVersion.Secrets = []SecretRef{{Name: "DEPLOY_KEY"}}
	if _, err := s.RecordAttempt(third.ID, "runner", noVersion, now); err == nil {
		t.Fatal("a secret with no version was stored")
	}
}

// An older runner does not echo ImageRepo/ImagePath/ImageRef. A record that still
// matches the pinned image and digest is accepted, and the queued provenance is
// filled in rather than dropping it from the run.
func TestOlderRunnerRecordKeepsQueuedImageProvenance(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	queued := run(mustID(t), "demo", now)
	queued.Image = "file:agent"
	queued.ImageFile = "agent"
	queued.ImageDefinition = "version: v1alpha3\nname: agent\n"
	queued.ImageSHA = strings.Repeat("a", 64)
	queued.ImageRepo = "factory"
	queued.ImagePath = ".vole/images/agent.yaml"
	queued.ImageRef = strings.Repeat("b", 40)
	if _, err := s.Enqueue(queued, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	rec := recordFor(leased, "runner", 0, now)
	rec.Image, rec.ImageFile, rec.ImageSHA = leased.Image, leased.ImageFile, leased.ImageSHA
	// Deliberately leave ImageRepo, ImagePath and ImageRef empty as an old runner would.
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	stored, err := s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil {
		t.Fatalf("attempt = %+v, %v", stored, err)
	}
	if stored.ImageRepo != "factory" || stored.ImagePath != ".vole/images/agent.yaml" ||
		stored.ImageRef != queued.ImageRef {
		t.Fatalf("stored provenance = %q %q %q", stored.ImageRepo, stored.ImagePath, stored.ImageRef)
	}
	got, err := s.Get(leased.ID)
	if err != nil || got == nil {
		t.Fatalf("run = %+v, %v", got, err)
	}
	if got.ImageRepo != "factory" || got.ImagePath != ".vole/images/agent.yaml" ||
		got.ImageRef != queued.ImageRef {
		t.Fatalf("run provenance = %q %q %q", got.ImageRepo, got.ImagePath, got.ImageRef)
	}
}

// A mapped shared-job-definition secret alias records which caller-repository secret
// supplied it. An older or broken runner that omits the source cannot be treated as
// an unmapped secret: the mapping is known, so the record must name it.
func TestMappedSecretRecordRequiresSourceProvenance(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()

	queued := run(mustID(t), "demo", now)
	queued.Secrets = []string{"API_KEY"}
	queued.SecretSources = map[string]string{"API_KEY": "MODEL_API_KEY"}
	if _, err := s.Enqueue(queued, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	missingSource := recordFor(leased, "runner", 0, now)
	missingSource.Secrets = []SecretRef{{Name: "API_KEY", Version: 1}}
	if ok, err := s.RecordAttempt(leased.ID, "runner", missingSource, now); err == nil || ok {
		t.Fatalf("mapped secret with empty source was accepted: ok=%v err=%v", ok, err)
	} else if !strings.Contains(err.Error(), "source") {
		t.Fatalf("error = %v, want it to name the missing source", err)
	}
	wrongSource := recordFor(leased, "runner", 0, now)
	wrongSource.Secrets = []SecretRef{{Name: "API_KEY", Version: 1, Source: "API_KEY"}}
	if ok, err := s.RecordAttempt(leased.ID, "runner", wrongSource, now); err == nil || ok {
		t.Fatalf("mapped secret with wrong source was accepted: ok=%v err=%v", ok, err)
	}
	correct := recordFor(leased, "runner", 0, now)
	correct.Secrets = []SecretRef{{Name: "API_KEY", Version: 1, Source: "MODEL_API_KEY"}}
	if ok, err := s.RecordAttempt(leased.ID, "runner", correct, now); err != nil || !ok {
		t.Fatalf("mapped secret with matching source was refused: ok=%v err=%v", ok, err)
	}

	// An ordinary job's secret is not mapped, so an empty source still works.
	ordinary := run(mustID(t), "demo", now)
	ordinary.Job = "ordinary"
	ordinary.SHA = strings.Repeat("c", 40)
	ordinary.Secrets = []string{"DEPLOY_KEY"}
	if _, err := s.Enqueue(ordinary, nil); err != nil {
		t.Fatal(err)
	}
	leasedOrdinary, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leasedOrdinary == nil {
		t.Fatalf("lease ordinary: %v %v", leasedOrdinary, err)
	}
	ordinaryRec := recordFor(leasedOrdinary, "runner", 0, now)
	ordinaryRec.Secrets = []SecretRef{{Name: "DEPLOY_KEY", Version: 1}}
	if ok, err := s.RecordAttempt(leasedOrdinary.ID, "runner", ordinaryRec, now); err != nil || !ok {
		t.Fatalf("ordinary secret with empty source was refused: ok=%v err=%v", ok, err)
	}
}

// A runner that predates shared job definition library fields ignores them and never
// materializes the pinned tree or sets VOLE_LIBRARY_ROOT. Its empty library
// provenance must not be backfilled from the queued pin into a successful record.
func TestJobDefinitionPinnedRunRejectsRecordWithoutDefinitionProvenance(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	queued := run(mustID(t), "demo", now)
	queued.Image = "file:agent"
	queued.ImageFile = "agent"
	queued.ImageDefinition = "version: v1alpha3\nname: agent\n"
	queued.ImageSHA = strings.Repeat("a", 64)
	queued.LibraryRepo = "factory"
	queued.LibraryPath = ".vole/jobs/reviewer.yaml"
	queued.LibraryRef = strings.Repeat("b", 40)
	queued.LibraryWorkflowSHA = strings.Repeat("c", 40)
	queued.LibraryWorkflowDigest = strings.Repeat("d", 64)
	queued.LibraryDigest = strings.Repeat("e", 64)
	if _, err := s.Enqueue(queued, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	rec := recordFor(leased, "runner", 0, now)
	rec.Image, rec.ImageFile, rec.ImageSHA = leased.Image, leased.ImageFile, leased.ImageSHA
	// Deliberately leave every library field empty as an older runner would.
	ok, err := s.RecordAttempt(leased.ID, "runner", rec, now)
	if err == nil || ok {
		t.Fatalf("a library-pinned run stored an empty library record: ok=%v err=%v", ok, err)
	}
	if !strings.Contains(err.Error(), "job definition") {
		t.Fatalf("error = %v, want it to name the missing job definition provenance", err)
	}
	if got, _ := s.Get(leased.ID); got.Status != StatusRunning || got.Attempts != leased.Attempts {
		t.Fatalf("a refused library record changed the run: %+v", got)
	}
	if stored, _ := s.Attempt(leased.ID, leased.Attempts); stored != nil {
		t.Fatalf("a refused library record was stored: %+v", stored)
	}
}

// freshLeased queues and leases a run that is distinct from every other one in the
// store. The queue's unique key is the commit, workflow and job, so a second run of
// the same job has to name a different one.
func freshLeased(t *testing.T, s *Store, now time.Time, job string) *Run {
	t.Helper()
	queued := run(mustID(t), "demo", now)
	queued.Job = job
	queued.SHA = strings.Repeat("c", 40)
	if _, err := s.Enqueue(queued, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	return leased
}

// mustID is a fresh run id for a test that builds a Run by hand.
func mustID(t *testing.T) string {
	t.Helper()
	id, err := voleid.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A runner that could not start the job reports where it stopped rather than claiming
// the attempt ran. That is not a failed attempt: nothing about the commit was tested,
// so the status is error and a required check must not read it as a verdict.
func TestASetupFailureIsNotAFailedAttempt(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	rec := recordFor(leased, "runner", 1, now)
	rec.Steps = nil
	rec.Failure = FailureSetup
	rec.FailureMessage = `building image-file "verify" exited 125`
	rec.LogSize = 64
	rec.Setup = &StepResult{
		Name: SetupStepName, Started: now, Finished: now.Add(2 * time.Second),
		Exit: 1, LogOffset: 0, LogSize: 64,
	}
	ok, err := s.RecordAttempt(leased.ID, "runner", rec, now)
	if err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	got, err := s.Get(leased.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusError {
		t.Fatalf("a job that never started is %q, want %q", got.Status, StatusError)
	}
	if got.Failure != FailureSetup || got.FailureMessage != rec.FailureMessage {
		t.Fatalf("the run does not carry the reason: %+v", got)
	}
	// The page reads the attempt, so the same facts have to survive the round trip
	// through the stored record.
	stored, err := s.NewestAttempt(leased.ID)
	if err != nil || stored == nil {
		t.Fatalf("attempt = %+v, %v", stored, err)
	}
	if stored.Failure != FailureSetup || stored.FailureMessage != rec.FailureMessage {
		t.Fatalf("stored attempt = %+v", stored)
	}
	if len(stored.Steps) != 0 {
		t.Fatalf("a setup failure recorded steps: %+v", stored.Steps)
	}
	if stored.Setup == nil || stored.Setup.Name != SetupStepName || stored.Setup.Exit == 0 ||
		stored.Setup.LogSize != 64 {
		t.Fatalf("the setup step did not survive the round trip: %+v", stored.Setup)
	}
}

// The setup step is stored as step 0 so it survives a reload beside the workflow's
// steps without taking one of their numbers. The row a reader sees first is the
// machine's own work, with the job's first step still numbered 1.
func TestTheSetupStepRoundTripsBeforeTheSteps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	rec := recordFor(leased, "runner", 0, now)
	rec.LogSize = 100
	rec.Setup = &StepResult{
		Name: SetupStepName, Started: now.Add(-time.Second), Finished: now,
		LogOffset: 0, LogSize: 40,
	}
	rec.Steps[0].LogOffset, rec.Steps[0].LogSize = 40, 60
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	stored, err := s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil {
		t.Fatalf("attempt = %+v, %v", stored, err)
	}
	if stored.Setup == nil || stored.Setup.Duration() != time.Second || stored.Setup.LogSize != 40 {
		t.Fatalf("stored setup = %+v", stored.Setup)
	}
	if len(stored.Steps) != 1 || stored.Steps[0].Name != "build" || stored.Steps[0].LogOffset != 40 {
		t.Fatalf("stored steps = %+v", stored.Steps)
	}
}

// The record is what the server stores, so a shape that contradicts itself is refused
// before it can be written: a step that ran is not a failure before the first step, and
// a reason without an origin is a message with nothing to explain.
func TestASetupFailureHasToBeConsistent(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	withStep := recordFor(leased, "runner", 1, now)
	withStep.Failure = FailureSetup
	if _, err := s.RecordAttempt(leased.ID, "runner", withStep, now); err == nil {
		t.Fatal("a record with a step and a setup failure was accepted")
	}
	reasonOnly := recordFor(leased, "runner", 1, now)
	reasonOnly.FailureMessage = "the image build failed"
	if _, err := s.RecordAttempt(leased.ID, "runner", reasonOnly, now); err == nil {
		t.Fatal("a failure message with no origin was accepted")
	}
	twoLines := recordFor(leased, "runner", 1, now)
	twoLines.Steps = nil
	twoLines.Failure = FailureSetup
	twoLines.FailureMessage = "the image build failed\nthen the disk filled"
	if _, err := s.RecordAttempt(leased.ID, "runner", twoLines, now); err == nil {
		t.Fatal("a two-line failure message was accepted")
	}
	// The setup row has to be the runner's own step, and it has to sit before the
	// job's steps rather than overlapping the first one.
	misnamed := recordFor(leased, "runner", 1, now)
	misnamed.Steps = nil
	misnamed.Failure = FailureSetup
	misnamed.Setup = &StepResult{
		Name: "image", Started: now, Finished: now.Add(time.Second), Exit: 1,
	}
	if _, err := s.RecordAttempt(leased.ID, "runner", misnamed, now); err == nil {
		t.Fatal("a setup step with another name was accepted")
	}
	overlap := recordFor(leased, "runner", 0, now)
	overlap.LogSize = 100
	overlap.Setup = &StepResult{
		Name: SetupStepName, Started: now, Finished: now.Add(time.Second),
		LogOffset: 0, LogSize: 50,
	}
	overlap.Steps[0].LogOffset, overlap.Steps[0].LogSize = 40, 10
	if _, err := s.RecordAttempt(leased.ID, "runner", overlap, now); err == nil {
		t.Fatal("a setup step overlapping the first workflow step was accepted")
	}
}

// A run queued before the rename records the old .vole/workflows library path.
// An old runner finishing it after upgrade must still be able to store its
// result, but a different or forged library path is still refused.
func TestRecordAttemptAcceptsLegacyWorkflowLibraryPathForQueuedRun(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	queued := run(mustID(t), "demo", now)
	queued.Image = "file:agent"
	queued.ImageFile = "agent"
	queued.ImageDefinition = "version: v1alpha3\nname: agent\n"
	queued.ImageSHA = strings.Repeat("a", 64)
	queued.LibraryRepo = "factory"
	queued.LibraryPath = ".vole/workflows/reviewer.yaml"
	queued.LibraryRef = strings.Repeat("b", 40)
	queued.LibraryWorkflowSHA = strings.Repeat("c", 40)
	queued.LibraryWorkflowDigest = strings.Repeat("d", 64)
	queued.LibraryDigest = strings.Repeat("e", 64)
	if _, err := s.Enqueue(queued, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	rec := recordFor(leased, "runner", 0, now)
	rec.Image, rec.ImageFile, rec.ImageSHA = leased.Image, leased.ImageFile, leased.ImageSHA
	rec.LibraryRepo, rec.LibraryPath, rec.LibraryRef = leased.LibraryRepo, leased.LibraryPath, leased.LibraryRef
	rec.LibraryWorkflowSHA, rec.LibraryWorkflowDigest, rec.LibraryDigest =
		leased.LibraryWorkflowSHA, leased.LibraryWorkflowDigest, leased.LibraryDigest

	// A valid but different legacy path does not match the queued row.
	forged := rec
	forged.LibraryPath = ".vole/workflows/other.yaml"
	if ok, err := s.RecordAttempt(leased.ID, "runner", forged, now); err == nil || ok {
		t.Fatalf("mismatched legacy library path accepted: ok=%v err=%v", ok, err)
	}

	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("legacy in-flight record refused: ok=%v err=%v", ok, err)
	}
	stored, err := s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil || stored.LibraryPath != ".vole/workflows/reviewer.yaml" {
		t.Fatalf("stored attempt = %+v, %v", stored, err)
	}
}

func TestMutableImageRequestedRefRoundTripsAndOldRunnerInfersIt(t *testing.T) {
	t.Parallel()
	for _, echo := range []bool{true, false} {
		name := "new-runner"
		if !echo {
			name = "old-runner"
		}
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			now := time.Now().UTC()
			queued := run(mustID(t), "demo", now)
			queued.Image = "file:agent"
			queued.ImageFile = "agent"
			queued.ImageDefinition = "version: v1alpha3\nname: agent\n"
			queued.ImageSHA = strings.Repeat("a", 64)
			queued.ImageRepo = "factory"
			queued.ImagePath = ".vole/images/agent.yaml"
			queued.ImageRef = strings.Repeat("b", 40)
			queued.ImageRequestedRef = "refs/heads/main"
			if _, err := s.Enqueue(queued, nil); err != nil {
				t.Fatal(err)
			}
			leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
			if err != nil || leased == nil {
				t.Fatalf("lease: %v %v", leased, err)
			}
			if leased.ImageRequestedRef != "refs/heads/main" {
				t.Fatalf("leased requested ref = %q", leased.ImageRequestedRef)
			}
			rec := recordFor(leased, "runner", 0, now)
			rec.Image, rec.ImageFile, rec.ImageSHA = leased.Image, leased.ImageFile, leased.ImageSHA
			if echo {
				rec.ImageRepo, rec.ImagePath, rec.ImageRef, rec.ImageRequestedRef = leased.ImageRepo, leased.ImagePath, leased.ImageRef, leased.ImageRequestedRef
			}
			if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
				t.Fatalf("RecordAttempt = %v, %v", ok, err)
			}
			stored, err := s.Attempt(leased.ID, leased.Attempts)
			if err != nil || stored == nil || stored.ImageRequestedRef != "refs/heads/main" || stored.ImageRef != leased.ImageRef {
				t.Fatalf("stored requested provenance = %+v, %v", stored, err)
			}
			got, err := s.Get(leased.ID)
			if err != nil || got == nil || got.ImageRequestedRef != "refs/heads/main" || got.ImageRef != leased.ImageRef {
				t.Fatalf("run requested provenance = %+v, %v", got, err)
			}
		})
	}
}

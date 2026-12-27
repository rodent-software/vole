package runs

import (
	"strings"
	"testing"
	"time"
)

// A dependent job is queued with its workflow occurrence but is not leasable until
// every needed job succeeds. The worker wake-up comes from the producer's finish,
// and the named artifact set is stored with its manifest digest.
func TestNeedsGateLeasesAndArtifactSetIsStored(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	build := run(mustID(t), "demo", now)
	build.Job = "build"
	build.Artifacts = []string{"dist/tool"}
	build.ArtifactDecls = []ArtifactDecl{{Name: "tool", Path: "dist/tool"}}
	if _, err := s.Enqueue(build, nil); err != nil {
		t.Fatal(err)
	}
	pkg := run(mustID(t), "demo", now)
	pkg.Job = "package"
	pkg.Needs = []string{"build"}
	pkg.Inputs = []Input{{Artifact: "tool", From: "build", Path: "tools/tool"}}
	if _, err := s.Enqueue(pkg, nil); err != nil {
		t.Fatal(err)
	}

	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil || leased.Job != "build" {
		t.Fatalf("first lease = %+v, %v; want build", leased, err)
	}
	// The package job must not be leasable while build is still running.
	if again, err := s.Lease(LeaseRequest{Owner: "runner2", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || again != nil {
		t.Fatalf("dependent was leasable early: %+v, %v", again, err)
	}

	oid := strings.Repeat("a", 64)
	file := Artifact{Name: "tool", OID: oid, Size: 7, Mode: 0o755}
	rec := recordFor(leased, "runner", 0, now)
	rec.Artifacts = []Artifact{file}
	rec.ArtifactSets = []ArtifactSet{{Name: "tool", Files: []Artifact{file}}}
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("record build = %v, %v", ok, err)
	}
	set, err := s.LatestArtifactSet("demo", leased.ID, "tool")
	if err != nil || set == nil {
		t.Fatalf("artifact set = %+v, %v", set, err)
	}
	if set.Job != "build" || set.Attempt != 1 || len(set.Files) != 1 ||
		set.Files[0].Mode != 0o755 || set.Files[0].OID != oid || len(set.Digest) != 64 {
		t.Fatalf("stored artifact set = %+v", set)
	}
	if got, err := s.ArtifactSetAt("demo", leased.ID, 1, "tool"); err != nil || got == nil || got.Digest != set.Digest {
		t.Fatalf("ArtifactSetAt = %+v, %v", got, err)
	}
	oids, err := s.ArtifactOIDs()
	if err != nil || len(oids["demo"]) != 1 || oids["demo"][0] != oid {
		t.Fatalf("artifact OIDs = %v, %v", oids, err)
	}

	next, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || next == nil || next.Job != "package" {
		t.Fatalf("second lease = %+v, %v; want package", next, err)
	}
	pin := InputPin{
		Artifact: "tool", From: "build", Path: "tools/tool",
		ProducerRun: leased.ID, ProducerAttempt: set.Attempt,
		ProducerJob: "build", Digest: set.Digest,
	}
	if err := s.PinInputs(next.ID, []InputPin{pin}); err != nil {
		t.Fatal(err)
	}
	// A different pin on a retry must not replace the first one.
	pin.Digest = strings.Repeat("0", 64)
	if err := s.PinInputs(next.ID, []InputPin{pin}); err != nil {
		t.Fatal(err)
	}
	pins, err := s.PinnedInputs(next.ID)
	if err != nil || len(pins) != 1 || pins[0].ProducerRun != leased.ID || pins[0].Digest != set.Digest {
		t.Fatalf("pins = %+v, %v", pins, err)
	}

	pending, err := s.PendingDispatches(10)
	if err != nil || len(pending) != 1 || pending[0].RunID != leased.ID || pending[0].Status != StatusSuccess {
		t.Fatalf("pending dispatches = %+v, %v", pending, err)
	}
	if err := s.MarkDispatched(leased.ID, now); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.PendingDispatches(10); err != nil || len(pending) != 0 {
		t.Fatalf("after mark = %+v, %v", pending, err)
	}
}

// A failed dependency cancels the queued dependent (and cascades), so a broken
// pipeline leaves visible canceled rows rather than jobs stuck waiting forever.
func TestFailedDependencyCancelsDependents(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	build := run(mustID(t), "demo", now)
	build.Job = "build"
	if _, err := s.Enqueue(build, nil); err != nil {
		t.Fatal(err)
	}
	pkg := run(mustID(t), "demo", now)
	pkg.Job = "package"
	pkg.Needs = []string{"build"}
	if _, err := s.Enqueue(pkg, nil); err != nil {
		t.Fatal(err)
	}
	ship := run(mustID(t), "demo", now)
	ship.Job = "ship"
	ship.Needs = []string{"package"}
	if _, err := s.Enqueue(ship, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil || leased.Job != "build" {
		t.Fatalf("lease = %+v, %v", leased, err)
	}
	rec := recordFor(leased, "runner", 1, now)
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("failed record = %v, %v", ok, err)
	}
	got, err := s.Get(pkg.ID)
	if err != nil || got.Status != StatusCanceled || got.CancelActor != "dependency:build" {
		t.Fatalf("package after failure = %+v, %v", got, err)
	}
	got, err = s.Get(ship.ID)
	if err != nil || got.Status != StatusCanceled || got.CancelActor != "dependency:package" {
		t.Fatalf("ship after cascade = %+v, %v", got, err)
	}
	if next, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || next != nil {
		t.Fatalf("lease after failure = %+v, %v", next, err)
	}
}

func TestJobRunFindsTheOccurrenceAndNoOther(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := run(mustID(t), "demo", now)
	r.Occurrence = "occ-1"
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	found, err := s.JobRun("demo", r.Ref, r.SHA, r.Workflow, "occ-1", r.Job)
	if err != nil || found == nil || found.ID != r.ID {
		t.Fatalf("JobRun = %+v, %v", found, err)
	}
	if missing, err := s.JobRun("demo", r.Ref, r.SHA, r.Workflow, "occ-other", r.Job); err != nil || missing != nil {
		t.Fatalf("JobRun other occurrence = %+v, %v", missing, err)
	}
}

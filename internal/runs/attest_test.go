package runs

// The attestation is the signed commit, so there is no claim byte form to pin any
// more: record_test.go pins the files, the signature requirement and the round trip.
// What is still worth pinning here is the steps digest — it is what makes a record
// cover the steps and not merely the workflow file they came from.

import "testing"

func TestStepDigestFollowsTheSteps(t *testing.T) {
	t.Parallel()
	a := StepDigest(`[{"name":"test","run":"go test ./..."}]`)
	b := StepDigest(`[{"name":"test","run":"go test ./... && rm -rf /"}]`)
	if a == b || len(a) != 64 {
		t.Fatalf("digests = %q and %q", a, b)
	}
}

package runs

import (
	"strings"
	"testing"
	"time"
)

// A job with an egress policy waits for a runner that can enforce one; it is never
// leased to a runner that would run it with unrestricted NAT.
func TestPolicyJobRequiresCapableRunner(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()

	unrestricted := jobRun("1", "demo", "policy-job", now.Add(-time.Minute))
	unrestricted.Network = "bridge"
	unrestricted.Policy = "closed"
	if _, err := s.Enqueue(unrestricted, nil); err != nil {
		t.Fatal(err)
	}

	// A bridge runner that does not advertise policy support cannot take it.
	if got, err := s.Lease(LeaseRequest{
		Owner: "plain", Repos: []string{"demo"}, Network: "bridge", TTL: time.Minute,
	}, now); err != nil || got != nil {
		t.Fatalf("a runner without policy support leased %+v, %v", got, err)
	}
	// Nor can a policy-capable runner without the network the policy filters.
	if got, err := s.Lease(LeaseRequest{
		Owner: "closed", Repos: []string{"demo"}, Policy: true, TTL: time.Minute,
	}, now); err != nil || got != nil {
		t.Fatalf("a policy runner without a network leased %+v, %v", got, err)
	}
	// A runner with both capabilities takes it, with the declaration pinned.
	got, err := s.Lease(LeaseRequest{
		Owner: "capable", Repos: []string{"demo"}, Network: "bridge", Policy: true, TTL: time.Minute,
	}, now)
	if err != nil || got == nil {
		t.Fatalf("a capable runner found nothing: %v %v", got, err)
	}
	if got.Policy != "closed" || got.Network != "bridge" {
		t.Fatalf("leased run policy=%q network=%q, want closed/bridge", got.Policy, got.Network)
	}

	// A custom policy document also marks the job policy-requiring.
	doc := "version: 1\ndefault: deny\nrules: []\n"
	custom := jobRun("2", "demo", "custom-policy", now)
	custom.Network = "bridge"
	custom.PolicyDefinition = doc
	custom.PolicySHA = "sha"
	if _, err := s.Enqueue(custom, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Lease(LeaseRequest{
		Owner: "plain", Repos: []string{"demo"}, Network: "bridge", TTL: time.Minute,
	}, now); err != nil || got != nil {
		t.Fatalf("a runner without policy support leased a custom policy job: %+v %v", got, err)
	}
	got, err = s.Lease(LeaseRequest{
		Owner: "capable", Repos: []string{"demo"}, Network: "bridge", Policy: true, TTL: time.Minute,
	}, now)
	if err != nil || got == nil || got.PolicyDefinition != doc {
		t.Fatalf("capable runner did not get the custom policy job: %+v %v", got, err)
	}
	if !strings.Contains(got.PolicyDefinition, "default: deny") {
		t.Fatalf("policy definition was not pinned: %q", got.PolicyDefinition)
	}
}

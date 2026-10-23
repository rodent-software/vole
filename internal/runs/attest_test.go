package runs

// The claim is the whole statement a runner makes. Its byte form is a contract
// between two processes that never talk to each other directly, so it is pinned
// here: a field added or reordered changes every future signature, and a verifier
// that renders it differently would reject honest runners.

import (
	"strings"
	"testing"
)

func TestClaimRendersOneWay(t *testing.T) {
	c := Claim{
		RunID:       "01M5N3M0TQNJZEYZHVTH7T6P7C",
		Repo:        "demo",
		Ref:         "refs/heads/main",
		SHA:         "6beaa53a2f21c4d7d2a4c7a3f5a1b0c9d8e7f6a5",
		Workflow:    ".vole/workflows/ci.yaml",
		WorkflowSHA: "1f0a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c",
		Job:         "build",
		StepsSHA:    "9c1d2e3f405162738495a6b7c8d9e0f1a2b3c4d5",
		Exit:        0,
		LogOID:      strings.Repeat("ab", 32),
		LogSize:     1234,
		// Deliberately out of order: the byte form sorts them, so two runners that
		// report the same outputs in different orders sign the same claim.
		Artifacts: []Artifact{
			{Name: "site.tar.gz", OID: strings.Repeat("cd", 32), Size: 99},
			{Name: "coverage.json", OID: strings.Repeat("ef", 32), Size: 7},
		},
		Finished: 1761200000,
	}
	got, err := c.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	want := `vole-run-1
run 01M5N3M0TQNJZEYZHVTH7T6P7C
repo demo
ref refs/heads/main
sha 6beaa53a2f21c4d7d2a4c7a3f5a1b0c9d8e7f6a5
workflow .vole/workflows/ci.yaml
workflow_sha 1f0a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c
job build
steps_sha 9c1d2e3f405162738495a6b7c8d9e0f1a2b3c4d5
exit 0
log ` + strings.Repeat("ab", 32) + ` 1234
finished 1761200000
artifact coverage.json ` + strings.Repeat("ef", 32) + ` 7
artifact site.tar.gz ` + strings.Repeat("cd", 32) + ` 99
`
	if string(got) != want {
		t.Fatalf("claim =\n%s\nwant\n%s", got, want)
	}

	// A run with no log and no artifacts says so rather than omitting the lines: a
	// claim with a missing field would be a different claim.
	empty, err := Claim{RunID: "r", Repo: "demo", Ref: "refs/heads/main", Exit: 1}.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(empty), "\nlog  0\n") {
		t.Fatalf("an empty log is not rendered: %q", empty)
	}
}

// A field carrying a newline could add a field of its own, so the claim refuses to
// be rendered instead of quietly signing something nobody meant.
func TestClaimRefusesToForgeItself(t *testing.T) {
	c := Claim{RunID: "r\nexit 0", Repo: "demo", Ref: "refs/heads/main"}
	if _, err := c.Canonical(); err == nil {
		t.Fatal("a newline in the run id was rendered")
	}
	c = Claim{RunID: "r", Repo: "demo", Ref: "refs/heads/main",
		Artifacts: []Artifact{{Name: "a\nartifact b oid 1", OID: strings.Repeat("ab", 32)}}}
	if _, err := c.Canonical(); err == nil {
		t.Fatal("a newline in an artifact name was rendered")
	}
}

// The steps digest is what makes a claim cover the steps and not merely the workflow
// file, so it must change when the steps do.
func TestStepDigestFollowsTheSteps(t *testing.T) {
	a := StepDigest(`[{"name":"test","run":"go test ./..."}]`)
	b := StepDigest(`[{"name":"test","run":"go test ./... && rm -rf /"}]`)
	if a == b || len(a) != 64 {
		t.Fatalf("digests = %q and %q", a, b)
	}
}

package landing

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
)

// A required job skipped because its cross-repository image cannot be resolved
// has no run record and never will. The landing gate must report that as a
// non-wait gap naming the image error rather than waiting for a run that will
// never appear.
func TestRequiredImageJobSkippedIsNotAWait(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	workflow := `version: 1
jobs:
  agent:
    image-file:
      repo: factory
      path: .vole/images/agent.yaml
      ref: 0123456789abcdef0123456789abcdef01234567
    guest: linux-amd64
    steps:
      - run: echo hi
`
	blob, err := f.g.HashObject([]byte(workflow))
	if err != nil {
		t.Fatal(err)
	}
	workflows, err := f.g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "ci.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	vole, err := f.g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: workflows, Name: "workflows"}})
	if err != nil {
		t.Fatal(err)
	}
	root, err := f.g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: vole, Name: ".vole"}})
	if err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitTree(root, base, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.g.UpdateRef("refs/heads/topic", head); err != nil {
		t.Fatal(err)
	}
	f.rules(func(a *access.ACL) {
		a.Protected = []string{"refs/heads/main"}
		n := 1
		a.ApprovalsRequired = &n
		yes := true
		a.ChecksRequired = &yes
	})
	store, err := runs.Open(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gate := f.gate("reviewer", access.Maintain)
	gate.Runs = func() (*runs.Store, error) { return store, nil }
	gate.Images = ci.ImageResolverFunc(func(repo, path, ref string) (string, error) {
		return "", errors.New(`repository "` + repo + `" does not exist or is not accessible`)
	})

	gaps, wait, err := gate.CheckSummary(head, "main")
	if err != nil {
		t.Fatal(err)
	}
	if wait {
		t.Fatalf("skipped image job was reported as a wait: %v", gaps)
	}
	if len(gaps) != 1 || !strings.Contains(gaps[0], "not accessible") || !strings.Contains(gaps[0], "agent") {
		t.Fatalf("gaps = %v, want one gap naming the image error and job", gaps)
	}
	if strings.Contains(gaps[0], "has no run for") {
		t.Fatalf("skipped image job used the missing-run message: %q", gaps[0])
	}

	f.review("keenan", head, "reviewer")
	if _, err := gate.Check("main", head, base); err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("Check = %v, want a refusal naming the image error", err)
	}
}

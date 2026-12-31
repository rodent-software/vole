package landing

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

func addOpenFinding(t *testing.T, f *fixture, id, head string) string {
	t.Helper()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	c, err := metadata.NewReviewComment("Fix this finding.", "reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	c.Head = head
	res, err := metadata.WriteRequestReview(f.g, id, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{c},
	}, "reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	return res.Comments[0].ID
}

func TestOpenReviewThreadsBlockLandingUnlessDisabledOrResolved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "v2\n", "change")
	if err := f.g.UpdateRef("refs/heads/topic", head); err != nil {
		t.Fatal(err)
	}
	f.protectMain(1)
	id := f.review("keenan", head, "reviewer")
	finding := addOpenFinding(t, f, id, head)

	gate := f.gate("reviewer", access.Maintain)
	if _, err := gate.Check("main", head, base); err == nil || !strings.Contains(err.Error(), "unresolved review thread") {
		t.Fatalf("Check with open finding = %v", err)
	}
	plan, err := Prepare(gate, id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Ready || !strings.Contains(plan.Blocked, "unresolved review thread") {
		t.Fatalf("plan with open finding = %+v", plan)
	}

	// The repository setting can disable the gate.
	f.rules(func(a *access.ACL) {
		no := false
		a.RequireResolvedFindings = &no
	})
	gate = f.gate("reviewer", access.Maintain)
	if merge, err := gate.Check("main", head, base); err != nil || merge == nil {
		t.Fatalf("disabled gate Check = %+v, %v", merge, err)
	}
	if plan, err := Prepare(gate, id, "reviewer", time.Now().UTC()); err != nil || !plan.Ready || plan.Blocked != "" {
		t.Fatalf("disabled gate plan = %+v, %v", plan, err)
	}

	// Re-enable and resolve the finding: landing is ready again.
	f.rules(func(a *access.ACL) {
		yes := true
		a.RequireResolvedFindings = &yes
	})
	gate = f.gate("reviewer", access.Maintain)
	if _, err := metadata.SetRequestThreadState(f.g, id, finding, metadata.ThreadResolved, "reviewer", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if merge, err := gate.Check("main", head, base); err != nil || merge == nil {
		t.Fatalf("resolved finding Check = %+v, %v", merge, err)
	}
	if plan, err := Prepare(gate, id, "reviewer", time.Now().UTC()); err != nil || !plan.Ready {
		t.Fatalf("resolved finding plan = %+v, %v", plan, err)
	}
}

func TestMergedRequestFindingsCanBeResolvedForCleanup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "v2\n", "change")
	if err := f.g.UpdateRef("refs/heads/topic", head); err != nil {
		t.Fatal(err)
	}
	f.protectMain(1)
	f.rules(func(a *access.ACL) {
		no := false
		a.RequireResolvedFindings = &no
	})
	id := f.review("keenan", head, "reviewer")
	finding := addOpenFinding(t, f, id, head)
	if _, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestThreadState(f.g, id, finding, metadata.ThreadResolved, "reviewer", time.Now().UTC()); err != nil {
		t.Fatalf("resolve merged finding: %v", err)
	}
	req, err := metadata.GetRequest(f.g, id)
	if err != nil {
		t.Fatal(err)
	}
	if req.State != "merged" || req.Threads[finding].State != metadata.ThreadResolved {
		t.Fatalf("after cleanup request state=%s thread=%+v", req.State, req.Threads[finding])
	}
}

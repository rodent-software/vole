package server_test

// The runners page is built from two derived facts in the queue: the presence a
// session writes while it is connected, and the work the queue is holding. It answers
// "is my build waiting because nobody is listening", which is otherwise a question
// about a process on somebody else's machine.

import (
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/runs"
)

func queuedRun(id, repo, job string, created time.Time) runs.Run {
	return runs.Run{
		ID: id, Repo: repo, Ref: "refs/heads/main", Branch: "main",
		SHA:      strings.Repeat("ab", 20),
		Workflow: ".vole/workflows/ci.yaml", WorkflowSHA: strings.Repeat("cd", 20),
		Job: job, Steps: []runs.Step{{Name: "test", Run: "true"}}, Created: created,
	}
}

func TestRunnersPageShowsTheRunnerHoldingAJobAndTheQueueDepth(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	now := time.Now().UTC()

	waiting := queuedRun("01WAITINGRUN00000000000000", f.repo, "waiting", now)
	if _, err := f.srv.Runs.Enqueue(waiting, nil); err != nil {
		t.Fatal(err)
	}
	building := queuedRun("01BUILDINGRUN0000000000000", f.repo, "building", now)
	if _, err := f.srv.Runs.Enqueue(building, nil); err != nil {
		t.Fatal(err)
	}
	// A runner connected as the owner, holding the second job — the state the page
	// exists to show.
	if err := f.srv.Runs.TouchSession("session-1", f.ownerID, nil, now); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Runs.SessionWorking("session-1", f.repo, building.ID, now); err != nil {
		t.Fatal(err)
	}

	code, body := f.get("/runners")
	if code != 200 {
		t.Fatalf("GET /runners = %d\n%s", code, body)
	}
	for _, want := range []string{
		"keenan",                      // the account the key resolved to
		"/r/demo/runs/" + building.ID, // the job it is building, linked
		"building",                    // its job name
		"Waiting", "Running", "demo",  // the queue, per repository
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the runners page does not mention %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "No runner is connected") {
		t.Error("the page says no runner is connected while one is holding a job")
	}
	// No cap is configured, so the depth is a plain count with nothing to bound it.
	if strings.Contains(body, " of 1") {
		t.Errorf("the queue shows a cap that is not configured:\n%s", body)
	}
}

// A repository at its per-repository cap is the case where a waiting job has a
// reason, and the page is where that reason has to be readable: "7 waiting, 4 running"
// is a mystery, "4 of 4 (at the cap)" is not.
func TestRunnersPageSaysWhenARepositoryIsAtItsCap(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.MaxJobsPerRepo = 1 })
	f.publish(f.repo)
	now := time.Now().UTC()

	// One running (leased) and one waiting, with a cap of one.
	running := queuedRun("01RUNNINGRUN00000000000000", f.repo, "running", now)
	if _, err := f.srv.Runs.Enqueue(running, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Runs.Lease(runs.LeaseRequest{Owner: f.ownerID,
		Repos: []string{f.repo}, TTL: time.Minute, MaxPerRepo: 1}, now); err != nil {
		t.Fatal(err)
	}
	waiting := queuedRun("01WAITINGRUN00000000000000", f.repo, "waiting", now)
	if _, err := f.srv.Runs.Enqueue(waiting, nil); err != nil {
		t.Fatal(err)
	}

	code, body := f.get("/runners")
	if code != 200 {
		t.Fatalf("GET /runners = %d\n%s", code, body)
	}
	if !strings.Contains(body, "1 of 1") || !strings.Contains(body, "at the cap") {
		t.Fatalf("the page does not say the repository is at its cap of 1:\n%s", body)
	}
}

func TestRunnersPageKeepsAPrivateRepositoryOut(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	now := time.Now().UTC()
	f.addWriter(t) // wilbur, who may write the public repo and nothing else

	secret, err := f.srv.Repos.Create("secret", f.ownerID, "not published")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secret); err != nil {
		t.Fatal(err)
	}
	private := queuedRun("01PRIVATERUN00000000000000", "secret", "private-job", now)
	if _, err := f.srv.Runs.Enqueue(private, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Runs.TouchSession("session-private", f.writerID, nil, now); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Runs.SessionWorking("session-private", "secret", private.ID, now); err != nil {
		t.Fatal(err)
	}

	code, body := f.get("/runners")
	if code != 200 {
		t.Fatalf("GET /runners = %d\n%s", code, body)
	}
	for _, hidden := range []string{"secret", "wilbur", private.ID, private.Job} {
		if strings.Contains(body, hidden) {
			t.Errorf("the runners page shows %q, which belongs to a private repository:\n%s", hidden, body)
		}
	}
}

// A job waiting for a machine that is not connected is invisible from the queue side:
// the depth says one is waiting, and nothing says why nobody took it. The runner's own
// labels are the missing half, so the page shows them next to the runner.
func TestRunnersPageShowsWhatEachRunnerTakes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	now := time.Now().UTC()

	if err := f.srv.Runs.TouchSession("session-linux", f.ownerID, []string{"linux", "arm64"}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Runs.TouchSession("session-plain", f.ownerID, nil, now); err != nil {
		t.Fatal(err)
	}

	code, body := f.get("/runners")
	if code != 200 {
		t.Fatalf("GET /runners = %d\n%s", code, body)
	}
	if !strings.Contains(body, "linux, arm64") {
		t.Fatalf("the page does not show the labels a runner carries:\n%s", body)
	}
	if !strings.Contains(body, "any job") {
		t.Fatalf("the page does not say an unlabelled runner takes any job:\n%s", body)
	}
}

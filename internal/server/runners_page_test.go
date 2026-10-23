package server_test

// The runners page is built from two derived facts in the queue: the presence a
// session writes while it is connected, and the work the queue is holding. It answers
// "is my build waiting because nobody is listening", which is otherwise a question
// about a process on somebody else's machine.

import (
	"strings"
	"testing"
	"time"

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
	f := newFixture(t)
	f.publish(f.repo)
	now := time.Now().UTC()

	waiting := queuedRun("01WAITINGRUN00000000000000", f.repo, "waiting", now)
	if _, err := f.srv.Runs.Enqueue(waiting); err != nil {
		t.Fatal(err)
	}
	building := queuedRun("01BUILDINGRUN0000000000000", f.repo, "building", now)
	if _, err := f.srv.Runs.Enqueue(building); err != nil {
		t.Fatal(err)
	}
	// A runner connected as the owner, holding the second job — the state the page
	// exists to show.
	if err := f.srv.Runs.TouchSession("session-1", f.ownerID, now); err != nil {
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
}

func TestRunnersPageKeepsAPrivateRepositoryOut(t *testing.T) {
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
	if _, err := f.srv.Runs.Enqueue(private); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Runs.TouchSession("session-private", f.writerID, now); err != nil {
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

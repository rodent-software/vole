package server_test

// The runners page is built from two derived facts in the queue: the presence a
// session writes while it is connected, and the work the queue is holding. It answers
// "is my build waiting because nobody is listening", which is otherwise a question
// about a process on somebody else's machine.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
)

func queuedRun(id, repo, job string, created time.Time) runs.Run {
	return runs.Run{
		ID: id, Repo: repo, Ref: "refs/heads/main", Branch: "main",
		SHA:      strings.Repeat("ab", 20),
		Workflow: ".vole/workflows/ci.yaml", WorkflowSHA: strings.Repeat("cd", 20),
		Job: job, Steps: []runs.Step{{Name: "test", Run: "true"}}, Created: created,
	}
}

func TestAdminRunnersTabShowsAHeldJobAndTheQueueDepth(t *testing.T) {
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
	if err := f.srv.Runs.TouchSession("session-1", f.ownerID, runs.SessionCapabilities{}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Runs.SessionWorking("session-1", f.repo, building.ID, now); err != nil {
		t.Fatal(err)
	}

	code, body := f.adminGet(t, "/-/admin?tab=runners")
	if code != 200 {
		t.Fatalf("GET /admin?tab=runners = %d\n%s", code, body)
	}
	for _, want := range []string{
		"keenan",                     // the account the key resolved to
		"/demo/runs/" + building.ID,  // the job it is building, linked
		"building",                   // its job name
		"Waiting", "Running", "demo", // the queue, per repository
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
func TestAdminRunnersTabSaysWhenARepositoryIsAtItsCap(t *testing.T) {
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

	code, body := f.adminGet(t, "/-/admin?tab=runners")
	if code != 200 {
		t.Fatalf("GET /admin?tab=runners = %d\n%s", code, body)
	}
	if !strings.Contains(body, "1 of 1") || !strings.Contains(body, "at the cap") {
		t.Fatalf("the page does not say the repository is at its cap of 1:\n%s", body)
	}
}

func TestRunnersRedirectsToAdmin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	resp, _ := f.browserGet(t, "/-/runners", "")
	if resp.StatusCode != http.StatusMovedPermanently {
		t.Fatalf("GET /runners = %d, want a redirect", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "/-/admin?tab=runners" {
		t.Fatalf("GET /runners redirected to %q", got)
	}
}

// A job waiting for a machine that is not connected is invisible from the queue side:
// the depth says one is waiting, and nothing says why nobody took it. The guest pairs
// and labels a runner advertises are the missing half, so the page shows them next to
// the agent.
func TestAdminRunnersTabShowsRunnerPlatformLabelsAndNetwork(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	now := time.Now().UTC()

	if err := f.srv.Runs.TouchSession("session-linux", f.ownerID, runs.SessionCapabilities{
		Labels: []string{"gpu", "fast"}, Guests: []string{"windows/amd64", "linux/amd64"},
		RepoFilter: []string{"paca", "vole"}, Network: "bridge",
		Version: "0.2.0", Host: "rodent-2", HostPlatform: "windows/amd64",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Runs.TouchSession("session-plain", f.ownerID, runs.SessionCapabilities{Network: "none"}, now); err != nil {
		t.Fatal(err)
	}

	code, body := f.adminGet(t, "/-/admin?tab=runners")
	if code != 200 {
		t.Fatalf("GET /admin?tab=runners = %d\n%s", code, body)
	}
	for _, want := range []string{
		`data-label="Platform">windows/amd64, linux/amd64</td>`, // every guest pair the runner advertises
		`data-label="Labels">gpu, fast</td>`,                    // the labels it carries
		`data-label="Labels">none</td>`,
		`data-label="Network">bridge</td>`,
		`data-label="Network">none</td>`,
		`data-label="Repos">paca, vole</td>`,
		`data-label="Repos">all allowed</td>`,
		`data-label="Host">rodent-2 (windows/amd64)</td>`,
		`data-label="Version">0.2.0</td>`,
		`data-label="Version">unknown</td>`,
		"any guest", // an older runner with no guest set
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the page does not mention %q:\n%s", want, body)
		}
	}
}

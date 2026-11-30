package ssh

// --repos lets one runner narrow what it will take, and the narrowing is done on the
// server against what the account's allowlist grants. These tests are about the
// direction of that: an operator's filter may shrink a grant, and a client's request
// may never grow it. The pure half (narrow) is pinned directly; the wire half is pinned
// through a real session, because the thing that could regress is a request field that
// nobody remembers to apply.

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
	"rodent.software/vole/forge/repo"
)

func TestNarrowCanOnlySubtract(t *testing.T) {
	t.Parallel()
	granted := []string{"a", "b", "c"}
	cases := []struct {
		name  string
		asked []string
		want  []string
	}{
		{"no filter keeps the whole grant", nil, []string{"a", "b", "c"}},
		{"a filter keeps only what it names", []string{"b"}, []string{"b"}},
		{"order follows the grant, not the filter", []string{"c", "a"}, []string{"a", "c"}},
		{"duplicates are harmless", []string{"a", "a"}, []string{"a"}},
		{"a name that was never granted is dropped", []string{"a", "z"}, []string{"a"}},
		{"names outside the grant yield nothing", []string{"z"}, nil},
		{"an empty grant yields nothing however it is asked for", []string{"a"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := granted
			if strings.Contains(c.name, "empty grant") {
				g = nil
			}
			got := narrow(g, c.asked)
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("narrow(%v, %v) = %v, want %v", g, c.asked, got, c.want)
			}
		})
	}
}

// A lease request that names a repository the account may not run for gets nothing,
// rather than that repository. The allowlist is what decides; the flag only filters
// what it produced.
func TestARequestCannotLeaseBeyondTheAllowlist(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	if rep := c.call(runnerRequest{Op: "ping"}); rep.Error != "" {
		t.Fatal(rep.Error)
	}

	// A second repository the writer's account is not a runner for. Its ACL gives the
	// writer write access, which is exactly the distinction that matters: writing to a
	// repository is not permission to execute its code.
	other, err := h.repos.Create("other", repo.CreateOptions{Owner: h.writerID})
	if err != nil {
		t.Fatal(err)
	}
	a, err := other.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry(h.writerID, "maintain"); err != nil {
		t.Fatal(err)
	}
	if err := other.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	runID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.runs.Enqueue(runs.Run{
		ID: runID, Repo: "other", Ref: "refs/heads/main", Branch: "main",
		SHA: strings.Repeat("ab", 20), Workflow: ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("cd", 20), Job: "forbidden",
		Steps: []runs.Step{{Name: "test", Run: "true"}}, Created: time.Now().UTC(),
	}, nil); err != nil {
		t.Fatal(err)
	}

	// Asking for it explicitly must not help: the grant for demo does not include
	// other, so the intersection is empty and nothing is leased.
	rep := c.call(runnerRequest{Op: "lease", Repos: []string{"other"}})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	if rep.Run != nil {
		t.Fatalf("leased %q from %q, which the account may not run for", rep.Run.Job, rep.Run.Repo)
	}

	// The work is still there for somebody who is allowed: an admin is implicit.
	admin, err := h.runs.Lease(runs.LeaseRequest{
		Owner: h.writerID, Repos: []string{"other"}, TTL: time.Minute,
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if admin == nil {
		t.Fatal("nobody could lease the job; it should still be queued")
	}
}

// A filter naming one repository takes that repository's jobs and leaves the rest.
func TestARepoFilterTakesOnlyWhatItNames(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	if rep := c.call(runnerRequest{Op: "ping"}); rep.Error != "" {
		t.Fatal(rep.Error)
	}

	// Two repositories the account may run for, one job in each.
	for _, name := range []string{"demo", "second"} {
		m, err := h.repos.Open(name)
		if err != nil {
			m, err = h.repos.Create(name, repo.CreateOptions{Owner: h.writerID})
			if err != nil {
				t.Fatal(err)
			}
		}
		a, err := m.ACL()
		if err != nil {
			t.Fatal(err)
		}
		a.SetRunners([]string{h.writerID})
		if err := m.SetACL(a, "test"); err != nil {
			t.Fatal(err)
		}
		runID, err := id.New(time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.runs.Enqueue(runs.Run{
			ID: runID, Repo: name, Ref: "refs/heads/main", Branch: "main",
			SHA: strings.Repeat("ab", 20), Workflow: ".vole/workflows/ci.yaml",
			WorkflowSHA: strings.Repeat("cd", 20), Job: "job-" + name,
			Steps: []runs.Step{{Name: "test", Run: "true"}}, Created: time.Now().UTC(),
		}, nil); err != nil {
			t.Fatal(err)
		}
	}

	// The ping reports the grant so the client can check its own filter against it.
	if rep := c.call(runnerRequest{Op: "ping"}); len(rep.Repos) != 2 {
		t.Fatalf("ping reported %v, want both repositories the account may run for", rep.Repos)
	}

	rep := c.call(runnerRequest{Op: "lease", Repos: []string{"second"}})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	if rep.Run == nil {
		t.Fatal("the filtered repository's job was not leased")
	}
	if rep.Run.Repo != "second" {
		t.Fatalf("leased %q from %q; the filter named only second", rep.Run.Job, rep.Run.Repo)
	}
	// demo's job is untouched by that filter: a second, unfiltered runner takes it.
	if again := c.call(runnerRequest{Op: "lease"}); again.Run == nil || again.Run.Repo != "demo" {
		t.Fatalf("unfiltered lease = %+v, want demo's job", again.Run)
	}
}

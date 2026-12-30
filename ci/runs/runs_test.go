package runs

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func run(id, repo string, created time.Time) Run {
	return Run{
		ID: id, Repo: repo, Ref: "refs/heads/main", Branch: "main",
		SHA:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Workflow: ".vole/workflows/ci.yaml", WorkflowSHA: "bbbb",
		Job: "test", Created: created,
		Steps: []Step{{Name: "build", Run: "true", Timeout: "1m0s"}},
	}
}

func TestTriggerTitleNamesWhatStartedTheRun(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		run   Run
		title string
	}{
		{"push", Run{Trigger: "push", TriggerAction: "pushed", Branch: "main"}, "pushed to main"},
		{"tag", Run{Trigger: "push", TriggerAction: "pushed", Tag: "v1.0.0"}, "pushed tag v1.0.0"},
		{"combined", Run{Trigger: "push", TriggerAction: "combined", Branch: "main"}, "combined result"},
		{"change opened", Run{Trigger: "change_request", TriggerAction: "opened"}, "opened change"},
		{"change ready", Run{Trigger: "change_request", TriggerAction: "ready"}, "marked change ready"},
		{"change conflicted", Run{Trigger: "change_request", TriggerAction: "conflicted"}, "found merge conflict"},
		{"issue assigned", Run{Trigger: "issue", TriggerAction: "assigned"}, "assigned issue"},
		{"comment", Run{Trigger: "comment", TriggerAction: "created"}, "commented"},
		{"schedule", Run{Trigger: "schedule", TriggerAction: "scheduled"}, "scheduled"},
		{"manual", Run{Trigger: "workflow_dispatch", TriggerAction: "dispatched"}, "started manually"},
		{"unknown", Run{Trigger: "custom_event", TriggerAction: "did_thing"}, "custom event did thing"},
		{"old run", Run{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.run.TriggerTitle(); got != tc.title {
				t.Fatalf("TriggerTitle() = %q, want %q", got, tc.title)
			}
		})
	}
}

// A parked lease is woken by a queue write, not by asking again: the channel closes
// after the row is committed, so the waiter that loses the race still sees the work.
// An existing instance is at schema version 1 and predates the platform,
// architecture, and runner-guest columns. Opening the queue must run the column
// additions even though the table already exists; the version gate is what makes
// that happen, and a version that did not move left the new queries failing at
// runtime on every real upgrade.
func TestOpenMigratesAnOlderQueueSchema(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "runs.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Put the database back in the shape an instance had before this change.
	for _, stmt := range []string{
		`ALTER TABLE runs DROP COLUMN platform`,
		`ALTER TABLE runs DROP COLUMN architecture`,
		`ALTER TABLE runner_sessions DROP COLUMN guests`,
		`ALTER TABLE runner_sessions DROP COLUMN network`,
		`ALTER TABLE runner_sessions DROP COLUMN repo_filter`,
		`ALTER TABLE runner_sessions DROP COLUMN version`,
		`ALTER TABLE runner_sessions DROP COLUMN host`,
		`ALTER TABLE runner_sessions DROP COLUMN host_platform`,
		`UPDATE schema_versions SET version = 1 WHERE component = 'runs'`,
	} {
		if _, err := s.db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The queries the lease and the presence row use must see the columns again.
	if _, err := s.db.Exec(`SELECT platform, architecture FROM runs LIMIT 0`); err != nil {
		t.Fatalf("runs columns were not added: %v", err)
	}
	if _, err := s.db.Exec(`SELECT guests, network, repo_filter, version, host, host_platform FROM runner_sessions LIMIT 0`); err != nil {
		t.Fatalf("runner_sessions guest, network, repo_filter, version, and host columns were not added: %v", err)
	}
	var version int
	if err := s.db.QueryRow(`SELECT version FROM schema_versions WHERE component = 'runs'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != queueSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, queueSchemaVersion)
	}
}

// services was removed with the workflow field. A queue from before the removal
// still has the column, and a fresh one never creates it; either way the upgrade
// leaves no dead column behind.
func TestOpenDropsTheServicesColumn(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "runs.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Put the database back in the shape an instance had when it pinned services.
	for _, stmt := range []string{
		`ALTER TABLE runs ADD COLUMN services TEXT NOT NULL DEFAULT '[]'`,
		`UPDATE schema_versions SET version = 2 WHERE component = 'runs'`,
	} {
		if _, err := s.db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`SELECT services FROM runs LIMIT 0`); err == nil {
		t.Fatal("the services column survived the upgrade")
	}
}

func TestQueuingWorkWakesTheParked(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	wake := s.Work()

	if _, err := s.Enqueue(run("1", "demo", time.Now().UTC()), nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("queueing a run did not wake the lease")
	}

	// Every waiter holds the channel from before its own attempt, so the next wake-up
	// has to be a fresh one rather than a closed channel an old waiter left behind.
	next := s.Work()
	select {
	case <-next:
		t.Fatal("the wake-up channel stayed closed after the queue was read")
	case <-time.After(50 * time.Millisecond):
	}
}

// A duplicate enqueue adds no work, so it must not wake anyone.
func TestADuplicateEnqueueDoesNotWakeTheParked(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	wake := s.Work()
	if created, err := s.Enqueue(run("2", "demo", now), nil); err != nil || created {
		t.Fatalf("a duplicate push was queued again: %v %v", created, err)
	}
	select {
	case <-wake:
		t.Fatal("a duplicate enqueue woke the lease")
	case <-time.After(50 * time.Millisecond):
	}
}

// jobRun is run() with the fields a lease test needs to tell two jobs apart.
func jobRun(id, repo, job string, created time.Time) Run {
	r := run(id, repo, created)
	r.Job = job
	return r
}

// A newer tip retires the runs of the older one: queued jobs are canceled and a
// running job is asked to stop. Another ref's queue and a run at the kept tip are
// untouched.
func TestCancelSupersededCancelsQueuedAndStopsRunningRunsOfTheSameRef(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	// The running job, then the stale one and one on another ref. The lease takes the
	// oldest, so the job that must survive cancellation is queued first.
	running := jobRun("3", "demo", "running", now)
	running.SHA = strings.Repeat("c", 40)
	if _, err := s.Enqueue(running, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}
	old := jobRun("1", "demo", "old", now)
	if _, err := s.Enqueue(old, nil); err != nil {
		t.Fatal(err)
	}
	other := jobRun("2", "demo", "other-ref", now)
	other.Ref = "refs/heads/next"
	if _, err := s.Enqueue(other, nil); err != nil {
		t.Fatal(err)
	}

	n, err := s.CancelSuperseded("demo", "refs/heads/main", strings.Repeat("b", 40), now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("canceled %d run(s), want the stale queued one and the running one", n)
	}
	if got, _ := s.Get("1"); got.Status != StatusCanceled {
		t.Fatalf("the superseded queued run is %q, want %q", got.Status, StatusCanceled)
	}
	if got, _ := s.Get("2"); got.Status != StatusQueued {
		t.Fatalf("a run on another ref was %q", got.Status)
	}
	if got, _ := s.Get("3"); got.Status != StatusRunning || !got.CancelRequested {
		t.Fatalf("the superseded running run is %q (cancel requested %t), want running and asked to stop",
			got.Status, got.CancelRequested)
	}
}

// A run at the tip the push kept is not superseded: it is building the commit the
// ref still names.
func TestCancelSupersededLeavesARunningRunAtTheKeptTip(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	live := jobRun("1", "demo", "live", now)
	live.SHA = strings.Repeat("b", 40)
	if _, err := s.Enqueue(live, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}

	n, err := s.CancelSuperseded("demo", "refs/heads/main", strings.Repeat("b", 40), now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("canceled %d run(s) at the kept tip", n)
	}
	got, err := s.Get("1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusRunning || got.CancelRequested {
		t.Fatalf("the kept run is %q (cancel requested %t), want running and untouched",
			got.Status, got.CancelRequested)
	}
}

// A newer event for the same subject retires the older queued runs of that subject,
// and nothing else: its own batch, another subject, another trigger, and a running
// handler survive.
func TestCancelSupersededEventsOnlyTouchesOlderQueuedRunsOfTheSubject(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	eventRun := func(id, job, trigger, subject, occurrence string) Run {
		r := jobRun(id, "demo", job, now)
		r.Trigger = trigger
		r.Subject = subject
		r.Occurrence = occurrence
		return r
	}
	// The running handler is queued first so the lease takes it; it must not be
	// stopped by an event supersede.
	running := eventRun("0", "slow", "change_request", "01CHANGE", "m0:change_request:opened:01CHANGE")
	if _, err := s.Enqueue(running, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Run{
		eventRun("1", "notify", "change_request", "01CHANGE", "m1:change_request:opened:01CHANGE"),
		eventRun("2", "assign", "change_request", "01CHANGE", "m1:change_request:assigned:01CHANGE"),
		eventRun("3", "notify", "change_request", "01OTHER", "m1:change_request:opened:01OTHER"),
		eventRun("4", "notify", "issue", "01CHANGE", "m1:issue:edited:01CHANGE"),
	} {
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}

	keep := []string{
		"m2:change_request:opened:01CHANGE",
		"m2:change_request:assigned:01CHANGE",
	}
	n, err := s.CancelSupersededEvents("demo", "change_request", "01CHANGE", keep, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("canceled %d run(s), want the other change's two actions and nothing else", n)
	}
	for _, id := range []string{"1", "2"} {
		if got, _ := s.Get(id); got.Status != StatusCanceled {
			t.Fatalf("run %s is %q, want %q", id, got.Status, StatusCanceled)
		}
	}
	if got, _ := s.Get("0"); got.Status != StatusRunning || got.CancelRequested {
		t.Fatalf("the running handler is %q (cancel requested %t), want running and untouched",
			got.Status, got.CancelRequested)
	}
	for _, id := range []string{"3", "4"} {
		if got, _ := s.Get(id); got.Status != StatusQueued {
			t.Fatalf("run %s is %q, want %q", id, got.Status, StatusQueued)
		}
	}

	// An event that queues nothing must not retire the previous event's work.
	if n, err := s.CancelSupersededEvents("demo", "change_request", "01CHANGE", nil, now); err != nil || n != 0 {
		t.Fatalf("cancel with no batch = %d, %v; want a no-op", n, err)
	}
}

// One repository's push burst must not occupy every runner on the instance: the lease
// serves the repository with the least work in flight, then the oldest job in it.
func TestLeaseServesTheLeastBusyRepoFirst(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	t0 := time.Now().UTC()
	// The busy repository's jobs are older, so age alone would hand both out first.
	for i, id := range []string{"1", "2"} {
		if _, err := s.Enqueue(jobRun(id, "busy", "job"+id, t0.Add(time.Duration(i)*time.Second)), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Enqueue(jobRun("3", "quiet", "job3", t0.Add(2*time.Second)), nil); err != nil {
		t.Fatal(err)
	}

	repos := []string{"busy", "quiet"}
	first, err := s.Lease(LeaseRequest{Owner: "runner", Repos: repos, TTL: time.Minute, MaxPerRepo: 0}, t0.Add(3*time.Second))
	if err != nil || first == nil {
		t.Fatalf("first lease: %v %v", first, err)
	}
	if first.ID != "1" {
		t.Fatalf("first lease took %s/%s, want the oldest job of the busiest-tied repository", first.Repo, first.ID)
	}
	second, err := s.Lease(LeaseRequest{Owner: "runner", Repos: repos, TTL: time.Minute, MaxPerRepo: 0}, t0.Add(3*time.Second))
	if err != nil || second == nil {
		t.Fatalf("second lease: %v %v", second, err)
	}
	if second.ID != "3" {
		t.Fatalf("second lease took %s/%s; the quiet repository should be served while the busy one works",
			second.Repo, second.ID)
	}

	// Without a cap, what is left is the busy repository's second job: ordering is the
	// only fairness there is.
	third, err := s.Lease(LeaseRequest{Owner: "runner", Repos: repos, TTL: time.Minute, MaxPerRepo: 0}, t0.Add(3*time.Second))
	if err != nil || third == nil || third.ID != "2" {
		t.Fatalf("third lease = %+v, %v; want the busy repository's second job", third, err)
	}
}

// A per-repository cap bounds one repository's footprint without starving the others.
// Ordering already stops a burst taking the whole fleet; the cap is for when the bound
// itself is what an operator wants.
func TestPerRepoCapBoundsOneRepositoryAndResumesWhenASlotFrees(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	t0 := time.Now().UTC()
	// Two jobs in each repository, so a cap of 1 leaves work waiting on both sides and
	// "no job" cannot be mistaken for "no work".
	for _, r := range []struct{ repo, id string }{
		{"busy", "1"}, {"busy", "2"}, {"quiet", "3"}, {"quiet", "4"},
	} {
		if _, err := s.Enqueue(jobRun(r.id, r.repo, "job"+r.id, t0), nil); err != nil {
			t.Fatal(err)
		}
	}
	repos := []string{"busy", "quiet"}
	at := t0.Add(time.Second)

	first, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: repos, TTL: time.Minute, MaxPerRepo: 1}, at)
	if err != nil || first == nil || first.Repo != "busy" {
		t.Fatalf("first lease = %+v, %v; want the busy repository, which was queued first", first, err)
	}
	// The other repository is still served: a cap skips a saturated repository, it does
	// not stop the lease dead.
	second, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: repos, TTL: time.Minute, MaxPerRepo: 1}, at)
	if err != nil || second == nil || second.Repo != "quiet" {
		t.Fatalf("second lease = %+v, %v; the quiet repository should be served", second, err)
	}
	// Both are at their cap, so a third runner gets nothing — even though two jobs wait.
	if third, err := s.Lease(LeaseRequest{Owner: "runner-c", Repos: repos, TTL: time.Minute, MaxPerRepo: 1}, at); err != nil {
		t.Fatal(err)
	} else if third != nil {
		t.Fatalf("a third lease took %s/%s; both repositories are at the cap of 1", third.Repo, third.ID)
	}

	// A job finishing frees a slot, and the waiting job of that same repository is now
	// leasable. The wake-up is the other half of that promise: a runner parked on the
	// cap must not have to wait out its whole lease to notice.
	wake := s.Work()
	if _, err := s.Finish(first.ID, "runner-a", 0, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("finishing a job released a slot without waking the parked lease")
	}
	fourth, err := s.Lease(LeaseRequest{Owner: "runner-c", Repos: repos, TTL: time.Minute, MaxPerRepo: 1}, at.Add(time.Second))
	if err != nil || fourth == nil {
		t.Fatalf("the freed slot was not leasable: %+v, %v", fourth, err)
	}
	if fourth.Repo != "busy" {
		t.Fatalf("leased %s/%s after busy freed a slot, want the busy repository's waiting job",
			fourth.Repo, fourth.ID)
	}

	// The cap counts running jobs, so a job that merely waits does not count against it.
	if depth, err := s.QueueByRepo(); err != nil {
		t.Fatal(err)
	} else if depth["busy"].Running != 1 || depth["busy"].Queued != 0 {
		t.Fatalf("busy depth = %+v, want the finished one replaced and nothing queued", depth["busy"])
	}
}

func TestEnqueueIsIdempotent(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	created, err := s.Enqueue(run("1", "demo", now), nil)
	if err != nil || !created {
		t.Fatalf("first enqueue: %v %v", created, err)
	}
	// The spool can be read twice after a crash; the same push must not run twice.
	created, err = s.Enqueue(run("2", "demo", now), nil)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("a duplicate push event queued a second run")
	}
	list, _ := s.Recent("demo", 10)
	if len(list) != 1 {
		t.Fatalf("%d runs, want 1", len(list))
	}
}

// TestRecentPageAndStatusCounts: the runs page counts once for its chips and
// pager, then reads only the rows on the page it shows. A status filter must
// apply to both the count and the page, or the pager would promise rows that the
// query never returns.
func TestRecentPageAndStatusCounts(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	base := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	ids := []string{"1", "2", "3"}
	jobs := []string{"build", "lint", "docs"}
	for i, id := range ids {
		r := run(id, "demo", base.Add(time.Duration(i)*time.Second))
		r.Job = jobs[i]
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	lease := func(exit int, at time.Duration) *Run {
		r, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, base.Add(at))
		if err != nil || r == nil {
			t.Fatalf("lease: %v %v", r, err)
		}
		if _, err := s.Finish(r.ID, "runner-a", exit, base.Add(at+time.Minute)); err != nil {
			t.Fatal(err)
		}
		return r
	}
	lease(0, time.Minute)
	failed := lease(1, 2*time.Minute)

	counts, err := s.StatusCounts("demo")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{StatusSuccess: 1, StatusFailed: 1, StatusQueued: 1}
	if len(counts) != len(want) {
		t.Fatalf("status counts = %v, want %v", counts, want)
	}
	for status, n := range want {
		if counts[status] != n {
			t.Fatalf("status counts = %v, want %v", counts, want)
		}
	}

	page, err := s.RecentPage("demo", "", 2, 0)
	if err != nil || len(page) != 2 || page[0].ID != "3" || page[1].ID != "2" {
		t.Fatalf("first page = %v, %v; want 3 then 2", pageIDs(page), err)
	}
	page, err = s.RecentPage("demo", "", 2, 2)
	if err != nil || len(page) != 1 || page[0].ID != "1" {
		t.Fatalf("second page = %v, %v; want only 1", pageIDs(page), err)
	}
	page, err = s.RecentPage("demo", StatusFailed, 10, 0)
	if err != nil || len(page) != 1 || page[0].ID != failed.ID {
		t.Fatalf("failed page = %v, %v; want %s", pageIDs(page), err, failed.ID)
	}
	if page, err := s.RecentPage("demo", "", 0, 0); err != nil || len(page) != 0 {
		t.Fatalf("empty page = %v, %v; want no rows", pageIDs(page), err)
	}
}

// TestSearchNarrowsWithoutAPage: the CLI asks for a few rows, not a page, and
// narrows by the two things somebody has when reading a failure: the branch that
// moved and the commit they are looking at. A short commit is a prefix, not a
// different value.
func TestSearchNarrowsWithoutAPage(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	base := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	for i, spec := range []struct {
		branch, sha string
	}{
		{"main", "aaaa0000"},
		{"main", "bbbb0000"},
		{"release", "cccc0000"},
	} {
		r := run("run-"+string(rune('a'+i)), "demo", base.Add(time.Duration(i)*time.Second))
		r.Branch, r.SHA = spec.branch, spec.sha+strings.Repeat("0", 40-len(spec.sha))
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}

	all, err := s.Search("demo", SearchFilter{Limit: 10})
	if err != nil || len(all) != 3 {
		t.Fatalf("all = %v, %v; want three rows", pageIDs(all), err)
	}
	main, err := s.Search("demo", SearchFilter{Branch: "main", Limit: 10})
	if err != nil || len(main) != 2 {
		t.Fatalf("main = %v, %v; want two rows", pageIDs(main), err)
	}
	one, err := s.Search("demo", SearchFilter{SHA: "bbbb", Limit: 10})
	if err != nil || len(one) != 1 || one[0].SHA != "bbbb0000"+strings.Repeat("0", 32) {
		t.Fatalf("prefix = %v, %v; want the bbbb commit", pageIDs(one), err)
	}
	if rows, err := s.Search("demo", SearchFilter{Limit: 0}); err != nil || len(rows) != 0 {
		t.Fatalf("zero limit = %v, %v; want no rows", pageIDs(rows), err)
	}
	if ValidStatus("fialed") || !ValidStatus(StatusRunning) {
		t.Fatal("ValidStatus disagrees with the stored statuses")
	}
}

func pageIDs(page []*Run) []string {
	ids := make([]string, len(page))
	for i, r := range page {
		ids[i] = r.ID
	}
	return ids
}

func TestLeaseHandsOutEachJobOnce(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	first, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now)
	if err != nil || first == nil {
		t.Fatalf("lease: %v %v", first, err)
	}
	if first.Attempts != 1 || first.Status != StatusRunning {
		t.Fatalf("leased run = %+v", first)
	}
	// Nothing left for a second agent.
	second, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now)
	if err != nil {
		t.Fatal(err)
	}
	if second != nil {
		t.Fatalf("the same job was leased twice: %+v", second)
	}
	// A runner only sees repositories it was given.
	if other, _ := s.Lease(LeaseRequest{Owner: "runner-c", Repos: []string{"other"}, TTL: time.Minute, MaxPerRepo: 0}, now); other != nil {
		t.Fatalf("leased a job outside the runner's repositories: %+v", other)
	}
}

func TestHeartbeatAndFinishNeedTheLease(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}
	if ok, _, err := s.Heartbeat("1", "runner-b", time.Minute, now); err != nil || ok {
		t.Fatalf("a stranger extended the lease: ok=%v err=%v", ok, err)
	}
	if ok, err := s.Finish("1", "runner-b", 0, now); err != nil || ok {
		t.Fatalf("a stranger finished the run: ok=%v err=%v", ok, err)
	}
	if ok, err := s.RecordLogSize("1", "runner-b", 1, 12, now); err != nil || ok {
		t.Fatalf("a stranger recorded a log: ok=%v err=%v", ok, err)
	}
	if ok, _, err := s.Heartbeat("1", "runner-a", time.Minute, now.Add(30*time.Second)); err != nil || !ok {
		t.Fatalf("the owner could not heartbeat: ok=%v err=%v", ok, err)
	}
	if ok, err := s.Finish("1", "runner-a", 3, now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("the owner could not finish: ok=%v err=%v", ok, err)
	}
	got, _ := s.Get("1")
	if got.Status != StatusFailed || got.ExitCode != 3 {
		t.Fatalf("finished run = %+v", got)
	}
	if ok, err := s.RecordLogSize("1", "runner-a", 1, 12, now); err != nil || ok {
		t.Fatalf("a finished run accepted a log: ok=%v err=%v", ok, err)
	}
}

// The machine and container environment are part of a finished attempt, mirrored
// under the same rule as the log and the artifacts: only the runner that still holds
// the lease may record them, and a finished run takes nothing. Empty values are
// accepted, because a record written by a build that does not know the environment is
// still a valid record.
func TestEnvironmentIsRecordedOnlyWhileTheLeaseIsHeld(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get("1"); got.OS != "" || got.Arch != "" || got.Image != "" || got.Runtime != "" {
		t.Fatalf("a fresh run names an environment: %q/%q/%q/%q", got.OS, got.Arch, got.Image, got.Runtime)
	}
	// A runner that lost the race must not leave a claim behind.
	if ok, err := s.RecordEnvironment("1", "runner-b", "openbsd", "riscv64", "alpine:3", "", "", "docker"); err != nil || ok {
		t.Fatalf("a stranger recorded an environment: ok=%v err=%v", ok, err)
	}
	if ok, err := s.RecordEnvironment("1", "runner-a", "linux", "arm64", "golang:1.27", "", "", "paca"); err != nil || !ok {
		t.Fatalf("the lease holder could not record an environment: ok=%v err=%v", ok, err)
	}
	got, err := s.Get("1")
	if err != nil {
		t.Fatal(err)
	}
	if got.OS != "linux" || got.Arch != "arm64" || got.Image != "golang:1.27" || got.Runtime != "paca" {
		t.Fatalf("environment = %q/%q/%q/%q, want linux/arm64/golang:1.27/podman",
			got.OS, got.Arch, got.Image, got.Runtime)
	}
	// It survives the lease ending, and the finish itself does not clear it.
	if _, err := s.Finish("1", "runner-a", 0, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get("1"); got.OS != "linux" || got.Arch != "arm64" || got.Image != "golang:1.27" {
		t.Fatalf("environment after finishing = %q/%q/%q", got.OS, got.Arch, got.Image)
	}
	if ok, err := s.RecordEnvironment("1", "runner-a", "plan9", "386", "alpine:3", "", "", "docker"); err != nil || ok {
		t.Fatalf("a finished run accepted an environment: ok=%v err=%v", ok, err)
	}
}

// TestLogsAreRecordedPerAttempt: a job that kills a runner is requeued, and the
// log of the attempt that died is the one somebody wants to read. So a log is named
// per attempt, the newest one is what a reader gets by default, and the sweep sees
// every one of them.

// A live step event is owned by the lease that is running the attempt. The same
// row is updated from running to finished, and the finish record replaces the
// whole live view so a finished run never shows a stale step.
func TestLiveStepsFollowTheRunnerUntilFinish(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner-a")

	started := now.Add(time.Second)
	ev := StepEvent{
		Attempt: leased.Attempts, Number: 1, Name: "build", Status: StatusRunning,
		Started: started, LogOffset: 10,
	}
	if ok, err := s.RecordStepEvent(leased.ID, "runner-a", ev, started); err != nil || !ok {
		t.Fatalf("recording step start = %t, %v", ok, err)
	}
	live, err := s.LiveSteps(leased.ID, leased.Attempts)
	if err != nil || len(live) != 1 || live[0].Status != StatusRunning || live[0].LogOffset != 10 {
		t.Fatalf("live steps = %+v, %v", live, err)
	}
	// A different runner cannot claim the step while runner-a holds the lease.
	if ok, err := s.RecordStepEvent(leased.ID, "runner-b", ev, started); err != nil || ok {
		t.Fatalf("step from the wrong runner = %t, %v", ok, err)
	}

	ev.Status, ev.Finished, ev.LogSize = StatusSuccess, started.Add(2*time.Second), 42
	if ok, err := s.RecordStepEvent(leased.ID, "runner-a", ev, ev.Finished); err != nil || !ok {
		t.Fatalf("recording step finish = %t, %v", ok, err)
	}
	live, err = s.LiveSteps(leased.ID, leased.Attempts)
	if err != nil || len(live) != 1 || live[0].Status != StatusSuccess ||
		live[0].LogSize != 42 || live[0].Duration() != 2*time.Second {
		t.Fatalf("finished live step = %+v, %v", live, err)
	}

	rec := recordFor(leased, "runner-a", 0, now.Add(3*time.Second))
	rec.LogSize = 52
	rec.Steps = []StepResult{{
		Name: "build", Started: started, Finished: started.Add(2 * time.Second),
		LogOffset: 10, LogSize: 42,
	}}
	if ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, now.Add(3*time.Second)); err != nil || !ok {
		t.Fatalf("recording the finish = %t, %v", ok, err)
	}
	live, err = s.LiveSteps(leased.ID, leased.Attempts)
	if err != nil || len(live) != 0 {
		t.Fatalf("the finish left live steps behind: %+v, %v", live, err)
	}
}

func TestLogsAreRecordedPerAttempt(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RecordLogSize("1", "runner-a", 1, 100, now); err != nil || !ok {
		t.Fatalf("recording attempt 1: %v %v", ok, err)
	}
	// The runner dies; the job goes back and a second attempt runs.
	if _, _, _, err := s.RequeueExpired(now.Add(2 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RecordLogSize("1", "runner-b", 2, 200, now.Add(2*time.Minute)); err != nil || !ok {
		t.Fatalf("recording attempt 2: %v %v", ok, err)
	}
	if _, err := s.Finish("1", "runner-b", 0, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}

	logs, err := s.AttemptLogs("1")
	if err != nil || len(logs) != 2 {
		t.Fatalf("logs = %+v, %v", logs, err)
	}
	if logs[0].Attempt != 1 || logs[0].Size != 100 || logs[1].Attempt != 2 || logs[1].Size != 200 {
		t.Fatalf("logs are not per attempt, oldest first: %+v", logs)
	}
	if ok, err := s.RecordLogSize("1", "runner-b", 2, 100, now.Add(3*time.Minute)); err != nil || ok {
		t.Fatalf("a finished run accepted a re-record: %v %v", ok, err)
	}

	// A list learns whether a log link is live from the same row, not from one
	// query per run. A run with no log must not inherit its neighbour's flag.
	if got, err := s.Get("1"); err != nil || !got.HasLog {
		t.Fatalf("Get HasLog = %v, %v; want true after a log was recorded", got.HasLog, err)
	}
	other := run("2", "demo", now.Add(time.Second))
	other.Job = "lint"
	if _, err := s.Enqueue(other, nil); err != nil {
		t.Fatal(err)
	}
	list, err := s.Recent("demo", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("Recent = %d runs, %v; want 2", len(list), err)
	}
	for _, r := range list {
		if want := r.ID == "1"; r.HasLog != want {
			t.Fatalf("run %s HasLog = %v, want %v", r.ID, r.HasLog, want)
		}
	}
}

// TestExpiredLeaseIsRequeued is the recovery path: the runner died, so the job goes
// back for somebody else rather than sitting in "running" forever.
func TestExpiredLeaseIsRequeued(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}
	// Before expiry nothing happens.
	if back, stopped, failed, err := s.RequeueExpired(now.Add(30 * time.Second)); err != nil || back != 0 || failed != 0 {
		t.Fatalf("requeued %d, stopped %d, failed %d, err %v", back, stopped, failed, err)
	}
	// After expiry the job is queued again.
	if back, _, _, err := s.RequeueExpired(now.Add(2 * time.Minute)); err != nil || back != 1 {
		t.Fatalf("requeued %d, err %v", back, err)
	}
	again, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now.Add(2*time.Minute))
	if err != nil || again == nil {
		t.Fatalf("the requeued job was not leasable: %v %v", again, err)
	}
	if again.Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", again.Attempts)
	}
}

// TestRunThatKeepsDyingIsFailed: a job that kills every runner must not cycle
// forever.
func TestRunThatKeepsDyingIsFailed(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxAttempts; i++ {
		at := now.Add(time.Duration(i) * time.Hour)
		leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, at)
		if err != nil || leased == nil {
			t.Fatalf("lease %d: %v %v", i, leased, err)
		}
		if _, _, _, err := s.RequeueExpired(at.Add(10 * time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Get("1")
	if got.Status != StatusFailed {
		t.Fatalf("status after %d deaths = %s, want failed", MaxAttempts, got.Status)
	}
	if got.Attempts != MaxAttempts {
		t.Fatalf("attempts = %d", got.Attempts)
	}
}

func TestSpoolIsOrderedAndConsumable(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "spool")
	for _, repo := range []string{"a", "b", "c"} {
		if err := WriteSpool(dir, Event{Repo: repo, Ref: "refs/heads/main", New: "aaaa"}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := Next(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("%d entries, want 3", len(entries))
	}
	for i, want := range []string{"a", "b", "c"} {
		if entries[i].Event.Repo != want {
			t.Fatalf("entry %d = %q, want %q", i, entries[i].Event.Repo, want)
		}
	}
	for _, e := range entries {
		if err := Done(e.Path); err != nil {
			t.Fatal(err)
		}
	}
	if left, _ := Next(dir); len(left) != 0 {
		t.Fatalf("%d entries left after Done", len(left))
	}
}

// TestArtifactsNeedTheLease pins the rule that an output belongs to the attempt
// that is still running: a runner that lost the job must not attach files to it.
func TestArtifactsNeedTheLease(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute, MaxPerRepo: 0}, now); err != nil {
		t.Fatal(err)
	}
	arts := []Artifact{{Name: "tool-linux", OID: strings.Repeat("ab", 32), Size: 12}}

	ok, err := s.RecordArtifacts("1", "runner-b", arts)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("a runner that does not hold the lease recorded artifacts")
	}
	ok, err = s.RecordArtifacts("1", "runner-a", arts)
	if err != nil || !ok {
		t.Fatalf("the lease holder could not record artifacts: %v %v", ok, err)
	}

	got, err := s.Artifacts("1")
	if err != nil || len(got) != 1 || got[0].Name != "tool-linux" || got[0].Size != 12 {
		t.Fatalf("artifacts = %+v, %v", got, err)
	}
	// The sweep asks for every object a run names, grouped by the repository that can
	// serve it: an object is only fetchable through the repository that owns it.
	oids, err := s.ArtifactOIDs()
	if err != nil || len(oids["demo"]) != 1 || oids["demo"][0] != arts[0].OID {
		t.Fatalf("artifact oids = %v, %v", oids, err)
	}

	// A retry of the same name replaces the row rather than duplicating it.
	if _, err := s.RecordArtifacts("1", "runner-a",
		[]Artifact{{Name: "tool-linux", OID: strings.Repeat("cd", 32), Size: 99}}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Artifacts("1")
	if len(got) != 1 || got[0].Size != 99 {
		t.Fatalf("after a retry: %+v", got)
	}

	// Once the run is finished the lease is gone, so nothing may be attached.
	if _, err := s.Finish("1", "runner-a", 0, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RecordArtifacts("1", "runner-a", arts); err != nil || ok {
		t.Fatalf("a finished run accepted artifacts: %v %v", ok, err)
	}
}

// TestTagRunsDoNotDecideBranchChecks pins a subtle one: the gate asks "did every job
// pass for this sha", and a tag pushed on a branch tip produces a *second* run with the
// same sha. If ForSHA counted it, a release build could satisfy — or break — the
// required checks of the branch that was pushed.
func TestTagRunsDoNotDecideBranchChecks(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	branchRun := run("1", "demo", now)

	tagRun := run("2", "demo", now)
	tagRun.Ref = "refs/tags/v1.0.0"
	tagRun.Branch = ""
	tagRun.Tag = "v1.0.0"
	tagRun.TagAnnotated = true

	for _, r := range []Run{branchRun, tagRun} {
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ForSHA("demo", branchRun.SHA)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("ForSHA returned %d runs, want the branch run only: %+v", len(got), got)
	}
	if r := got[Key(branchRun.Workflow, branchRun.Job)]; r == nil || r.ID != branchRun.ID {
		t.Fatalf("ForSHA picked %+v, want the branch run", r)
	}

	// The tag fields survive a round trip, which is how the runner learns what it is
	// publishing.
	stored, err := s.Get("2")
	if err != nil || stored == nil {
		t.Fatal(err)
	}
	if stored.Tag != "v1.0.0" || !stored.TagAnnotated || stored.Branch != "" {
		t.Fatalf("stored tag run = %+v", stored)
	}
}

// runs-on is a set difference, not a preference: a job that asks for linux must not run
// on a machine that is not linux. These cases pin the four ways that can go — a job
// with no requirement, an exact match, a runner missing one of several labels, and a
// runner carrying labels the job never asked for (which is not a match problem).
func TestLabelsDecideWhichRunnerMayTakeAJob(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()

	// Two jobs in the same repository: one that asks for nothing, one that asks for two
	// labels. Same repo, so only the labels can tell them apart.
	anyJob := jobRun("1", "demo", "free", now)
	anyJob.Created = now.Add(-time.Minute) // older, so it would be handed out first
	if _, err := s.Enqueue(anyJob, nil); err != nil {
		t.Fatal(err)
	}
	pinned := jobRun("2", "demo", "pinned", now)
	if _, err := s.Enqueue(pinned, []string{"gpu", "fast"}); err != nil {
		t.Fatal(err)
	}

	// A runner with no labels takes the job that asks for nothing, and only that one.
	got, err := s.Lease(LeaseRequest{Owner: "plain", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || got == nil {
		t.Fatalf("an unlabelled runner could not take a job that asks for nothing: %v %v", got, err)
	}
	if got.ID != anyJob.ID {
		t.Fatalf("an unlabelled runner took %q, which asked for labels", got.Job)
	}
	if again, err := s.Lease(LeaseRequest{Owner: "plain", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil {
		t.Fatal(err)
	} else if again != nil {
		t.Fatalf("an unlabelled runner took %q, which asked for gpu and fast", again.Job)
	}

	// One of the two labels is not enough.
	if half, err := s.Lease(LeaseRequest{
		Owner: "half", Repos: []string{"demo"}, Labels: []string{"gpu"}, TTL: time.Minute,
	}, now); err != nil {
		t.Fatal(err)
	} else if half != nil {
		t.Fatalf("a runner with only gpu took a job that also asks for fast: %q", half.Job)
	}

	// The wrong label is not enough either, and carrying others does not help.
	if wrong, err := s.Lease(LeaseRequest{
		Owner: "wrong", Repos: []string{"demo"}, Labels: []string{"metal", "ssd"}, TTL: time.Minute,
	}, now); err != nil {
		t.Fatal(err)
	} else if wrong != nil {
		t.Fatalf("a runner with unrelated labels took a gpu/fast job: %q", wrong.Job)
	}

	// Both labels, plus one the job never asked for: extra labels are not a mismatch.
	right, err := s.Lease(LeaseRequest{
		Owner: "right", Repos: []string{"demo"}, Labels: []string{"gpu", "fast", "ssd"},
		TTL: time.Minute,
	}, now)
	if err != nil || right == nil {
		t.Fatalf("a matching runner found nothing: %v %v", right, err)
	}
	if right.ID != pinned.ID {
		t.Fatalf("a matching runner took %q, want the job that asked for its labels", right.Job)
	}
}

// A job declares its guest platform and architecture, and a runner advertises the
// pairs it can boot. The pair is a set difference too: a macOS job must not be
// leased to a Linux runner merely because that runner is idle and the job is old.
func TestGuestPairDecidesWhichRunnerMayTakeAJob(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()

	// The macOS job is older, so age alone would hand it out first.
	mac := jobRun("1", "demo", "mac", now.Add(-time.Minute))
	mac.Platform, mac.Architecture = "macos", "arm64"
	if _, err := s.Enqueue(mac, nil); err != nil {
		t.Fatal(err)
	}
	linux := jobRun("2", "demo", "linux", now)
	linux.Platform, linux.Architecture = "linux", "amd64"
	if _, err := s.Enqueue(linux, nil); err != nil {
		t.Fatal(err)
	}

	// A Linux/amd64 runner takes the Linux job and never the older macOS one.
	got, err := s.Lease(LeaseRequest{
		Owner: "linux", Repos: []string{"demo"}, Guests: []string{"linux/amd64"}, TTL: time.Minute,
	}, now)
	if err != nil || got == nil {
		t.Fatalf("a linux/amd64 runner found nothing: %v %v", got, err)
	}
	if got.ID != linux.ID {
		t.Fatalf("a linux/amd64 runner took %q, want the linux job", got.Job)
	}
	if again, err := s.Lease(LeaseRequest{
		Owner: "linux", Repos: []string{"demo"}, Guests: []string{"linux/amd64"}, TTL: time.Minute,
	}, now); err != nil {
		t.Fatal(err)
	} else if again != nil {
		t.Fatalf("a linux/amd64 runner took %q, a macOS job", again.Job)
	}

	// A macOS/arm64 runner takes the macOS job. A runner advertising the wrong
	// architecture is not a candidate for either.
	if wrong, err := s.Lease(LeaseRequest{
		Owner: "wrong-arch", Repos: []string{"demo"}, Guests: []string{"linux/arm64"}, TTL: time.Minute,
	}, now); err != nil {
		t.Fatal(err)
	} else if wrong != nil {
		t.Fatalf("a linux/arm64 runner took %q", wrong.Job)
	}
	macRunner, err := s.Lease(LeaseRequest{
		Owner: "mac", Repos: []string{"demo"}, Guests: []string{"macos/arm64"}, TTL: time.Minute,
	}, now)
	if err != nil || macRunner == nil {
		t.Fatalf("a macos/arm64 runner found nothing: %v %v", macRunner, err)
	}
	if macRunner.ID != mac.ID {
		t.Fatalf("a macos/arm64 runner took %q, want the macOS job", macRunner.Job)
	}

	// A runner that advertises no pair only sees runs queued before the fields
	// existed; it is not a wildcard for current work.
	if left, err := s.Lease(LeaseRequest{Owner: "legacy", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil {
		t.Fatal(err)
	} else if left != nil {
		t.Fatalf("a runner with no guest took %q", left.Job)
	}
}

// A job that asks for the bridge only runs on a runner that can give one. The match is
// a capability check rather than a preference: the job waits for a capable machine
// instead of running without the network it asked for, and a job that asks for none or
// says nothing is not held back by a machine that could have given it the network.
func TestNetworkDecidesWhichRunnerMayTakeAJob(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()

	// The bridge job is older, so it would be handed out first if the queue ignored the
	// request; the unspecified job is the control.
	bridge := jobRun("1", "demo", "needs-network", now.Add(-2*time.Minute))
	bridge.Network = "bridge"
	if _, err := s.Enqueue(bridge, nil); err != nil {
		t.Fatal(err)
	}
	silent := jobRun("2", "demo", "says-nothing", now.Add(-time.Minute))
	if _, err := s.Enqueue(silent, nil); err != nil {
		t.Fatal(err)
	}
	none := jobRun("3", "demo", "asks-for-none", now)
	none.Network = "none"
	if _, err := s.Enqueue(none, nil); err != nil {
		t.Fatal(err)
	}

	// A runner with no network takes the jobs that do not need one, and never the
	// bridge job — even though it is the oldest.
	first, err := s.Lease(LeaseRequest{Owner: "plain", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || first == nil {
		t.Fatalf("a runner without a network found nothing: %v %v", first, err)
	}
	if first.ID != silent.ID {
		t.Fatalf("a runner without a network took %q, want the job that asked for nothing", first.Job)
	}
	second, err := s.Lease(LeaseRequest{Owner: "plain", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || second == nil {
		t.Fatalf("a runner without a network found nothing for the none job: %v %v", second, err)
	}
	if second.ID != none.ID {
		t.Fatalf("a runner without a network took %q, want the job that asked for none", second.Job)
	}
	if left, err := s.Lease(LeaseRequest{Owner: "plain", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil {
		t.Fatal(err)
	} else if left != nil {
		t.Fatalf("a runner without a network took %q, which asked for the bridge", left.Job)
	}

	// A runner that can provide the bridge takes it.
	got, err := s.Lease(LeaseRequest{
		Owner: "networked", Repos: []string{"demo"}, Network: "bridge", TTL: time.Minute,
	}, now)
	if err != nil || got == nil {
		t.Fatalf("a runner that can bridge found nothing: %v %v", got, err)
	}
	if got.ID != bridge.ID {
		t.Fatalf("a capable runner took %q, want the bridge job", got.Job)
	}
	if got.Network != "bridge" {
		t.Fatalf("the leased run carries network %q, want bridge pinned with it", got.Network)
	}
}

// A job's budget is pinned with the run like its steps and its labels: a workflow
// edited after the push must not lengthen or shorten what is already queued.
func TestTimeoutIsPinnedAtEnqueue(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := jobRun("1", "demo", "budgeted", now)
	r.Timeout = "2h"
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	// Re-reading gives the pinned budget back, and a job that declares none reads as
	// empty rather than as a zero timeout.
	got, err := s.Get("1")
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if got.Timeout != "2h" {
		t.Fatalf("timeout = %q, want 2h", got.Timeout)
	}
	plain := jobRun("2", "demo", "plain", now)
	if _, err := s.Enqueue(plain, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("2"); err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	} else if got.Timeout != "" {
		t.Fatalf("timeout = %q, want none", got.Timeout)
	}
}

// A newer tip and a rebuild must not lose what a job asked for: labels are pinned at
// enqueue, so a queued job whose workflow is edited afterwards still needs the machine
// it was queued for.
func TestLabelsArePinnedAtEnqueue(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := jobRun("1", "demo", "pinned", now)
	if _, err := s.Enqueue(r, []string{"gpu"}); err != nil {
		t.Fatal(err)
	}
	// The same push ingested twice (a spool read after a crash) must not duplicate or
	// drop the labels.
	if created, err := s.Enqueue(r, []string{"gpu"}); err != nil || created {
		t.Fatalf("a duplicate enqueue: created=%v err=%v", created, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM run_labels WHERE run_id = ?`, r.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("%d label row(s) for one run, want 1", n)
	}
	// And the pin is what the lease consults, not anything re-read later.
	if got, err := s.Lease(LeaseRequest{
		Owner: "other", Repos: []string{"demo"}, Labels: []string{"metal"}, TTL: time.Minute,
	}, now); err != nil {
		t.Fatal(err)
	} else if got != nil {
		t.Fatalf("a metal runner took a job pinned to gpu: %q", got.Job)
	}
}

// Deleting a repository takes its queued runs' labels with it: run_labels has no foreign
// key, so an explicit delete is the only thing standing between the table and orphans
// that no row can ever name.
func TestForgettingARepositoryDropsItsLabels(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := jobRun("1", "demo", "pinned", now)
	if _, err := s.Enqueue(r, []string{"linux", "arm64"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetRepo("demo"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM run_labels WHERE run_id = ?`, r.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d label row(s) survived the repository being forgotten", n)
	}
}

func TestCIApprovalIsPerTipAndFollowsRepositoryRename(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	ref := "refs/heads/contrib/01ACCOUNT/fix"
	sha := strings.Repeat("a", 40)
	next := strings.Repeat("b", 40)

	if ok, err := s.CIAllowed("demo", ref, sha); err != nil || ok {
		t.Fatalf("unapproved tip: %v %v", ok, err)
	}
	if err := s.AllowCI("demo", ref, sha, "maintainer", now); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CIAllowed("demo", ref, sha); err != nil || !ok {
		t.Fatalf("approved tip: %v %v", ok, err)
	}
	// A new commit is a new decision, even on the same branch.
	if ok, err := s.CIAllowed("demo", ref, next); err != nil || ok {
		t.Fatalf("unapproved next tip: %v %v", ok, err)
	}

	if err := s.RenameRepo("demo", "renamed"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CIAllowed("renamed", ref, sha); err != nil || !ok {
		t.Fatalf("approval did not follow rename: %v %v", ok, err)
	}
	if err := s.ForgetRepo("renamed"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CIAllowed("renamed", ref, sha); err != nil || ok {
		t.Fatalf("approval survived deletion: %v %v", ok, err)
	}
}

// Skip records carry the repository name in their primary key. A rename must
// move them and replace stale rows left under the target name, and deleting a
// repository must drop them so a recreated repository does not inherit old skips.
func TestRunSkipsFollowRenameAndAreDroppedOnForget(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	sha := strings.Repeat("c", 40)
	if err := s.RecordSkip("demo", "refs/heads/main", sha, ".vole/workflows/ci.yaml",
		"review", "", "payload with call inputs is too large", now); err != nil {
		t.Fatal(err)
	}
	// A colliding stale row under the target name and a separate stale row it
	// should not leak into the renamed repository.
	if err := s.RecordSkip("renamed", "refs/heads/main", sha, ".vole/workflows/ci.yaml",
		"review", "", "stale collision", now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSkip("renamed", "refs/heads/main", sha, ".vole/workflows/ci.yaml",
		"stale-job", "", "stale row", now); err != nil {
		t.Fatal(err)
	}

	if err := s.RenameRepo("demo", "renamed"); err != nil {
		t.Fatalf("rename with colliding skip rows: %v", err)
	}
	if old, err := s.Skips("demo", sha); err != nil || len(old) != 0 {
		t.Fatalf("old skips = %v, %v; want none after rename", old, err)
	}
	skips, err := s.Skips("renamed", sha)
	if err != nil {
		t.Fatal(err)
	}
	key := Key(".vole/workflows/ci.yaml", "review")
	if skips[key] != "payload with call inputs is too large" {
		t.Fatalf("renamed skip = %q, want the old repository's reason", skips[key])
	}
	if _, ok := skips[Key(".vole/workflows/ci.yaml", "stale-job")]; ok {
		t.Fatalf("stale skip leaked into the renamed repository: %v", skips)
	}

	if err := s.ForgetRepo("renamed"); err != nil {
		t.Fatal(err)
	}
	if left, err := s.Skips("renamed", sha); err != nil || len(left) != 0 {
		t.Fatalf("skips after forget = %v, %v; want none", left, err)
	}
}

func TestCancelQueuedOnlyTouchesWaitingWork(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	queued := run("1", "demo", now)
	queued.Status = StatusQueued
	if _, err := s.Enqueue(queued, []string{"linux", "amd64"}); err != nil {
		t.Fatal(err)
	}
	running := run("2", "demo", now)
	running.Status = StatusRunning
	if _, err := s.Enqueue(running, nil); err != nil {
		t.Fatal(err)
	}

	ok, err := s.CancelQueued("1", "demo", "maintainer", now)
	if err != nil || !ok {
		t.Fatalf("cancel queued = %t, %v", ok, err)
	}
	got, err := s.Get("1")
	if err != nil || got.Status != StatusCanceled || got.Finished.IsZero() {
		t.Fatalf("canceled run = %+v, %v", got, err)
	}
	if got.CancelActor != "maintainer" || got.CancelRequested {
		t.Fatalf("a queued cancel = %+v, want the account and no stop request", got)
	}
	if ok, _ := s.CancelQueued("1", "demo", "maintainer", now); ok {
		t.Fatal("a canceled run was canceled twice")
	}
	if ok, _ := s.CancelQueued("2", "demo", "maintainer", now); ok {
		t.Fatal("a running run was canceled")
	}

	labels, err := s.Labels("1")
	if err != nil || strings.Join(labels, ",") != "amd64,linux" {
		t.Fatalf("labels = %v, %v", labels, err)
	}
}

// A running run is not retired by the click: the runner holds the lease and the
// queue cannot kill a process it does not own. The request is a marker the runner
// sees on its next heartbeat, and the attempt it reports keeps the canceled status.
func TestCancelRunningAsksTheRunnerToStop(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner-a")

	ok, err := s.CancelRunning(leased.ID, "demo", "maintainer", now)
	if err != nil || !ok {
		t.Fatalf("cancel running = %t, %v", ok, err)
	}
	run, err := s.Get(leased.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != StatusRunning || run.LeaseOwner != "runner-a" {
		t.Fatalf("the click took the lease away: %+v", run)
	}
	if !run.CancelRequested || run.CancelActor != "maintainer" {
		t.Fatalf("stop request = %+v, want the marker and the account", run)
	}

	// The runner asks whether it still holds the job; the same reply says somebody
	// asked it to stop.
	held, cancelBy, err := s.Heartbeat(leased.ID, "runner-a", time.Minute, now.Add(time.Second))
	if err != nil || !held || cancelBy != "maintainer" {
		t.Fatalf("heartbeat = held %t, cancel by %q, %v", held, cancelBy, err)
	}

	// The attempt is stored, partial log and step timings included, and the exit code
	// the runner reports does not turn the run into a failure.
	rec := recordFor(leased, "runner-a", 1, now.Add(2*time.Second))
	if ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, now.Add(2*time.Second)); err != nil || !ok {
		t.Fatalf("recording the stopped attempt = %t, %v", ok, err)
	}
	run, err = s.Get(leased.ID)
	if err != nil || run.Status != StatusCanceled || !run.CancelRequested || run.CancelActor != "maintainer" {
		t.Fatalf("stopped run = %+v, %v", run, err)
	}
	if stored, err := s.Attempt(leased.ID, rec.Attempt); err != nil || stored == nil || stored.Exit != 1 {
		t.Fatalf("the stopped attempt was not kept: %+v, %v", stored, err)
	}
	if held, _, err := s.Heartbeat(leased.ID, "runner-a", time.Minute, now.Add(3*time.Second)); err != nil || held {
		t.Fatalf("a finished run still held its lease: %t, %v", held, err)
	}
}

// Finish is the simpler path a caller may use instead of a record, and it makes the
// same promise: the decision to stop outranks the exit code.
func TestFinishKeepsAStoppedRunCanceled(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner-a")

	if ok, err := s.CancelRunning(leased.ID, "demo", "maintainer", now); err != nil || !ok {
		t.Fatalf("cancel running = %t, %v", ok, err)
	}
	if ok, err := s.Finish(leased.ID, "runner-a", 1, now.Add(time.Second)); err != nil || !ok {
		t.Fatalf("finish = %t, %v", ok, err)
	}
	run, err := s.Get(leased.ID)
	if err != nil || run.Status != StatusCanceled || run.ExitCode != 1 {
		t.Fatalf("finished run = %+v, %v", run, err)
	}
}

// A runner that dies after the stop request never reports, so the expiry sweep is
// what answers the request. The run becomes canceled rather than leasable again.
func TestAStopRequestOutlivesItsRunner(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner-a")

	if ok, err := s.CancelRunning(leased.ID, "demo", "maintainer", now); err != nil || !ok {
		t.Fatalf("cancel running = %t, %v", ok, err)
	}
	// Before the lease expires the runner may still report, so the request waits.
	if back, stopped, failed, err := s.RequeueExpired(now.Add(30 * time.Second)); err != nil || back != 0 || stopped != 0 || failed != 0 {
		t.Fatalf("requeued %d, stopped %d, failed %d, %v", back, stopped, failed, err)
	}
	back, stopped, failed, err := s.RequeueExpired(now.Add(2 * time.Minute))
	if err != nil || back != 0 || stopped != 1 || failed != 0 {
		t.Fatalf("requeued %d, stopped %d, failed %d, %v", back, stopped, failed, err)
	}
	run, err := s.Get(leased.ID)
	if err != nil || run.Status != StatusCanceled || run.CancelActor != "maintainer" {
		t.Fatalf("run after the sweep = %+v, %v", run, err)
	}
	if again, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute}, now.Add(2*time.Minute)); err != nil || again != nil {
		t.Fatalf("a canceled run was leased again: %+v, %v", again, err)
	}
}

// A rerun is a new decision: the stop request from the old attempt does not follow it.
func TestRequeueClearsAStopRequest(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner-a")

	if ok, err := s.CancelRunning(leased.ID, "demo", "maintainer", now); err != nil || !ok {
		t.Fatalf("cancel running = %t, %v", ok, err)
	}
	rec := recordFor(leased, "runner-a", 1, now.Add(time.Second))
	if ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, now.Add(time.Second)); err != nil || !ok {
		t.Fatalf("record = %t, %v", ok, err)
	}
	if ok, err := s.Requeue(leased.ID, "demo", now.Add(2*time.Second)); err != nil || !ok {
		t.Fatalf("requeue = %t, %v", ok, err)
	}
	run, err := s.Get(leased.ID)
	if err != nil || run.Status != StatusQueued || run.CancelRequested || run.CancelActor != "" {
		t.Fatalf("requeued run = %+v, %v", run, err)
	}
}

func TestRequeueRestartsAFinishedRunWithoutANewRow(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := run("1", "demo", now.Add(-time.Hour))
	if _, err := s.Enqueue(r, []string{"gpu"}); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, Labels: []string{"gpu"}, TTL: time.Minute}, now.Add(-30*time.Minute))
	if err != nil || leased == nil {
		t.Fatalf("lease = %+v, %v", leased, err)
	}
	finished, err := s.Finish("1", "runner", 1, now.Add(-29*time.Minute))
	if err != nil || !finished {
		t.Fatalf("finish = %t, %v", finished, err)
	}
	ok, err := s.Requeue("1", "demo", now)
	if err != nil || !ok {
		t.Fatalf("requeue = %t, %v", ok, err)
	}
	got, err := s.Get("1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusQueued || got.Attempts != 1 || got.ExitCode != -1 || !got.Finished.IsZero() {
		t.Fatalf("requeued run = %+v", got)
	}
	if got.Created.Before(now.Add(-time.Minute)) {
		t.Fatalf("requeued run kept its old queue time: %s", got.Created)
	}
	if ok, _ := s.Requeue("1", "demo", now); ok {
		t.Fatal("a queued run was requeued")
	}
	labels, err := s.Labels("1")
	if err != nil || strings.Join(labels, ",") != "gpu" {
		t.Fatalf("labels after requeue = %v, %v", labels, err)
	}
}

// A job that stopped before its first step ended as StatusError, not a failure of
// the commit. It is finished, so rerunning it queues the same pinned job again.
func TestRequeueRestartsARunThatCouldNotRun(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	rec := recordFor(leased, "runner", 1, now)
	rec.Steps = nil
	rec.Failure = FailureSetup
	rec.FailureMessage = "building the image failed"
	ok, err := s.RecordAttempt(leased.ID, "runner", rec, now)
	if err != nil || !ok {
		t.Fatalf("RecordAttempt = %t, %v", ok, err)
	}
	if got, err := s.Get(leased.ID); err != nil || got.Status != StatusError {
		t.Fatalf("run after a setup failure = %+v, %v", got, err)
	}

	ok, err = s.Requeue(leased.ID, "demo", now.Add(time.Second))
	if err != nil || !ok {
		t.Fatalf("requeue = %t, %v", ok, err)
	}
	got, err := s.Get(leased.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusQueued || got.Attempts != 1 || got.ExitCode != -1 || !got.Finished.IsZero() {
		t.Fatalf("requeued error run = %+v", got)
	}
}

// TestLateLogChunkSurvivesARequeue: a lease that expired during the last step does
// not immediately end the attempt. The log may keep growing until the runner
// reports, and it belongs to the same attempt until another runner leases the job.
func TestLateLogChunkSurvivesARequeue(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Enqueue(run("1", "demo", now), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RecordLogSize("1", "runner-a", 1, 100, now); err != nil || !ok {
		t.Fatalf("recording attempt 1: %v %v", ok, err)
	}
	if _, _, _, err := s.RequeueExpired(now.Add(2 * time.Minute)); err != nil {
		t.Fatal(err)
	}

	at := now.Add(2 * time.Minute)
	if ok, err := s.Held("1", "runner-a"); err != nil || !ok {
		t.Fatalf("the waiting attempt was taken away from its runner: %v %v", ok, err)
	}
	if ok, err := s.RecordLogSize("1", "runner-a", 1, 200, at); err != nil || !ok {
		t.Fatalf("a late log chunk was refused: %v %v", ok, err)
	}
	// The kept owner is not a claim anybody else can use.
	if ok, err := s.Held("1", "runner-b"); err != nil || ok {
		t.Fatalf("a stranger held the waiting attempt: %v %v", ok, err)
	}
	if ok, err := s.RecordLogSize("1", "runner-b", 1, 300, at); err != nil || ok {
		t.Fatalf("a stranger wrote the waiting log: %v %v", ok, err)
	}

	// A new lease moves the run to attempt 2 and closes attempt 1 for good.
	if _, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute}, at); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Held("1", "runner-a"); err != nil || ok {
		t.Fatalf("the old runner still held the re-leased job: %v %v", ok, err)
	}
	if ok, err := s.RecordLogSize("1", "runner-a", 1, 300, at); err != nil || ok {
		t.Fatalf("the old stream wrote after a new lease: %v %v", ok, err)
	}
	if ok, err := s.RecordLogSize("1", "runner-b", 2, 300, at); err != nil || !ok {
		t.Fatalf("the new attempt could not write its log: %v %v", ok, err)
	}
}

// TestDrainStopsNewLeasesAndLetsARunningJobFinish: a clean shutdown stops handing
// out work but does not take back the job a runner already has. That job may still
// report, which is the difference between a deploy and a kill.
func TestDrainStopsNewLeasesAndLetsARunningJobFinish(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	leased := leasedRun(t, s, "demo", "runner-a")
	if _, err := s.Enqueue(jobRun("2", "demo", "lint", time.Now().UTC()), nil); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Running(); err != nil || n != 1 {
		t.Fatalf("Running = %d, %v; want 1", n, err)
	}

	wake := s.Work()
	s.Drain()
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("Drain did not wake a parked lease")
	}
	if got, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute},
		time.Now().UTC()); err != nil || got != nil {
		t.Fatalf("a draining queue handed out work: %+v, %v", got, err)
	}

	at := time.Now().UTC()
	rec := recordFor(leased, "runner-a", 0, at)
	if ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, at); err != nil || !ok {
		t.Fatalf("a leased job could not finish during a drain: %v %v", ok, err)
	}
	if n, err := s.Running(); err != nil || n != 0 {
		t.Fatalf("Running = %d, %v after the job finished; want 0", n, err)
	}
}

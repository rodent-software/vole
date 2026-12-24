package server

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

func TestRunSchedulesQueuesOncePerSlot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	acls, err := access.Open(filepath.Join(dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(dir, "audit.log")
	repos := repo.New(filepath.Join(dir, "repos"), "", acls)
	m, err := repos.Create("demo", repo.CreateOptions{Owner: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	workflow := `version: 1
on:
  schedule:
    - cron: "* * * * *"
jobs:
  tick:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo tick
`
	if _, err := git.CommitFiles(m.Git(), "refs/heads/main", func(files map[string][]byte) error {
		files[".vole/workflows/tick.yaml"] = []byte(workflow)
		files[".vole/images/verify.yaml"] = []byte(defaultVerifyImage)
		return nil
	}, "add the schedule", "owner"); err != nil {
		t.Fatal(err)
	}
	store, err := runs.Open(filepath.Join(dir, "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	s := &Server{Repos: repos, Runs: store,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	slot := time.Date(2026, 11, 2, 3, 17, 0, 0, time.UTC)
	s.runSchedules(slot)
	list, err := store.Recent("demo", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Trigger != "schedule" || list[0].TriggerAction != "scheduled" {
		t.Fatalf("schedule runs = %+v", list)
	}
	if list[0].Occurrence != "schedule:"+slot.Format(time.RFC3339) {
		t.Fatalf("occurrence = %q", list[0].Occurrence)
	}
	// A second look inside the same minute is the same slot, not a second run.
	s.runSchedules(slot.Add(20 * time.Second))
	list, err = store.Recent("demo", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("a second check duplicated the slot: %+v", list)
	}
}

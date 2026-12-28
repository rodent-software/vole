package server

import (
	"testing"
	"time"
)

// A retry block is part of the job definition, so it is pinned on the queued run
// with the other lease-time policy. The runner never needs to understand it: the
// server schedules the next attempt.
func TestQueuePinsRetryPolicy(t *testing.T) {
	t.Parallel()
	s, m, store := newConcurrencyServer(t, map[string]string{
		".vole/workflows/notify.yaml": `version: 1
on:
  workflow-dispatch:
jobs:
  notify:
    guest: linux-amd64
    image-file: verify
    retry:
      max-attempts: 4
      backoff: 45s
    steps:
      - run: echo notify
`,
	})
	if n, err := s.dispatchWorkflow(m.Name, ".vole/workflows/notify.yaml", "main", nil, "owner"); err != nil || n != 1 {
		t.Fatalf("dispatch = %d, %v", n, err)
	}
	list, err := store.Recent(m.Name, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("runs = %+v, %v", list, err)
	}
	got := list[0]
	if got.RetryMaxAttempts != 4 || got.RetryBackoff != 45*time.Second {
		t.Fatalf("pinned retry = %d attempts, %s backoff; want 4 and 45s",
			got.RetryMaxAttempts, got.RetryBackoff)
	}
}

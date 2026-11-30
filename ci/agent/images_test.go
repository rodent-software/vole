package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakePruneRuntime puts a docker on PATH that records how it was asked to prune
// and answers with a reclaimed total. FAKE_PRUNE_FAIL makes it refuse, which is
// the case the runner has to survive with one line rather than a failure.
func fakePruneRuntime(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "prune.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_PRUNE_LOG"
[ "${FAKE_PRUNE_FAIL:-0}" = 0 ] || {
  echo 'Error: the image store is not available' >&2
  exit 1
}
echo 'Total reclaimed space: 1.5GB'
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PRUNE_LOG", log)
	return log
}

func pruneCalls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// The policy is the runtime's own age filter, and the scope depends on whether the
// runner could fetch an image again: a never-pull runner keeps every tag.
func TestImageTrimmerUsesTheRuntimesPruneForThePolicy(t *testing.T) {
	log := fakePruneRuntime(t)

	box, err := containerOptions(Options{ContainerRuntime: "docker", ContainerPull: "missing"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trimmer := newImageTrimmer(box, 24*time.Hour)
	if !trimmer.enabled() {
		t.Fatal("a configured age did not enable the trimmer")
	}
	trimmer.trim(context.Background(), box)
	calls := pruneCalls(t, log)
	if len(calls) != 1 || !strings.Contains(calls[0], "until=24h0m0s") || !strings.Contains(calls[0], "--all") {
		t.Fatalf("prune calls = %q, want one aged, all-images prune", calls)
	}

	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	box, err = containerOptions(Options{ContainerRuntime: "docker", ContainerPull: "never"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trimmer = newImageTrimmer(box, 24*time.Hour)
	trimmer.trim(context.Background(), box)
	calls = pruneCalls(t, log)
	if len(calls) != 1 || strings.Contains(calls[0], "--all") {
		t.Fatalf("never-pull prune calls = %q, want dangling layers only", calls)
	}
}

// A pass that races a job resolving or starting an image gives way. The lease is
// the thing that must not lose; the next beat tries again.
func TestImageTrimmerGivesWayToAJob(t *testing.T) {
	log := fakePruneRuntime(t)
	box, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trimmer := newImageTrimmer(box, time.Hour)

	release := box.images.hold()
	trimmer.trim(context.Background(), box)
	if calls := pruneCalls(t, log); len(calls) != 0 {
		t.Fatalf("prune ran while a job held the image guard: %q", calls)
	}
	release()

	trimmer.trim(context.Background(), box)
	if calls := pruneCalls(t, log); len(calls) != 1 {
		t.Fatalf("prune did not run after the job released the guard: %q", calls)
	}
}

// A runtime that cannot prune is a line, not a retry every five minutes and not a
// runner that refuses to serve.
func TestImageTrimmerStopsAfterTheRuntimeRefuses(t *testing.T) {
	log := fakePruneRuntime(t)
	box, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_PRUNE_FAIL", "1")
	trimmer := newImageTrimmer(box, time.Hour)
	trimmer.trim(context.Background(), box)
	trimmer.trim(context.Background(), box)
	if calls := pruneCalls(t, log); len(calls) != 1 {
		t.Fatalf("a refusing runtime was asked %d times, want once: %q", len(calls), calls)
	}
	if !trimmer.stopped {
		t.Fatal("the trimmer kept trying after the runtime refused")
	}
}

// Zero is a policy ("keep every image"), not a very short age.
func TestImageTrimmerIsOffAtAgeZero(t *testing.T) {
	log := fakePruneRuntime(t)
	box, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trimmer := newImageTrimmer(box, 0)
	if trimmer.enabled() {
		t.Fatal("age 0 enabled the image trimmer")
	}
	trimmer.trim(context.Background(), box)
	if calls := pruneCalls(t, log); len(calls) != 0 {
		t.Fatalf("age 0 pruned images: %q", calls)
	}
}

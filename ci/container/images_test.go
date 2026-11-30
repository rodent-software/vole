package container

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A prune is the runtime's own command, with the age and the scope in terms every
// supported runtime understands. This is the whole policy in one assertion.
func TestPruneImagesAsksTheRuntimeForAgeAndScope(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	fakeRuntime(t, "podman", `#!/bin/sh
printf '%s\n' "$@" >> "$FAKE_LOG"
echo "Total reclaimed space: 1.5GB"
`)
	t.Setenv("FAKE_LOG", log)
	cfg, err := Validate(Config{Runtime: "podman"})
	if err != nil {
		t.Fatal(err)
	}

	got, err := PruneImages(context.Background(), cfg, 24*time.Hour, true)
	if err != nil {
		t.Fatalf("PruneImages: %v", err)
	}
	if want := int64(1610612736); got != want { // 1.5 GiB as the runtime prints it
		t.Fatalf("reclaimed = %d, want %d", got, want)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"image", "prune", "--force", "--filter", "until=24h0m0s", "--all"}
	if args := strings.Split(strings.TrimSpace(string(data)), "\n"); strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("prune arguments = %q, want %q", args, want)
	}

	// Dangling layers only is the offline-safe half of the policy: no --all.
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	if _, err := PruneImages(context.Background(), cfg, time.Hour, false); err != nil {
		t.Fatalf("PruneImages dangling: %v", err)
	}
	data, err = os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "--all") {
		t.Fatalf("dangling-only prune asked to remove tagged images:\n%s", data)
	}
}

// An age of zero is the operator saying "keep every image". It must not run a
// command, because a prune is not free and 0 is a policy, not a very short age.
func TestPruneImagesDoesNothingAtAgeZero(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	fakeRuntime(t, "docker", `#!/bin/sh
printf 'ran\n' >> "$FAKE_LOG"
`)
	t.Setenv("FAKE_LOG", log)
	cfg, err := Validate(Config{Runtime: "docker"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := PruneImages(context.Background(), cfg, 0, true)
	if err != nil || got != 0 {
		t.Fatalf("PruneImages(0) = %d, %v; want 0, nil", got, err)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("prune ran with age 0: %v", err)
	}
}

// A runtime that will not prune is an error for the caller to say once; it must
// carry the runtime's own last word so the line explains the state.
func TestPruneImagesReportsTheRuntimesReason(t *testing.T) {
	fakeRuntime(t, "nerdctl", `#!/bin/sh
echo 'WARN[0000] something unrelated' >&2
echo 'FATA[0000] image prune is not supported by this runtime' >&2
exit 1
`)
	cfg, err := Validate(Config{Runtime: "nerdctl"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = PruneImages(context.Background(), cfg, time.Hour, true)
	want := "nerdctl image prune: FATA[0000] image prune is not supported by this runtime"
	if err == nil || err.Error() != want {
		t.Fatalf("PruneImages = %v, want %q", err, want)
	}
}

// The total is the runtime's accounting. Sizes in the wild use both bases and
// neither is ours to correct; the point is a log line that says roughly how much
// disk came back.
func TestReclaimedBytes(t *testing.T) {
	t.Parallel()
	cases := map[string]int64{
		"Deleted Images:\nTotal reclaimed space: 1.2GB\n": int64(1288490188),
		"Total reclaimed space: 512MiB":                   int64(512 << 20),
		"noise\nTotal Reclaimed Space: 0B\n":              0,
		"Total reclaimed space: 1,024MB\n":                1024 << 20,
		"Total reclaimed space: 3.5 GB\n":                 int64(3758096384),
		"Total reclaimed space: unreadable\n":             0,
		"nothing was reclaimed and the line is absent\n":  0,
	}
	for out, want := range cases {
		if got := reclaimedBytes(out); got != want {
			t.Errorf("reclaimedBytes(%q) = %d, want %d", out, got, want)
		}
	}
}

func TestRuntimeBytes(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]int64{
		"0B":    0,
		"1B":    1,
		"1K":    1 << 10,
		"2KiB":  2 << 10,
		"3MB":   3 << 20,
		"4MiB":  4 << 20,
		"5GB":   5 << 30,
		"6GiB":  6 << 30,
		"7TB":   7 << 40,
		"8TiB":  8 << 40,
		"1.5GB": int64(1610612736),
	} {
		got, ok := runtimeBytes(text)
		if !ok || got != want {
			t.Errorf("runtimeBytes(%q) = %d, %v; want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "GB", "1XB", "-1MB"} {
		if got, ok := runtimeBytes(text); ok {
			t.Errorf("runtimeBytes(%q) = %d, true; want false", text, got)
		}
	}
}

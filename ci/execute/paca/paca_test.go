package paca

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/execute"
)

func fakePaca(t *testing.T) (*Executor, string) {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(filepath.Join(home, "vms", "tahoe", ""), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "vms", "tahoe", "agent.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls")
	script := filepath.Join(dir, "paca")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "$PACA_TEST_LOG"
case "$1" in
  version) echo "paca 0.1.0 (OCI protocol v1)";;
  image)
    if [ "$2" = "pull" ]; then
      shift 2
      name=""
      while [ "$#" -gt 0 ]; do
        if [ "$1" = "--name" ]; then name="$2"; shift 2; else shift; fi
      done
      mkdir -p "$PACA_HOME/vms/$name"
      : > "$PACA_HOME/vms/$name/agent.json"
      echo "pulled"
    elif [ "$2" = "prepare" ]; then
      echo "prepared"
    elif [ "$2" = "prune" ]; then
      echo "reclaimed 12345 bytes"
    elif [ "$2" = "commit" ]; then
      mkdir -p "$PACA_HOME/vms/$4"
      : > "$PACA_HOME/vms/$4/agent.json"
      echo "committed"
    else
      printf 'tahoe\tghcr.io/example/tahoe:latest@sha256:abc\t1\tnow\n'
    fi;;
  ps) echo '[{"id":"vole-old"},{"id":"other"}]';;
esac
exit 0
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_HOME", home)
	t.Setenv("PACA_TEST_LOG", log)
	exec, err := New(script)
	if err != nil {
		t.Fatal(err)
	}
	return exec, log
}

func TestProbeAndPrepare(t *testing.T) {
	exec, _ := fakePaca(t)
	ctx := context.Background()
	if err := exec.Probe(ctx); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	name, release, err := exec.Prepare(ctx, execute.Image{Ref: "tahoe"}, &out, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if name != "tahoe" {
		t.Fatalf("name = %q", name)
	}
	caps := exec.Capabilities()
	if caps.Backend != "paca" || !caps.Network || !caps.Limits || caps.Services {
		t.Fatalf("caps = %+v", caps)
	}
}

func TestMemoryMiB(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
	}{
		{"2G", 2048}, {"2048MiB", 2048}, {"1.5g", 1536}, {"512m", 512}, {"1GB", 954},
	} {
		got, err := memoryMiB(c.in)
		if err != nil || got != c.want {
			t.Fatalf("memoryMiB(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	if _, err := memoryMiB("nope"); err == nil {
		t.Fatal("garbage memory limit was accepted")
	}
}

func TestPreparePullsARegistryImage(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	ref := "ghcr.io/example/remote-tahoe:latest"
	name, release, err := exec.Prepare(ctx, execute.Image{Ref: ref}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	want := imageNameForRef(ref)
	if name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"image pull " + ref + " --name " + name,
		"image prepare " + name,
	} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
}

func TestPrepareBuildsAnImageFileRecipe(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	definition := "version: 1\nfrom: tahoe\nrun:\n  - echo built\n"
	name, release, err := exec.Prepare(ctx, execute.Image{
		File: "build", Definition: definition, Digest: "recipe-digest",
	}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	want := imageNameForDigest("recipe-digest", definition)
	if name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"create tahoe --name " + want + "-build",
		"exec " + want + "-build --user root --cwd / -- /bin/sh -c echo built",
		"image commit " + want + "-build " + want + " --force",
	} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
}

func TestPruneImagesByAge(t *testing.T) {
	exec, log := fakePaca(t)
	got, err := exec.Prune(context.Background(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got != 12345 {
		t.Fatalf("reclaimed = %d, want 12345", got)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "image prune --images --age 3600") {
		t.Fatalf("calls:\n%s\nmissing prune", calls)
	}
	if got, err := exec.Prune(context.Background(), 0); err != nil || got != 0 {
		t.Fatalf("age zero prune = %d, %v", got, err)
	}
}

func TestStartUsesSharesWhenPoolIsDisabled(t *testing.T) {
	t.Setenv("PACA_POOL", "0")
	exec, log := fakePaca(t)
	_, err := exec.Start(context.Background(), execute.Spec{
		Name:  "vole-job-1",
		Image: "tahoe",
		Work:  execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Shares: []execute.Share{
			{Host: "/tmp/cache", Path: "/cache"},
			{Host: "/tmp/run", Path: "/run/vole"},
		},
		Network: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	text := string(calls)
	for _, want := range []string{
		"--share /tmp/cache:cache:/cache",
		"--share /tmp/run:run:/run/vole",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("calls:\n%s\nmissing %q", text, want)
		}
	}
	if strings.Contains(text, "cp /tmp/cache vole-job-1:/cache") {
		t.Fatalf("pool-disabled run copied a shared cache:\n%s", text)
	}
}

func TestStartExecAndCleanup(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	sandbox, err := exec.Start(ctx, execute.Spec{
		Name:  "vole-job-1",
		Image: "tahoe",
		Work:  execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Shares: []execute.Share{
			{Host: "/tmp/cache", Path: "/cache"},
			{Host: "/tmp/run", Path: "/run/vole"},
		},
		Env:         map[string]string{"FOO": "bar"},
		SecretsFile: "/run/vole/secrets.env",
		Network:     "none",
		Memory:      "2G",
		CPUs:        "2",
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := sandbox.Exec(ctx, "echo hi")
	args := strings.Join(cmd.Args, " ")
	for _, want := range []string{
		"exec vole-job-1", "--cwd /workspace", "--user admin",
		"--env FOO=bar", ". /run/vole/secrets.env", "-- /bin/sh -c . /run/vole/secrets.env",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("exec args %q missing %q", args, want)
		}
	}
	if err := sandbox.CopyOut(ctx); err != nil {
		t.Fatal(err)
	}
	if err := exec.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"create tahoe --name vole-job-1",
		"--network none",
		"--pool --pool-target 2",
		"--memory 2048",
		"--cpu 2",
		"cp /tmp/work vole-job-1:/workspace",
		"cp /tmp/cache vole-job-1:/cache",
		"cp /tmp/run vole-job-1:/run/vole",
		"cp vole-job-1:/workspace /tmp/work",
		"cp vole-job-1:/cache /tmp/cache",
		"cp vole-job-1:/run/vole /tmp/run",
		"rm --force vole-old",
	} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	sandbox.Stop()
}

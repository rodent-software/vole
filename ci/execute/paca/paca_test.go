package paca

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
  image) printf 'tahoe\tghcr.io/example/tahoe:latest@sha256:abc\t1\tnow\n';;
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
	if exec.Capabilities().Backend != "paca" {
		t.Fatalf("caps = %+v", exec.Capabilities())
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
	if err := exec.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"create tahoe --name vole-job-1",
		"--share /tmp/work:workspace:/workspace",
		"--share /tmp/cache:cache:/cache",
		"--share /tmp/run:run:/run/vole",
		"rm vole-old",
	} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	sandbox.Stop()
}

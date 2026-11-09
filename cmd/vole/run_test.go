package main

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/client"
)

// TestFormatRunSummary exposes the fields a script needs to find the run that
// failed, including the full id that `run show` and `run logs` take.
func TestFormatRunSummary(t *testing.T) {
	at := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	r := client.RunSummary{
		ID: "01M7143PYHX6NSF1J92JT15EQX", Status: "failed",
		Workflow: ".vole/workflows/ci.yaml", Job: "build", Branch: "main",
		SHA: strings.Repeat("ab", 20), Trigger: "push", TriggerTitle: "pushed to main",
		ExitCode: 1, Attempts: 2, HasLog: true, Created: at,
	}
	out := formatRunSummary("%(shortid) %(status) %(workflow)/%(job) %(branch) %(exit) %(attempts) %(log) %(created)", r)
	want := "01M7143P failed .vole/workflows/ci.yaml/build main 1 2 yes 2026-11-09T12:00:00Z"
	if out != want {
		t.Fatalf("format = %q, want %q", out, want)
	}
}

func TestRunRemoteDefaultsToOrigin(t *testing.T) {
	f, err := parseFlags(nil, flagSpec{long: "remote"})
	if err != nil {
		t.Fatal(err)
	}
	if got := runRemote(f); got != "origin" {
		t.Fatalf("default remote = %q, want origin", got)
	}
	f, err = parseFlags([]string{"--remote", "ssh://git@example.com:2222/demo.git"}, flagSpec{long: "remote"})
	if err != nil {
		t.Fatal(err)
	}
	if got := runRemote(f); got != "ssh://git@example.com:2222/demo.git" {
		t.Fatalf("explicit remote = %q", got)
	}
}

func TestRunIndicesMustBeNumbers(t *testing.T) {
	if n, err := positiveOrZero("", "--attempt"); err != nil || n != 0 {
		t.Fatalf("omitted = %d, %v; want the default", n, err)
	}
	for _, raw := range []string{"-1", "two"} {
		if _, err := positiveOrZero(raw, "--attempt"); err == nil || !isUsageErr(err) {
			t.Fatalf("%q was accepted", raw)
		}
	}
}

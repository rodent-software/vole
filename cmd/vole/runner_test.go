package main

import (
	"strings"
	"testing"
)

// --jobs is a slot count, and a slot is a job at a time: one or more. Zero would be
// a runner that connects, leases nothing and looks healthy, which is never what
// somebody meant to type, so it is refused where the flag is read.
func TestRunnerRejectsAJobCountBelowOne(t *testing.T) {
	for _, raw := range []string{"0", "-1", "two"} {
		stderr, err := captureStderrErr(t, func() error {
			return cmdRunner([]string{"--remote", "ssh://git@example.com:2222", "--jobs", raw})
		})
		if err == nil {
			t.Fatalf("--jobs %s was accepted", raw)
		}
		if !strings.Contains(err.Error(), "--jobs") {
			t.Fatalf("--jobs %s: %v does not name the flag", raw, err)
		}
		if strings.Contains(stderr, "connected as") {
			t.Fatalf("--jobs %s tried to connect before refusing:\n%s", raw, stderr)
		}
	}
}

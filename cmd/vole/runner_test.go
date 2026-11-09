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

// The disk reserve is a size or nothing: a typo must be refused where the flag is
// read, not once a job has been leased and is filling the disk.
func TestRunnerRejectsADiskReserveThatIsNotASize(t *testing.T) {
	for _, raw := range []string{"two", "2 gigabytes", "-1"} {
		_, err := captureStderrErr(t, func() error {
			return cmdRunner([]string{"--remote", "ssh://git@example.com:2222", "--disk-reserve", raw})
		})
		if err == nil {
			t.Fatalf("--disk-reserve %s was accepted", raw)
		}
		if !strings.Contains(err.Error(), "--disk-reserve") {
			t.Fatalf("--disk-reserve %s: %v does not name the flag", raw, err)
		}
	}
}

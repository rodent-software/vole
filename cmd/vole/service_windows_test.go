//go:build windows

package main

import (
	"testing"

	"golang.org/x/sys/windows"
)

// TestStateNames covers the mapping the status and wait paths print; a wrong
// name here is how "the service is 4" reaches an operator.
func TestStateNames(t *testing.T) {
	for state, want := range map[uint32]string{
		windows.SERVICE_STOPPED:       "stopped",
		windows.SERVICE_START_PENDING: "starting",
		windows.SERVICE_STOP_PENDING:  "stopping",
		windows.SERVICE_RUNNING:       "running",
		windows.SERVICE_PAUSED:        "paused",
	} {
		if got := stateName(state); got != want {
			t.Errorf("stateName(%d) = %q, want %q", state, got, want)
		}
	}
}

// TestLookupSIDResolvesAnAccount exercises the buffer sizing in lookupSID against
// an account that always exists, so the SCM path is not the first caller.
func TestLookupSIDResolvesAnAccount(t *testing.T) {
	sid, err := lookupSID(`NT AUTHORITY\SYSTEM`)
	if err != nil {
		t.Fatal(err)
	}
	if !sid.IsWellKnown(windows.WinLocalSystemSid) {
		t.Fatalf("lookupSID(SYSTEM) = %s, want the local system SID", sid)
	}
}

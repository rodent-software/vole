package server

import (
	"testing"
	"time"
)

// leaseSweep is the lag between a runner dying and its job going back on the
// queue, so it follows the lease instead of being a constant: a two-second lease
// with a five-second sweep would look dead for longer than the lease it replaced.
func TestLeaseSweepFollowsTheLease(t *testing.T) {
	for _, tc := range []struct {
		lease, want time.Duration
	}{
		{60 * time.Second, 5 * time.Second},
		{30 * time.Second, 5 * time.Second},
		{20 * time.Second, 5 * time.Second},
		{8 * time.Second, 2 * time.Second},
		{2 * time.Second, 500 * time.Millisecond},
		{400 * time.Millisecond, 100 * time.Millisecond},
		{10 * time.Millisecond, 100 * time.Millisecond},
	} {
		if got := leaseSweep(tc.lease); got != tc.want {
			t.Errorf("leaseSweep(%s) = %s, want %s", tc.lease, got, tc.want)
		}
	}
}

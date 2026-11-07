package agent

// The slot is one worker: one session, one job at a time. --jobs N is N of them in
// one process, which is where the failure policy matters: a lost connection belongs
// to the slot, and a job the runner refuses belongs to the runner.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

func TestNextDelayDoublesAndCaps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ from, want time.Duration }{
		{time.Second, 2 * time.Second},
		{20 * time.Second, reconnectMax},
		{reconnectMax, reconnectMax},
	} {
		if got := nextDelay(tc.from); got != tc.want {
			t.Errorf("nextDelay(%s) = %s, want %s", tc.from, got, tc.want)
		}
	}
}

func TestSleepStopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleep(ctx, time.Minute) {
		t.Fatal("a cancelled context slept the whole delay")
	}
	if !sleep(context.Background(), time.Millisecond) {
		t.Fatal("a live context did not finish a short wait")
	}
}

// A refused job is the one error a slot must not retry: the runner and the instance
// disagree about what a job may contain, and reconnecting asks the same question.
func TestARefusedJobSurvivesWrapping(t *testing.T) {
	t.Parallel()
	refused := refusedJob{errors.New("run id is not a run id")}
	wrapped := fmt.Errorf("slot stopped: %w", error(refused))
	var got refusedJob
	if !errors.As(wrapped, &got) {
		t.Fatal("a wrapped refusal is no longer a refusal")
	}
	if got.Error() != "run id is not a run id" {
		t.Fatalf("the refusal lost its reason: %q", got.Error())
	}
}

// pipeSession is a session with no ssh under it: requests go into a pipe, and the
// answering goroutine writes one reply per request from the list. It is enough to
// exercise what a slot does before it touches a checkout or a container.
func pipeSession(t *testing.T, replies ...runnerReply) *runnerSession {
	t.Helper()
	reqR, reqW := io.Pipe()
	repR, repW := io.Pipe()
	go func() {
		defer repW.Close()
		dec := json.NewDecoder(reqR)
		enc := json.NewEncoder(repW)
		for _, reply := range replies {
			var req runnerRequest
			if err := dec.Decode(&req); err != nil {
				return
			}
			if err := enc.Encode(reply); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = reqW.Close() })
	return &runnerSession{
		in:  bufio.NewWriter(reqW),
		out: bufio.NewReader(repR),
		enc: json.NewEncoder(reqW),
		dec: json.NewDecoder(repR),
	}
}

// A leased job that does not have the shape this runner documents stops the slot
// with a refusal, not with a retry loop that would lease it again.
func TestASlotRefusesAJobItWillNotRun(t *testing.T) {
	t.Parallel()
	job := &runnerJob{ID: "not-a-ulid", Repo: "demo", SHA: "ab", Image: "alpine:3.22"}
	sess := pipeSession(t, runnerReply{Op: "lease", OK: true, Run: job})
	sl := &slot{sess: sess}

	err := sl.serve(context.Background())
	var refused refusedJob
	if !errors.As(err, &refused) {
		t.Fatalf("serve = %v, want a refused job", err)
	}
}

// A lease that answers "nothing to do" is not a failure: a one-shot slot leaves,
// and a resident one asks again. Either way it is not a refusal.
func TestAnEmptyLeaseIsNotARefusal(t *testing.T) {
	t.Parallel()
	sess := pipeSession(t, runnerReply{Op: "lease", OK: true})
	sl := &slot{sess: sess, opts: Options{Once: true}}

	if err := sl.serve(context.Background()); err != nil {
		t.Fatalf("serve = %v, want no error from an empty one-shot lease", err)
	}
}

// silentSession is a session whose reader never gets a reply: what a resident runner
// looks like while it is parked on a lease.
func silentSession(t *testing.T) *runnerSession {
	t.Helper()
	reqR, reqW := io.Pipe()
	repR, repW := io.Pipe()
	go func() { _, _ = io.Copy(io.Discard, reqR) }()
	t.Cleanup(func() {
		_ = reqW.Close()
		_ = repW.Close()
	})
	return &runnerSession{
		in:  bufio.NewWriter(reqW),
		out: bufio.NewReader(repR),
		enc: json.NewEncoder(reqW),
		dec: json.NewDecoder(repR),
	}
}

// A parked lease is the only wait a stopping runner cannot interrupt from inside, so
// it has to end when the runner is asked to stop — otherwise a shutdown sits out the
// whole wait window while nothing is running.
func TestAParkedLeaseEndsWhenTheRunnerStops(t *testing.T) {
	t.Parallel()
	sess := silentSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := sess.lease(ctx, runnerRequest{Op: "lease", Wait: 25})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, errStopped) {
			t.Fatalf("a canceled lease returned %v, want errStopped", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a canceled lease stayed parked")
	}
}

// A slot that was told to stop before it leased anything does not lease at all: the
// shutdown is not a last chance to pick up work.
func TestAStoppedSlotTakesNoWork(t *testing.T) {
	t.Parallel()
	sess := silentSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (&slot{sess: sess}).serve(ctx); err != nil {
		t.Fatalf("serve = %v, want no error from a stopped slot", err)
	}
}

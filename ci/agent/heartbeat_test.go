package agent

import (
	"bufio"
	"encoding/json"
	"io"
	"testing"
	"time"
)

// captureSession is a session with no ssh under it that records the requests it is
// given, so a test can say what the runner asked for and not only what it did with
// the answer. One reply is written per request.
func captureSession(t *testing.T, reqs chan<- runnerRequest, replies ...runnerReply) *runnerSession {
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
			select {
			case reqs <- req:
			default:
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

// The renewal between steps has to be the request the server expects, carrying the
// run it belongs to: the whole point of the step boundary is that no command is
// running to send it.
func TestHeartbeatBetweenStepsNamesTheRun(t *testing.T) {
	t.Parallel()
	for _, held := range []bool{true, false} {
		reqs := make(chan runnerRequest, 1)
		s := captureSession(t, reqs, runnerReply{Op: "heartbeat", OK: held})
		if got := s.heartbeat("run-1"); got != held {
			t.Fatalf("heartbeat = %v, want %v", got, held)
		}
		select {
		case req := <-reqs:
			if req.Op != "heartbeat" || req.Run != "run-1" {
				t.Fatalf("heartbeat sent %+v; want op=heartbeat run=run-1", req)
			}
		default:
			t.Fatal("heartbeat sent no request")
		}
	}
}

func TestHeartbeatIntervalCapsLongLeases(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lease time.Duration
		want  time.Duration
	}{
		{0, time.Second},
		{3 * time.Second, time.Second},
		{30 * time.Second, 10 * time.Second},
		{60 * time.Second, 10 * time.Second},
		{300 * time.Second, 10 * time.Second},
		{time.Hour, 10 * time.Second},
	} {
		if got := heartbeatInterval(tc.lease); got != tc.want {
			t.Fatalf("heartbeatInterval(%s) = %s, want %s", tc.lease, got, tc.want)
		}
	}
}

// A heartbeat that cannot be sent is not a lease: the attempt must stop rather than
// run a step the queue may already have given to another runner.
func TestHeartbeatWithoutAConnectionIsNotHeld(t *testing.T) {
	t.Parallel()
	reqR, reqW := io.Pipe()
	repR, repW := io.Pipe()
	_ = reqR.Close()
	_ = repW.Close()
	t.Cleanup(func() { _ = reqW.Close(); _ = repR.Close() })
	s := &runnerSession{
		in:  bufio.NewWriter(reqW),
		out: bufio.NewReader(repR),
		enc: json.NewEncoder(reqW),
		dec: json.NewDecoder(repR),
	}
	if s.heartbeat("run-1") {
		t.Fatal("a heartbeat on a dead connection reported the lease as held")
	}
}

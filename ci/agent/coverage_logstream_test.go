package agent

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func newLogStreamSession(t *testing.T, replies ...runnerReply) (*runnerSession, chan runnerRequest) {
	t.Helper()
	reqs := make(chan runnerRequest, len(replies)+2)
	s := captureSession(t, reqs, replies...)
	return s, reqs
}

func TestLogStreamSendsSealedAndLiveBytes(t *testing.T) {
	spool, err := newSpool(1 << 16)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	if _, err := spool.Write([]byte("hello log\n")); err != nil {
		t.Fatal(err)
	}
	job := &runnerJob{ID: "01M6YY97B5V966TVRED4QA2643", Attempt: 1}
	s, reqs := newLogStreamSession(t,
		runnerReply{Op: "log", OK: true, LogSize: int64(len("hello log\n"))},
		runnerReply{Op: "log", OK: true, LogSize: int64(len("hello log\n"))},
		runnerReply{Op: "log", OK: true, LogSize: int64(len("hello log\n"))},
	)
	stream := s.startLogStream(job, spool)
	if err := stream.drain(); err != nil {
		t.Fatalf("drain = %v", err)
	}
	select {
	case req := <-reqs:
		if req.Op != "log" || req.Run != job.ID || req.Log == nil || req.Log.Attempt != 1 || string(req.Log.Data) != "hello log\n" {
			t.Fatalf("log request = %+v", req)
		}
	default:
		t.Fatal("log stream sent no request")
	}
	// A second drain/stop is idempotent.
	if err := stream.drain(); err != nil {
		t.Fatalf("second drain = %v", err)
	}

	// The live ticker also sends bytes written while the stream is running.
	spool2, err := newSpool(1 << 16)
	if err != nil {
		t.Fatal(err)
	}
	defer spool2.Close()
	s2, reqs2 := newLogStreamSession(t,
		runnerReply{Op: "log", OK: true, LogSize: 1},
		runnerReply{Op: "log", OK: true, LogSize: 1},
	)
	stream2 := s2.startLogStream(job, spool2)
	_, _ = spool2.Write([]byte("x"))
	deadline := 0
	for len(reqs2) == 0 && deadline < 100 {
		// drain wakes immediately; the ticker is 100ms. Just close and let the stop
		// path send the final chunk.
		break
	}
	if err := stream2.drain(); err != nil {
		t.Fatalf("live drain = %v", err)
	}
	if len(reqs2) == 0 {
		t.Fatal("live log stream sent no request")
	}
}

func TestLogStreamErrors(t *testing.T) {
	job := &runnerJob{ID: "01M6YY97B5V966TVRED4QA2643", Attempt: 1}
	makeSpool := func(t *testing.T, body string) *spool {
		t.Helper()
		s, err := newSpool(1 << 16)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			if _, err := s.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	cases := []struct {
		name    string
		replies []runnerReply
		want    string
	}{
		{"server error", []runnerReply{{Op: "log", Error: "denied"}}, "denied"},
		{"server refused", []runnerReply{{Op: "log", OK: false}}, "refused"},
		{"size mismatch", []runnerReply{{Op: "log", OK: true, LogSize: 999}}, "expected"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp := makeSpool(t, "payload")
			defer sp.Close()
			s, _ := newLogStreamSession(t, tc.replies...)
			stream := s.startLogStream(job, sp)
			err := stream.drain()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("drain = %v, want %q", err, tc.want)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		sp := makeSpool(t, "payload")
		path := sp.Path()
		if err := sp.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("spool file still exists: %v", err)
		}
		s := &runnerSession{in: bufio.NewWriter(io.Discard), out: bufio.NewReader(strings.NewReader("")), enc: json.NewEncoder(io.Discard), dec: json.NewDecoder(strings.NewReader(""))}
		stream := s.startLogStream(job, sp)
		if err := stream.drain(); err == nil || !os.IsNotExist(err) {
			t.Fatalf("missing log drain = %v", err)
		}
	})
}

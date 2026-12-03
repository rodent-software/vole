package agent

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"rodent.software/vole/ci/execute"
)

// stubExecutor is an executor whose only interesting behaviour is its prune, which
// is what the runner's image trimmer drives. The trimming policy belongs to the
// backend (ci/container tests it there); what is left here is the beat and the
// once-only complaint.
type stubExecutor struct {
	calls   int
	err     error
	present bool
}

func (s *stubExecutor) Capabilities() execute.Capabilities {
	return execute.Capabilities{Backend: "stub"}
}
func (s *stubExecutor) Probe(context.Context) error { return nil }
func (s *stubExecutor) Prepare(context.Context, execute.Image, io.Writer, execute.Runner) (string, func(), error) {
	return "", nil, errors.New("not used")
}
func (s *stubExecutor) Start(context.Context, execute.Spec) (execute.Sandbox, error) {
	return execute.Nothing(), nil
}
func (s *stubExecutor) Reconcile(context.Context) error { return nil }
func (s *stubExecutor) Prune(_ context.Context, age time.Duration) (int64, error) {
	s.calls++
	if age <= 0 {
		return 0, nil
	}
	return 0, s.err
}

// A backend that cannot prune is a line, not a retry every five minutes and not a
// runner that refuses to serve.
func TestImageTrimmerStopsAfterTheExecutorRefuses(t *testing.T) {
	exec := &stubExecutor{err: errors.New("the image store is not available")}
	trimmer := newImageTrimmer(exec, time.Hour)
	trimmer.trim(context.Background())
	trimmer.trim(context.Background())
	if exec.calls != 1 {
		t.Fatalf("a refusing executor was asked %d times, want once", exec.calls)
	}
	if !trimmer.stopped {
		t.Fatal("the trimmer kept trying after the executor refused")
	}
}

// Zero is a policy ("keep every image"), not a very short age: the pass is never
// scheduled at all.
func TestImageTrimmerIsOffAtAgeZero(t *testing.T) {
	exec := &stubExecutor{}
	trimmer := newImageTrimmer(exec, 0)
	if trimmer.enabled() {
		t.Fatal("age 0 enabled the image trimmer")
	}
	if trimmer.age != 0 {
		t.Fatalf("age = %s", trimmer.age)
	}
}

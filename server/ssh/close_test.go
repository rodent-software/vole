package ssh

import (
	"testing"
	"time"
)

// A closed server has nothing running. The test harness removes its temporary
// directory as the last cleanup step, and a handler that is still finishing a
// disconnect — writing the last row, dropping the session — would race that removal
// and leave the directory non-empty. So Close ends the connections it is serving and
// waits, and this is the contract that makes it worth doing.
func TestClosingTheServerEndsItsConnections(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	if rep := c.call(runnerRequest{Op: "ping"}); rep.Error != "" {
		t.Fatal(rep.Error)
	}

	if err := h.srv.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// The session ends because the server ended the connection under it. Waiting for
	// it is the assertion: a server that let a handler outlive Close would leave this
	// hanging, and that handler would be free to write into the directory the caller
	// is about to remove. The error itself is not interesting — EOF is the answer.
	waited := make(chan struct{})
	go func() {
		_ = c.sess.Wait()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("the session stayed open after the server closed")
	}
}

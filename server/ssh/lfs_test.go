package ssh

import (
	"bytes"
	"strings"
	"testing"
)

// A contributor can upload LFS objects and take locks for the branches it may
// push; a reader still cannot. The write boundary is the same contributor role
// that controls branch pushes, not the runner role used for CI artifacts.
func TestContributorMayUseLFSWrites(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	allow := func(name, role string) {
		t.Helper()
		m, err := h.repos.Open(h.repoName)
		if err != nil {
			t.Fatal(err)
		}
		a, err := m.ACL()
		if err != nil {
			t.Fatal(err)
		}
		if err := a.SetEntry(name, role); err != nil {
			t.Fatal(err)
		}
		if err := m.SetACL(a, "test"); err != nil {
			t.Fatal(err)
		}
	}

	run := func() (string, string) {
		t.Helper()
		sess, err := h.dial(t, h.roKey).NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer sess.Close()
		var out, errs bytes.Buffer
		sess.Stdout, sess.Stderr = &out, &errs
		sess.Stdin = strings.NewReader("")
		// The session ends at EOF without an exit-status packet when the client
		// closes before the protocol finishes; the output is what this test checks.
		_ = sess.Run("git-lfs-transfer 'demo.git' upload")
		return out.String(), errs.String()
	}

	// A contributor reaches the transfer handler and gets the protocol
	// advertisement instead of a permission refusal.
	allow("reader", "contribute")
	out, errs := run()
	if !strings.Contains(out, "version=1") {
		t.Fatalf("contributor LFS upload did not reach the protocol: stdout=%q stderr=%q", out, errs)
	}

	// Lowering the account back to reader removes the upload permission again.
	allow("reader", "read")
	out, errs = run()
	if !strings.Contains(out+errs, "does not have contributor") {
		t.Fatalf("a reader started an LFS upload: stdout=%q stderr=%q", out, errs)
	}
}

package ssh

// `vole change merge` is a verb that moves a branch, so the two things worth
// pinning over the wire are that it is not a shell and that it asks the repository's
// rules rather than the caller's word. The landing rules themselves are pinned in
// forge/landing; these are about who gets to ask and what a refusal looks like.

import (
	"strings"
	"testing"
)

func TestMergeVerbRefusesNonMaintainers(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	// reader holds the reader role: it may clone, and it may not merge.
	c := h.dial(t, h.roKey)

	sess, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, err := sess.CombinedOutput("vole-change-merge /demo.git 01M5XF4XWHVMMCQEYENA8X32GK")
	sess.Close()
	if err == nil {
		t.Fatalf("a reader merged a change request: %s", out)
	}
	if !strings.Contains(string(out), "may not merge") {
		t.Fatalf("refusal = %q, want it to name the missing capability", out)
	}
}

func TestMergeVerbShowsTheGateRefusal(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.dial(t, h.keyPath) // the writer, a maintainer

	sess, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	// A request id nobody opened: the landing refuses and says so, on the channel,
	// with the prefix the client turns into an error.
	out, err := sess.CombinedOutput("vole-change-merge /demo.git 01M5XF4XWHVMMCQEYENA8X32GK")
	sess.Close()
	if err == nil {
		t.Fatalf("merging an unknown request succeeded: %s", out)
	}
	if !strings.HasPrefix(string(out), "vole: ") {
		t.Fatalf("refusal = %q, want the vole: prefix the client reads", out)
	}
}

func TestMergeVerbIsNotAShell(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.dial(t, h.keyPath)

	for _, command := range []string{
		"vole-change-merge",
		"vole-change-merge /demo.git",
		"vole-change-merge /demo.git 01M5XF4XWHVMMCQEYENA8X32GK; cat /etc/passwd",
		"vole-change-merge /../demo.git 01M5XF4XWHVMMCQEYENA8X32GK",
	} {
		sess, err := c.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		out, err := sess.CombinedOutput(command)
		sess.Close()
		if err == nil {
			t.Fatalf("%q succeeded, want a refusal (output: %s)", command, out)
		}
		if strings.Contains(string(out), "root:") {
			t.Fatalf("%q executed something: %s", command, out)
		}
	}
}

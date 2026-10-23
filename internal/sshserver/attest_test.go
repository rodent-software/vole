package sshserver

// A finished run is only recorded if the party that did the work signs it. These
// tests speak the runner protocol over a real SSH channel, because the property is
// about the boundary between two parties, not about a function: the account comes
// from the key that opened the connection, the signature comes from the runner, and
// neither alone is enough to record a result.

import (
	"crypto/ed25519"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/runs"
	"golang.org/x/crypto/ssh"
)

// runnerConn is the wire, as a runner would see it.
type runnerConn struct {
	t    *testing.T
	sess *ssh.Session
	enc  *json.Encoder
	dec  *json.Decoder
}

func (h *harness) runner(t *testing.T, keyPath string) *runnerConn {
	t.Helper()
	client := h.dial(t, keyPath)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatalf("stdin: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout: %v", err)
	}
	if err := sess.Start("vole-runner"); err != nil {
		t.Fatalf("start vole-runner: %v", err)
	}
	return &runnerConn{t: t, sess: sess, enc: json.NewEncoder(stdin), dec: json.NewDecoder(stdout)}
}

func (c *runnerConn) call(req runnerRequest) runnerReply {
	c.t.Helper()
	if err := c.enc.Encode(req); err != nil {
		c.t.Fatalf("%s: %v", req.Op, err)
	}
	var rep runnerReply
	if err := c.dec.Decode(&rep); err != nil {
		c.t.Fatalf("%s: reading the reply: %v", req.Op, err)
	}
	return rep
}

// signingKey reads one of the harness's private keys, the way a runner reads its own.
func signingKey(t *testing.T, path string) ed25519.PrivateKey {
	t.Helper()
	data, err := readFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ssh.ParseRawPrivateKey(data)
	if err != nil {
		t.Fatal(err)
	}
	switch k := raw.(type) {
	case *ed25519.PrivateKey:
		return *k
	case ed25519.PrivateKey:
		return k
	}
	t.Fatalf("%s is %T", path, raw)
	return nil
}

func readFile(path string) ([]byte, error) { return os.ReadFile(path) }

func TestAFinishedRunBelongsToTheRunnerThatSignsIt(t *testing.T) {
	h := newHarness(t)
	now := time.Now().UTC()
	run := runs.Run{
		ID:          "01M5N3M0TQNJZEYZHVTH7T6P7C",
		Repo:        "demo",
		Ref:         "refs/heads/main",
		Branch:      "main",
		SHA:         strings.Repeat("ab", 20),
		Workflow:    ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("cd", 20),
		Job:         "build",
		Steps:       []runs.Step{{Name: "test", Run: "true"}},
		Created:     now,
	}
	if _, err := h.runs.Enqueue(run); err != nil {
		t.Fatal(err)
	}

	c := h.runner(t, h.keyPath)

	// Who am I: the reply names the account and its keys, so a runner can check the
	// key it intends to sign with before it starts work.
	who := c.call(runnerRequest{Op: "ping"})
	if !who.OK || who.Account != h.writerID || len(who.Keys) == 0 {
		t.Fatalf("ping = %+v", who)
	}
	lease := c.call(runnerRequest{Op: "lease"})
	if lease.Run == nil {
		t.Fatal("no job was leased")
	}
	job := lease.Run
	// The lease has to carry everything the claim names: a runner cannot sign what
	// it was never told.
	if job.Ref != run.Ref || job.StepsSHA == "" || job.WorkflowSHA != run.WorkflowSHA {
		t.Fatalf("lease = %+v", job)
	}

	claim := runs.Claim{
		RunID:       job.ID,
		Repo:        job.Repo,
		Ref:         job.Ref,
		SHA:         job.SHA,
		Workflow:    job.Workflow,
		WorkflowSHA: job.WorkflowSHA,
		Job:         job.Job,
		StepsSHA:    job.StepsSHA,
		Exit:        0,
		Finished:    now.Unix(),
	}
	payload, err := claim.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	key := signingKey(t, h.keyPath)

	// Unsigned: refused, and nothing recorded. An unattributed result is what the
	// queue already had.
	rep := c.call(runnerRequest{Op: "finish", Run: job.ID, Exit: 0, Finished: now.Unix()})
	if rep.Error == "" || !strings.Contains(rep.Error, "signed") {
		t.Fatalf("an unsigned finish was accepted: %+v", rep)
	}

	// Signed by a key of a different account: refused. The channel decides who the
	// runner is; a signature cannot claim to be somebody else.
	other := signingKey(t, h.roKey)
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Exit: 0, Finished: now.Unix(),
		Signature: ed25519.Sign(other, payload)})
	if rep.Error == "" || !strings.Contains(rep.Error, "does not verify") {
		t.Fatalf("a signature by another account was accepted: %+v", rep)
	}

	// Signed by the runner's key over a claim that says something else: refused. The
	// signature covers the outcome, not just the identity.
	lie := claim
	lie.Exit = 1
	liePayload, err := lie.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Exit: 0, Finished: now.Unix(),
		Signature: ed25519.Sign(key, liePayload)})
	if rep.Error == "" || !strings.Contains(rep.Error, "does not verify") {
		t.Fatalf("a signature over a different result was accepted: %+v", rep)
	}

	// Nothing above may have left a mark on the run.
	if got, _ := h.runs.Get(job.ID); got.Status == runs.StatusSuccess {
		t.Fatal("a refused finish recorded a result")
	}

	// The real thing.
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Exit: 0, Finished: now.Unix(),
		Signature: ed25519.Sign(key, payload)})
	if rep.Error != "" || !rep.OK {
		t.Fatalf("a signed finish was refused: %+v", rep)
	}
	got, err := h.runs.Get(job.ID)
	if err != nil || got.Status != runs.StatusSuccess || got.ExitCode != 0 {
		t.Fatalf("run = %+v, %v", got, err)
	}

	// The record keeps the exact bytes that were signed, attributed to the account
	// and the key, and the signature still verifies against the roster afterwards.
	att, err := h.runs.Attestation(job.ID)
	if err != nil || att == nil {
		t.Fatalf("no attestation: %v", err)
	}
	if att.Signer != h.writerID || att.Fingerprint == "" {
		t.Fatalf("attestation = %+v", att)
	}
	acct, err := h.ident.Find(h.writerID)
	if err != nil {
		t.Fatal(err)
	}
	if acct.Keys[0].Fingerprint != att.Fingerprint {
		t.Fatalf("fingerprint = %q, want the key that signed", att.Fingerprint)
	}
	pub, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("not an ed25519 public key")
	}
	if !ed25519.Verify(pub, att.Payload, att.Signature) {
		t.Fatal("the stored payload does not verify under the stored signature: the record is not checkable later")
	}
	if !strings.Contains(string(att.Payload), "run "+job.ID) || !strings.Contains(string(att.Payload), "exit 0") {
		t.Fatalf("the claim does not describe the run:\n%s", att.Payload)
	}
}

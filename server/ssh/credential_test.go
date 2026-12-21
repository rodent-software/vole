package ssh

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
)

// A job credential may use the Git transports for its own repository, including
// the LFS transfer session a normal Git push or pull starts. It must not reach a
// different repository or any other verb.
func TestRunCredentialUsesLFSOnlyForItsRepository(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	credKey, credPub := keypair(t, filepath.Join(h.dir, "credential"))
	credFP := fingerprint(t, credPub)
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: credFP,
		Account:     "writer",
		Repo:        "demo",
		RunID:       "run-1",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	// The allowed repository reaches the LFS handler: the capability
	// advertisement arrives instead of the credential refusal. Empty stdin ends the
	// session after the advertisement, which is enough to prove the gate opened.
	out, errs, code := runOverSSH(t, h, credKey, "git-lfs-transfer 'demo.git' download", "")
	if !strings.Contains(out, "version=1") {
		t.Fatalf("allowed LFS session did not advertise the protocol:\nstdout: %q\nstderr: %q\ncode: %d", out, errs, code)
	}
	if strings.Contains(errs, "job credential may only") {
		t.Fatalf("the run credential was refused an LFS session for its repository:\n%s", errs)
	}

	// The same credential cannot name another repository. Refusals are written on
	// the command's own output stream, which for git-lfs-transfer is stdout.
	out, errs, code = runOverSSH(t, h, credKey, "git-lfs-transfer 'other.git' download", "")
	if code == 0 || !strings.Contains(out+errs, `credential is for "demo"`) {
		t.Fatalf("a run credential reached another repository over LFS: code=%d stdout=%q stderr=%q", code, out, errs)
	}

	// Server verbs remain outside the run credential even when its account holds
	// an admin role. Minting a browser enrollment link is not a job capability.
	for _, command := range []string{"vole-run-list demo", "vole-passkey-enroll"} {
		out, errs, code = runOverSSH(t, h, credKey, command, "")
		if code == 0 || !strings.Contains(out+errs, "job credential may only") {
			t.Fatalf("a run credential reached server verb %q: code=%d stdout=%q stderr=%q", command, code, out, errs)
		}
	}
}

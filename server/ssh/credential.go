package ssh

// The key a job acts with.
//
// A workflow that names `acts-as: <account>` gets a credential for that account
// when the job is leased: an ed25519 pair generated here, the public half stored in
// the queue with the run, repository and expiry, and the private half sent on the
// lease channel. The runner writes it into the job's run directory, so a step's
// `git push` or `vole issue comment` authenticates as the account without the
// repository holding a long-lived key.
//
// Two checks decide whether the job can have it: the account must exist, be active,
// and be a bot account. The role it may act with is not decided here — the hook
// applies the same role rules to a credential session that it applies to the
// account's own key, so a job cannot act as more than its account may.

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	xssh "golang.org/x/crypto/ssh"
)

const (
	// credentialGrace is how long a run's key remains valid after the job's own
	// budget ends. A step may need to push its last commit after the last step, and
	// the runner's finish is what normally ends the key; this is the backstop for a
	// runner that dies without one.
	credentialGrace = 30 * time.Minute
	// credentialMin and credentialMax bound the backstop. A run with no budget gets
	// the minimum; a long one is still capped, so a key cannot outlive its job by a
	// working day.
	credentialMin = time.Hour
	credentialMax = 6 * time.Hour
)

// mintCredential issues a key for one run and returns the private half and the
// instance's host key line. A non-empty reason means the run asked for an account it
// cannot have, and the job fails with that line instead of running without a key.
func (s *Server) mintCredential(run *runs.Run, now time.Time) (*runnerCredential, string, string) {
	acct, err := s.cfg.Identity.Find(run.Bot)
	if err != nil || acct == nil {
		return nil, "", fmt.Sprintf("this job acts as %s, which is not an account on this instance", run.Bot)
	}
	if !acct.Active() {
		return nil, "", fmt.Sprintf("this job acts as %s, which is retired", run.Bot)
	}
	if !acct.Bot() {
		return nil, "", fmt.Sprintf("this job acts as %s, which is not a bot account", run.Bot)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", "cannot generate a credential: " + err.Error()
	}
	publicKey, err := xssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", "cannot prepare a credential: " + err.Error()
	}
	block, err := xssh.MarshalPrivateKey(priv, "vole run "+run.ID)
	if err != nil {
		return nil, "", "cannot encode a credential: " + err.Error()
	}
	fingerprint := xssh.FingerprintSHA256(publicKey)
	if err := s.cfg.Runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint,
		Account:     run.Bot,
		Repo:        run.Repo,
		RunID:       run.ID,
		Expires:     now.Add(credentialTTL(run.Timeout)),
	}, now); err != nil {
		return nil, "", "cannot record a credential: " + err.Error()
	}
	return &runnerCredential{
		PrivateKey:  string(pem.EncodeToMemory(block)),
		Fingerprint: fingerprint,
	}, s.hostKey, ""
}

// credentialTTL is how long a run's key may live: its own budget plus a grace, so a
// step that pushes at the end of the budget is not cut off, bounded at both ends.
func credentialTTL(budget string) time.Duration {
	ttl := credentialMin
	if d, err := time.ParseDuration(budget); err == nil && d > 0 {
		ttl = d
	}
	return min(ttl+credentialGrace, credentialMax)
}

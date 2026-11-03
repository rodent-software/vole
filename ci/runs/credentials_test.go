package runs

import (
	"testing"
	"time"
)

// A run credential is one job's key: it resolves while the run may still be going,
// and it stops resolving on its own, because a runner that is killed never reports.
func TestRunCredentialsAreScopedAndExpire(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	cred := RunCredential{
		Fingerprint: "SHA256:one", Account: "coding-agent", Repo: "demo",
		RunID: "01M6FFY0BARR9YDQ3KK64VQ0MG", Expires: now.Add(time.Hour),
	}
	if err := s.SetRunCredential(cred, now); err != nil {
		t.Fatal(err)
	}
	got, err := s.RunCredential(cred.Fingerprint, now)
	if err != nil || got == nil {
		t.Fatalf("a live credential did not resolve: %+v %v", got, err)
	}
	if got.Account != cred.Account || got.Repo != cred.Repo || got.RunID != cred.RunID {
		t.Fatalf("credential = %+v", got)
	}
	// Past its expiry it is not a credential, even before the sweep removes the row.
	if expired, err := s.RunCredential(cred.Fingerprint, now.Add(2*time.Hour)); err != nil || expired != nil {
		t.Fatalf("an expired credential resolved: %+v %v", expired, err)
	}
	// An unknown fingerprint is simply not a credential: that is the answer an account
	// key gets, and it is what makes the scoped path opt-in.
	if none, err := s.RunCredential("SHA256:unknown", now); err != nil || none != nil {
		t.Fatalf("an unknown key resolved: %+v %v", none, err)
	}
	if err := s.DropRunCredentials(cred.RunID); err != nil {
		t.Fatal(err)
	}
	if gone, err := s.RunCredential(cred.Fingerprint, now); err != nil || gone != nil {
		t.Fatalf("a dropped credential resolved: %+v %v", gone, err)
	}
}

// SetRunCredential replaces the row for a run rather than accumulating keys: a job
// that is leased again gets a new key and the old one must stop working.
func TestReissuedCredentialReplacesTheOldKey(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	first := RunCredential{
		Fingerprint: "SHA256:first", Account: "coding-agent", Repo: "demo",
		RunID: "01M6FFY0BARR9YDQ3KK64VQ0MG", Expires: now.Add(time.Hour),
	}
	if err := s.SetRunCredential(first, now); err != nil {
		t.Fatal(err)
	}
	second := first
	second.Fingerprint = "SHA256:second"
	if err := s.SetRunCredential(second, now); err != nil {
		t.Fatal(err)
	}
	if old, err := s.RunCredential(first.Fingerprint, now); err != nil || old != nil {
		t.Fatalf("the replaced key still resolves: %+v %v", old, err)
	}
	if live, err := s.RunCredential(second.Fingerprint, now); err != nil || live == nil {
		t.Fatalf("the new key does not resolve: %+v %v", live, err)
	}
}

// A credential whose runner vanished is swept, and sweeping is idempotent so the
// periodic call cannot fail a push or a lease by being early.
func TestExpiredCredentialsAreSwept(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	cred := RunCredential{
		Fingerprint: "SHA256:stale", Account: "coding-agent", Repo: "demo",
		RunID: "01M6FFY0BARR9YDQ3KK64VQ0MG", Expires: now.Add(time.Minute),
	}
	if err := s.SetRunCredential(cred, now); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ExpiredCredentials(now.Add(2 * time.Minute)); err != nil || n != 1 {
		t.Fatalf("sweep dropped %d, err %v", n, err)
	}
	if n, err := s.ExpiredCredentials(now.Add(2 * time.Minute)); err != nil || n != 0 {
		t.Fatalf("second sweep dropped %d, err %v", n, err)
	}
}

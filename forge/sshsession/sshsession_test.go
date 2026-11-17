package sshsession

// The token is the only thing that proves a forced command was authorised by an
// authenticated connection. These tests are about the ways it must stop working.

import (
	"path/filepath"
	"testing"
	"time"
)

// connection is one client's four endpoint values in SSH_CONNECTION's order:
// client address, client port, server address, server port.
const connection = "203.0.113.5 4242 192.0.2.10 22"

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "instance.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTokenIsSpentOnceAndOnlyByItsConnection(t *testing.T) {
	now := time.Now().UTC()
	s := newStore(t)
	token, err := s.Mint(Token{Account: "alice", Client: connection}, now)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}

	// The same connection, in the order sshd's %C gives it on OpenSSH 9.6p1:
	// server first. It has to open the session the mint was for.
	got, err := s.Consume(token, "192.0.2.10 22 203.0.113.5 4242", now.Add(time.Second))
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got == nil || got.Account != "alice" {
		t.Fatalf("consume = %+v, want alice", got)
	}
	if again, err := s.Consume(token, connection, now.Add(2*time.Second)); err != nil || again != nil {
		t.Fatalf("second consume = %+v, %v; want nil, nil", again, err)
	}
}

func TestTokenFromAnotherEndpointIsRefusedAndSpent(t *testing.T) {
	now := time.Now().UTC()
	s := newStore(t)
	token, err := s.Mint(Token{Account: "alice", Client: connection}, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Consume(token, "198.51.100.9 4242 192.0.2.10 22", now)
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got != nil {
		t.Fatalf("a token from another endpoint opened a session: %+v", got)
	}
	// A capability that turned up at the wrong endpoint has leaked. It must not
	// be available for the rest of its minute.
	if again, err := s.Consume(token, connection, now); err != nil || again != nil {
		t.Fatalf("the refused token was still usable: %+v, %v", again, err)
	}
}

func TestExpiredTokenIsRefused(t *testing.T) {
	now := time.Now().UTC()
	s := newStore(t)
	token, err := s.Mint(Token{Account: "alice", Client: connection}, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Consume(token, connection, now.Add(Lifetime))
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got != nil {
		t.Fatalf("a token at the end of its life opened a session: %+v", got)
	}
}

func TestMintPrunesAndPruneEmpties(t *testing.T) {
	now := time.Now().UTC()
	s := newStore(t)
	if _, err := s.Mint(Token{Account: "alice", Client: "203.0.113.5 1 192.0.2.10 22"}, now); err != nil {
		t.Fatal(err)
	}
	// A minute later both the mint and the sweep are allowed to drop the first.
	if _, err := s.Mint(Token{Account: "bob", Client: "203.0.113.5 2 192.0.2.10 22"}, now.Add(Lifetime)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Prune(now.Add(2 * Lifetime)); err != nil || n != 1 {
		t.Fatalf("prune = %d, %v; want 1 row", n, err)
	}
	if n, err := s.Prune(now.Add(2 * Lifetime)); err != nil || n != 0 {
		t.Fatalf("second prune = %d, %v; want 0 rows", n, err)
	}
}

func TestMintNeedsAnAccountAndAConnection(t *testing.T) {
	now := time.Now().UTC()
	s := newStore(t)
	if _, err := s.Mint(Token{Client: connection}, now); err == nil {
		t.Error("a token without an account was minted")
	}
	if _, err := s.Mint(Token{Account: "alice"}, now); err == nil {
		t.Error("a token without a connection was minted")
	}
	if _, err := s.Mint(Token{Account: "alice", Client: "203.0.113.5 4242"}, now); err == nil {
		t.Error("a token for a half a connection was minted")
	}
}

// TestNormalizeClientIgnoresTheOrderOfTheFourValues is the regression test for
// the bug that refused every session on a real host: sshd's %C and
// SSH_CONNECTION carry the same four values in opposite order.
func TestNormalizeClientIgnoresTheOrderOfTheFourValues(t *testing.T) {
	// The first string is what OpenSSH 9.6p1 expanded %C to on a real host; the
	// second is that connection's SSH_CONNECTION.
	cpp := "159.203.28.66 22 97.120.120.103 58036"
	sshConnection := "97.120.120.103 58036 159.203.28.66 22"
	a, err := NormalizeClient(cpp)
	if err != nil {
		t.Fatalf("NormalizeClient(%%C) = %v", err)
	}
	b, err := NormalizeClient(sshConnection)
	if err != nil {
		t.Fatalf("NormalizeClient(SSH_CONNECTION) = %v", err)
	}
	if a != b {
		t.Fatalf("the same connection canonicalizes differently: %q vs %q", a, b)
	}

	// A different connection must not canonicalize to the same value. The client
	// port is what distinguishes two connections from one address.
	other, err := NormalizeClient("97.120.120.103 58037 159.203.28.66 22")
	if err != nil {
		t.Fatal(err)
	}
	if other == a {
		t.Errorf("a different client port canonicalized to %q", other)
	}
}

func TestNormalizeClientNeedsAllFourEndpoints(t *testing.T) {
	for _, in := range []string{
		"",
		"203.0.113.5",
		"203.0.113.5 4242",
		"203.0.113.5 4242 192.0.2.10",
		"203.0.113.5 4242 192.0.2.10 22 extra",
	} {
		if got, err := NormalizeClient(in); err == nil {
			t.Errorf("NormalizeClient(%q) = %q, want an error", in, got)
		}
	}

	// Whitespace between the values is not significant.
	got, err := NormalizeClient("  203.0.113.5   4242\t192.0.2.10  22 ")
	if err != nil || got != "192.0.2.10 203.0.113.5 22 4242" {
		t.Errorf("NormalizeClient with padding = %q, %v", got, err)
	}
}

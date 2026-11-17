package sshsession

// The token is the only thing that proves a forced command was authorised by an
// authenticated connection. These tests are about the ways it must stop working.

import (
	"path/filepath"
	"testing"
	"time"
)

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
	token, err := s.Mint(Token{Account: "alice", Client: "203.0.113.5 4242"}, now)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}

	// The server half of sshd's %C is the same accept either way, so it is not
	// part of the binding: only the address and port the client came from are.
	got, err := s.Consume(token, "203.0.113.5 4242 192.0.2.10 22", now.Add(time.Second))
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got == nil || got.Account != "alice" {
		t.Fatalf("consume = %+v, want alice", got)
	}
	if again, err := s.Consume(token, "203.0.113.5 4242", now.Add(2*time.Second)); err != nil || again != nil {
		t.Fatalf("second consume = %+v, %v; want nil, nil", again, err)
	}
}

func TestTokenFromAnotherEndpointIsRefusedAndSpent(t *testing.T) {
	now := time.Now().UTC()
	s := newStore(t)
	token, err := s.Mint(Token{Account: "alice", Client: "203.0.113.5 4242"}, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Consume(token, "198.51.100.9 4242", now)
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got != nil {
		t.Fatalf("a token from another endpoint opened a session: %+v", got)
	}
	// A capability that turned up at the wrong endpoint has leaked. It must not
	// be available for the rest of its minute.
	if again, err := s.Consume(token, "203.0.113.5 4242", now); err != nil || again != nil {
		t.Fatalf("the refused token was still usable: %+v, %v", again, err)
	}
}

func TestExpiredTokenIsRefused(t *testing.T) {
	now := time.Now().UTC()
	s := newStore(t)
	token, err := s.Mint(Token{Account: "alice", Client: "203.0.113.5 4242"}, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Consume(token, "203.0.113.5 4242", now.Add(Lifetime))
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
	if _, err := s.Mint(Token{Account: "alice", Client: "203.0.113.5 1"}, now); err != nil {
		t.Fatal(err)
	}
	// A minute later both the mint and the sweep are allowed to drop the first.
	if _, err := s.Mint(Token{Account: "bob", Client: "203.0.113.5 2"}, now.Add(Lifetime)); err != nil {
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
	if _, err := s.Mint(Token{Client: "203.0.113.5 1"}, now); err == nil {
		t.Error("a token without an account was minted")
	}
	if _, err := s.Mint(Token{Account: "alice"}, now); err == nil {
		t.Error("a token without a client endpoint was minted")
	}
	if _, err := s.Mint(Token{Account: "alice", Client: "203.0.113.5"}, now); err == nil {
		t.Error("a token for a client with no port was minted")
	}
}

func TestNormalizeClient(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"203.0.113.5 4242 192.0.2.10 22", "203.0.113.5 4242", true},
		{"  203.0.113.5   4242  ", "203.0.113.5 4242", true},
		{"2001:db8::1 4242 2001:db8::2 22", "2001:db8::1 4242", true},
		{"", "", false},
		{"203.0.113.5", "", false},
	} {
		got, err := NormalizeClient(tc.in)
		if tc.ok && (err != nil || got != tc.want) {
			t.Errorf("NormalizeClient(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("NormalizeClient(%q) = %q, want an error", tc.in, got)
		}
	}
}

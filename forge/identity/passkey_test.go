package identity

import (
	"crypto/rand"
	"errors"
	"testing"
	"time"
)

func testCredential(t *testing.T, label string) Credential {
	t.Helper()
	id := make([]byte, 20)
	pub := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(pub); err != nil {
		t.Fatal(err)
	}
	return Credential{
		ID:              id,
		PublicKey:       pub,
		AttestationType: "none",
		Transport:       []string{"internal", "hybrid"},
		Flags:           CredentialFlags{UserPresent: true, UserVerified: true, BackupEligible: true, BackupState: true},
		Authenticator: Authenticator{
			AAGUID:       []byte{1, 2, 3, 4},
			SignCount:    7,
			CloneWarning: false,
			Attachment:   "platform",
		},
		Label: label,
	}
}

func TestCreateWithInviteAndAcceptPasskey(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a, inv, err := s.CreateWithInvite("alice", "", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == "" || len(a.Keys) != 0 {
		t.Fatalf("created account = %+v, want an id and no SSH key", a)
	}
	if inv.Token == "" || !inv.Expires.After(time.Now()) {
		t.Fatalf("invite = %+v", inv)
	}
	got, err := s.InviteAccount(inv.Token)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != a.ID || got.Name != "alice" {
		t.Fatalf("InviteAccount = %+v, want %s", got, a.ID)
	}

	cred := testCredential(t, "laptop")
	redeemed, err := s.AcceptInvite(inv.Token, cred, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if redeemed.ID != a.ID {
		t.Fatalf("redeemed account = %s, want %s", redeemed.ID, a.ID)
	}
	creds, err := s.Credentials("alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 {
		t.Fatalf("credentials = %d, want 1", len(creds))
	}
	if string(creds[0].ID) != string(cred.ID) || creds[0].Label != "laptop" {
		t.Fatalf("stored credential = %+v, want id %x label laptop", creds[0], cred.ID)
	}
	if !creds[0].Flags.UserVerified || !creds[0].Flags.BackupEligible || !creds[0].Flags.BackupState {
		t.Fatalf("credential flags lost: %+v", creds[0].Flags)
	}
	if creds[0].Authenticator.SignCount != 7 || string(creds[0].Authenticator.AAGUID) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("authenticator fields lost: %+v", creds[0].Authenticator)
	}

	found, owner, err := s.FindCredential(cred.ID)
	if err != nil {
		t.Fatal(err)
	}
	if owner.ID != a.ID || string(found.ID) != string(cred.ID) {
		t.Fatalf("FindCredential = %s/%x, want %s/%x", owner.ID, found.ID, a.ID, cred.ID)
	}

	// The link is spent, including a second attempt with a fresh credential.
	if _, err := s.InviteAccount(inv.Token); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("used invite still resolves: %v", err)
	}
	if _, err := s.AcceptInvite(inv.Token, testCredential(t, "other"), "alice"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("used invite still redeems: %v", err)
	}
}

func TestNewInviteSupersedesTheOldOne(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	_, first, err := s.CreateWithInvite("alice", "", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Invite("alice", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InviteAccount(first.Token); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("superseded invite still resolves: %v", err)
	}
	if _, err := s.InviteAccount(second.Token); err != nil {
		t.Fatalf("new invite does not resolve: %v", err)
	}
}

func TestExpiredInviteIsInvalid(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	_, inv, err := s.CreateWithInvite("alice", "", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE user_invites SET expires=? WHERE token_hash=?`,
		time.Now().Add(-time.Minute).Unix(), hashToken(inv.Token)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InviteAccount(inv.Token); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("expired invite resolves: %v", err)
	}
	if _, err := s.AcceptInvite(inv.Token, testCredential(t, "laptop"), "alice"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("expired invite redeems: %v", err)
	}
}

func TestPasskeyOnlyAccountSurvivesReopen(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a, inv, err := s.CreateWithInvite("alice", "", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cred := testCredential(t, "phone")
	if _, err := s.AcceptInvite(inv.Token, cred, "alice"); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	creds, err := reopened.Credentials(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 || string(creds[0].ID) != string(cred.ID) {
		t.Fatalf("reopened credentials = %+v", creds)
	}
}

func TestDuplicatePasskeyRejected(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice := mustCreate(t, s, "alice")
	bob := mustCreate(t, s, "bob")
	cred := testCredential(t, "laptop")
	if err := s.AddCredential(alice.ID, cred, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCredential(bob.ID, cred, "test"); err == nil {
		t.Fatal("the same passkey was attached to two accounts")
	}
}

func TestUpdatePasskeyCounterAndRemove(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a := mustCreate(t, s, "alice")
	cred := testCredential(t, "laptop")
	// A minimal credential has no AAGUID and no transports; both columns are
	// nullable and must not break a later read.
	cred.Authenticator.AAGUID = nil
	cred.Transport = nil
	if err := s.AddCredential(a.ID, cred, "test"); err != nil {
		t.Fatal(err)
	}
	used := time.Now().UTC().Truncate(time.Second)
	if err := s.UpdateCredential(cred.ID, 42, used); err != nil {
		t.Fatal(err)
	}
	creds, err := s.Credentials(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if creds[0].Authenticator.SignCount != 42 || !creds[0].LastUsed.Equal(used) {
		t.Fatalf("counter update lost: %+v", creds[0])
	}
	if err := s.RemoveCredential(a.ID, cred.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.FindCredential(cred.ID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("removed credential still resolves: %v", err)
	}
	if err := s.RemoveCredential(a.ID, cred.ID, "test"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("removing twice = %v, want ErrCredentialNotFound", err)
	}
}

func TestRetireEndsInvitesAndSessionsAndHidesCredentials(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a, inv, err := s.CreateWithInvite("alice", "", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cred := testCredential(t, "laptop")
	if _, err := s.AcceptInvite(inv.Token, cred, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sessions(token_hash, account_id, credential_id, created, last_seen, expires)
VALUES('hash', ?, ?, 1, 1, 9999999999)`, a.ID, credentialIDString(cred.ID)); err != nil {
		t.Fatal(err)
	}
	// An outstanding invite must also die with the account.
	if _, err := s.Invite("alice", "operator", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Retire("alice", "operator"); err != nil {
		t.Fatal(err)
	}
	var sessions, invites int
	if err := s.db.QueryRow(`SELECT count(*) FROM sessions WHERE account_id=?`, a.ID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Fatalf("retire left %d session(s)", sessions)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM user_invites WHERE user_id=?`, a.ID).Scan(&invites); err != nil {
		t.Fatal(err)
	}
	if invites != 0 {
		t.Fatalf("retire left %d invite(s)", invites)
	}
	if _, _, err := s.FindCredential(cred.ID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("retired account's passkey still resolves: %v", err)
	}
}

func TestRemovingPasskeyCascadesItsSessions(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a := mustCreate(t, s, "alice")
	cred := testCredential(t, "laptop")
	if err := s.AddCredential(a.ID, cred, "test"); err != nil {
		t.Fatal(err)
	}
	other := testCredential(t, "phone")
	if err := s.AddCredential(a.ID, other, "test"); err != nil {
		t.Fatal(err)
	}
	for _, id := range [][]byte{cred.ID, other.ID} {
		if _, err := s.db.Exec(`INSERT INTO sessions(token_hash, account_id, credential_id, created, last_seen, expires)
VALUES(?, ?, ?, 1, 1, 9999999999)`, "hash-"+credentialIDString(id), a.ID, credentialIDString(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveCredential(a.ID, cred.ID, "test"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM sessions WHERE credential_id=?`, credentialIDString(cred.ID)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("removed passkey left %d session(s)", n)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM sessions WHERE credential_id=?`, credentialIDString(other.ID)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("removing one passkey removed another's session (count=%d)", n)
	}
}

func TestCreatePasskeySelfRegistration(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	id := "01M5JR2JK29KKMAA1T9MDNTPBP"
	cred := testCredential(t, "first passkey")
	a, err := s.CreatePasskey("alice", "", id, cred, "self-registration")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != id || a.Name != "alice" || len(a.Keys) != 0 {
		t.Fatalf("created account = %+v", a)
	}
	creds, err := s.Credentials(a.ID)
	if err != nil || len(creds) != 1 || string(creds[0].ID) != string(cred.ID) {
		t.Fatalf("credentials = %+v, %v", creds, err)
	}

	// A second registration for the same name must not leave an account behind.
	other := "01M5JR2JK29KKMAA1T9MDNTPBQ"
	if _, err := s.CreatePasskey("alice", "", other, testCredential(t, "other"), "self-registration"); err == nil {
		t.Fatal("duplicate name was accepted")
	}
	if _, err := s.Find(other); err == nil {
		t.Fatal("failed registration left an account behind")
	}
}

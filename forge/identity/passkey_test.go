package identity

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/access"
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
	a, inv, err := s.CreateWithInvite("alice", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name == "" || len(a.Keys) != 0 {
		t.Fatalf("created account = %+v, want an id and no SSH key", a)
	}
	if inv.Token == "" || !inv.Expires.After(time.Now()) {
		t.Fatalf("invite = %+v", inv)
	}
	got, err := s.InviteAccount(inv.Token)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "alice" {
		t.Fatalf("InviteAccount = %+v, want %s", got, a.Name)
	}

	cred := testCredential(t, "laptop")
	redeemed, err := s.AcceptInvite(inv.Token, cred, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if redeemed.Name != a.Name {
		t.Fatalf("redeemed account = %s, want %s", redeemed.Name, a.Name)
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
	if owner.Name != a.Name || string(found.ID) != string(cred.ID) {
		t.Fatalf("FindCredential = %s/%x, want %s/%x", owner.Name, found.ID, a.Name, cred.ID)
	}

	// The link is spent, including a second attempt with a fresh credential.
	if _, err := s.InviteAccount(inv.Token); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("used invite still resolves: %v", err)
	}
	if _, err := s.AcceptInvite(inv.Token, testCredential(t, "other"), "alice"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("used invite still redeems: %v", err)
	}
}

func TestDeviceInviteIsShortLivedAndKeepsExistingPasskeys(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	first := testCredential(t, "laptop")
	if _, err := s.CreatePasskey("alice", first, "self-registration"); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	inv, err := s.Invite("alice", "alice", DeviceEnrollTTL)
	if err != nil {
		t.Fatal(err)
	}
	if d := inv.Expires.Sub(before); d <= 14*time.Minute || d > DeviceEnrollTTL+time.Second {
		t.Fatalf("device invite lifetime = %s, want about %s", d, DeviceEnrollTTL)
	}
	second := testCredential(t, "work laptop")
	if _, err := s.AcceptInvite(inv.Token, second, "alice"); err != nil {
		t.Fatal(err)
	}
	creds, err := s.Credentials("alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 2 {
		t.Fatalf("credentials = %d, want the old passkey and the new one", len(creds))
	}
	labels := map[string]bool{}
	for _, c := range creds {
		labels[c.Label] = true
	}
	if !labels["laptop"] || !labels["work laptop"] {
		t.Fatalf("credential labels = %v, want both passkeys", labels)
	}
}

func TestNewInviteSupersedesTheOldOne(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	_, first, err := s.CreateWithInvite("alice", "operator", time.Hour)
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
	_, inv, err := s.CreateWithInvite("alice", "operator", time.Hour)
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
	a, inv, err := s.CreateWithInvite("alice", "operator", time.Hour)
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
	creds, err := reopened.Credentials(a.Name)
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
	if err := s.AddCredential(alice.Name, cred, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCredential(bob.Name, cred, "test"); err == nil {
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
	if err := s.AddCredential(a.Name, cred, "test"); err != nil {
		t.Fatal(err)
	}
	used := time.Now().UTC().Truncate(time.Second)
	if err := s.UpdateCredential(cred.ID, 42, used); err != nil {
		t.Fatal(err)
	}
	creds, err := s.Credentials(a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if creds[0].Authenticator.SignCount != 42 || !creds[0].LastUsed.Equal(used) {
		t.Fatalf("counter update lost: %+v", creds[0])
	}
	if err := s.RemoveCredential(a.Name, cred.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.FindCredential(cred.ID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("removed credential still resolves: %v", err)
	}
	if err := s.RemoveCredential(a.Name, cred.ID, "test"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("removing twice = %v, want ErrCredentialNotFound", err)
	}
}

func TestRetireEndsInvitesAndSessionsAndHidesCredentials(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a, inv, err := s.CreateWithInvite("alice", "operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cred := testCredential(t, "laptop")
	if _, err := s.AcceptInvite(inv.Token, cred, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sessions(token_hash, user_name, credential_id, created, last_seen, expires)
VALUES('hash', ?, ?, 1, 1, 9999999999)`, a.Name, credentialIDString(cred.ID)); err != nil {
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
	if err := s.db.QueryRow(`SELECT count(*) FROM sessions WHERE user_name=?`, a.Name).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Fatalf("retire left %d session(s)", sessions)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM user_invites WHERE user_name=?`, a.Name).Scan(&invites); err != nil {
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
	if err := s.AddCredential(a.Name, cred, "test"); err != nil {
		t.Fatal(err)
	}
	other := testCredential(t, "phone")
	if err := s.AddCredential(a.Name, other, "test"); err != nil {
		t.Fatal(err)
	}
	for _, id := range [][]byte{cred.ID, other.ID} {
		if _, err := s.db.Exec(`INSERT INTO sessions(token_hash, user_name, credential_id, created, last_seen, expires)
VALUES(?, ?, ?, 1, 1, 9999999999)`, "hash-"+credentialIDString(id), a.Name, credentialIDString(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveCredential(a.Name, cred.ID, "test"); err != nil {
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
	cred := testCredential(t, "first passkey")
	a, err := s.CreatePasskeyWithRole("alice", access.Contribute, cred, "self-registration")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "alice" || len(a.Keys) != 0 || a.Role != access.Contribute {
		t.Fatalf("created account = %+v", a)
	}
	creds, err := s.Credentials(a.Name)
	if err != nil || len(creds) != 1 || string(creds[0].ID) != string(cred.ID) {
		t.Fatalf("credentials = %+v, %v", creds, err)
	}

	// A second registration for the same name must not leave an account behind.
	if _, err := s.CreatePasskey("alice", testCredential(t, "other"), "self-registration"); err == nil {
		t.Fatal("duplicate name was accepted")
	}
}

// TestCredentialMetadataIsBounded: a label and the fields copied from the
// authenticator are stored beside the credential, so each is bounded before it
// reaches the roster.
func TestCredentialMetadataIsBounded(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*Credential)
	}{
		{"label", func(c *Credential) { c.Label = strings.Repeat("x", MaxCredentialLabel+1) }},
		{"transports", func(c *Credential) {
			c.Transport = make([]string, maxCredentialTransports+1)
		}},
		{"transport length", func(c *Credential) {
			c.Transport = []string{strings.Repeat("x", maxCredentialTransport+1)}
		}},
		{"attachment", func(c *Credential) {
			c.Authenticator.Attachment = strings.Repeat("x", maxCredentialAttachment+1)
		}},
		{"attestation", func(c *Credential) {
			c.AttestationType = strings.Repeat("x", maxCredentialAttestation+1)
		}},
	}
	for _, tc := range cases {
		cred := testCredential(t, "laptop")
		tc.mutate(&cred)
		if err := validateCredential(cred); err == nil {
			t.Fatalf("%s: an oversized value was accepted", tc.name)
		}
	}
}

func TestCredentialLabelBound(t *testing.T) {
	t.Parallel()
	if err := ValidateCredentialLabel(strings.Repeat("x", MaxCredentialLabel)); err != nil {
		t.Fatalf("a label at the limit was refused: %v", err)
	}
	if err := ValidateCredentialLabel("  " + strings.Repeat("x", MaxCredentialLabel+1) + "  "); err == nil {
		t.Fatal("an oversized label was accepted")
	}
}

// A label is display text. Renaming a passkey changes what its owner calls it and
// nothing about what signs in: the credential id and the key are untouched.
func TestRenameCredentialChangesOnlyTheLabel(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	pub, _ := pubLine(t)
	alice, err := s.Create("alice", pub, "operator")
	if err != nil {
		t.Fatal(err)
	}
	cred := testCredential(t, "laptop")
	if err := s.AddCredential(alice.Name, cred, "alice"); err != nil {
		t.Fatal(err)
	}

	if err := s.RenameCredential(alice.Name, cred.ID, "  desk key  ", "alice"); err != nil {
		t.Fatal(err)
	}
	creds, err := s.Credentials(alice.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 {
		t.Fatalf("credentials = %d, want 1", len(creds))
	}
	if creds[0].Label != "desk key" {
		t.Fatalf("label = %q, want %q", creds[0].Label, "desk key")
	}
	if string(creds[0].ID) != string(cred.ID) || string(creds[0].PublicKey) != string(cred.PublicKey) {
		t.Fatal("a rename changed the credential itself")
	}

	// An empty label is allowed: the page calls it a passkey with no name.
	if err := s.RenameCredential(alice.Name, cred.ID, "   ", "alice"); err != nil {
		t.Fatal(err)
	}
	if creds, _ = s.Credentials(alice.Name); creds[0].Label != "" {
		t.Fatalf("label = %q, want it cleared", creds[0].Label)
	}

	// The label is capped where it is accepted, not only when a ceremony stores it.
	if err := s.RenameCredential(alice.Name, cred.ID, strings.Repeat("x", MaxCredentialLabel+1), "alice"); err == nil {
		t.Fatal("an over-long label was accepted")
	}

	// An unknown id, or a passkey that belongs to somebody else, is not renamed.
	bobPub, _ := pubLine(t)
	bob, err := s.Create("bob", bobPub, "operator")
	if err != nil {
		t.Fatal(err)
	}
	bobCred := testCredential(t, "bob's phone")
	if err := s.AddCredential(bob.Name, bobCred, "bob"); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameCredential(alice.Name, bobCred.ID, "mine now", "alice"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("renaming another account's passkey = %v, want %v", err, ErrCredentialNotFound)
	}
}

// A passkey that is revoked cannot keep a browser session alive: the session it signed
// in ends with it, including one that is open at the time.
func TestRemoveCredentialEndsItsSessions(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	pub, _ := pubLine(t)
	alice, err := s.Create("alice", pub, "operator")
	if err != nil {
		t.Fatal(err)
	}
	cred := testCredential(t, "laptop")
	if err := s.AddCredential(alice.Name, cred, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sessions(token_hash, user_name, credential_id, created, last_seen, expires)
		VALUES('hash', ?, ?, 0, 0, 0)`, alice.Name, credentialIDString(cred.ID)); err != nil {
		t.Fatal(err)
	}

	if err := s.RemoveCredential(alice.Name, cred.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE credential_id=?`,
		credentialIDString(cred.ID)).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Fatalf("%d session(s) outlived the passkey", sessions)
	}
}

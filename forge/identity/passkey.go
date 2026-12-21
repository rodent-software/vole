package identity

// Passkeys and enrollment invites.
//
// A passkey is the browser counterpart of an SSH key: the authenticator holds
// the private half, Vole stores the public half, and a successful assertion
// resolves to the same account name the SSH handshake produces. An account
// created without an SSH key starts with an invite instead; the invite is a
// one-time bearer secret, stored only as a hash, that lets the account holder
// register their first passkey.
//
// Invites are deliberately short-lived and single-use. An existing passkey or
// SSH key can authorize a new device link, and losing every passkey still has
// the administrator-issued invite as an out-of-band recovery path rather than
// an email reset flow.

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/forge/access"
)

const (
	// DefaultInviteTTL is how long an administrator-issued enrollment link stays
	// usable. Long enough for an administrator to hand it over; short enough that
	// a leaked link is not an indefinite key to the account.
	DefaultInviteTTL = 72 * time.Hour

	// DeviceEnrollTTL is how long a self-service link for adding a passkey on
	// another device stays usable. The person is holding both ends of the handoff,
	// so the link does not need a day to travel.
	DeviceEnrollTTL = 15 * time.Minute

	inviteTokenBytes = 32

	// MaxCredentialLabel bounds the name a person gives a passkey. The label is
	// shown on the account page and stored beside the credential, so it is a
	// label, not prose.
	MaxCredentialLabel = 128

	// Credential fields come from the authenticator and a client, so each is
	// bounded before it reaches a ceremony or the roster. A value that is not a
	// passkey shape is refused rather than stored at whatever size the client
	// chose.
	maxCredentialTransports  = 16
	maxCredentialTransport   = 32
	maxCredentialAttachment  = 32
	maxCredentialAttestation = 64
)

var (
	// ErrInviteInvalid covers missing, expired, used and superseded invites. It
	// is deliberately one error so a page cannot be used to probe which links
	// once existed.
	ErrInviteInvalid = errors.New("identity: invite is invalid or expired")
	// ErrCredentialNotFound covers unknown and retired-account credentials.
	ErrCredentialNotFound = errors.New("identity: no such passkey")
)

// Credential is the public half of a passkey. The field names follow the
// WebAuthn credential shape so the server's ceremony code can convert without a
// second vocabulary.
type Credential struct {
	ID              []byte
	PublicKey       []byte
	AttestationType string
	Transport       []string
	Flags           CredentialFlags
	Authenticator   Authenticator
	Label           string
	Created         time.Time
	LastUsed        time.Time
}

type CredentialFlags struct {
	UserPresent    bool
	UserVerified   bool
	BackupEligible bool
	BackupState    bool
}

type Authenticator struct {
	AAGUID       []byte
	SignCount    uint32
	CloneWarning bool
	Attachment   string
}

// Invite is returned once, when it is created. The Token is the plaintext part
// of the enrollment URL; the database only has its hash.
type Invite struct {
	Token   string
	Expires time.Time
}

// CreatePasskey creates a self-registered account and its first passkey in one
// transaction. The name is fixed when the ceremony begins; the row is only
// written when the authenticator has actually produced a credential, so an
// abandoned registration reserves no name.
func (s *Store) CreatePasskey(name string, cred Credential, actor string) (*Account, error) {
	return s.CreatePasskeyWithRole(name, access.None, cred, actor)
}

// CreatePasskeyWithRole is self-registration with an instance-wide role. The
// role is chosen by instance policy, never by the person registering.
func (s *Store) CreatePasskeyWithRole(name string, role access.Role, cred Credential, actor string) (*Account, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	if err := validateCredential(cred); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	err := s.mutate("identity.create", actor, name, name+" passkey role="+role.String(), func(tx *sql.Tx) error {
		// A passkey is a browser credential, and a bot has no browser sign-in.
		if err := createAccount(tx, name, KindPerson, role, now, nil, nil); err != nil {
			return err
		}
		return insertCredential(tx, name, cred, now)
	})
	if err != nil {
		return nil, err
	}
	return s.Find(name)
}

// CreateWithInvite creates an account with no SSH key and an enrollment invite
// in the same transaction. This is how a browser-only account — somebody who
// files issues but does not push — comes into existence.
func (s *Store) CreateWithInvite(name, actor string, ttl time.Duration) (*Account, *Invite, error) {
	return s.CreateWithInviteRole(name, access.None, actor, ttl)
}

// CreateWithInviteRole creates an account with an instance-wide role and an
// enrollment invite in the same transaction. This is how an invited
// contributor comes into existence without being added to every repository.
func (s *Store) CreateWithInviteRole(name string, role access.Role, actor string, ttl time.Duration) (*Account, *Invite, error) {
	if err := ValidateName(name); err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	token, tokenHash, err := newInviteToken()
	if err != nil {
		return nil, nil, err
	}
	inv := &Invite{Token: token, Expires: now.Add(inviteTTL(ttl))}
	pending := &pendingInvite{tokenHash: tokenHash, expires: inv.Expires, createdBy: actor}
	err = s.mutate("identity.create", actor, name, name+" invite role="+role.String(), func(tx *sql.Tx) error {
		return createAccount(tx, name, KindPerson, role, now, nil, pending)
	})
	if err != nil {
		return nil, nil, err
	}
	a, err := s.Find(name)
	if err != nil {
		return nil, nil, err
	}
	return a, inv, nil
}

// Invite issues a fresh enrollment link for an existing account and supersedes
// any unused link that came before it. The caller chooses the TTL: an
// administrator-issued link uses DefaultInviteTTL, while a link authorized by
// an existing passkey or SSH key uses DeviceEnrollTTL.
func (s *Store) Invite(name, actor string, ttl time.Duration) (*Invite, error) {
	now := time.Now().UTC()
	token, tokenHash, err := newInviteToken()
	if err != nil {
		return nil, err
	}
	inv := &Invite{Token: token, Expires: now.Add(inviteTTL(ttl))}
	pending := &pendingInvite{tokenHash: tokenHash, expires: inv.Expires, createdBy: actor}
	err = s.mutate("identity.invite", actor, name, "expires "+inv.Expires.Format(time.RFC3339), func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		if !a.Active() {
			return fmt.Errorf("identity: %s is retired", a.Name)
		}
		// A bot has no browser sign-in, so an enrollment link would be a credential
		// nobody can use and a secret in the roster for no reason.
		if a.Bot() {
			return fmt.Errorf("identity: %s is a bot account; it signs in with a key, not a browser", a.Name)
		}
		// One live link per account. Marking the old ones used rather than
		// deleting them leaves an audit trail without leaving a usable secret.
		if _, err := tx.Exec(`UPDATE user_invites SET used_at=? WHERE user_name=? AND used_at IS NULL`, now.Unix(), a.Name); err != nil {
			return fmt.Errorf("identity: replace invite: %w", err)
		}
		return insertInvite(tx, a.Name, pending, now)
	})
	if err != nil {
		return nil, err
	}
	return inv, nil
}

// InviteAccount validates an enrollment token without consuming it. The invite
// page uses this to show whose account is being claimed; nothing is changed
// until the passkey ceremony succeeds.
func (s *Store) InviteAccount(token string) (*Account, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrInviteInvalid
	}
	var a Account
	var created int64
	err := s.db.QueryRow(`
SELECT u.name, u.status, u.created
FROM user_invites i JOIN users u ON u.name = i.user_name
WHERE i.token_hash = ? AND i.used_at IS NULL AND i.expires > ? AND u.status = 'active'`,
		hashToken(token), time.Now().UTC().Unix()).
		Scan(&a.Name, &a.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInviteInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("identity: read invite: %w", err)
	}
	a.Created = time.Unix(created, 0).UTC()
	return &a, nil
}

// AcceptInvite consumes an enrollment token and attaches a passkey. The
// conditional update and the credential insert are one transaction, so two
// browsers racing on the same link cannot both claim the account.
func (s *Store) AcceptInvite(token string, cred Credential, actor string) (*Account, error) {
	if err := validateCredential(cred); err != nil {
		return nil, err
	}
	// Resolve once for the audit line; the transaction checks everything again.
	account, err := s.InviteAccount(token)
	if err != nil {
		return nil, err
	}
	if account.Bot() {
		// No link should exist for a bot; refuse rather than spend one if one does.
		return nil, fmt.Errorf("identity: %s is a bot account; it signs in with a key, not a browser", account.Name)
	}
	token = strings.TrimSpace(token)
	now := time.Now().UTC()
	accountName := account.Name
	err = s.mutate("identity.credential-add", actor, accountName, "invite", func(tx *sql.Tx) error {
		var userName string
		var expires int64
		var used sql.NullInt64
		err := tx.QueryRow(`
SELECT i.user_name, i.expires, i.used_at
FROM user_invites i JOIN users u ON u.name = i.user_name
WHERE i.token_hash = ? AND u.status = 'active'`, hashToken(token)).
			Scan(&userName, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInviteInvalid
		}
		if err != nil {
			return fmt.Errorf("identity: read invite: %w", err)
		}
		if used.Valid || expires <= now.Unix() {
			return ErrInviteInvalid
		}
		res, err := tx.Exec(`UPDATE user_invites SET used_at=? WHERE token_hash=? AND used_at IS NULL`, now.Unix(), hashToken(token))
		if err != nil {
			return fmt.Errorf("identity: consume invite: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrInviteInvalid
		}
		// A second live link for the same account must not survive the first
		// successful enrollment.
		if _, err := tx.Exec(`UPDATE user_invites SET used_at=? WHERE user_name=? AND used_at IS NULL`, now.Unix(), userName); err != nil {
			return fmt.Errorf("identity: close sibling invites: %w", err)
		}
		if err := insertCredential(tx, userName, cred, now); err != nil {
			return err
		}
		accountName = userName
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Find(accountName)
}

// AddCredential attaches another passkey to an account that is already logged
// in or already has an SSH key.
func (s *Store) AddCredential(name string, cred Credential, actor string) error {
	if err := validateCredential(cred); err != nil {
		return err
	}
	now := time.Now().UTC()
	return s.mutate("identity.credential-add", actor, name, strings.TrimSpace(cred.Label), func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		if a.Bot() {
			return fmt.Errorf("identity: %s is a bot account; it has no browser sign-in", a.Name)
		}
		if !a.Active() {
			return fmt.Errorf("identity: %s is retired", a.Name)
		}
		return insertCredential(tx, a.Name, cred, now)
	})
}

// Credentials lists an account's passkeys. Retired accounts are included so the
// operator can still see what was registered.
func (s *Store) Credentials(name string) ([]Credential, error) {
	a, err := s.Find(name)
	if err != nil {
		return nil, err
	}
	return s.credentialsFor(a.Name)
}

// FindCredential resolves a credential id to its account. A retired account's
// credential behaves as if it no longer exists.
func (s *Store) FindCredential(credentialID []byte) (*Credential, *Account, error) {
	cred, accountName, err := s.credentialByID(credentialID)
	if err != nil {
		return nil, nil, err
	}
	a, err := s.Find(accountName)
	if err != nil || !a.Active() {
		return nil, nil, ErrCredentialNotFound
	}
	return cred, a, nil
}

// UpdateCredential records an assertion counter and the time the key was last
// used. Counter policy belongs to the ceremony: this layer stores what it is
// given so an authenticator that always reports zero is not locked out.
func (s *Store) UpdateCredential(credentialID []byte, signCount uint32, lastUsed time.Time) error {
	if len(credentialID) == 0 {
		return ErrCredentialNotFound
	}
	res, err := s.db.Exec(`UPDATE user_credentials SET sign_count=?, last_used=? WHERE credential_id=?`,
		int64(signCount), unixOrZero(lastUsed), credentialIDString(credentialID))
	if err != nil {
		return fmt.Errorf("identity: update passkey: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrCredentialNotFound
	}
	return nil
}

// RemoveCredential revokes one passkey. Sessions created by that passkey are
// removed by the foreign key in sessions.
func (s *Store) RemoveCredential(name string, credentialID []byte, actor string) error {
	if len(credentialID) == 0 {
		return ErrCredentialNotFound
	}
	return s.mutate("identity.credential-remove", actor, name, credentialIDString(credentialID), func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		// The sessions table has a cascading foreign key, and this says the same thing
		// on purpose: a passkey that is gone cannot keep a browser session alive,
		// including the one the person is using at this moment.
		if _, err := tx.Exec(`DELETE FROM sessions WHERE credential_id=?`,
			credentialIDString(credentialID)); err != nil {
			return fmt.Errorf("identity: end the sessions of a removed passkey: %w", err)
		}
		res, err := tx.Exec(`DELETE FROM user_credentials WHERE credential_id=? AND user_name=?`,
			credentialIDString(credentialID), a.Name)
		if err != nil {
			return fmt.Errorf("identity: remove passkey: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrCredentialNotFound
		}
		return nil
	})
}

// RenameCredential changes the label on one of an account's passkeys. A label is
// display text, not identity: the credential id is what authenticates, so a rename
// cannot affect signing in, and an empty label is allowed and means "no label".
func (s *Store) RenameCredential(name string, credentialID []byte, label, actor string) error {
	if len(credentialID) == 0 {
		return ErrCredentialNotFound
	}
	label = strings.TrimSpace(label)
	if err := ValidateCredentialLabel(label); err != nil {
		return err
	}
	return s.mutate("identity.credential-rename", actor, name,
		credentialIDString(credentialID)+" "+label, func(tx *sql.Tx) error {
			a, err := findTx(tx, name)
			if err != nil {
				return err
			}
			res, err := tx.Exec(`UPDATE user_credentials SET label=? WHERE credential_id=? AND user_name=?`,
				label, credentialIDString(credentialID), a.Name)
			if err != nil {
				return fmt.Errorf("identity: rename passkey: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrCredentialNotFound
			}
			return nil
		})
}

// ---------- internal ----------

func inviteTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultInviteTTL
	}
	return ttl
}

func newInviteToken() (token, hash string, err error) {
	b := make([]byte, inviteTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("identity: invite token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func validateCredential(c Credential) error {
	if err := ValidateCredentialLabel(c.Label); err != nil {
		return err
	}
	switch {
	case len(c.ID) == 0:
		return errors.New("identity: passkey id is empty")
	case len(c.ID) > 2048:
		return errors.New("identity: passkey id is too long")
	case len(c.PublicKey) == 0:
		return errors.New("identity: passkey public key is empty")
	case len(c.PublicKey) > 8192:
		return errors.New("identity: passkey public key is too long")
	case len(c.AttestationType) > maxCredentialAttestation:
		return fmt.Errorf("identity: passkey attestation type is too long")
	case len(c.Transport) > maxCredentialTransports:
		return fmt.Errorf("identity: passkey has %d transports, limit %d", len(c.Transport), maxCredentialTransports)
	case len(c.Authenticator.Attachment) > maxCredentialAttachment:
		return fmt.Errorf("identity: passkey attachment is too long")
	case len(c.Authenticator.AAGUID) > 256:
		return errors.New("identity: passkey AAGUID is too long")
	}
	for _, transport := range c.Transport {
		if len(transport) > maxCredentialTransport {
			return fmt.Errorf("identity: passkey transport is %d bytes, limit %d", len(transport), maxCredentialTransport)
		}
	}
	return nil
}

// ValidateCredentialLabel checks the label before a ceremony stores it. A label
// is display text, not prose, so it is capped where it is accepted rather than
// only when the finished credential is written.
func ValidateCredentialLabel(label string) error {
	label = strings.TrimSpace(label)
	if len(label) > MaxCredentialLabel {
		return fmt.Errorf("identity: passkey label is %d bytes, limit %d", len(label), MaxCredentialLabel)
	}
	return nil
}

func insertCredential(tx *sql.Tx, name string, cred Credential, now time.Time) error {
	id := credentialIDString(cred.ID)
	var existing string
	err := tx.QueryRow(`SELECT user_name FROM user_credentials WHERE credential_id=?`, id).Scan(&existing)
	if err == nil {
		return errors.New("identity: that passkey is already registered")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("identity: read passkey: %w", err)
	}
	transports, err := json.Marshal(cred.Transport)
	if err != nil {
		return fmt.Errorf("identity: passkey transports: %w", err)
	}
	created := cred.Created
	if created.IsZero() {
		created = now
	}
	_, err = tx.Exec(`INSERT INTO user_credentials(
credential_id, user_name, public_key, attestation_type, transports, flags, aaguid,
sign_count, clone_warning, attachment, label, created, last_used)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, name, cred.PublicKey, cred.AttestationType, string(transports),
		flagsValue(cred.Flags), cred.Authenticator.AAGUID, int64(cred.Authenticator.SignCount),
		boolValue(cred.Authenticator.CloneWarning), cred.Authenticator.Attachment,
		strings.TrimSpace(cred.Label), created.Unix(), unixOrZero(cred.LastUsed))
	if err != nil {
		return fmt.Errorf("identity: add passkey: %w", err)
	}
	return nil
}

const credentialColumns = `credential_id, public_key, attestation_type, transports, flags, aaguid,
sign_count, clone_warning, attachment, label, created, last_used`

func scanCredential(scan func(dest ...any) error) (Credential, error) {
	var (
		cred            Credential
		id, transports  string
		flags           int64
		aaguid          []byte
		signCount       int64
		cloneWarning    int64
		created, last   int64
		credentialLabel string
	)
	if err := scan(&id, &cred.PublicKey, &cred.AttestationType, &transports, &flags, &aaguid,
		&signCount, &cloneWarning, &cred.Authenticator.Attachment, &credentialLabel, &created, &last); err != nil {
		return Credential{}, err
	}
	rawID, err := ParseCredentialID(id)
	if err != nil {
		return Credential{}, fmt.Errorf("identity: stored passkey id: %w", err)
	}
	if transports != "" {
		if err := json.Unmarshal([]byte(transports), &cred.Transport); err != nil {
			return Credential{}, fmt.Errorf("identity: stored passkey transports: %w", err)
		}
	}
	cred.ID = rawID
	cred.Flags = flagsFrom(flags)
	cred.Authenticator.AAGUID = aaguid
	cred.Authenticator.SignCount = uint32(signCount)
	cred.Authenticator.CloneWarning = cloneWarning != 0
	cred.Label = credentialLabel
	cred.Created = time.Unix(created, 0).UTC()
	if last > 0 {
		cred.LastUsed = time.Unix(last, 0).UTC()
	}
	return cred, nil
}

func (s *Store) credentialsFor(name string) ([]Credential, error) {
	rows, err := s.db.Query(`SELECT `+credentialColumns+` FROM user_credentials WHERE user_name=? ORDER BY created, credential_id`, name)
	if err != nil {
		return nil, fmt.Errorf("identity: read passkeys: %w", err)
	}
	defer rows.Close()
	var out []Credential
	for rows.Next() {
		cred, err := scanCredential(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("identity: read passkeys: %w", err)
		}
		out = append(out, cred)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}

func (s *Store) credentialByID(credentialID []byte) (*Credential, string, error) {
	if len(credentialID) == 0 {
		return nil, "", ErrCredentialNotFound
	}
	var accountName string
	var cred Credential
	// Scan the credential columns and the owner in one row, so a credential
	// cannot disappear between two queries.
	row := s.db.QueryRow(`SELECT `+credentialColumns+`, user_name FROM user_credentials WHERE credential_id=?`,
		credentialIDString(credentialID))
	var (
		id, transports, label string
		flags                 int64
		aaguid                []byte
		signCount             int64
		cloneWarning          int64
		created, last         int64
	)
	err := row.Scan(&id, &cred.PublicKey, &cred.AttestationType, &transports, &flags, &aaguid,
		&signCount, &cloneWarning, &cred.Authenticator.Attachment, &label, &created, &last, &accountName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrCredentialNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("identity: read passkey: %w", err)
	}
	rawID, err := ParseCredentialID(id)
	if err != nil {
		return nil, "", fmt.Errorf("identity: stored passkey id: %w", err)
	}
	if transports != "" {
		if err := json.Unmarshal([]byte(transports), &cred.Transport); err != nil {
			return nil, "", fmt.Errorf("identity: stored passkey transports: %w", err)
		}
	}
	cred.ID = rawID
	cred.Flags = flagsFrom(flags)
	cred.Authenticator.AAGUID = aaguid
	cred.Authenticator.SignCount = uint32(signCount)
	cred.Authenticator.CloneWarning = cloneWarning != 0
	cred.Label = label
	cred.Created = time.Unix(created, 0).UTC()
	if last > 0 {
		cred.LastUsed = time.Unix(last, 0).UTC()
	}
	return &cred, accountName, nil
}

// CredentialIDString renders a credential id the way the CLI and URLs carry it.
func CredentialIDString(id []byte) string { return credentialIDString(id) }

func credentialIDString(id []byte) string {
	return base64.RawURLEncoding.EncodeToString(id)
}

// ParseCredentialID accepts the unpadded base64url form Vole prints, and the
// padded form people paste from other tools.
func ParseCredentialID(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty credential id")
	}
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	b, err := base64.URLEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("credential id is not base64url")
	}
	return b, nil
}

const (
	flagUserPresent = 1 << iota
	flagUserVerified
	flagBackupEligible
	flagBackupState
)

func flagsValue(f CredentialFlags) int64 {
	var v int64
	if f.UserPresent {
		v |= flagUserPresent
	}
	if f.UserVerified {
		v |= flagUserVerified
	}
	if f.BackupEligible {
		v |= flagBackupEligible
	}
	if f.BackupState {
		v |= flagBackupState
	}
	return v
}

func flagsFrom(v int64) CredentialFlags {
	return CredentialFlags{
		UserPresent:    v&flagUserPresent != 0,
		UserVerified:   v&flagUserVerified != 0,
		BackupEligible: v&flagBackupEligible != 0,
		BackupState:    v&flagBackupState != 0,
	}
}

func boolValue(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

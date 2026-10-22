// Package identity stores the user roster in git.
//
//	data/system.git
//	  refs/heads/main
//	    users/<ulid>/meta.json
//
// An account has a stable id and a mutable name. The id is what ACL entries and
// approvals refer to, so renaming somebody touches no repository state, and a
// retired name is never handed to a second account — which is what stops a new
// user from inheriting an old one's access and approvals.
//
// The keys anchor the account: the SSH handshake resolves a presented key to an
// account id, and every authorization decision downstream uses that id rather
// than a name somebody chose to type.
//
// Nothing stored here is secret, so the repository can be cloned, copied or put
// under configuration management without leaking anything.
package identity

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/id"
	"golang.org/x/crypto/ssh"
)

const (
	// Ref is the branch of the system repository carrying the roster.
	Ref = "refs/heads/main"
	// Dir is the roster subtree.
	Dir = "users"

	metaName = "/meta.json"
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

// ValidateName reports whether s may be an account name.
func ValidateName(s string) error {
	if !nameRE.MatchString(s) {
		return fmt.Errorf("name %q is not valid: 2-32 characters, lowercase letters, digits, - and _", s)
	}
	return nil
}

type Key struct {
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Line        string `json:"line"`
	Comment     string `json:"comment,omitempty"`
}

type Account struct {
	ID      string
	Name    string
	Status  string // active | retired
	Former  []string
	Keys    []Key
	Created time.Time
}

func (a *Account) Active() bool { return a.Status == "active" }

type meta struct {
	Name    string   `json:"name"`
	Status  string   `json:"status"`
	Created string   `json:"created"`
	Former  []string `json:"former_names,omitempty"`
	Keys    []Key    `json:"keys"`
}

// Snapshot is an immutable view of the roster, swapped atomically so the SSH
// auth callback stays a map lookup.
type Snapshot struct {
	ByID map[string]*Account
	// ByKey maps a key fingerprint to an active account id. Retired accounts are
	// absent, so revoking is immediate.
	ByKey map[string]string
	// ByName maps an active name to its account.
	ByName map[string]*Account
	// Reserved holds every name an account has ever held, including former names
	// and retired accounts. A reserved name is never issued twice.
	Reserved map[string]string

	Count int // active accounts
}

func (s *Snapshot) Lookup(fingerprint string) (string, bool) {
	if s == nil {
		return "", false
	}
	a, ok := s.ByKey[fingerprint]
	return a, ok
}

type Store struct {
	// AuditPath, when set, receives one line per roster change.
	AuditPath string
	repo      *gitx.Repo
	snap      atomic.Pointer[Snapshot]
}

// Init creates the system repository if it is missing.
func Init(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	// -b main so that `git log` in the roster repository shows the roster rather
	// than an unborn master branch.
	if out, err := exec.Command("git", "init", "--bare", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("identity: git init --bare %s: %w: %s", dir, err, out)
	}
	return nil
}

// Open loads the roster. An empty roster is valid: it means nobody can write yet.
// A roster that does not parse is a hard error, because booting with a partial
// roster would silently change who can authenticate.
func Open(dir string) (*Store, error) {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if _, err := os.Stat(dir); err != nil {
			return nil, fmt.Errorf("identity: %s is missing; run vole init", dir)
		}
	}
	s := &Store{repo: gitx.Open(dir)}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Snapshot() *Snapshot { return s.snap.Load() }

// Dir is the system repository's path.
func (s *Store) Dir() string { return s.repo.Dir }

// Reload re-reads the roster, keeping the previous snapshot if the new one does
// not parse: a half-finished edit must not lock everybody out.
func (s *Store) Reload() error {
	commit, err := s.repo.RevParse(Ref)
	if err != nil {
		return err
	}
	files := map[string][]byte{}
	if commit != "" {
		files, err = s.repo.FlatTree(commit)
		if err != nil {
			return err
		}
	}
	snap, err := parse(files)
	if err != nil {
		return err
	}
	s.snap.Store(snap)
	return nil
}

func parse(files map[string][]byte) (*Snapshot, error) {
	snap := &Snapshot{
		ByID:     map[string]*Account{},
		ByKey:    map[string]string{},
		ByName:   map[string]*Account{},
		Reserved: map[string]string{},
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		if strings.HasPrefix(p, Dir+"/") && strings.HasSuffix(p, metaName) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		accountID := strings.TrimSuffix(strings.TrimPrefix(path, Dir+"/"), metaName)
		if strings.Contains(accountID, "/") || !id.Valid(accountID) {
			return nil, fmt.Errorf("identity: %s: %q is not a valid account id", path, accountID)
		}
		var m meta
		dec := json.NewDecoder(strings.NewReader(string(files[path])))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("identity: %s: %w", path, err)
		}
		if err := ValidateName(m.Name); err != nil {
			return nil, fmt.Errorf("identity: %s: %w", path, err)
		}
		switch m.Status {
		case "":
			m.Status = "active"
		case "active", "retired":
		default:
			return nil, fmt.Errorf("identity: %s: status must be active or retired", path)
		}
		created, err := time.Parse(time.RFC3339, m.Created)
		if err != nil {
			return nil, fmt.Errorf("identity: %s: created must be RFC3339: %w", path, err)
		}
		a := &Account{ID: accountID, Name: m.Name, Status: m.Status, Former: m.Former, Keys: m.Keys, Created: created.UTC()}
		if a.Active() {
			snap.ByName[a.Name] = a
			snap.Count++
		}
		for _, n := range append([]string{a.Name}, a.Former...) {
			if other, taken := snap.Reserved[n]; taken && other != a.ID {
				return nil, fmt.Errorf("identity: the name %q is claimed by both %s and %s", n, other, a.ID)
			}
			snap.Reserved[n] = a.ID
		}
		for _, k := range a.Keys {
			if other, ok := snap.ByKey[k.Fingerprint]; ok && other != a.ID {
				return nil, fmt.Errorf("identity: key %s appears under both %s and %s", k.Fingerprint, other, a.ID)
			}
			if a.Active() {
				snap.ByKey[k.Fingerprint] = a.ID
			}
		}
		sort.Slice(a.Keys, func(i, j int) bool { return a.Keys[i].Fingerprint < a.Keys[j].Fingerprint })
		snap.ByID[a.ID] = a
	}
	return snap, nil
}

// Lookup resolves a key fingerprint to an active account id and name.
func (s *Store) Lookup(fingerprint string) (accountID, name string, ok bool) {
	a, ok := s.Snapshot().ByID[s.Snapshot().ByKey[fingerprint]]
	if !ok {
		return "", "", false
	}
	return a.ID, a.Name, true
}

// ResolveID maps a name to an active account id.
func (s *Store) ResolveID(name string) (string, bool) {
	a, ok := s.Snapshot().ByName[name]
	if !ok {
		return "", false
	}
	return a.ID, true
}

// Name returns the display name for an account id, or the id itself when the
// account is unknown.
func (s *Store) Name(accountID string) string {
	if a, ok := s.Snapshot().ByID[accountID]; ok {
		return a.Name
	}
	return accountID
}

// Find resolves an id, an active name, a former name or a retired name.
func (s *Store) Find(idOrName string) (*Account, error) {
	snap := s.Snapshot()
	if a, ok := snap.ByID[idOrName]; ok {
		return a, nil
	}
	if a, ok := snap.ByName[idOrName]; ok {
		return a, nil
	}
	if owner, ok := snap.Reserved[idOrName]; ok {
		if a, ok := snap.ByID[owner]; ok {
			return a, nil
		}
	}
	return nil, fmt.Errorf("identity: no account %q", idOrName)
}

// All returns every account, active first, then by name.
func (s *Store) All() []*Account {
	snap := s.Snapshot()
	out := make([]*Account, 0, len(snap.ByID))
	for _, a := range snap.ByID {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active() != out[j].Active() {
			return out[i].Active()
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ---------- mutations ----------
//
// Every change is one commit on the system repository, so `git log users'`
// answers who changed what and when without a separate audit trail.

func (s *Store) update(message, actor string, mutate func(files map[string][]byte, snap *Snapshot) error) error {
	_, err := gitx.CommitFiles(s.repo, Ref, func(files map[string][]byte) error {
		snap, err := parse(files)
		if err != nil {
			return err
		}
		return mutate(files, snap)
	}, message, actor)
	if err != nil {
		return err
	}
	return s.Reload()
}

// Create adds an account with a fresh id and no keys.
func (s *Store) Create(name, actor string) (*Account, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	var created *Account
	err := s.update("user: create "+name, actor, func(files map[string][]byte, snap *Snapshot) error {
		if owner, taken := snap.Reserved[name]; taken {
			return fmt.Errorf("identity: the name %q belongs to %s and cannot be reused; a retired or former name is never handed out twice", name, owner)
		}
		now := time.Now().UTC()
		accountID, err := id.New(now)
		if err != nil {
			return err
		}
		a := &Account{ID: accountID, Name: name, Status: "active", Created: now}
		raw, err := marshal(a)
		if err != nil {
			return err
		}
		files[Dir+"/"+accountID+metaName] = raw
		created = a
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.audit("identity.create", created.ID, created.Name)
	return created, nil
}

// Rename changes the name on an account. The old name stays reserved forever, so
// nobody can inherit it later.
func (s *Store) Rename(idOrName, newName, actor string) (*Account, error) {
	if err := ValidateName(newName); err != nil {
		return nil, err
	}
	var renamed *Account
	err := s.update("user: rename "+idOrName+" to "+newName, actor, func(files map[string][]byte, snap *Snapshot) error {
		a, err := find(snap, idOrName)
		if err != nil {
			return err
		}
		if a.Name == newName {
			return fmt.Errorf("identity: %s is already called %q", a.ID, newName)
		}
		if owner, taken := snap.Reserved[newName]; taken && owner != a.ID {
			return fmt.Errorf("identity: the name %q belongs to %s and cannot be reused", newName, owner)
		}
		a.Former = append(append([]string{}, a.Former...), a.Name)
		a.Name = newName
		raw, err := marshal(a)
		if err != nil {
			return err
		}
		files[Dir+"/"+a.ID+metaName] = raw
		renamed = a
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.audit("identity.rename", renamed.ID, renamed.Name)
	return renamed, nil
}

// Retire disables an account. Its keys stop authenticating at the next reload and
// its name is never reissued.
func (s *Store) Retire(idOrName, actor string) (*Account, error) {
	var retired *Account
	err := s.update("user: retire "+idOrName, actor, func(files map[string][]byte, snap *Snapshot) error {
		a, err := find(snap, idOrName)
		if err != nil {
			return err
		}
		a.Status = "retired"
		raw, err := marshal(a)
		if err != nil {
			return err
		}
		files[Dir+"/"+a.ID+metaName] = raw
		retired = a
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.audit("identity.retire", retired.ID, retired.Name)
	return retired, nil
}

// AddKey attaches an authorized_keys line to an account and returns its
// fingerprint.
func (s *Store) AddKey(idOrName, authorizedKey, actor string) (string, error) {
	line := strings.TrimSpace(authorizedKey)
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return "", fmt.Errorf("identity: not an SSH public key: %w", err)
	}
	fp := ssh.FingerprintSHA256(pub)
	err = s.update("user: add key "+fp, actor, func(files map[string][]byte, snap *Snapshot) error {
		a, err := find(snap, idOrName)
		if err != nil {
			return err
		}
		if owner, taken := snap.ByKey[fp]; taken && owner != a.ID {
			return fmt.Errorf("identity: that key is already registered to %s", owner)
		}
		for _, k := range a.Keys {
			if k.Fingerprint == fp {
				return fmt.Errorf("identity: %s already has that key", a.Name)
			}
		}
		a.Keys = append(a.Keys, Key{Fingerprint: fp, Type: pub.Type(), Line: line, Comment: comment})
		raw, err := marshal(a)
		if err != nil {
			return err
		}
		files[Dir+"/"+a.ID+metaName] = raw
		return nil
	})
	if err != nil {
		return "", err
	}
	s.audit("identity.add-key", idOrName, fp+" "+comment)
	return fp, nil
}

// RemoveKey revokes one key. An exact fingerprint or a unique prefix is accepted.
func (s *Store) RemoveKey(idOrName, fingerprint, actor string) error {
	err := s.update("user: remove key "+fingerprint, actor, func(files map[string][]byte, snap *Snapshot) error {
		a, err := find(snap, idOrName)
		if err != nil {
			return err
		}
		var kept []Key
		found := 0
		for _, k := range a.Keys {
			if k.Fingerprint == fingerprint || strings.HasPrefix(k.Fingerprint, fingerprint) {
				found++
				continue
			}
			kept = append(kept, k)
		}
		switch {
		case found == 0:
			return fmt.Errorf("identity: %s has no key %s", a.Name, fingerprint)
		case found > 1:
			return fmt.Errorf("identity: %q matches %d keys of %s; give more of the fingerprint", fingerprint, found, a.Name)
		}
		a.Keys = kept
		raw, err := marshal(a)
		if err != nil {
			return err
		}
		files[Dir+"/"+a.ID+metaName] = raw
		return nil
	})
	if err != nil {
		return err
	}
	s.audit("identity.remove-key", idOrName, fingerprint)
	return nil
}

func find(snap *Snapshot, idOrName string) (*Account, error) {
	if a, ok := snap.ByID[idOrName]; ok {
		return a, nil
	}
	if a, ok := snap.ByName[idOrName]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("identity: no active account %q", idOrName)
}

func marshal(a *Account) ([]byte, error) {
	b, err := json.MarshalIndent(meta{
		Name:    a.Name,
		Status:  a.Status,
		Created: a.Created.UTC().Format(time.RFC3339),
		Former:  a.Former,
		Keys:    a.Keys,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// audit appends one line describing a roster change. The git history is the real
// record; this is for operators grepping one file.
func (s *Store) audit(action, account, detail string) {
	if s.AuditPath == "" {
		return
	}
	f, err := os.OpenFile(s.AuditPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s\t%s\t%s\t%s\n", time.Now().UTC().Format(time.RFC3339), action, account, detail)
	f.Close()
}

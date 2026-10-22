// Package identity is the instance's user roster: one file of SSH public keys
// per user, in a trusted-keys directory.
//
//	data/trusted_keys/keenan.keys    # one authorized_keys line per device
//
// This is the same shape sshd uses for AuthorizedKeysFile, so the tools people
// already reach for work here: ssh-keygen -lf, ansible, rsync, an editor. Nothing
// stored is secret, which is what lets the directory be copied or put under
// configuration management without leaking anything.
//
// Adds are appends, so two processes cannot lose each other's writes. Removes are
// read-modify-rename and assume a single operator, which is the deployment this
// is built for.
package identity

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	keysSuffix = ".keys"
	header     = "# vole: SSH public keys for %s, one per device (authorized_keys format).\n"
)

type User struct {
	Name string
	Keys []Key
}

type Key struct {
	Fingerprint string
	Type        string
	Comment     string
	Line        string
}

// Snapshot is an immutable view of the roster, swapped atomically so the SSH
// auth callback is a map lookup rather than a file read.
type Snapshot struct {
	Users         map[string]*User
	ByFingerprint map[string]string
}

func (s *Snapshot) Lookup(fingerprint string) (string, bool) {
	if s == nil {
		return "", false
	}
	name, ok := s.ByFingerprint[fingerprint]
	return name, ok
}

func (s *Snapshot) Names() []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(s.Users))
	for n := range s.Users {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

type Store struct {
	Dir string
	// AuditPath, when set, receives one line per key change: the audit trail a
	// git-backed roster used to provide for free.
	AuditPath string
	snap      atomic.Pointer[Snapshot]
	mu        sync.Mutex
}

// Init creates the trusted-keys directory if it is missing.
func Init(dir string) error { return os.MkdirAll(dir, 0o755) }

// Open loads the roster. An unreadable or unparsable file is a hard error:
// booting with a partial roster would silently change who can authenticate.
func Open(dir string) (*Store, error) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("identity: %s is missing; run vole init", dir)
	}
	s := &Store{Dir: dir}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Reload() error {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return err
	}
	snap := &Snapshot{Users: map[string]*User{}, ByFingerprint: map[string]string{}}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), keysSuffix) {
			continue
		}
		name := strings.TrimSuffix(e.Name(), keysSuffix)
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if err := ValidateName(name); err != nil {
			return fmt.Errorf("identity: file %q: %w", e.Name(), err)
		}
		data, err := os.ReadFile(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			return err
		}
		u := &User{Name: name}
		for i, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
			if err != nil {
				return fmt.Errorf("identity: %s line %d: %w", e.Name(), i+1, err)
			}
			fp := ssh.FingerprintSHA256(pub)
			if owner, ok := snap.ByFingerprint[fp]; ok {
				return fmt.Errorf("identity: key %s appears under both %s and %s", fp, owner, name)
			}
			u.Keys = append(u.Keys, Key{
				Fingerprint: fp,
				Type:        pub.Type(),
				Comment:     comment,
				Line:        line,
			})
			snap.ByFingerprint[fp] = name
		}
		sort.Slice(u.Keys, func(i, j int) bool { return u.Keys[i].Fingerprint < u.Keys[j].Fingerprint })
		snap.Users[name] = u
	}
	s.snap.Store(snap)
	return nil
}

func (s *Store) Snapshot() *Snapshot { return s.snap.Load() }

func (s *Store) Lookup(fingerprint string) (string, bool) {
	return s.Snapshot().Lookup(fingerprint)
}

func ValidateName(name string) error {
	if len(name) < 2 || len(name) > 32 {
		return fmt.Errorf("username must be 2-32 characters")
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return fmt.Errorf("username may only contain lowercase letters, digits, dash and underscore")
	}
	return nil
}

func (s *Store) path(name string) string { return filepath.Join(s.Dir, name+keysSuffix) }

// Create adds an empty key file: a user who exists but cannot authenticate yet.
func (s *Store) Create(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if _, ok := s.Snapshot().Users[name]; ok {
		return fmt.Errorf("identity: user %q already exists", name)
	}
	f, err := os.OpenFile(s.path(name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("identity: user %q already exists", name)
		}
		return err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, header, name); err != nil {
		return err
	}
	s.audit("identity.create", name, "")
	return s.Reload()
}

// AddKey registers an SSH public key for a user and returns its fingerprint.
// The write is an append, so it cannot lose a concurrent add.
func (s *Store) AddKey(name, authorizedKey, actor string) (string, error) {
	line := strings.TrimSpace(authorizedKey)
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return "", fmt.Errorf("identity: not an SSH public key: %w", err)
	}
	fp := ssh.FingerprintSHA256(pub)
	if owner, ok := s.Lookup(fp); ok {
		return "", fmt.Errorf("identity: that key is already registered to %s", owner)
	}
	if _, ok := s.Snapshot().Users[name]; !ok {
		return "", fmt.Errorf("identity: no such user %q", name)
	}

	f, err := os.OpenFile(s.path(name), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	if _, err := fmt.Fprintf(f, "%s\n", line); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	s.audit("identity.add-key", name, fp+" "+comment)
	if err := s.Reload(); err != nil {
		return "", err
	}
	return fp, nil
}

// RemoveKey revokes a key by rewriting the file without it. Read-modify-rename,
// so it assumes a single operator process.
func (s *Store) RemoveKey(name, fingerprint, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	u, ok := s.Snapshot().Users[name]
	if !ok {
		return fmt.Errorf("identity: no such user %q", name)
	}
	found := false
	for _, k := range u.Keys {
		if k.Fingerprint == fingerprint {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("identity: %s has no key %s", name, fingerprint)
	}

	p := s.path(name)
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	var kept []string
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			continue
		case strings.HasPrefix(trimmed, "#"):
			kept = append(kept, line)
		default:
			pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(trimmed))
			if err != nil {
				return fmt.Errorf("identity: %s: %w", p, err)
			}
			if ssh.FingerprintSHA256(pub) != fingerprint {
				kept = append(kept, line)
			}
		}
	}
	if err := writeAtomic(p, strings.Join(kept, "\n")+"\n"); err != nil {
		return err
	}
	s.audit("identity.remove-key", name, fingerprint)
	return s.Reload()
}

// writeAtomic replaces path via a temp file in the same directory, so a reader
// never observes a half-written roster.
func writeAtomic(path, content string) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".vole-keys-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// audit appends one line describing a roster change. Best effort: failing to
// write the log must not fail an otherwise valid key change.
func (s *Store) audit(action, user, detail string) {
	if s.AuditPath == "" {
		return
	}
	f, err := os.OpenFile(s.AuditPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s\t%s\t%s\t%s\n",
		time.Now().UTC().Format(time.RFC3339), action, user, detail)
	f.Close()
}

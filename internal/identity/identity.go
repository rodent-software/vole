// Package identity keeps the instance's user roster in git, inside a dedicated
// system repository.
//
// The directory listing is the table: users/<name>/keys/<hex>.pub. Everything
// stored here is public material, so a copy of the system repo is a complete
// backup that leaks nothing. Writes are compare-and-swap commits; reads come
// from an in-memory snapshot refreshed when the ref moves, because the SSH auth
// callback is on the hot path and must be a map lookup, not a git invocation.
//
// The roster lives on refs/heads/main on purpose. A custom namespace such as
// refs/vole/users is invisible to a plain `git clone`, which only mirrors
// refs/heads/*, so the obvious backup command would have silently produced an
// instance with no users. The system repo is never pushed to by clients, so it
// gains nothing from a reserved namespace.
package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/internal/gitx"
)

const (
	UsersRef = "refs/heads/main"
	usersDir = "users"
	metaFile = "meta.json"
	keysDir  = "keys"
	maxCAS   = 64
	DirName  = "system.git"
)

type User struct {
	Name     string
	ID       string
	Created  time.Time
	Disabled bool
	Keys     []Key
}

type Key struct {
	Fingerprint string // ssh.FingerprintSHA256 of the key
	Type        string
	Comment     string
	Line        string // authorized_keys-format line
	Added       time.Time
}

// Snapshot is an immutable view of the roster, swapped atomically.
type Snapshot struct {
	Users         map[string]*User
	ByFingerprint map[string]string
	SHA           string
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
	Dir  string
	Git  *gitx.Repo
	snap atomic.Pointer[Snapshot]
	mu   sync.Mutex // serialises local writers
}

// Init creates the system repo with an empty roster.
func Init(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := gitx.InitBare(dir, "main"); err != nil {
		return err
	}
	s, err := Open(dir)
	if err != nil {
		return err
	}
	return s.writeTree(map[string][]byte{
		usersDir + "/.keep": []byte("the users tree: one directory per user\n"),
	}, "users: initialise empty roster", "vole")
}

// Open loads an existing system repo. A missing or unreadable roster is a hard
// error: booting with an empty roster would silently mean "nobody can
// authenticate", and the diagnosis would happen at an inconvenient hour.
func Open(dir string) (*Store, error) {
	g := gitx.Open(dir)
	if !g.Exists() {
		return nil, fmt.Errorf("identity: %s is missing; run vole init", dir)
	}
	s := &Store{Dir: dir, Git: g}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload re-reads the roster from the ref.
func (s *Store) Reload() error {
	sha, err := s.Git.RevParseRaw(UsersRef)
	if err != nil {
		return err
	}
	snap := &Snapshot{Users: map[string]*User{}, ByFingerprint: map[string]string{}, SHA: sha}
	if sha == "" {
		s.snap.Store(snap)
		return nil
	}
	// A ref pointing at anything but a commit means the roster is corrupt. Left
	// unchecked, `ls-tree` on a blob prints nothing and the instance would boot
	// with an empty roster — meaning nobody can authenticate.
	typ, err := s.Git.ObjectType(sha)
	if err != nil {
		return fmt.Errorf("identity: read %s: %w", UsersRef, err)
	}
	if typ != "commit" {
		return fmt.Errorf("identity: %s points at a %s, want a commit", UsersRef, typ)
	}
	entries, err := s.Git.LsTreeR(sha)
	if err != nil {
		return fmt.Errorf("identity: read roster: %w", err)
	}
	for _, e := range entries {
		if e.Type != "blob" || !strings.HasSuffix(e.Name, ".pub") {
			continue
		}
		name := userNameFromPath(e.Name)
		if name == "" {
			continue
		}
		data, err := s.Git.BlobBySHA(e.SHA)
		if err != nil {
			return fmt.Errorf("identity: read key %s: %w", e.Name, err)
		}
		pub, comment, _, rest, err := ssh.ParseAuthorizedKey(data)
		if err != nil {
			return fmt.Errorf("identity: %s: unparsable key: %w", e.Name, err)
		}
		_ = rest
		u := snap.Users[name]
		if u == nil {
			u = &User{Name: name}
			snap.Users[name] = u
		}
		fp := ssh.FingerprintSHA256(pub)
		u.Keys = append(u.Keys, Key{
			Fingerprint: fp,
			Type:        pub.Type(),
			Comment:     comment,
			Line:        strings.TrimSpace(string(data)),
		})
		snap.ByFingerprint[fp] = name
	}
	// Metadata files.
	for _, e := range entries {
		if e.Type != "blob" || !strings.HasSuffix(e.Name, "/"+metaFile) {
			continue
		}
		name := userNameFromPath(e.Name)
		if name == "" {
			continue
		}
		data, err := s.Git.BlobBySHA(e.SHA)
		if err != nil {
			return err
		}
		var m struct {
			ID       string    `json:"id"`
			Created  time.Time `json:"created"`
			Disabled bool      `json:"disabled"`
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("identity: %s/%s: %w", name, metaFile, err)
		}
		u := snap.Users[name]
		if u == nil {
			u = &User{Name: name}
			snap.Users[name] = u
		}
		u.ID, u.Created, u.Disabled = m.ID, m.Created, m.Disabled
	}
	// Order keys for stable output.
	for _, u := range snap.Users {
		sort.Slice(u.Keys, func(i, j int) bool { return u.Keys[i].Fingerprint < u.Keys[j].Fingerprint })
	}
	s.snap.Store(snap)
	return nil
}

// Snapshot returns the current roster view. Cheap and lock-free.
func (s *Store) Snapshot() *Snapshot { return s.snap.Load() }

// Lookup resolves a key fingerprint to a username.
func (s *Store) Lookup(fingerprint string) (string, bool) {
	name, ok := s.Snapshot().Lookup(fingerprint)
	if !ok {
		return "", false
	}
	if u, ok := s.Snapshot().Users[name]; ok && u.Disabled {
		return "", false
	}
	return name, true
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

// Create adds a user with no keys. They cannot authenticate until a key is
// added, which is the intended order of operations.
func (s *Store) Create(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if _, ok := s.Snapshot().Users[name]; ok {
		return fmt.Errorf("identity: user %q already exists", name)
	}
	id, err := randomID()
	if err != nil {
		return err
	}
	meta, err := json.MarshalIndent(struct {
		ID       string    `json:"id"`
		Created  time.Time `json:"created"`
		Disabled bool      `json:"disabled"`
	}{id, time.Now().UTC(), false}, "", "  ")
	if err != nil {
		return err
	}
	return s.apply(func(files map[string][]byte) error {
		files[fmt.Sprintf("%s/%s/%s", usersDir, name, metaFile)] = append(meta, '\n')
		return nil
	}, fmt.Sprintf("users: create %s", name), "vole")
}

// AddKey registers an SSH public key for a user and returns its fingerprint.
func (s *Store) AddKey(name, authorizedKey, addedBy string) (string, error) {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(authorizedKey)))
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
	line := strings.TrimSpace(authorizedKey) + "\n"
	path := fmt.Sprintf("%s/%s/%s/%s.pub", usersDir, name, keysDir, keyFileName(pub))
	err = s.apply(func(files map[string][]byte) error {
		files[path] = []byte(line)
		return nil
	}, fmt.Sprintf("users: add key for %s (%s)", name, fp), addedBy)
	if err != nil {
		return "", err
	}
	return fp, nil
}

// RemoveKey revokes a key. Recovery is an operator adding a new key, which is
// why there is no reset flow to build.
func (s *Store) RemoveKey(name, fingerprint, removedBy string) error {
	u, ok := s.Snapshot().Users[name]
	if !ok {
		return fmt.Errorf("identity: no such user %q", name)
	}
	var target *Key
	for i := range u.Keys {
		if u.Keys[i].Fingerprint == fingerprint {
			target = &u.Keys[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("identity: %s has no key %s", name, fingerprint)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(target.Line))
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/%s/%s/%s.pub", usersDir, name, keysDir, keyFileName(pub))
	return s.apply(func(files map[string][]byte) error {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("identity: key file vanished: %s", path)
		}
		delete(files, path)
		return nil
	}, fmt.Sprintf("users: revoke key for %s (%s)", name, fingerprint), removedBy)
}

// apply is the single write path: read the tree, mutate a flat path map, write
// it back with a compare-and-swap ref update, then refresh the snapshot.
func (s *Store) apply(mutate func(map[string][]byte) error, message, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// The read, the mutation and the compare must all see the same ref value.
	// Reading the tree once outside this loop and then CAS-ing against a fresh
	// old value silently discards a concurrent writer's commit, because the CAS
	// succeeds while the tree content is stale.
	var lastErr error
	for attempt := 0; attempt < maxCAS; attempt++ {
		old, err := s.Git.RevParseRaw(UsersRef)
		if err != nil {
			return err
		}
		files, err := s.readFlat(old)
		if err != nil {
			return err
		}
		if err := mutate(files); err != nil {
			return err
		}
		tree, err := buildTree(s.Git, files)
		if err != nil {
			return err
		}
		commit, err := s.Git.CommitTree(tree, old, withActor(message, actor))
		if err != nil {
			return err
		}
		ok, err := s.Git.UpdateRefCAS(UsersRef, commit, old)
		if err != nil {
			return err
		}
		if ok {
			return s.Reload()
		}
		lastErr = fmt.Errorf("identity: lost %d ref race(s)", attempt+1)
		time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
	}
	return lastErr
}

func (s *Store) readFlat(sha string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if sha == "" {
		return out, nil
	}
	if typ, err := s.Git.ObjectType(sha); err != nil {
		return nil, err
	} else if typ != "commit" {
		return nil, fmt.Errorf("identity: %s points at a %s, want a commit", UsersRef, typ)
	}
	entries, err := s.Git.LsTreeR(sha)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		data, err := s.Git.BlobBySHA(e.SHA)
		if err != nil {
			return nil, err
		}
		out[e.Name] = data
	}
	return out, nil
}

// writeTree is the one-shot path used by Init, where the ref cannot exist yet.
func (s *Store) writeTree(files map[string][]byte, message, actor string) error {
	tree, err := buildTree(s.Git, files)
	if err != nil {
		return err
	}
	commit, err := s.Git.CommitTree(tree, "", withActor(message, actor))
	if err != nil {
		return err
	}
	_, err = s.Git.UpdateRefCAS(UsersRef, commit, "")
	return err
}

func withActor(message, actor string) string {
	if strings.TrimSpace(actor) == "" {
		actor = "unknown"
	}
	return message + "\n\nBy: " + actor
}

// buildTree writes a nested tree from flat paths.
func buildTree(g *gitx.Repo, files map[string][]byte) (string, error) {
	var entries []gitx.Entry
	dirs := map[string]map[string][]byte{}
	for path, content := range files {
		parts := strings.SplitN(path, "/", 2)
		if len(parts) == 1 {
			blob, err := g.HashObject(content)
			if err != nil {
				return "", err
			}
			entries = append(entries, gitx.Entry{Mode: "100644", Type: "blob", SHA: blob, Name: parts[0]})
			continue
		}
		if dirs[parts[0]] == nil {
			dirs[parts[0]] = map[string][]byte{}
		}
		dirs[parts[0]][parts[1]] = content
	}
	for name, sub := range dirs {
		sha, err := buildTree(g, sub)
		if err != nil {
			return "", err
		}
		entries = append(entries, gitx.Entry{Mode: "040000", Type: "tree", SHA: sha, Name: name})
	}
	return g.MkTree(entries)
}

// keyFileName derives a filesystem-safe name from the key itself. The filename
// is only an address; the .pub content stays authoritative.
func keyFileName(pub ssh.PublicKey) string {
	sum := sha256.Sum256(pub.Marshal())
	return hex.EncodeToString(sum[:])
}

// userNameFromPath extracts the user from "users/<name>/...".
func userNameFromPath(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) < 3 || parts[0] != usersDir {
		return ""
	}
	return parts[1]
}

func randomID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// KeyDir is where a user's keys live inside the tree.
func KeyDir(name string) string { return filepath.Join(usersDir, name, keysDir) }

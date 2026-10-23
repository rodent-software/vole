// Package repo owns the on-disk bare-repo store and the metadata refs that live
// inside each repository.
package repo

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/gitx"
)

const (
	ACLRef      = "refs/vole/acl"
	ACLPath     = "acl.json"
	idFile      = "vole-id"
	descFile    = "description"
	maxCASRetry = 32
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// ValidateName enforces a repo naming scheme that is safe as a directory name
// and as a URL path segment.
func ValidateName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid repo name %q: use lowercase letters, digits, dot, dash or underscore, starting with a letter or digit (max 63)", name)
	}
	if strings.HasSuffix(name, ".git") {
		return fmt.Errorf("invalid repo name %q: drop the .git suffix", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("invalid repo name %q", name)
	}
	return nil
}

type Store struct {
	Root    string
	BinPath string
	// MaxInputBytes is written into each repo as git's receive.maxInputSize, so
	// git enforces the push cap on every transport instead of the proxy
	// buffering to count bytes.
	MaxInputBytes int64
}

func New(root, binPath string) *Store { return &Store{Root: root, BinPath: binPath} }

// Meta is a repository's identity plus the facts the web layer needs.
type Meta struct {
	ID            string
	Name          string
	Dir           string
	Created       time.Time
	Description   string
	DefaultBranch string
}

func (s *Store) path(name string) string { return filepath.Join(s.Root, name+".git") }

// Create initialises a bare repo, stamps it with a stable id and seeds its ACL
// so the creator is admin.
func (s *Store) Create(name, owner, description string) (*Meta, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	dir := s.path(name)
	if _, err := os.Stat(dir); err == nil {
		return nil, fmt.Errorf("repo %q already exists", name)
	}
	if err := gitx.InitBare(dir, "main"); err != nil {
		return nil, err
	}
	g := gitx.Open(dir)
	if s.MaxInputBytes > 0 {
		if err := g.SetConfig("receive.maxInputSize", strconv.FormatInt(s.MaxInputBytes, 10)); err != nil {
			return nil, err
		}
	}
	// http-backend refuses receive-pack unless told otherwise; our own hook is
	// the actual gate, and HTTP writes are refused in the transport anyway.
	if err := g.SetConfig("http.receivepack", "false"); err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, idFile), []byte(id+"\n"), 0o644); err != nil {
		return nil, err
	}
	if description != "" {
		if err := os.WriteFile(filepath.Join(dir, descFile), []byte(description+"\n"), 0o644); err != nil {
			return nil, err
		}
	}
	m := &Meta{ID: id, Name: name, Dir: dir, Created: time.Now().UTC(), Description: description, DefaultBranch: "main"}
	if err := m.SetACL(acl.Empty(owner), owner); err != nil {
		return nil, err
	}
	if err := s.InstallHooks(m.Dir); err != nil {
		return nil, err
	}
	return m, nil
}

// Open loads a repo by name, returning an error if it is not a Vole repo.
func (s *Store) Open(name string) (*Meta, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	dir := s.path(name)
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil, os.ErrNotExist
	}
	idb, err := os.ReadFile(filepath.Join(dir, idFile))
	if err != nil {
		return nil, fmt.Errorf("repo %q is not a Vole repository (no %s)", name, idFile)
	}
	m := &Meta{ID: strings.TrimSpace(string(idb)), Name: name, Dir: dir, DefaultBranch: "main"}
	if st, err := os.Stat(dir); err == nil {
		m.Created = st.ModTime().UTC()
	}
	if b, err := os.ReadFile(filepath.Join(dir, descFile)); err == nil {
		m.Description = strings.TrimSpace(string(b))
	}
	if br := gitx.Open(dir).Symref(); br != "" {
		m.DefaultBranch = br
	}
	return m, nil
}

// List returns every repo in the store, sorted by name.
func (s *Store) List() ([]*Meta, error) {
	ents, err := os.ReadDir(s.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*Meta
	for _, e := range ents {
		if !e.IsDir() || !strings.HasSuffix(e.Name(), ".git") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".git")
		m, err := s.Open(name)
		if err != nil {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Store) Rename(oldName, newName string) error {
	if err := ValidateName(newName); err != nil {
		return err
	}
	oldDir, newDir := s.path(oldName), s.path(newName)
	if _, err := os.Stat(newDir); err == nil {
		return fmt.Errorf("repo %q already exists", newName)
	}
	if _, err := os.Stat(oldDir); err != nil {
		return fmt.Errorf("repo %q not found", oldName)
	}
	if err := os.Rename(oldDir, newDir); err != nil {
		return err
	}
	// The clone URL changed, so the hooks must still point at a valid binary.
	return s.InstallHooks(newDir)
}

func (s *Store) Delete(name string) error {
	dir := s.path(name)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("repo %q not found", name)
	}
	return os.RemoveAll(dir)
}

func (m *Meta) Git() *gitx.Repo { return gitx.Open(m.Dir) }

// ACL reads the repo's access rules from refs/vole/acl. A repo with no ACL ref
// gets a deny-by-default ACL with no principals.
func (m *Meta) ACL() (*acl.ACL, error) {
	g := m.Git()
	commit, err := g.RevParse(ACLRef)
	if err != nil {
		return nil, err
	}
	if commit == "" {
		return acl.Empty(""), nil
	}
	data, err := g.BlobAt(commit, ACLPath)
	if err != nil {
		return nil, fmt.Errorf("read acl: %w", err)
	}
	return acl.Parse(data)
}

// SetACL writes the ACL as a commit on refs/vole/acl with a compare-and-swap ref
// update, so two concurrent edits cannot silently lose one another.
func (m *Meta) SetACL(a *acl.ACL, actor string) error {
	payload, err := a.Bytes()
	if err != nil {
		return err
	}
	g := m.Git()
	blob, err := g.HashObject(payload)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < maxCASRetry; attempt++ {
		old, err := g.RevParse(ACLRef)
		if err != nil {
			return err
		}
		var entries []gitx.Entry
		if old != "" {
			entries, err = g.LsTree(old)
			if err != nil {
				return err
			}
		}
		entries = upsert(entries, gitx.Entry{Mode: "100644", Type: "blob", SHA: blob, Name: ACLPath})
		tree, err := g.MkTree(entries)
		if err != nil {
			return err
		}
		commit, err := g.CommitTree(tree, old, fmt.Sprintf("acl: update by %s", actorOr(actor)))
		if err != nil {
			return err
		}
		ok, err := g.UpdateRefCAS(ACLRef, commit, old)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		lastErr = fmt.Errorf("acl: lost %d ref races", attempt+1)
	}
	return lastErr
}

// InstallHooks writes the server-side hook that enforces policy. It is
// regenerated on serve start and after rename so the binary path stays correct.
func (s *Store) InstallHooks(dir string) error {
	hookDir := filepath.Join(dir, "hooks")
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		return err
	}
	// pre-receive is the policy gate; post-receive only queues CI, so it runs after
	// the refs have moved and can never reject a push.
	for _, hook := range []string{"pre-receive", "post-receive"} {
		body := "#!/bin/sh\n# Generated by Vole. Do not edit: rewritten on startup.\nexec " +
			shellQuote(s.BinPath) + " hook " + hook + "\n"
		p := filepath.Join(hookDir, hook)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) InstallAllHooks() (int, error) {
	repos, err := s.List()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range repos {
		if err := s.InstallHooks(m.Dir); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func upsert(es []gitx.Entry, add gitx.Entry) []gitx.Entry {
	for i := range es {
		if es[i].Name == add.Name {
			es[i] = add
			return es
		}
	}
	return append(es, add)
}

func actorOr(a string) string {
	if strings.TrimSpace(a) == "" {
		return "unknown"
	}
	return a
}

func newID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

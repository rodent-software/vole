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
	"unicode/utf8"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/images"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/secret"
	"rodent.software/vole/metadata"
)

const (
	ACLRef   = "refs/vole/acl"
	ACLPath  = "access.json"
	idFile   = "vole-id"
	descFile = "description"

	// MaxDescriptionRunes bounds the one-line description shown beside a
	// repository. It is counted in characters, not bytes, and the web and CLI
	// share this limit.
	MaxDescriptionRunes = 500
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// reservedNames are the root paths the forge itself must keep. A repository owns
// the root of the URL space otherwise (/<name> is its page and /<name>.git its
// transport), so these are the only names it cannot take. The forge's own pages
// are all below /-/ and cannot collide with a name at all: a repository may be
// called "admin" or "u".
var reservedNames = map[string]string{
	"static":            "the asset route /-/static/ serves from the root",
	"robots.txt":        "crawlers only look for /robots.txt at the root",
	"sitemap.xml":       "crawlers only look for /sitemap.xml at the root",
	"sitemap-pages.xml": "crawlers only look for /sitemap-pages.xml at the root",
}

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
	if why, ok := reservedNames[name]; ok {
		return fmt.Errorf("invalid repo name %q: %s; choose another name", name, why)
	}
	return nil
}

// ValidateDescription checks the repository's one-line summary. The limit is
// counted in characters so it matches the settings form's maxlength.
func ValidateDescription(description string) error {
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > MaxDescriptionRunes {
		return fmt.Errorf("The description is limited to %d characters.", MaxDescriptionRunes)
	}
	if strings.ContainsFunc(description, func(r rune) bool {
		return r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029'
	}) {
		return fmt.Errorf("The description must be one line of text.")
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
	// ACLs is where access rules live. They are not in the repository: they are
	// configuration the instance owns, keyed by account name, read on every push and
	// every request (see the access package).
	ACLs *access.Store
	// Secrets is where the repository's sealed values live, keyed by the same stable
	// id the rules use. A deleted repository takes its secrets with it.
	Secrets *secret.Store
}

func New(root, binPath string, acls *access.Store) *Store {
	return &Store{Root: root, BinPath: binPath, ACLs: acls}
}

// Meta is a repository's identity plus the facts the web layer needs.
type Meta struct {
	ID            string
	Name          string
	Dir           string
	Created       time.Time
	Description   string
	DefaultBranch string
	// ACLs is the store this repository's rules are read from. It is copied in from
	// the Store so a Meta always knows where its rules live.
	ACLs *access.Store
}

func (s *Store) path(name string) string { return filepath.Join(s.Root, name+".git") }

// Visibility is who may read a repository. Reading is the repository default
// role, so these are the two states a create surface offers; anything finer is
// an explicit role entry in the ACL store.
type Visibility string

const (
	Private Visibility = "private"
	Public  Visibility = "public"
)

// ParseVisibility reads the one word the create commands and the web form
// accept. An unknown value is refused rather than silently made private.
func ParseVisibility(s string) (Visibility, error) {
	v := Visibility(strings.ToLower(strings.TrimSpace(s)))
	switch v {
	case Private, Public:
		return v, nil
	}
	return "", fmt.Errorf("visibility must be private or public, not %q", s)
}

// CreateOptions are the facts a repository is born with. Access is not one of
// them beyond the initial visibility: the rules live in the ACL store, and a
// repository starts private unless Visibility says otherwise.
type CreateOptions struct {
	// Description is the one line shown beside the repository.
	Description string
	// Visibility is the initial read rule. The zero value is private.
	Visibility Visibility
	// Owner, when set, is granted repository admin as part of creation. The
	// create commands leave it empty: a repository has no owner, and access is
	// granted through the ACL commands. Internal callers that need a repository
	// to start with an administrator set it.
	Owner string
	// Actor is credited with the initial rule set in the audit log, and falls
	// back to Owner when empty.
	Actor string
}

// Create initialises a bare repo, stamps it with a stable id and writes the
// access rules it starts with.
func (s *Store) Create(name string, opt CreateOptions) (*Meta, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	description := strings.TrimSpace(opt.Description)
	if err := ValidateDescription(description); err != nil {
		return nil, err
	}
	visibility := opt.Visibility
	if visibility == "" {
		visibility = Private
	}
	switch visibility {
	case Private, Public:
	default:
		return nil, fmt.Errorf("unknown repository visibility %q", visibility)
	}
	dir := s.path(name)
	if _, err := os.Stat(dir); err == nil {
		return nil, fmt.Errorf("repo %q already exists", name)
	}
	if err := git.InitBare(dir, "main"); err != nil {
		return nil, err
	}
	g := git.Open(dir)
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
	m := &Meta{ID: id, Name: name, Dir: dir, Created: time.Now().UTC(), Description: description,
		DefaultBranch: "main", ACLs: s.ACLs}
	a := access.Empty(opt.Owner)
	if visibility == Public {
		a.Default = access.Read.String()
	}
	actor := opt.Actor
	if actor == "" {
		actor = opt.Owner
	}
	if err := m.SetACL(a, actor); err != nil {
		return nil, err
	}
	if err := s.InstallHooks(m.Dir); err != nil {
		return nil, err
	}
	return m, nil
}

// Public reports whether anonymous readers may read the repository. It avoids
// git: certificate host policy calls it on a handshake, and a private
// repository's name should not end up in a public certificate.
func (s *Store) Public(name string) bool {
	if ValidateName(name) != nil {
		return false
	}
	idb, err := os.ReadFile(filepath.Join(s.path(name), idFile))
	if err != nil {
		return false
	}
	id := strings.TrimSpace(string(idb))
	if id == "" || s.ACLs == nil {
		return false
	}
	a, err := s.ACLs.Get(id)
	return err == nil && a != nil && a.Can("", access.Read)
}

// Open loads a repo by name, returning an error if it is not a Vole repo.
func (s *Store) Open(name string) (*Meta, error) {
	m, err := s.Meta(name)
	if err != nil {
		return nil, err
	}
	if br := git.Open(m.Dir).Symref(); br != "" {
		m.DefaultBranch = br
	}
	return m, nil
}

// Meta loads a repo's instance-side facts without running git. The id, name,
// directory, description and creation time are files and a stat; the default
// branch is what Open adds, and that costs a git call. A caller that only needs
// the ACL or the git directory should use this.
func (s *Store) Meta(name string) (*Meta, error) {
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
	m := &Meta{ID: strings.TrimSpace(string(idb)), Name: name, Dir: dir, DefaultBranch: "main", ACLs: s.ACLs}
	m.Created = st.ModTime().UTC()
	if b, err := os.ReadFile(filepath.Join(dir, descFile)); err == nil {
		m.Description = strings.TrimSpace(string(b))
	}
	return m, nil
}

// SetDescription writes the repository's description beside the bare repo. An
// empty description removes the file, so a later Open cannot resurrect a value
// the operator cleared.
func (m *Meta) SetDescription(description string) error {
	description = strings.TrimSpace(description)
	if err := ValidateDescription(description); err != nil {
		return err
	}
	path := filepath.Join(m.Dir, descFile)
	if description == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if err := os.WriteFile(path, []byte(description+"\n"), 0o644); err != nil {
		return err
	}
	m.Description = description
	return nil
}

// SetDefaultBranch points HEAD at a branch that already exists. It validates the
// name and the ref before touching HEAD, so a rejected branch changes nothing.
func (m *Meta) SetDefaultBranch(branch string) error {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return fmt.Errorf("default branch is required")
	}
	internal := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	if branch == internal || images.IsBranch(branch) || strings.HasPrefix(branch, "contrib/") {
		return fmt.Errorf("Choose a shared branch, not an internal branch, a contributor branch, or the artifacts branch.")
	}
	g := m.Git()
	if !g.ValidBranch(branch) {
		return fmt.Errorf("%q is not a valid branch name", branch)
	}
	if sha, err := g.RevParse("refs/heads/" + branch); err != nil || sha == "" {
		return fmt.Errorf("branch %q does not exist", branch)
	}
	if err := g.SetHEAD(branch); err != nil {
		return err
	}
	m.DefaultBranch = branch
	return nil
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

func (s *Store) Delete(name, actor string) error {
	m, err := s.Open(name)
	if err != nil {
		return fmt.Errorf("repo %q not found", name)
	}
	// The deletion is recorded before anything is removed: a repository that
	// vanishes without a line is exactly the event the audit log exists for. The
	// rules themselves go only after the content is gone, so a removal that fails
	// leaves a repository that can still be administered.
	if s.ACLs != nil {
		if err := s.ACLs.RecordDelete(m.ID, actor); err != nil {
			return err
		}
	}
	if s.Secrets != nil {
		if err := s.Secrets.RecordRepoDelete(m.ID, actor); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(m.Dir); err != nil {
		return err
	}
	if s.Secrets != nil {
		if err := s.Secrets.DeleteRepo(m.ID); err != nil {
			return err
		}
	}
	if s.ACLs != nil {
		return s.ACLs.Delete(m.ID)
	}
	return nil
}

func (m *Meta) Git() *git.Repo { return git.Open(m.Dir) }

// ACL reads the repo's access rules from the instance database. A repository with no
// row gets a deny-by-default ACL with no principals, which is also what a repository
// whose rules were never written looks like.
func (m *Meta) ACL() (*access.ACL, error) {
	if m.ACLs == nil {
		return nil, fmt.Errorf("repo %q has no access store wired, so its rules cannot be read", m.Name)
	}
	a, err := m.ACLs.Get(m.ID)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return m.ACLs.Attach(access.Empty("")), nil
	}
	return a, nil
}

// SetACL replaces the repo's access rules. A rule set read from the store carries its
// revision, so a write against a stale read is refused instead of undoing whatever the
// other writer did; the old copy's commit message (who changed what) is kept in the row
// and the audit log.
func (m *Meta) SetACL(a *access.ACL, actor string) error {
	if m.ACLs == nil {
		return fmt.Errorf("repo %q has no access store wired, so its rules cannot be written", m.Name)
	}
	return m.ACLs.Set(m.ID, a, actor, time.Now().UTC())
}

// UpdateACL changes the repo's current rules by applying fn to them, and returns the
// result. Use it for a change that owns one field — the visibility, one account's role,
// one role entry — so a concurrent change to another field is kept rather than
// overwritten by a map somebody loaded a page ago.
func (m *Meta) UpdateACL(actor string, fn func(*access.ACL) error) (*access.ACL, error) {
	if m.ACLs == nil {
		return nil, fmt.Errorf("repo %q has no access store wired, so its rules cannot be written", m.Name)
	}
	return m.ACLs.Update(m.ID, actor, fn)
}

// SetVisibility changes only the repository's anonymous read rule, keeping
// every explicit ACL entry and the rest of the policy untouched. Public means
// the default role is read; private means it is none.
func (m *Meta) SetVisibility(actor string, visibility Visibility) (*access.ACL, error) {
	var want access.Role
	switch visibility {
	case Private:
		want = access.None
	case Public:
		want = access.Read
	default:
		return nil, fmt.Errorf("unknown repository visibility %q", visibility)
	}
	return m.UpdateACL(actor, func(cur *access.ACL) error {
		cur.Default = want.String()
		return nil
	})
}

// ImportACLs reads rules from refs/vole/acl in every repository that has them and no
// row yet, which is how an instance that stored them in git keeps them across the
// upgrade. It is idempotent and reports how many repositories it took rules from.
func (s *Store) ImportACLs() (int, error) {
	if s.ACLs == nil {
		return 0, fmt.Errorf("no access store is wired")
	}
	repos, err := s.List()
	if err != nil {
		return 0, err
	}
	imported := 0
	for _, m := range repos {
		have, err := s.ACLs.Get(m.ID)
		if err != nil {
			return imported, err
		}
		if have != nil {
			continue
		}
		g := m.Git()
		commit, err := g.RevParse(ACLRef)
		if err != nil || commit == "" {
			continue // nothing to import: a repository with no rules is deny-all
		}
		data, err := g.BlobAt(commit, ACLPath)
		if err != nil {
			return imported, fmt.Errorf("%s: read %s: %w", m.Name, ACLRef, err)
		}
		a, err := access.Parse(data)
		if err != nil {
			return imported, fmt.Errorf("%s: %w", m.Name, err)
		}
		if err := s.ACLs.Set(m.ID, a, "import from "+ACLRef, time.Now().UTC()); err != nil {
			return imported, err
		}
		imported++
	}
	return imported, nil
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

func newID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

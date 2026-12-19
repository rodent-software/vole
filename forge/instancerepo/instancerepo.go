// Package instancerepo reads the repository whose tree customizes the instance.
//
// The idea is the ".github" repository, adapted to Vole: fixed paths in one
// repository, no templating and no code execution. The tree supplies the landing
// page's introduction, one extra stylesheet, a favicon, and static assets. Every
// value is data — markdown is rendered through the issue sanitiser, CSS is served
// as CSS, assets are served as files — so there is no trust flag to turn on.
//
// A snapshot is built from one commit and swapped atomically. The reader never
// runs git and never builds a filesystem path from a URL; the reloader runs on a
// short timer and is the only writer.
package instancerepo

import (
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
)

const (
	// ReadmePath is the landing page introduction shown to everyone.
	ReadmePath = "profile/README.md"
	// PrivateReadmePath replaces it for signed-in viewers when it exists.
	PrivateReadmePath = "profile/private/README.md"
	// CSSPath is appended after Vole's standard stylesheet on every page.
	CSSPath = "profile/custom.css"
	// FaviconPath replaces the built-in favicon links when it exists.
	FaviconPath = "profile/favicon.svg"
	// AssetsPrefix is served under /-/static/custom/assets/.
	AssetsPrefix = "assets/"

	// The caps keep one repository from turning into a large allocation on every
	// reload. They are generous for a stylesheet, a favicon, and a logo.
	maxCustomBytes = 8 << 20
	maxFileBytes   = 1 << 20
	maxAssets      = 100
)

// Asset is one file under assets/.
type Asset struct {
	Body []byte
}

// Snapshot is one commit's contribution to the instance. It is immutable after
// it is published, so a request can hold it without a lock.
type Snapshot struct {
	Commit        string
	Readme        []byte
	PrivateReadme []byte
	CSS           []byte
	Favicon       []byte
	// Assets maps the path below assets/ to its contents.
	Assets map[string]Asset
}

// Store resolves the instance repository to the current snapshot.
type Store struct {
	repos *repo.Store
	name  string

	mu      sync.Mutex
	snap    atomic.Pointer[Snapshot]
	errMsg  string
	errAt   time.Time
	lastTip string
}

// New names the repository. An empty name disables the store: no repository is
// read and the instance keeps its built-in presentation.
func New(repos *repo.Store, name string) *Store {
	return &Store{repos: repos, name: strings.TrimSpace(name)}
}

func (s *Store) Name() string { return s.name }

func (s *Store) Enabled() bool { return s != nil && s.name != "" && s.repos != nil }

// Current is what a request reads. Nil means no usable snapshot yet.
func (s *Store) Current() *Snapshot {
	if s == nil {
		return nil
	}
	return s.snap.Load()
}

// Ready reports whether a snapshot has ever loaded.
func (s *Store) Ready() bool { return s.Current() != nil }

// Status is what the Admin page shows: the name, the commit, and the last load
// error when there is one. Err is emptied by the next successful load.
func (s *Store) Status() (name, commit, errMsg string, errAt time.Time) {
	if s == nil {
		return "", "", "", time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	commit = s.lastTip
	return s.name, commit, s.errMsg, s.errAt
}

// Reload reads the branch tip and rebuilds the snapshot when it moved. Every
// failure keeps the last good snapshot: a broken customization file must not
// take the instance's own pages down.
func (s *Store) Reload() error {
	if !s.Enabled() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	m, err := s.repos.Open(s.name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// A repository nobody has created yet is not a load failure: the
			// instance keeps its built-in presentation, and the Admin page offers
			// to scaffold it.
			s.snap.Store(nil)
			s.lastTip = ""
			s.ok()
			return nil
		}
		s.fail(err)
		return err
	}
	tip, err := m.Git().RevParseRaw("refs/heads/" + m.DefaultBranch)
	if err != nil {
		s.fail(err)
		return err
	}
	s.lastTip = tip
	if tip == "" {
		s.fail(errors.New("the repository has no commits"))
		return nil
	}
	if cur := s.snap.Load(); cur != nil && cur.Commit == tip {
		s.ok()
		return nil
	}
	snap, err := load(m.Git(), tip)
	if err != nil {
		s.fail(err)
		return err
	}
	s.snap.Store(snap)
	s.ok()
	return nil
}

func (s *Store) fail(err error) {
	s.errMsg = err.Error()
	s.errAt = time.Now().UTC()
}

func (s *Store) ok() {
	s.errMsg = ""
	s.errAt = time.Time{}
}

// load builds a snapshot from one commit. Anything outside the fixed paths is
// ignored rather than rejected, so the repository can also hold a README and
// notes without surprising the loader.
func load(g *git.Repo, tip string) (*Snapshot, error) {
	entries, err := g.LsTreeR(tip)
	if err != nil {
		return nil, err
	}
	type pick struct {
		path string
		sha  string
	}
	var picks []pick
	assets := 0
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		switch {
		case e.Name == ReadmePath, e.Name == PrivateReadmePath, e.Name == CSSPath, e.Name == FaviconPath:
		case strings.HasPrefix(e.Name, AssetsPrefix):
			if !allowedAsset(e.Name) {
				continue
			}
			assets++
			if assets > maxAssets {
				return nil, fmt.Errorf("%s holds more than %d assets", AssetsPrefix, maxAssets)
			}
		default:
			continue
		}
		picks = append(picks, pick{path: e.Name, sha: e.SHA})
	}
	if len(picks) == 0 {
		return &Snapshot{Commit: tip}, nil
	}
	shas := make([]string, 0, len(picks))
	for _, p := range picks {
		shas = append(shas, p.sha)
	}
	sizes, err := g.BlobSizes(shas)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, p := range picks {
		size := sizes[p.sha]
		if size > maxFileBytes {
			return nil, fmt.Errorf("%s is %d bytes, over the %d byte limit", p.path, size, maxFileBytes)
		}
		total += size
	}
	if total > maxCustomBytes {
		return nil, fmt.Errorf("the instance repository holds %d bytes of customization files, over the %d byte limit", total, maxCustomBytes)
	}
	bodies, err := g.BlobsBySHA(shas)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string][]byte, len(picks))
	for _, p := range picks {
		byPath[p.path] = bodies[p.sha]
	}
	snap := &Snapshot{Commit: tip, Assets: map[string]Asset{}}
	for _, p := range picks {
		switch {
		case p.path == ReadmePath:
			snap.Readme = byPath[p.path]
		case p.path == PrivateReadmePath:
			snap.PrivateReadme = byPath[p.path]
		case p.path == CSSPath:
			snap.CSS = byPath[p.path]
		case p.path == FaviconPath:
			snap.Favicon = byPath[p.path]
		default:
			snap.Assets[strings.TrimPrefix(p.path, AssetsPrefix)] = Asset{Body: byPath[p.path]}
		}
	}
	return snap, nil
}

// allowedAsset is the extension whitelist. HTML and scripts are deliberately
// absent: an asset is served from the forge's origin, and a same-origin document
// or script is the whole session, not a theme.
func allowedAsset(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".css", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg", ".ico", ".woff", ".woff2", ".ttf", ".otf":
		return true
	}
	return false
}

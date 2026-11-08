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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/repo"
)

const (
	// ReadmePath is the landing page introduction shown to everyone.
	ReadmePath = "profile/README.md"
	// PrivateReadmePath replaces it for signed-in viewers when it exists.
	PrivateReadmePath = "profile/private/README.md"
	// CSSPath is appended after the built-in stylesheets on every page.
	CSSPath = "profile/custom.css"
	// ThemesDir holds one stylesheet per selectable theme.
	ThemesDir = "profile/themes/"
	// ThemesIndexPath lists the themes the Appearance picker offers.
	ThemesIndexPath = ThemesDir + "index.json"
	// FaviconPath replaces the built-in favicon links when it exists.
	FaviconPath = "profile/favicon.svg"
	// AssetsPrefix is served under /static/custom/assets/.
	AssetsPrefix = "assets/"

	// The caps keep one repository from turning into a large allocation on every
	// reload. They are generous for a stylesheet, a favicon, and a logo.
	maxThemeBytes = 8 << 20
	maxFileBytes  = 1 << 20
	maxAssets     = 100
	maxThemes     = 24
	maxThemeName  = 60
)

var themeIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)

// Asset is one file under assets/.
type Asset struct {
	Body []byte
}

// Theme is one selectable stylesheet from the instance repository. The
// stylesheet is expected to scope its tokens to :root[data-theme="<ID>"].
type Theme struct {
	ID   string
	Name string
	CSS  []byte
}

// Snapshot is one commit's contribution to the instance. It is immutable after
// it is published, so a request can hold it without a lock.
type Snapshot struct {
	Commit        string
	Readme        []byte
	PrivateReadme []byte
	CSS           []byte
	Favicon       []byte
	// Themes are the selectable theme stylesheets, in manifest order.
	Themes []Theme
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
// failure keeps the last good snapshot: a broken theme must not take the
// instance's own pages down.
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
	assets, themes := 0, 0
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		switch {
		case e.Name == ReadmePath, e.Name == PrivateReadmePath, e.Name == CSSPath, e.Name == FaviconPath, e.Name == ThemesIndexPath:
		case strings.HasPrefix(e.Name, ThemesDir) && strings.HasSuffix(e.Name, ".css") &&
			!strings.Contains(strings.TrimPrefix(e.Name, ThemesDir), "/"):
			themes++
			if themes > maxThemes {
				return nil, fmt.Errorf("%s holds more than %d themes", ThemesDir, maxThemes)
			}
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
	if total > maxThemeBytes {
		return nil, fmt.Errorf("the instance repository holds %d bytes of theme files, over the %d byte limit", total, maxThemeBytes)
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
		case p.path == ThemesIndexPath, strings.HasPrefix(p.path, ThemesDir):
			// Assembled from the manifest below.
		default:
			snap.Assets[strings.TrimPrefix(p.path, AssetsPrefix)] = Asset{Body: byPath[p.path]}
		}
	}
	if manifest, ok := byPath[ThemesIndexPath]; ok {
		themes, err := parseThemes(manifest, byPath)
		if err != nil {
			return nil, err
		}
		snap.Themes = themes
	}
	return snap, nil
}

// parseThemes reads profile/themes/index.json and pairs each entry with the
// stylesheet named after its id. A bad manifest is a load error, not a silent
// omission: the Admin page shows the message and the previous theme stays in
// use, which is how an admin finds the typo.
func parseThemes(manifest []byte, byPath map[string][]byte) ([]Theme, error) {
	var doc struct {
		Themes []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"themes"`
	}
	if err := json.Unmarshal(manifest, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", ThemesIndexPath, err)
	}
	if len(doc.Themes) > maxThemes {
		return nil, fmt.Errorf("%s lists %d themes, more than the %d allowed", ThemesIndexPath, len(doc.Themes), maxThemes)
	}
	seen := map[string]bool{}
	out := make([]Theme, 0, len(doc.Themes))
	for _, entry := range doc.Themes {
		id := strings.TrimSpace(entry.ID)
		name := strings.TrimSpace(entry.Name)
		if !themeIDRE.MatchString(id) {
			return nil, fmt.Errorf("%s: theme id %q must use lowercase letters, digits, and dashes (max 41 characters)", ThemesIndexPath, id)
		}
		if id == "system" || strings.HasPrefix(id, "everforest-") {
			return nil, fmt.Errorf("%s: theme id %q is reserved", ThemesIndexPath, id)
		}
		if seen[id] {
			return nil, fmt.Errorf("%s: theme id %q is listed twice", ThemesIndexPath, id)
		}
		seen[id] = true
		if name == "" || utf8.RuneCountInString(name) > maxThemeName {
			return nil, fmt.Errorf("%s: theme %q needs a name of 1-%d characters", ThemesIndexPath, id, maxThemeName)
		}
		cssPath := ThemesDir + id + ".css"
		body, ok := byPath[cssPath]
		if !ok {
			return nil, fmt.Errorf("%s lists theme %q but %s is missing", ThemesIndexPath, id, cssPath)
		}
		out = append(out, Theme{ID: id, Name: name, CSS: body})
	}
	return out, nil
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

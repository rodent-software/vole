package ci

// Shared job definitions and their pinned public library trees.
//
// A caller job names one definition file in another repository at a full commit:
//
//	uses: factory/.vole/jobs/review.yaml@<40-char-commit-sha>
//
// The server resolves the exact commit and pins the definition and the library's
// whole .vole/ tree into the queued job. The runner materializes those pinned
// bytes read-only and exposes their root as $VOLE_LIBRARY_ROOT. It never
// re-resolves a ref, and the caller repository remains the working checkout.

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"rodent.software/vole/core/git"
)

const (
	// MaxLibraryFiles bounds the number of regular files materialized from a
	// library repository at a pinned commit. The .vole/ tree holds workflows,
	// images and agent scripts, not a whole source tree.
	MaxLibraryFiles = 256
	// MaxLibraryBytes bounds the total bytes of those files. A library is a
	// pinned set of small scripts and definitions; a large repository belongs in
	// the job's checkout, not the read-only library share.
	MaxLibraryBytes = 1 << 20
	// MaxLibraryPathComponentBytes is the common filesystem filename limit
	// (NAME_MAX on POSIX, 255 UTF-16 units on NTFS). Library paths are ASCII-only,
	// so bytes and UTF-16 units are the same here.
	MaxLibraryPathComponentBytes = 255
	// MaxLibraryPathBytes bounds a library-relative path so that its materialized
	// guest path fits under Windows' legacy MAX_PATH (260 characters including
	// the terminator). The Windows library root is C:\vole-library (15 chars),
	// plus a separator (1), leaving a conservative 240 bytes for the relative
	// path below the 243-byte hard limit.
	MaxLibraryPathBytes = 240
)

// Library file modes are the only two a git blob can represent in this policy:
// regular, or regular with any executable bit. Git stores no others for files.
const (
	LibraryFileMode uint32 = 0o644
	LibraryFileExec uint32 = 0o755
	libraryRootDir         = ".vole"
)

// JobDefinitionRef names one shared job definition in another repository at a
// requested ref. It is the parsed form of a caller's `uses:` string. Ref may be
// an exact commit or a branch/tag ref; the resolver reports the resolved commit.
type JobDefinitionRef struct {
	Repo string
	Path string
	Ref  string
}

// String is the canonical provenance form used in errors, logs and run pages.
func (s JobDefinitionRef) String() string {
	return s.Repo + "/" + s.Path + "@" + s.Ref
}

// LibraryFile is one file from the pinned library's .vole/ tree. Path is relative
// to the library repository root and always begins ".vole/". Mode is 0644 or
// 0755, preserving git's executable bit. Content is the exact blob bytes.
type LibraryFile struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	Mode    uint32 `json:"mode"`
}

// LibraryResolution is one resolved library reference: the .vole/ tree bytes and
// the exact commit they were read from.
type LibraryResolution struct {
	Files  []LibraryFile `json:"files"`
	Commit string        `json:"commit"`
}

// LibraryResolver reads the .vole/ tree of a public repository. The ref may be an
// exact commit or a mutable branch/tag ref. Like ImageResolver, implementations
// only read public source repositories and answer missing and inaccessible
// sources with the same non-disclosing error.
type LibraryResolver interface {
	ResolveLibrary(repo, ref string) ([]LibraryFile, error)
}

// PinnedLibraryResolver is a LibraryResolver that also reports the exact commit
// a mutable ref resolved to.
type PinnedLibraryResolver interface {
	ResolveLibraryPin(repo, ref string) (LibraryResolution, error)
}

// JobDefinitionPin is the resolved shared job definition a job runs against. It
// pins the definition source and blob digest beside the whole materialized .vole/
// tree and its digest, so later commits in the library cannot change a queued run.
// Ref is the resolved commit; RequestedRef is the ref the caller wrote (which may
// be mutable and equal to Ref for an exact commit pin).
type JobDefinitionPin struct {
	Repo             string        `json:"repo"`
	Path             string        `json:"path"`
	Ref              string        `json:"ref"`
	RequestedRef     string        `json:"requested_ref,omitempty"`
	DefinitionSHA    string        `json:"definition_sha"`
	DefinitionDigest string        `json:"definition_digest"`
	Digest           string        `json:"digest"`
	Files            []LibraryFile `json:"files"`
}

// ValidateJobDefinitionRepo reports why repo is not a repository name for a
// shared job definition reference. It is the same repository-name rule as images.
func ValidateJobDefinitionRepo(repo string) error {
	return ValidateImageRepo(repo)
}

// ValidateJobDefinitionPath reports why p is not a shared job definition path. A
// job definition lives directly under .vole/jobs/ and ends in .yaml or .yml.
func ValidateJobDefinitionPath(p string) error {
	if err := validateJobDefinitionPathShape(p, JobDefinitionDir); err != nil {
		return err
	}
	parts := strings.Split(p, "/")
	if len(parts) != 3 || parts[0] != ".vole" || parts[1] != "jobs" {
		if strings.HasPrefix(p, Dir+"/") {
			return fmt.Errorf("%q is a workflow path, not a shared job definition path; shared job definitions live directly under %s/", p, JobDefinitionDir)
		}
		return fmt.Errorf("%q must be a file directly under %s/, not a subdirectory or another path", p, JobDefinitionDir)
	}
	return validateJobDefinitionBase(p, parts[2], JobDefinitionDir)
}

// ValidateLegacyJobDefinitionPath reports why p is not the legacy callable
// workflow path recorded for jobs queued before shared job definitions moved to
// .vole/jobs. It is deliberately narrower than a general workflow path: one flat
// .yaml or .yml file directly under .vole/workflows/.
func ValidateLegacyJobDefinitionPath(p string) error {
	if err := validateJobDefinitionPathShape(p, Dir); err != nil {
		return err
	}
	parts := strings.Split(p, "/")
	if len(parts) != 3 || parts[0] != ".vole" || parts[1] != "workflows" {
		return fmt.Errorf("%q is not a legacy workflow path directly under %s/", p, Dir)
	}
	return validateJobDefinitionBase(p, parts[2], Dir)
}

func validateJobDefinitionPathShape(p, dir string) error {
	switch {
	case p == "":
		return fmt.Errorf("a job definition path is required")
	case strings.ContainsAny(p, "\\\x00\r\n"):
		return fmt.Errorf("%q is not a job definition path", p)
	case strings.HasPrefix(p, "/") || path.Clean(p) != p:
		return fmt.Errorf("%q must be a relative path directly under %s/", p, dir)
	}
	return nil
}

func validateJobDefinitionBase(p, base, dir string) error {
	if base == "." || base == ".." || !strings.HasSuffix(base, ".yaml") && !strings.HasSuffix(base, ".yml") {
		return fmt.Errorf("%q must name a .yaml or .yml file directly under %s/", p, dir)
	}
	if len(base) > 128 {
		return fmt.Errorf("%q is too long (limit 128 bytes)", p)
	}
	if !isASCII(base) {
		return fmt.Errorf("%q contains a character a job definition path cannot contain; library paths are ASCII-only", p)
	}
	if strings.ContainsAny(base, " @<>:\"|?*") || strings.ContainsFunc(base, func(r rune) bool {
		return r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029'
	}) {
		return fmt.Errorf("%q contains a character a job definition path cannot contain", p)
	}
	for i := 0; i < len(base); i++ {
		if !isPortableLibraryPathChar(base[i]) {
			return fmt.Errorf("%q contains a character a job definition path cannot contain; use ASCII letters, digits, '.', '_' and '-'", p)
		}
	}
	if base == ".yaml" || base == ".yml" {
		return fmt.Errorf("%q names no job definition file", p)
	}
	return nil
}

// ValidateJobDefinitionSource validates all three fields of a shared job
// definition reference.
func ValidateJobDefinitionSource(repo, definitionPath, ref string) (JobDefinitionRef, error) {
	if err := ValidateJobDefinitionRepo(repo); err != nil {
		return JobDefinitionRef{}, err
	}
	if err := ValidateJobDefinitionPath(definitionPath); err != nil {
		return JobDefinitionRef{}, err
	}
	if err := ValidateImageRef(ref); err != nil {
		return JobDefinitionRef{}, err
	}
	return JobDefinitionRef{Repo: repo, Path: definitionPath, Ref: ref}, nil
}

// ValidatePinnedJobDefinitionSource validates a queued or recorded library source,
// whose ref must be the resolved commit rather than a mutable requested ref.
func ValidatePinnedJobDefinitionSource(repo, definitionPath, ref string) (JobDefinitionRef, error) {
	if err := ValidateJobDefinitionRepo(repo); err != nil {
		return JobDefinitionRef{}, err
	}
	if err := ValidateJobDefinitionPath(definitionPath); err != nil {
		return JobDefinitionRef{}, err
	}
	if err := ValidatePinnedImageRef(ref); err != nil {
		return JobDefinitionRef{}, err
	}
	return JobDefinitionRef{Repo: repo, Path: definitionPath, Ref: ref}, nil
}

// ValidateJobDefinitionSourceLegacy validates a queued or recorded library source
// and accepts the legacy .vole/workflows path. It requires a resolved commit.
// record or leased job. It accepts the current .vole/jobs path and the legacy
// .vole/workflows path from jobs queued before the rename, so an in-flight run
// can finish after upgrade; callers still match the path against the queued row.
func ValidateJobDefinitionSourceLegacy(repo, definitionPath, ref string) (JobDefinitionRef, error) {
	if err := ValidateJobDefinitionRepo(repo); err != nil {
		return JobDefinitionRef{}, err
	}
	if err := ValidateJobDefinitionPath(definitionPath); err != nil {
		if legacyErr := ValidateLegacyJobDefinitionPath(definitionPath); legacyErr != nil {
			return JobDefinitionRef{}, err
		}
	}
	if err := ValidatePinnedImageRef(ref); err != nil {
		return JobDefinitionRef{}, err
	}
	return JobDefinitionRef{Repo: repo, Path: definitionPath, Ref: ref}, nil
}

// ParseJobDefinitionUse parses repo/.vole/jobs/<file>.yaml@<ref>. The ref may be
// a full commit SHA, refs/heads/<branch>, refs/tags/<tag>, or a bare branch/tag
// name. URLs, traversal, subdirectories and short/uppercase SHAs are refused.
func ParseJobDefinitionUse(raw string) (JobDefinitionRef, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return JobDefinitionRef{}, fmt.Errorf("a shared job definition reference is required")
	}
	if strings.ContainsAny(s, " \t\r\n\x00") {
		return JobDefinitionRef{}, fmt.Errorf("%q is not a shared job definition reference", raw)
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "git@") || strings.Contains(s, "\\") || strings.Contains(s, "..") {
		return JobDefinitionRef{}, fmt.Errorf("%q is not a shared job definition reference; use <repo>/.vole/jobs/<file>.yaml@<commit-or-ref>", raw)
	}
	repo, rest, ok := strings.Cut(s, "/")
	if !ok || repo == "" || rest == "" {
		return JobDefinitionRef{}, fmt.Errorf("%q is not a shared job definition reference; use <repo>/.vole/jobs/<file>.yaml@<commit-or-ref>", raw)
	}
	if strings.Contains(rest, "@") && strings.Count(rest, "@") != 1 {
		return JobDefinitionRef{}, fmt.Errorf("%q is not a shared job definition reference; use <repo>/.vole/jobs/<file>.yaml@<commit-or-ref>", raw)
	}
	definitionPath, ref, ok := strings.Cut(rest, "@")
	if !ok || definitionPath == "" || ref == "" {
		return JobDefinitionRef{}, fmt.Errorf("%q is not a shared job definition reference; use <repo>/.vole/jobs/<file>.yaml@<commit-or-ref>", raw)
	}
	return ValidateJobDefinitionSource(repo, definitionPath, ref)
}

// ValidateLibraryPath reports why p is not a safe path in a materialized library
// tree. Paths are relative to the library root, live under .vole/, and are
// limited to a portable ASCII component allowlist so they resolve identically on
// every guest filesystem.
func ValidateLibraryPath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("a library file path is required")
	case strings.ContainsAny(p, "\\\x00\r\n"):
		return fmt.Errorf("%q is not a library file path", p)
	case !utf8.ValidString(p):
		return fmt.Errorf("%q is not a valid UTF-8 library file path", p)
	case strings.HasPrefix(p, "/") || path.Clean(p) != p:
		return fmt.Errorf("%q is not a clean relative library path", p)
	case !strings.HasPrefix(p, ".vole/"):
		return fmt.Errorf("%q is outside the .vole/ library tree", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%q contains an empty or traversal path component", p)
		}
		if len(part) > MaxLibraryPathComponentBytes {
			return fmt.Errorf("%q contains a path component of %d bytes, limit %d", p, len(part), MaxLibraryPathComponentBytes)
		}
		if !isASCII(part) {
			return fmt.Errorf("%q contains non-ASCII characters; library paths are ASCII-only", p)
		}
		if strings.EqualFold(part, ".git") {
			return fmt.Errorf("%q contains git metadata", p)
		}
		if strings.ContainsAny(part, `<>:"|?*`) || strings.ContainsFunc(part, func(r rune) bool {
			return r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029'
		}) {
			return fmt.Errorf("%q contains a control or reserved character", p)
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return fmt.Errorf("%q contains a path component ending in a dot or space", p)
		}
		if isWindowsReservedPathComponent(part) {
			return fmt.Errorf("%q contains a reserved Windows device name", p)
		}
		for i := 0; i < len(part); i++ {
			if !isPortableLibraryPathChar(part[i]) {
				return fmt.Errorf("%q contains characters outside the portable ASCII library path allowlist (letters, digits, '.', '_' and '-')", p)
			}
		}
	}
	if len(p) > MaxLibraryPathBytes {
		return fmt.Errorf("library file path is %d bytes, limit %d", len(p), MaxLibraryPathBytes)
	}
	return nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func isPortableLibraryPathChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
}

// isWindowsReservedPathComponent reports whether a path component names a
// Windows device, with or without an extension. Pinned libraries must resolve
// identically on every guest instead of failing only when materialized on
// Windows.
func isWindowsReservedPathComponent(part string) bool {
	base := part
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
		return true
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		return base[3] >= '1' && base[3] <= '9'
	}
	return false
}

// LibraryMode normalizes a file mode to the two regular modes Vole materializes.
func LibraryMode(mode uint32) (uint32, error) {
	switch {
	case mode == 0 || mode == LibraryFileMode:
		return LibraryFileMode, nil
	case mode == LibraryFileExec || mode&0o111 != 0 && mode&^0o111 == 0o644:
		return LibraryFileExec, nil
	default:
		if mode <= 0o777 && mode&0o111 == 0 && mode&0o400 != 0 {
			return LibraryFileMode, nil
		}
		if mode <= 0o777 && mode&0o111 != 0 && mode&0o400 != 0 {
			return LibraryFileExec, nil
		}
		return 0, fmt.Errorf("%#o is not a regular library file mode", mode)
	}
}

// libraryPathKey is the comparison key for a path on a host filesystem that
// folds ASCII case. Library paths are ASCII-only, so a simple lowercase key
// avoids Unicode case-mapping ambiguities while catching aliases on Windows and
// default macOS filesystems.
func libraryPathKey(p string) string {
	b := []byte(p)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

type libraryPathAlias struct {
	path string
	dir  bool
}

// checkLibraryPathAliases records every path component and ancestor of p and
// rejects a second spelling that aliases an existing file or directory under
// ASCII case-insensitive comparison. This catches file/file,
// directory/directory and file/directory collisions such as
// .vole/agents/Review.sh vs .vole/agents/review.sh or .vole/Agents/x vs
// .vole/agents/y.
func checkLibraryPathAliases(aliases map[string]libraryPathAlias, p string) error {
	parts := strings.Split(p, "/")
	for i := range parts {
		prefix := strings.Join(parts[:i+1], "/")
		isDir := i < len(parts)-1
		key := libraryPathKey(prefix)
		prev, ok := aliases[key]
		if !ok {
			aliases[key] = libraryPathAlias{path: prefix, dir: isDir}
			continue
		}
		if prev.path == prefix && prev.dir == isDir {
			continue
		}
		switch {
		case !prev.dir && !isDir:
			return fmt.Errorf("library files %q and %q collide under ASCII case-insensitive comparison", prev.path, prefix)
		case prev.dir && isDir:
			return fmt.Errorf("library directories %q and %q collide under ASCII case-insensitive comparison", prev.path, prefix)
		case !prev.dir && isDir:
			return fmt.Errorf("library file %q collides with directory %q under ASCII case-insensitive comparison", prev.path, prefix)
		default:
			return fmt.Errorf("library file %q collides with directory %q under ASCII case-insensitive comparison", prefix, prev.path)
		}
	}
	return nil
}

// ValidateLibraryFiles enforces the file-count, total-byte, path, duplicate,
// alias-collision and mode rules and returns the canonical digest of the tree.
func ValidateLibraryFiles(files []LibraryFile) (string, error) {
	if len(files) > MaxLibraryFiles {
		return "", fmt.Errorf("%d library files, limit %d", len(files), MaxLibraryFiles)
	}
	seen := make(map[string]bool, len(files))
	aliases := make(map[string]libraryPathAlias, len(files)*2)
	var total int64
	normalized := make([]LibraryFile, 0, len(files))
	for _, file := range files {
		if err := ValidateLibraryPath(file.Path); err != nil {
			return "", err
		}
		if seen[file.Path] {
			return "", fmt.Errorf("library file %q is listed twice", file.Path)
		}
		seen[file.Path] = true
		if err := checkLibraryPathAliases(aliases, file.Path); err != nil {
			return "", err
		}
		mode, err := LibraryMode(file.Mode)
		if err != nil {
			return "", fmt.Errorf("library file %q: %w", file.Path, err)
		}
		total += int64(len(file.Content))
		if total > MaxLibraryBytes {
			return "", fmt.Errorf("library files total more than %d bytes", MaxLibraryBytes)
		}
		normalized = append(normalized, LibraryFile{Path: file.Path, Content: file.Content, Mode: mode})
	}
	return libraryFilesDigest(normalized), nil
}

// LibraryDigest returns the canonical digest of a validated library file set.
func LibraryDigest(files []LibraryFile) string {
	normalized := make([]LibraryFile, 0, len(files))
	for _, file := range files {
		mode, err := LibraryMode(file.Mode)
		if err != nil {
			mode = file.Mode
		}
		normalized = append(normalized, LibraryFile{Path: file.Path, Content: file.Content, Mode: mode})
	}
	return libraryFilesDigest(normalized)
}

func libraryFilesDigest(files []LibraryFile) string {
	sorted := append([]LibraryFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	h := sha256.New()
	for _, file := range sorted {
		fmt.Fprintf(h, "%s\x00%o\x00%d\x00", file.Path, file.Mode, len(file.Content))
		h.Write(file.Content)
		h.Write([]byte{0})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// ContentDigest is the SHA-256 digest of one byte slice, used for pinned
// job definition content.
func ContentDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return fmt.Sprintf("%x", sum)
}

// GitBlobSHA returns the git blob object id for content bytes. It lets a caller
// pin the job definition blob id from content without another git process.
func GitBlobSHA(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

// ReadLibraryTree reads the .vole/ tree at an exact commit from a git repository,
// enforcing the same limits and path rules the server and runner validate. It is
// shared by the server resolver and local sibling resolution.
func ReadLibraryTree(g *git.Repo, commit string) ([]LibraryFile, error) {
	// Scope the listing to the .vole/ tree before recursing. Listing the whole
	// commit would make a huge public repository walk every path outside the
	// library, and the file-count and byte caps could only reject it afterwards.
	root, err := g.LsTree(commit)
	if err != nil {
		return nil, fmt.Errorf("cannot read .vole/ tree: %w", err)
	}
	voleTree := ""
	for _, entry := range root {
		if entry.Name != libraryRootDir {
			continue
		}
		if entry.Type != "tree" {
			return []LibraryFile{}, nil
		}
		voleTree = entry.SHA
		break
	}
	if voleTree == "" {
		return []LibraryFile{}, nil
	}
	type selected struct {
		name string
		sha  string
		mode uint32
	}
	var picked []selected
	var total int64
	var callbackErr error
	err = g.LsTreeRStream(voleTree, func(entry git.Entry) error {
		name := libraryRootDir + "/" + entry.Name
		if err := ValidateLibraryPath(name); err != nil {
			callbackErr = err
			return err
		}
		if entry.Type != "blob" || (entry.Mode != "100644" && entry.Mode != "100755") {
			callbackErr = fmt.Errorf("library path %q is not a regular file", name)
			return callbackErr
		}
		mode := LibraryFileMode
		if entry.Mode == "100755" {
			mode = LibraryFileExec
		}
		if len(picked) >= MaxLibraryFiles {
			callbackErr = fmt.Errorf("library files exceed the limit of %d", MaxLibraryFiles)
			return callbackErr
		}
		picked = append(picked, selected{name: name, sha: entry.SHA, mode: mode})
		return nil
	})
	if err != nil {
		if callbackErr != nil {
			return nil, callbackErr
		}
		return nil, fmt.Errorf("cannot read .vole/ tree: %w", err)
	}
	if len(picked) == 0 {
		return []LibraryFile{}, nil
	}
	shas := make([]string, 0, len(picked))
	for _, p := range picked {
		shas = append(shas, p.sha)
	}
	sizes, err := g.BlobSizes(shas)
	if err != nil {
		return nil, fmt.Errorf("cannot size .vole/ files: %w", err)
	}
	for _, p := range picked {
		total += sizes[p.sha]
		if total > MaxLibraryBytes {
			return nil, fmt.Errorf("library files total more than %d bytes", MaxLibraryBytes)
		}
	}
	blobs, err := g.BlobsBySHA(shas)
	if err != nil {
		return nil, fmt.Errorf("cannot read .vole/ files: %w", err)
	}
	files := make([]LibraryFile, 0, len(picked))
	for _, p := range picked {
		content, ok := blobs[p.sha]
		if !ok {
			return nil, fmt.Errorf("library file %q has no content", p.name)
		}
		// Copy: BlobsBySHA shares one backing buffer across returns.
		copied := append([]byte(nil), content...)
		files = append(files, LibraryFile{Path: p.name, Content: copied, Mode: p.mode})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if _, err := ValidateLibraryFiles(files); err != nil {
		return nil, err
	}
	return files, nil
}

// MaterializeLibrary writes a pinned library tree into a fresh directory and
// makes it read-only, preserving executable bits. The caller removes it with
// RemoveLibrary.
func MaterializeLibrary(dir string, files []LibraryFile) error {
	if _, err := ValidateLibraryFiles(files); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	sorted := append([]LibraryFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var dirs []string
	for _, file := range sorted {
		if err := ValidateLibraryPath(file.Path); err != nil {
			return err
		}
		mode, err := LibraryMode(file.Mode)
		if err != nil {
			return fmt.Errorf("%s: %w", file.Path, err)
		}
		target := filepath.Join(dir, filepath.FromSlash(file.Path))
		parent := filepath.Dir(target)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		// Collect every directory under dir once so they can be made read-only
		// bottom-up after all files exist.
		for cur := parent; cur != dir && strings.HasPrefix(cur, dir+string(filepath.Separator)); cur = filepath.Dir(cur) {
			dirs = append(dirs, cur)
		}
		perm := os.FileMode(0o444)
		if mode == LibraryFileExec {
			perm = 0o555
		}
		if err := os.WriteFile(target, file.Content, 0o600); err != nil {
			return err
		}
		if err := os.Chmod(target, perm); err != nil {
			return err
		}
	}
	dirs = append(dirs, dir)
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			continue
		}
		seen[d] = true
		if err := os.Chmod(d, 0o555); err != nil {
			return err
		}
	}
	return nil
}

// RemoveLibrary removes a tree materialized by MaterializeLibrary. Directories
// were made read-only, so permissions are relaxed first.
func RemoveLibrary(dir string) error {
	if dir == "" {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // relaxing permissions is best-effort; os.RemoveAll reports the outcome
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o755)
		} else {
			_ = os.Chmod(p, 0o644)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

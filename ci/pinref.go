package ci

// Shared source references for reusable job definitions and cross-repository
// image definitions.
//
// A source may name an exact commit, a branch ref, a tag ref, or a bare branch
// or tag name:
//
//	0123456789abcdef0123456789abcdef01234567
//	refs/heads/main
//	refs/tags/v1.4.0
//	main
//
// Mutable refs are resolved once, when the job is queued, and the queued run
// pins the resolved commit. A later move of the branch or tag cannot change
// what an already-queued run executes.

import (
	"fmt"
	"regexp"
	"strings"

	"rodent.software/vole/core/git"
)

// PinRefKind classifies a requested source reference.
type PinRefKind int

const (
	// PinCommit is a full-length lowercase commit SHA.
	PinCommit PinRefKind = iota
	// PinBranch is a fully qualified branch ref (refs/heads/<name>).
	PinBranch
	// PinTag is a fully qualified tag ref (refs/tags/<name>).
	PinTag
	// PinShort is a bare branch or tag name, resolved against both namespaces.
	PinShort
)

// PinRef is one validated source reference. Requested is the source spelling,
// Kind says how to resolve it, and Name is the branch or tag name when Kind is
// not PinCommit.
type PinRef struct {
	Requested string
	Kind      PinRefKind
	Name      string
}

// IsCommit reports whether the reference is already an immutable full commit.
func (r PinRef) IsCommit() bool { return r.Kind == PinCommit }

// FullRef returns the fully qualified ref name for branch and tag refs, or ""
// for a commit or bare shorthand (which could name either namespace).
func (r PinRef) FullRef() string {
	switch r.Kind {
	case PinBranch:
		return "refs/heads/" + r.Name
	case PinTag:
		return "refs/tags/" + r.Name
	default:
		return ""
	}
}

var commitRefRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ParsePinRef validates a source reference. It accepts a 40-character lowercase
// commit SHA, a full refs/heads/ or refs/tags/ ref, or a bare branch/tag name.
// Short and uppercase SHAs are refused so they cannot be confused with mutable
// branch names.
func ParsePinRef(raw string) (PinRef, error) {
	invalid := func() error {
		return fmt.Errorf("%q is not an immutable full-length commit SHA (40 lowercase hex characters) or a branch/tag ref like refs/heads/main, refs/tags/v1.0.0, or main", raw)
	}
	switch {
	case raw == "":
		return PinRef{}, fmt.Errorf("a commit ref is required")
	case strings.ContainsAny(raw, " \t\r\n\x00"):
		return PinRef{}, invalid()
	}
	if commitRefRE.MatchString(raw) {
		return PinRef{Requested: raw, Kind: PinCommit}, nil
	}
	// Reject short or uppercase SHA-shaped strings rather than letting them look
	// like branch names.
	if looksLikeSHA(raw) {
		return PinRef{}, invalid()
	}
	if strings.HasPrefix(raw, "refs/") {
		switch {
		case strings.HasPrefix(raw, "refs/heads/"):
			name := strings.TrimPrefix(raw, "refs/heads/")
			if err := validateRefName(name, "branch"); err != nil {
				return PinRef{}, fmt.Errorf("%q is not a valid branch ref: %w", raw, err)
			}
			return PinRef{Requested: raw, Kind: PinBranch, Name: name}, nil
		case strings.HasPrefix(raw, "refs/tags/"):
			name := strings.TrimPrefix(raw, "refs/tags/")
			if err := validateRefName(name, "tag"); err != nil {
				return PinRef{}, fmt.Errorf("%q is not a valid tag ref: %w", raw, err)
			}
			return PinRef{Requested: raw, Kind: PinTag, Name: name}, nil
		default:
			return PinRef{}, fmt.Errorf("%q is not a supported ref; use a 40-character commit SHA, refs/heads/<branch>, or refs/tags/<tag>", raw)
		}
	}
	if err := validateRefName(raw, "branch or tag"); err != nil {
		return PinRef{}, invalid()
	}
	return PinRef{Requested: raw, Kind: PinShort, Name: raw}, nil
}

func looksLikeSHA(s string) bool {
	if len(s) == 0 {
		return false
	}
	hex := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			hex = false
			break
		}
	}
	if !hex {
		return false
	}
	// 40 or 64 hex characters are SHA-shaped; shorter hex strings are refused
	// too so a short SHA cannot silently become a branch name.
	return true
}

func validateRefName(name, kind string) error {
	switch {
	case name == "":
		return fmt.Errorf("a %s name is required", kind)
	case name == "@":
		return fmt.Errorf("%q is not a valid %s name", name, kind)
	case strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//"):
		return fmt.Errorf("%q is not a valid %s name", name, kind)
	case strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.Contains(name, "\\"):
		return fmt.Errorf("%q is not a valid %s name", name, kind)
	case strings.ContainsAny(name, " ~^:?*[\t\r\n\x00\x7f"):
		return fmt.Errorf("%q is not a valid %s name", name, kind)
	case strings.HasSuffix(name, "."):
		return fmt.Errorf("%q is not a valid %s name", name, kind)
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return fmt.Errorf("%q is not a valid %s name", name, kind)
		}
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return fmt.Errorf("%q is not a valid %s name", name, kind)
		}
	}
	return nil
}

// PinProvenance formats a pinned source for logs, records and pages. When a
// mutable ref was resolved to a different commit, both the requested ref and
// the resolved commit are shown.
func PinProvenance(base, requested, resolved string) string {
	if requested != "" && resolved != "" && requested != resolved {
		return base + "@" + requested + " (resolved " + resolved + ")"
	}
	if resolved != "" {
		return base + "@" + resolved
	}
	return base + "@" + requested
}

// ResolvePinRef resolves a validated source reference in g to an exact commit.
// Mutable refs are resolved using git's normal ref rules. A tag is peeled
// through annotated tag objects to the commit it names. A bare name that exists
// as both a branch and a tag is ambiguous and fails rather than choosing one.
// Resolution errors name the ref and never include file contents.
func ResolvePinRef(g *git.Repo, raw string) (string, error) {
	parsed, err := ParsePinRef(raw)
	if err != nil {
		return "", err
	}
	switch parsed.Kind {
	case PinCommit:
		resolved, err := g.RevParseFull(raw)
		if err != nil || resolved != raw {
			return "", fmt.Errorf("commit %s does not exist", raw)
		}
		return resolved, nil
	case PinBranch:
		return resolveBranch(g, raw, parsed.Name)
	case PinTag:
		return resolveTag(g, raw, parsed.Name)
	default:
		return resolveShort(g, parsed)
	}
}

func resolveShort(g *git.Repo, ref PinRef) (string, error) {
	branchRef := "refs/heads/" + ref.Name
	tagRef := "refs/tags/" + ref.Name
	branchExists := refRawExists(g, branchRef)
	tagExists := refRawExists(g, tagRef)
	switch {
	case branchExists && tagExists:
		return "", fmt.Errorf("ambiguous ref %q: matches both %s and %s; use the full ref", ref.Requested, branchRef, tagRef)
	case branchExists:
		return resolveBranch(g, branchRef, ref.Name)
	case tagExists:
		return resolveTag(g, tagRef, ref.Name)
	default:
		return "", fmt.Errorf("ref %q does not exist as a branch or tag", ref.Requested)
	}
}

func resolveBranch(g *git.Repo, full, name string) (string, error) {
	raw, err := g.RevParseRaw(full)
	if err != nil || raw == "" {
		return "", fmt.Errorf("branch %s does not exist", full)
	}
	kind, err := g.ObjectType(raw)
	if err != nil || kind != "commit" {
		return "", fmt.Errorf("branch %s does not point to a commit", full)
	}
	resolved, err := g.RevParseFull(full)
	if err != nil || resolved != raw {
		return "", fmt.Errorf("branch %s does not resolve to a commit", full)
	}
	return resolved, nil
}

func resolveTag(g *git.Repo, full, name string) (string, error) {
	raw, err := g.RevParseRaw(full)
	if err != nil || raw == "" {
		return "", fmt.Errorf("tag %s does not exist", full)
	}
	resolved, err := g.RevParseFull(full)
	if err != nil || resolved == "" {
		return "", fmt.Errorf("tag %s does not resolve to a commit", full)
	}
	return resolved, nil
}

func refRawExists(g *git.Repo, full string) bool {
	raw, err := g.RevParseRaw(full)
	return err == nil && raw != ""
}

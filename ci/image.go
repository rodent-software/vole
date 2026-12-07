package ci

// Image definitions for jobs.
//
// A workflow can name a registry image directly:
//
//	image: golang:1.27-bookworm
//
// or a definition kept under .vole/images:
//
//	image-file: go
//
// which resolves .vole/images/go.yaml:
//
//	version: 1
//	from: golang:1.27-bookworm
//	env:
//	  CGO_ENABLED: "0"
//	run:
//	  - apt-get update && apt-get install -y --no-install-recommends jq
//
// The file is a small, validated build recipe rather than a full Dockerfile. It is
// pinned when the job is queued, so editing the definition later cannot change what
// an already-queued run builds. The runner turns it into a Dockerfile and builds it
// with the container runtime it already has.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// ImageDir is where custom image definitions live, relative to the repository root.
	ImageDir = ".vole/images"

	MaxImageFileBytes = 64 << 10
	MaxImageRuns      = 100
	MaxImageEnv       = 64
	MaxImageValue     = 8 << 10
)

const pacaRefScheme = "paca://"

var (
	imageNameRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	imageRefRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@+~-]*$`)
	pacaDigestRE = regexp.MustCompile(`^sha256:[0-9a-fA-F]{64}$`)
	envNameRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// PacaImageRef is a parsed paca:// image reference:
//
//	paca://forge.example.com/acme/images/macos:latest
//	paca://forge.example.com/acme/images/macos@sha256:...
//
// Name is everything after the scheme and before the tag and digest, including
// the host and any repository path. Tag is empty when the reference names no tag.
// Digest is empty when the reference is not pinned.
type PacaImageRef struct {
	Name   string
	Tag    string
	Digest string
}

// ParsePacaImageRef parses s as a paca:// reference. ok is false when s uses a
// different scheme or none; err reports a paca:// reference that is malformed.
func ParsePacaImageRef(s string) (ref PacaImageRef, ok bool, err error) {
	if len(s) < len(pacaRefScheme) || !strings.EqualFold(s[:len(pacaRefScheme)], pacaRefScheme) {
		return PacaImageRef{}, false, nil
	}
	bad := func(format string, args ...any) (PacaImageRef, bool, error) {
		return PacaImageRef{}, true, fmt.Errorf(format, args...)
	}
	rest := s[len(pacaRefScheme):]
	switch {
	case rest == "":
		return bad("paca image reference %q has no name", s)
	case strings.Contains(rest, "://"):
		return bad("paca image reference %q contains a second scheme", s)
	}

	var digest string
	if index := strings.Index(rest, "@"); index >= 0 {
		digest = rest[index+1:]
		rest = rest[:index]
		if !pacaDigestRE.MatchString(digest) {
			return bad("paca image reference %q has an invalid digest; want sha256:<64 hex characters>", s)
		}
	}

	var tag string
	lastSlash := strings.LastIndex(rest, "/")
	lastColon := strings.LastIndex(rest, ":")
	if lastColon > lastSlash {
		tag = rest[lastColon+1:]
		rest = rest[:lastColon]
		if tag == "" {
			return bad("paca image reference %q has an empty tag", s)
		}
		if !imageRefRE.MatchString(tag) {
			return bad("paca image tag %q is not a tag (letters, digits, '.', '_', and '-', starting with a letter or digit)", tag)
		}
	}
	switch {
	case rest == "":
		return bad("paca image reference %q has no name", s)
	case strings.HasPrefix(rest, "/") || strings.HasSuffix(rest, "/"):
		return bad("paca image name %q must not start or end with '/'", rest)
	case path.Clean(rest) != rest:
		return bad("paca image name %q has an empty, '.', or '..' segment", rest)
	case !imageRefRE.MatchString(rest):
		return bad("paca image name %q is not a name (letters, digits, '.', '_', '/', ':', '+', '~' and '-')", rest)
	}
	return PacaImageRef{Name: rest, Tag: tag, Digest: digest}, true, nil
}

// String returns the reference in canonical form. The scheme and digest are
// lowercased so two spellings of one digest identify the same image.
func (r PacaImageRef) String() string {
	var b strings.Builder
	b.WriteString(pacaRefScheme)
	b.WriteString(r.Name)
	if r.Tag != "" {
		b.WriteString(":")
		b.WriteString(r.Tag)
	}
	if r.Digest != "" {
		b.WriteString("@")
		b.WriteString(strings.ToLower(r.Digest))
	}
	return b.String()
}

// ValidImageRef reports whether s is a plausible image reference. It accepts an
// OCI reference, a paca:// remote reference, or a local image name. It is
// deliberately narrower than either distribution grammar: it accepts the
// spellings people use in workflows and refuses whitespace, shell metacharacters,
// and a leading dash that a runtime CLI would read as an option.
func ValidImageRef(s string) error {
	switch {
	case s == "":
		return fmt.Errorf("an image reference is required")
	case len(s) > 255:
		return fmt.Errorf("image reference is %d bytes, limit 255", len(s))
	case strings.HasPrefix(s, "-"):
		return fmt.Errorf("%q starts with '-'", s)
	case strings.HasPrefix(s, "file:"):
		return fmt.Errorf("%q starts with 'file:', which is reserved for image-file definitions", s)
	case strings.Contains(s, ".."):
		return fmt.Errorf("%q contains '..'", s)
	case strings.Contains(s, "://"):
		if _, ok, err := ParsePacaImageRef(s); ok {
			return err
		}
		return fmt.Errorf("%q is a URL, not an image reference", s)
	case !imageRefRE.MatchString(s):
		return fmt.Errorf("%q is not an image reference (letters, digits, '.', '_', '/', ':', '@', '+', '~' and '-')", s)
	}
	return nil
}

// ImageName normalizes an image-file reference. The extension is optional:
// image-file: go and image-file: go.yaml both name .vole/images/go.yaml.
func ImageName(s string) (string, error) {
	name := strings.TrimSpace(s)
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
	if !imageNameRE.MatchString(name) {
		return "", fmt.Errorf("%q is not an image name (1-64 characters: lowercase letters, digits, '.', '_' and '-', starting with a letter or digit)", s)
	}
	return name, nil
}

// ImagePath is where a normalized image name lives.
func ImagePath(name string) string {
	return ImageDir + "/" + name + ".yaml"
}

// ImageDigest identifies the exact definition bytes. It is what a queued run pins.
func ImageDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return fmt.Sprintf("%x", sum)
}

// ImageDef is a validated custom image recipe.
type ImageDef struct {
	Version int
	From    string
	Env     map[string]string
	Run     []string
}

type rawImageDef struct {
	Version int               `yaml:"version"`
	From    string            `yaml:"from"`
	Env     map[string]string `yaml:"env"`
	Run     []string          `yaml:"run"`
}

// ParseImage validates one .vole/images file. Every problem is reported.
func ParseImage(path, content string) (*ImageDef, []string) {
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", path, fmt.Sprintf(format, args...)))
	}

	if len(content) > MaxImageFileBytes {
		bad("file is %d bytes, limit %d", len(content), MaxImageFileBytes)
		return nil, problems
	}
	var rw rawImageDef
	dec := yaml.NewDecoder(strings.NewReader(content))
	dec.KnownFields(true)
	if err := dec.Decode(&rw); err != nil {
		if err.Error() == "EOF" {
			bad("file is empty")
			return nil, problems
		}
		bad("%s", tidyYAMLError(err))
		return nil, problems
	}

	if rw.Version == 0 {
		bad("version is required (currently 1)")
	} else if rw.Version != 1 {
		bad("version %d is not supported; this server runs version 1", rw.Version)
	}
	from := strings.TrimSpace(rw.From)
	if err := ValidImageRef(from); err != nil {
		bad("from: %v", err)
	}
	if len(rw.Env) > MaxImageEnv {
		bad("%d environment entries, limit %d", len(rw.Env), MaxImageEnv)
	}
	env := make(map[string]string, len(rw.Env))
	keys := make([]string, 0, len(rw.Env))
	for k := range rw.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := rw.Env[k]
		switch {
		case !envNameRE.MatchString(k):
			bad("env: %q is not an environment variable name", k)
		case len(v) > MaxImageValue:
			bad("env.%s: value is %d bytes, limit %d", k, len(v), MaxImageValue)
		case strings.ContainsAny(v, "\r\n"):
			bad("env.%s: value must be one line", k)
		default:
			env[k] = v
		}
	}
	if len(rw.Run) > MaxImageRuns {
		bad("%d build steps, limit %d", len(rw.Run), MaxImageRuns)
	}
	var run []string
	for i, raw := range rw.Run {
		cmd := strings.TrimSpace(raw)
		switch {
		case cmd == "":
			bad("run[%d]: command is empty", i)
		case len(cmd) > MaxStepBytes:
			bad("run[%d]: command is %d bytes, limit %d", i, len(cmd), MaxStepBytes)
		case strings.ContainsAny(cmd, "\r\n"):
			bad("run[%d]: command must be one line (use && to join commands)", i)
		default:
			run = append(run, cmd)
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return &ImageDef{Version: rw.Version, From: from, Env: env, Run: run}, nil
}

// Dockerfile renders the recipe as the small Dockerfile the runner builds. Env
// values are quoted so spaces and quotes survive the Dockerfile parser.
func (d *ImageDef) Dockerfile() string {
	var b strings.Builder
	b.WriteString("# generated by vole from a .vole/images definition\n")
	b.WriteString("FROM ")
	b.WriteString(d.From)
	b.WriteByte('\n')
	keys := make([]string, 0, len(d.Env))
	for k := range d.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("ENV ")
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strconv.Quote(d.Env[k]))
		b.WriteByte('\n')
	}
	for _, cmd := range d.Run {
		// Exec form keeps the command's first word from being read as a Dockerfile
		// flag such as RUN --network=host. The recipe is still shell code, but it is
		// shell code inside the builder, not a build option.
		b.WriteString("RUN [\"/bin/sh\", \"-c\", ")
		b.WriteString(jsonString(cmd))
		b.WriteString("]\n")
	}
	return b.String()
}

func jsonString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSpace(b.String())
}

// RenderImage parses a pinned definition and returns its Dockerfile. The runner
// receives the definition text from the queue and validates it again before build.
func RenderImage(content string) (string, error) {
	def, problems := ParseImage("image definition", content)
	if len(problems) > 0 {
		return "", fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return def.Dockerfile(), nil
}

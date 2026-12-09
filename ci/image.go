package ci

// Image definitions for jobs.
//
// A workflow can name a Paca image directly:
//
//	image: paca://forge.example.com/paca/images/golang:1.27.4-bookworm@sha256:...
//
// or a local prepared Paca image:
//
//	image: tahoe-base
//
// It can also name a Pacafile kept under .vole/images:
//
//	image-file: go
//
// which resolves .vole/images/go.yaml:
//
//	apiVersion: paca.dev/v1alpha1
//	kind: Image
//	metadata:
//	  name: go
//	spec:
//	  platform: {os: linux, arch: amd64, boot: rootfs}
//	  from:
//	    image: paca://forge.example.com/paca/images/debian:bookworm@sha256:...
//	  build:
//	    shell: /bin/sh -c
//	    steps:
//	      - run: apt-get update && apt-get install -y --no-install-recommends jq
//	  image:
//	    env:
//	      CGO_ENABLED: "0"
//	  output:
//	    type: paca
//	    ref: paca://local/go:latest
//
// The schema is Paca's, parsed by Paca's own pacafile package: Vole does not keep
// a second image format. What this file adds is policy — where the file lives,
// what the runner honours, and what must be pinned — because a definition is
// code: its build runs in a guest on the runner. The text is pinned when the job
// is queued, so editing the definition later cannot change what an already-queued
// run builds. Both the base and the result are Paca artifacts: Vole does not
// pull, flatten, or import OCI images.

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"rodent.software/paca/artifact"
	"rodent.software/paca/pacafile"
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

// ValidImageRef reports whether s is a Paca image reference. It accepts a
// paca:// remote reference or a local prepared Paca image name, and refuses an
// OCI reference with a migration message: Vole runs Paca images only. It is
// deliberately narrow: a local name has no tag, slash, or digest, so an OCI
// spelling cannot be mistaken for one, and whitespace, shell metacharacters, and
// a leading dash that a runtime CLI would read as an option are refused.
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
		return fmt.Errorf("%q is a URL; a workflow image is a paca:// reference or a local Paca image name", s)
	case imageNameRE.MatchString(s):
		return nil
	default:
		return fmt.Errorf("%q is an OCI image reference; Vole runs Paca images only. Use a paca:// reference from the base-image set or a local prepared image name (see docs/images.md#migrating-from-oci-references)", s)
	}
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

// ImageDef is a validated .vole/images definition, reduced to what a Vole runner
// builds. A Pacafile is Paca's document; what is left here is the part the runner
// acts on, so the executor never reads a field it does not honour. A legacy
// definition has no File and no Platform until the old reader is deleted.
type ImageDef struct {
	// File is the parsed Pacafile, including its raw bytes and digest.
	File pacafile.File
	// Name is the image-file name: the file's base name without its extension.
	Name string
	// Platform is the guest the definition builds.
	Platform pacafile.Platform
	// From is the digest-pinned base image.
	From string
	// BuildEnv is spec.build.env: environment for the build steps only.
	BuildEnv map[string]string
	// Env is spec.image.env: the environment recorded in the image.
	Env map[string]string
	// Shell, User and Workdir are the build defaults from spec.build.
	Shell   string
	User    string
	Workdir string
	// Steps are the build steps, in order.
	Steps []ImageStep
}

// ImageStep is one spec.build.steps entry. Only run steps are accepted: a Vole
// runner builds the image before the job tree is mounted, so there is no context
// to copy from, and a job image is never rebooted while it is built.
type ImageStep struct {
	Run   string
	Env   map[string]string
	Cwd   string
	User  string
	Shell string
}

// ParseImage validates one .vole/images Pacafile. Every problem is reported.
//
// Paca's parser owns the schema, the field names, and the error text. The checks
// that follow are Vole's policy: a definition the runner could not build the way
// it says is refused at push time, not halfway through a job.
func ParseImage(where, content string) (*ImageDef, []string) {
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", where, fmt.Sprintf(format, args...)))
	}

	if strings.TrimSpace(where) == "" {
		bad("an image-file name is required")
		return nil, problems
	}
	name, err := ImageName(path.Base(where))
	if err != nil {
		bad("%v", err)
		return nil, problems
	}
	if len(content) > MaxImageFileBytes {
		bad("file is %d bytes, limit %d", len(content), MaxImageFileBytes)
		return nil, problems
	}
	if strings.TrimSpace(content) == "" {
		bad("file is empty")
		return nil, problems
	}
	if legacyShape(content) {
		return parseLegacyImage(where, name, content)
	}
	doc, err := pacafile.Parse([]byte(content))
	if err != nil {
		bad("%s", tidyPacafileError(err))
		return nil, problems
	}

	def := &ImageDef{
		File:     doc,
		Name:     name,
		Platform: doc.Spec.Platform,
		From:     strings.TrimSpace(doc.Spec.From.Image),
		Shell:    strings.TrimSpace(doc.Spec.Build.Shell),
		User:     strings.TrimSpace(doc.Spec.Build.User),
		Workdir:  strings.TrimSpace(doc.Spec.Build.Workdir),
	}
	if doc.Metadata.Name != name {
		bad("metadata.name %q must match the definition name %q", doc.Metadata.Name, name)
	}
	from, err := artifact.ParseReference(def.From)
	switch {
	case !strings.HasPrefix(strings.ToLower(def.From), pacaRefScheme):
		bad("spec.from.image must be a paca:// reference: Vole does not import an OCI or local image (%q)", def.From)
	case err != nil:
		bad("spec.from.image: %v", err)
	case from.Digest == "":
		bad("spec.from.image %q is not pinned; add @sha256:<digest> to the base so a rebuild is the same image", def.From)
	}
	out, err := artifact.ParseReference(doc.Spec.Output.Ref)
	switch {
	case err != nil:
		bad("spec.output.ref: %v", err)
	case !localReference(out):
		bad("spec.output.ref must be local, paca://local/... or file://...: the runner names the image by definition digest and does not publish it")
	}
	if doc.Spec.Resources.CPU != 0 || doc.Spec.Resources.Memory != "" || doc.Spec.Resources.Disk != "" {
		bad("spec.resources is not supported: the runner sets the VM's limits from the workflow and its own flags")
	}
	if doc.Spec.Context.Dir != "" || doc.Spec.Context.Ignore != "" {
		bad("spec.context is not supported: the image is built before the job tree is mounted")
	}
	if doc.Spec.Build.Timeout != "" {
		bad("spec.build.timeout is not supported: the job's timeout bounds the run")
	}
	if doc.Spec.Build.Cache {
		bad("spec.build.cache is not supported: the runner caches the built image by definition digest")
	}
	if doc.Spec.Build.Network == "none" {
		bad("spec.build.network: none is not supported: a package manager needs the build network")
	}
	if len(doc.Spec.Build.Secrets) > 0 {
		bad("spec.build.secrets is not supported: a Vole image build has no secrets")
	}
	if len(doc.Spec.Build.Caches) > 0 {
		bad("spec.build.caches is not supported: a Vole image build has no host mounts")
	}
	if len(doc.Spec.Image.Entrypoint) > 0 {
		bad("spec.image.entrypoint is not supported: the runner supplies the command")
	}
	if len(doc.Spec.Image.Cmd) > 0 {
		bad("spec.image.cmd is not supported: the runner supplies the command")
	}
	if doc.Spec.Image.WorkingDir != "" {
		bad("spec.image.workingDir is not supported: set spec.build.workdir or a step's cwd")
	}
	if doc.Spec.Image.User != "" {
		bad("spec.image.user is not supported: set spec.build.user or a step's user")
	}
	def.BuildEnv = imageEnv("spec.build.env", doc.Spec.Build.Env, bad)
	def.Env = imageEnv("spec.image.env", doc.Spec.Image.Env, bad)

	if len(doc.Spec.Build.Steps) > MaxImageRuns {
		bad("%d build steps, limit %d", len(doc.Spec.Build.Steps), MaxImageRuns)
	}
	for i, step := range doc.Spec.Build.Steps {
		where := fmt.Sprintf("spec.build.steps[%d]", i)
		switch {
		case step.Copy != nil:
			bad("%s: copy is not supported: the image is built before the job tree is mounted", where)
			continue
		case step.Reboot != nil:
			bad("%s: reboot is not supported", where)
			continue
		case step.Run == nil:
			continue
		}
		switch {
		case step.Timeout != "":
			bad("%s: timeout is not supported: the job's timeout bounds the run", where)
		case step.Cache:
			bad("%s: cache is not supported: the runner caches the built image by definition digest", where)
		case len(step.Secrets) > 0:
			bad("%s: secrets are not supported: a Vole image build has no secrets", where)
		case len(step.Caches) > 0:
			bad("%s: caches are not supported: a Vole image build has no host mounts", where)
		}
		command := strings.TrimSpace(*step.Run)
		if len(*step.Run) > MaxStepBytes {
			bad("%s: command is %d bytes, limit %d", where, len(*step.Run), MaxStepBytes)
		}
		def.Steps = append(def.Steps, ImageStep{
			Run:   command,
			Env:   imageEnv(where+".env", step.Env, bad),
			Cwd:   strings.TrimSpace(step.Cwd),
			User:  strings.TrimSpace(step.User),
			Shell: strings.TrimSpace(step.Shell),
		})
	}
	if len(doc.Spec.Build.Steps) == 0 {
		bad("spec.build.steps must not be empty")
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return def, nil
}

// imageEnv validates one environment mapping and returns the usable entries.
func imageEnv(where string, in map[string]string, bad func(string, ...any)) map[string]string {
	if len(in) > MaxImageEnv {
		bad("%s: %d entries, limit %d", where, len(in), MaxImageEnv)
	}
	out := make(map[string]string, len(in))
	keys := make([]string, 0, len(in))
	for key := range in {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := in[key]
		switch {
		case !envNameRE.MatchString(key):
			bad("%s: %q is not an environment variable name", where, key)
		case len(value) > MaxImageValue:
			bad("%s.%s: value is %d bytes, limit %d", where, key, len(value), MaxImageValue)
		case strings.ContainsAny(value, "\r\n"):
			bad("%s.%s: value must be one line", where, key)
		default:
			out[key] = value
		}
	}
	return out
}

// localReference reports whether ref names local state rather than a remote
// store, the same rule Paca uses when it decides whether a push was asked for.
func localReference(ref artifact.Reference) bool {
	return ref.Scheme == "file" ||
		(ref.Scheme == "paca" && (ref.Name == "local" || strings.HasPrefix(ref.Name, "local/")))
}

// legacyImageDef is the .vole/images format Vole used before Pacafiles. It is
// read only so a repository can still push while the instance it pushes to runs
// a release that predates Pacafiles: the pre-receive check is the server's, so
// the format has to be accepted on both sides of the upgrade. Delete this reader
// and oldImageShape once every instance running has the Pacafile release.
type legacyImageDef struct {
	Version int               `yaml:"version"`
	From    string            `yaml:"from"`
	Env     map[string]string `yaml:"env"`
	Run     []string          `yaml:"run"`
}

// parseLegacyImage reads the old shape with its old rules: a local prepared name
// or a tag is allowed in from, and its single env: applied to both the build and
// the image. It is translated into the same ImageDef the rest of Vole uses, so
// there is still one executor and one cache key.
func parseLegacyImage(where, name, content string) (*ImageDef, []string) {
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", where, fmt.Sprintf(format, args...)))
	}
	var rw legacyImageDef
	dec := yaml.NewDecoder(strings.NewReader(content))
	dec.KnownFields(true)
	if err := dec.Decode(&rw); err != nil {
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
	env := imageEnv("env", rw.Env, bad)
	if len(rw.Run) > MaxImageRuns {
		bad("%d build steps, limit %d", len(rw.Run), MaxImageRuns)
	}
	var steps []ImageStep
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
			steps = append(steps, ImageStep{Run: cmd})
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return &ImageDef{
		Name: name, From: from, BuildEnv: env, Env: env,
		Shell: "/bin/sh -c", Steps: steps,
	}, nil
}

// legacyShape reports whether content is a definition in the format Vole used
// before Pacafiles. A Pacafile is recognised by a key only it has, so a document
// that is missing apiVersion is still parsed as a Pacafile and reported by Paca
// as missing it, rather than being read as a different format.
func legacyShape(content string) bool {
	var keys map[string]any
	if err := yaml.Unmarshal([]byte(content), &keys); err != nil {
		return false
	}
	for _, key := range []string{"apiVersion", "kind", "metadata", "spec"} {
		if _, ok := keys[key]; ok {
			return false
		}
	}
	return true
}

// tidyPacafileError drops the Go type names yaml.v3 leaks into Paca's messages,
// which mean nothing to someone editing a definition.
func tidyPacafileError(err error) string {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "parse Pacafile: ")
	msg = strings.ReplaceAll(msg, "yaml: unmarshal errors:\n  ", "")
	for _, suffix := range []string{
		" not found in type pacafile.File",
		" not found in type pacafile.Metadata",
		" not found in type pacafile.Spec",
		" not found in type pacafile.Platform",
		" not found in type pacafile.From",
		" not found in type pacafile.Resources",
		" not found in type pacafile.Context",
		" not found in type pacafile.Build",
		" not found in type pacafile.Step",
		" not found in type pacafile.CopyStep",
		" not found in type pacafile.RebootStep",
		" not found in type pacafile.Image",
		" not found in type pacafile.Output",
	} {
		msg = strings.ReplaceAll(msg, suffix, " is not a known Pacafile key here")
	}
	msg = strings.ReplaceAll(msg, "yaml: ", "")
	return strings.TrimSpace(msg)
}

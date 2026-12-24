package ci

// Image definitions for jobs.
//
// A workflow can name a Paca image directly, by a self-contained Git+LFS
// locator or by a paca:// reference:
//
//	image: ssh://git@forge.example.com/paca.git/images/golang:1.27.4-bookworm@sha256:...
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
//	version: v1alpha2
//	name: go
//	platform: {os: linux, arch: amd64}
//	from: ssh://git@forge.example.com/paca.git/images/debian:bookworm@sha256:...
//	build:
//	  shell: /bin/sh -c
//	  steps:
//	    - run: apt-get update && apt-get install -y --no-install-recommends jq
//	image:
//	  env:
//	    CGO_ENABLED: "0"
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
	"rodent.software/paca/artifact/gitlfs"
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

const directImageExample = "ssh://git@forge.example.com/paca.git/images/alpine:latest"

var (
	imageNameRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	imageRefRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@+~-]*$`)
	pacaDigestRE = regexp.MustCompile(`^sha256:[0-9a-fA-F]{64}$`)
	envNameRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// PacaImageRef is a parsed image reference, either a paca:// reference or a
// self-contained Git+LFS locator:
//
//	paca://forge.example.com/acme/images/macos:latest
//	ssh://git@forge.example.com/paca.git/images/macos:latest@sha256:...
//
// Name is the logical image name (host and repository prefix plus image path),
// or for a direct locator the prefix derived from the repository URL. Tag is
// empty when the reference names no tag; Digest is empty when not pinned.
// Locator is set only for a direct locator and holds the repository URL plus
// image key, without tag or digest.
type PacaImageRef struct {
	Name    string
	Tag     string
	Digest  string
	Locator string
}

// ParsePacaImageRef parses s as a paca:// reference or a direct Git+LFS locator.
// ok is false when s is neither form; err reports a malformed reference.
func ParsePacaImageRef(s string) (ref PacaImageRef, ok bool, err error) {
	if len(s) < len(pacaRefScheme) || !strings.EqualFold(s[:len(pacaRefScheme)], pacaRefScheme) {
		return parseDirectPacaImageRef(s)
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

// parseDirectPacaImageRef parses a self-contained Git+LFS locator. The `.git/`
// boundary separates the Git remote URL from the image key, which is what makes
// the locator resolvable without a configured Paca remote:
//
//	ssh://git@forge.example.com/paca.git/images/alpine:latest
func parseDirectPacaImageRef(s string) (PacaImageRef, bool, error) {
	bad := func(format string, args ...any) (PacaImageRef, bool, error) {
		return PacaImageRef{}, true, fmt.Errorf(format, args...)
	}
	index := strings.Index(s, "://")
	isURL := index > 0
	scheme := ""
	if isURL {
		scheme = strings.ToLower(s[:index])
	}
	scpLike := !isURL && looksLikeSCPLocator(s)
	directScheme := isURL && (scheme == "ssh" || scheme == "http" || scheme == "https")
	if !directScheme && !scpLike {
		return PacaImageRef{}, false, nil
	}
	boundary := strings.Index(s, ".git/")
	if boundary < 0 {
		return bad("direct image URL locator %q needs an explicit .git/ boundary between the repository URL and image key, for example %s", s, directImageExample)
	}
	remoteURL := s[:boundary+len(".git")]
	imageKey := s[boundary+len(".git/"):]
	if imageKey == "" {
		return bad("direct image locator %q has no image key after .git/", s)
	}
	if strings.Contains(imageKey, "://") {
		return bad("direct image locator %q contains a second scheme", s)
	}

	var digest string
	if at := strings.Index(imageKey, "@"); at >= 0 {
		digest = imageKey[at+1:]
		imageKey = imageKey[:at]
		if !pacaDigestRE.MatchString(digest) {
			return bad("direct image locator %q has an invalid digest; want sha256:<64 hex characters>", s)
		}
	}
	var tag string
	lastSlash := strings.LastIndex(imageKey, "/")
	lastColon := strings.LastIndex(imageKey, ":")
	if lastColon > lastSlash {
		tag = imageKey[lastColon+1:]
		imageKey = imageKey[:lastColon]
		if tag == "" {
			return bad("direct image locator %q has an empty tag", s)
		}
		if !imageRefRE.MatchString(tag) {
			return bad("direct image locator %q has an invalid tag", s)
		}
	}
	switch {
	case imageKey == "":
		return bad("direct image locator %q has no image key after .git/", s)
	case strings.HasPrefix(imageKey, "/") || strings.HasSuffix(imageKey, "/"):
		return bad("direct image locator %q image key %q must not start or end with '/'", s, imageKey)
	case path.Clean(imageKey) != imageKey:
		return bad("direct image locator %q image key %q has an empty, '.', or '..' segment", s, imageKey)
	case !imageRefRE.MatchString(imageKey):
		return bad("direct image locator %q image key %q is not a name (letters, digits, '.', '_', '/', ':', '+', '~' and '-')", s, imageKey)
	}
	prefix, err := gitlfs.RemotePrefix(remoteURL)
	if err != nil {
		return bad("direct image locator %q: %v", s, err)
	}
	return PacaImageRef{
		Name: prefix + "/" + imageKey, Tag: tag, Digest: digest,
		Locator: remoteURL + "/" + imageKey,
	}, true, nil
}

// looksLikeSCPLocator recognizes Git's user@host:path SSH shorthand. Requiring a
// slash after the colon keeps bare image tags with digests from matching.
func looksLikeSCPLocator(value string) bool {
	colon := strings.Index(value, ":")
	if colon <= 0 || colon+1 >= len(value) {
		return false
	}
	left := value[:colon]
	right := value[colon+1:]
	if strings.Contains(left, "/") || strings.ContainsAny(left, " \t") {
		return false
	}
	at := strings.Index(left, "@")
	if at <= 0 || at == len(left)-1 {
		return false
	}
	return strings.Contains(right, "/")
}

// String returns the reference in canonical form. The scheme and digest are
// lowercased so two spellings of one digest identify the same image.
func (r PacaImageRef) String() string {
	var b strings.Builder
	if r.Locator != "" {
		b.WriteString(r.Locator)
	} else {
		b.WriteString(pacaRefScheme)
		b.WriteString(r.Name)
	}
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

// ValidImageRef reports whether s is an image reference. It accepts a direct
// Git+LFS locator, a paca:// remote reference, or a local prepared Paca image
// name, and refuses an OCI reference with a migration message: Vole runs Paca
// images only. It is deliberately narrow: a local name has no tag, slash, or
// digest, so an OCI spelling cannot be mistaken for one, and whitespace, shell
// metacharacters, and a leading dash that a runtime CLI would read as an option
// are refused.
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
	}
	if _, ok, err := ParsePacaImageRef(s); ok {
		return err
	}
	switch {
	case imageNameRE.MatchString(s):
		return nil
	case strings.Contains(s, "://"):
		return fmt.Errorf("%q is a URL; a workflow image is a direct Git locator (with a .git/ boundary), a paca:// reference, or a local Paca image name", s)
	default:
		return fmt.Errorf("%q is an OCI image reference; Vole runs Paca images only. Use a direct Git locator or paca:// reference from the base-image set, or a local prepared image name (see docs/images.md#migrating-from-oci-references)", s)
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

// ImageDef is a validated .vole/images Pacafile, reduced to what a Vole runner
// builds. The document is Paca's; what is left here is the part the runner acts
// on, so the executor never reads a field it does not honour.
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

// maskPacafileFrom replaces a direct Git+LFS base in a Pacafile's top-level
// from field with the equivalent logical paca:// reference so Paca's parser can
// validate the rest of the document. Vole restores the original value after.
func maskPacafileFrom(content string, ref PacaImageRef) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return "", err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return content, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return content, nil
	}
	logical := PacaImageRef{Name: ref.Name, Tag: ref.Tag, Digest: ref.Digest}.String()
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "from" {
			continue
		}
		value := root.Content[i+1]
		value.Kind = yaml.ScalarNode
		value.Tag = "!!str"
		value.Value = logical
		value.Style = 0
		out, err := yaml.Marshal(&doc)
		if err != nil {
			return "", err
		}
		return string(out), nil
	}
	return content, nil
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
	if notPacafile(content) {
		bad("a .vole/images file is a Pacafile: add name, from and build (see docs/workflows.md#image-reference)")
		return nil, problems
	}
	var raw struct {
		From  string         `yaml:"from"`
		Build map[string]any `yaml:"build"`
	}
	if err := yaml.Unmarshal([]byte(content), &raw); err == nil {
		if _, ok := raw.Build["vtpm"]; ok {
			bad("build.vtpm is not supported: Vole's image-file builder does not boot Windows builds with a vTPM")
			return nil, problems
		}
	}
	// Paca's current Pacafile parser only understands logical paca:// bases.
	// Parse a direct Git+LFS locator with Vole's parser and hand Paca an
	// equivalent logical reference, then restore the original text and base.
	fromRef, fromOK, fromErr := ParsePacaImageRef(strings.TrimSpace(raw.From))
	if fromOK && fromErr != nil {
		bad("from: %v", fromErr)
		return nil, problems
	}
	parseContent := content
	originalFrom := ""
	if fromOK && fromRef.Locator != "" {
		masked, err := maskPacafileFrom(content, fromRef)
		if err != nil {
			bad("from: %v", err)
			return nil, problems
		}
		parseContent = masked
		originalFrom = strings.TrimSpace(raw.From)
	}
	doc, err := pacafile.Parse([]byte(parseContent))
	if err != nil {
		bad("%s", tidyPacafileError(err))
		return nil, problems
	}
	if originalFrom != "" {
		doc.From = originalFrom
		doc.Raw = []byte(content)
		doc.Digest = artifact.FromBytes([]byte(content))
	}

	var platform pacafile.Platform
	if doc.Platform != nil {
		platform = *doc.Platform
	}
	def := &ImageDef{
		File:     doc,
		Name:     name,
		Platform: platform,
		From:     strings.TrimSpace(doc.From),
		Shell:    strings.TrimSpace(doc.Build.Shell),
		User:     strings.TrimSpace(doc.Build.User),
		Workdir:  strings.TrimSpace(doc.Build.Workdir),
	}
	if def.Shell == "" {
		if platform.OS == "windows" {
			def.Shell = "cmd /c"
		} else {
			def.Shell = "/bin/sh -c"
		}
	}
	if doc.Name != name {
		bad("name %q must match the definition name %q", doc.Name, name)
	}
	if doc.Platform == nil || platform.OS == "" || platform.Arch == "" {
		bad("platform.os and platform.arch are required: a job image names the guest it builds")
	}
	if doc.IsScratch() {
		if doc.Bootstrap == nil {
			bad("from: scratch requires a bootstrap section")
		} else {
			switch platform.OS {
			case "linux":
				if doc.Bootstrap.Linux == nil {
					bad("bootstrap.linux is required for a linux image")
				}
			case "macos":
				if doc.Bootstrap.MacOS == nil {
					bad("bootstrap.macos is required for a macos image")
				}
			case "windows":
				if doc.Bootstrap.Windows == nil {
					bad("bootstrap.windows is required for a windows image")
				}
			}
		}
	} else {
		from, ok, err := ParsePacaImageRef(def.From)
		switch {
		case !ok:
			bad("from must be a direct Git locator or paca:// reference: Vole does not import an OCI or local image (%q)", def.From)
		case err != nil:
			bad("from: %v", err)
		case from.Digest == "":
			bad("from %q is not pinned; add @sha256:<digest> to the base so a rebuild is the same image", def.From)
		}
	}
	if doc.Resources.CPU != 0 || doc.Resources.Memory != "" {
		bad("resources is not supported: the runner sets the VM's limits from the workflow and its own flags")
	}
	if doc.Context.Dir != "" {
		bad("context is not supported: the image is built before the job tree is mounted")
	}
	if doc.Build.Timeout != "" {
		bad("build.timeout is not supported: the job's timeout bounds the run")
	}
	if doc.Build.Network == "none" {
		bad("build.network: none is not supported: a package manager needs the build network")
	}
	if platform.OS == "windows" && def.User != "" {
		bad("build.user: guest user selection is not supported on Windows")
	}
	if len(doc.Build.Secrets) > 0 {
		bad("build.secrets is not supported: a Vole image build has no secrets")
	}
	if len(doc.Build.Caches) > 0 {
		bad("build.caches is not supported: a Vole image build has no host mounts")
	}
	if len(doc.Image.Entrypoint) > 0 {
		bad("image.entrypoint is not supported: the runner supplies the command")
	}
	if len(doc.Image.Cmd) > 0 {
		bad("image.cmd is not supported: the runner supplies the command")
	}
	if doc.Image.Workdir != "" {
		bad("image.workdir is not supported: set build.workdir or a step's workdir")
	}
	if doc.Image.User != "" {
		bad("image.user is not supported: set build.user or a step's user")
	}
	def.BuildEnv = imageEnv("build.env", doc.Build.Env, bad)
	def.Env = imageEnv("image.env", doc.Image.Env, bad)

	if len(doc.Build.Steps) > MaxImageRuns {
		bad("%d build steps, limit %d", len(doc.Build.Steps), MaxImageRuns)
	}
	for i, step := range doc.Build.Steps {
		where := fmt.Sprintf("build.steps[%d]", i)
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
		if platform.OS == "windows" && strings.TrimSpace(step.User) != "" {
			bad("%s: guest user selection is not supported on Windows", where)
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
			Cwd:   strings.TrimSpace(step.Workdir),
			User:  strings.TrimSpace(step.User),
			Shell: strings.TrimSpace(step.Shell),
		})
	}
	if len(doc.Build.Steps) == 0 {
		bad("build.steps must not be empty")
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

// notPacafile reports whether content has none of the keys a Pacafile starts
// with. It exists only to turn "field version is not a known Pacafile key" into a
// sentence that names the change, for a repository still holding the format Vole
// read before Pacafiles.
func notPacafile(content string) bool {
	var keys map[string]any
	if err := yaml.Unmarshal([]byte(content), &keys); err != nil {
		return false
	}
	for _, key := range []string{"build", "apiVersion", "kind", "metadata", "spec"} {
		if _, ok := keys[key]; ok {
			return false
		}
	}
	// The format Vole read before Pacafiles had top-level env and run, and
	// version was a number rather than a Pacafile version string.
	for _, key := range []string{"run", "env"} {
		if _, ok := keys[key]; ok {
			return true
		}
	}
	if version, ok := keys["version"]; ok {
		if _, isString := version.(string); !isString {
			return true
		}
	}
	return false
}

// tidyPacafileError drops the Go type names yaml.v3 leaks into Paca's messages,
// which mean nothing to someone editing a definition.
func tidyPacafileError(err error) string {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "parse Pacafile: ")
	msg = strings.ReplaceAll(msg, "yaml: unmarshal errors:\n  ", "")
	for _, suffix := range []string{
		" not found in type pacafile.File",
		" not found in type pacafile.Platform",
		" not found in type pacafile.Resources",
		" not found in type pacafile.Context",
		" not found in type pacafile.Build",
		" not found in type pacafile.Step",
		" not found in type pacafile.CopyStep",
		" not found in type pacafile.RebootStep",
		" not found in type pacafile.Image",
	} {
		msg = strings.ReplaceAll(msg, suffix, " is not a known Pacafile key here")
	}
	msg = strings.ReplaceAll(msg, "yaml: ", "")
	return strings.TrimSpace(msg)
}

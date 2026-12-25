package ci

// Image definitions for jobs.
//
// Every job names a PacaFile kept under .vole/images:
//
//	image-file: go
//
// which resolves .vole/images/go.yaml:
//
//	version: v1alpha2
//	name: go
//	bootstrap: ubuntu-24.04.5-amd64
//	build:
//	  shell: /bin/sh -c
//	  steps:
//	    - run: apt-get update && apt-get install -y --no-install-recommends jq
//	image:
//	  env:
//	    CGO_ENABLED: "0"
//
// The schema is Paca's, parsed by Paca's own pacafile package. Vole keeps no
// image storage: a definition is self-contained from installation media and is
// built on the runner host, then cached locally by the build-affecting parts of
// the definition. The text is pinned when the job is queued, so editing the
// definition later cannot change what an already-queued run builds.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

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

var (
	imageNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	envNameRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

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

// ImageBuildDigest identifies the image a parsed definition builds. Unlike
// ImageDigest it ignores comments, whitespace, formatting, and the definition
// name, so editing those reuses the runner's prepared image. Every input that
// affects the built guest is included in a canonical JSON form.
func ImageBuildDigest(def *ImageDef) string {
	if def == nil {
		return ""
	}
	key := struct {
		Platform  pacafile.Platform
		Bootstrap *pacafile.Bootstrap
		Shell     string
		User      string
		Workdir   string
		Network   string
		BuildEnv  map[string]string
		Env       map[string]string
		Policy    string
		Steps     []ImageStep
	}{
		Platform:  def.Platform,
		Bootstrap: def.File.Bootstrap,
		Shell:     def.Shell,
		User:      def.User,
		Workdir:   def.Workdir,
		Network:   def.File.Build.Network,
		BuildEnv:  def.BuildEnv,
		Env:       def.Env,
		Policy:    def.File.Image.Policy,
		Steps:     def.Steps,
	}
	data, err := json.Marshal(key)
	if err != nil {
		// Every field is a string, slice, map, or pointer to those; encoding
		// cannot fail for a validated definition.
		return ""
	}
	sum := sha256.Sum256(data)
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
	if notPacafile(content) {
		bad("a .vole/images file is a Pacafile: add name and bootstrap (see docs/workflows.md#image-reference)")
		return nil, problems
	}
	var raw struct {
		Build map[string]any `yaml:"build"`
	}
	if err := yaml.Unmarshal([]byte(content), &raw); err == nil {
		if _, ok := raw.Build["vtpm"]; ok {
			bad("build.vtpm is not supported: Vole's image-file builder does not boot Windows builds with a vTPM")
			return nil, problems
		}
	}
	doc, err := pacafile.Parse([]byte(content))
	if err != nil {
		bad("%s", tidyPacafileError(err))
		return nil, problems
	}

	var platform pacafile.Platform
	if doc.Platform != nil {
		platform = *doc.Platform
	}
	def := &ImageDef{
		File:     doc,
		Name:     name,
		Platform: platform,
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
	if doc.Bootstrap == nil {
		bad("bootstrap is required: every PacaFile is a complete image definition built from installation media")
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
			bad("%s: cache is not supported: the runner caches the built image from its definition", where)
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

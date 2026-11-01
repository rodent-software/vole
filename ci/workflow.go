// Package ci validates Vole's CI workflow files and defines the CI schema.
//
//	.vole/workflows/<name>.yaml
//
// The format is deliberately small: jobs of shell steps, filtered by branch. It
// is validated when it is pushed, so a broken workflow fails the push that
// introduced it instead of silently never running — which is the failure mode
// that wastes the most of a person's afternoon.
package ci

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	"gopkg.in/yaml.v3"
)

const (
	// Dir is where workflows live, relative to the repository root.
	Dir = ".vole/workflows"

	MaxFileBytes = 256 << 10
	MaxStepBytes = 64 << 10
	MaxJobs      = 50
	MaxSteps     = 100
	MaxArtifacts = 32
	// MaxLabels bounds runs-on. A job naming more than a handful of labels is
	// describing a specific machine, which is what --repos and the allowlist are for.
	MaxLabels = 8
	// MaxEnv and MaxEnvValue bound a job's environment, matching what an image
	// definition may set. An environment is configuration, not a payload.
	MaxEnv      = 64
	MaxEnvValue = 8 << 10
	// MaxArtifactPathBytes bounds one pattern. A declaration is a path, not a
	// manifest: the files it matches are discovered when the job runs.
	MaxArtifactPathBytes = 256
	// MaxNameBytes bounds a display name: a workflow, a job. It is a label on a
	// page, not a sentence.
	MaxNameBytes = 80
	// MaxDescriptionBytes bounds a display description. One sentence a reader can
	// repeat is enough to say what a workflow is for.
	MaxDescriptionBytes = 500
	// DefaultTimeout applies to a step that does not set one. A hung step must not
	// hold a runner forever.
	DefaultTimeout = 10 * time.Minute
	MaxTimeout     = time.Hour
	// Version is the only schema this binary understands.
	Version = 1
)

var (
	jobIDRE    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	branchGlob = regexp.MustCompile(`^[A-Za-z0-9*?\[\]!._/-]+$`)
	// labelRE is a runner label: what a workflow asks for with runs-on and what a
	// runner says it is with --label. Lowercase because a label is an identity, and
	// `Linux` and `linux` being different machines is a support question nobody wants.
	labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	// reservedEnv is what the sandbox itself sets. A job that could replace these
	// could make the container lie about being in CI or move HOME out of the writable
	// path, so they are refused rather than overridden.
	reservedEnv = map[string]bool{
		"CI":                  true,
		"VOLE_CI":             true,
		"GIT_TERMINAL_PROMPT": true,
		"HOME":                true,
		"TMPDIR":              true,
	}
)

// ValidLabel reports whether s can be a runner label. It is exported so the runner
// refuses a bad --label at startup with the same rule the workflow validator applies:
// a label that can never be stored would otherwise be a machine that silently never
// matches a job.
func ValidLabel(s string) error {
	if !labelRE.MatchString(s) {
		return fmt.Errorf("%q is not a runner label (1-32 characters: lowercase letters, digits, '.', '_' and '-', starting with a letter or digit)", s)
	}
	return nil
}

type Step struct {
	Name    string
	Run     string
	Timeout time.Duration
}

// Artifact declares an output of a job: a path pattern whose matches are uploaded
// when the steps succeed. It is a declaration rather than a step that calls the
// CLI, because a workflow is validated when it is pushed — a typo here fails the
// push, while a shell command would fail at run time, possibly much later.
type Artifact struct {
	Path string
	// Release publishes the matches as artifacts of the tag's release instead of
	// only as this run's outputs. It requires a tag-triggered workflow: a branch run
	// has no tag to attach to.
	Release bool
}

type Job struct {
	ID string
	// Name is the display name from `name:`, or the job ID when the job does not
	// declare one. The ID stays the key a run and a command line use; this is what
	// a reader sees.
	Name string
	// Description is an optional one-line summary of what the job does.
	Description string
	Steps       []Step
	// Labels are the runner labels this job requires (`runs-on`). Empty means any
	// runner: a workflow that says nothing about where it runs keeps the behaviour it
	// had before targeting existed. A job is only leased to a runner carrying every
	// label here, so this is a filter on machines, not a preference among them.
	Labels []string
	// Image is the image the job runs in. It is either a registry reference from
	// `image:` or `file:<name>` for a definition under .vole/images.
	Image string
	// ImageFile names the custom definition when `image-file:` was used. It is empty
	// for a registry image.
	ImageFile string
	// ImageDefinition is the pinned definition text for an image-file job. It is set
	// when the workflow is validated against the tree, so a queued run keeps the
	// definition it was queued from.
	ImageDefinition string
	// ImageSHA is the digest of ImageDefinition.
	ImageSHA string
	// Env is the environment every step of this job runs with, on top of the
	// image's own. It is where a job opts in to things the runner provides but does
	// not decide for it, such as the cache mounted at /cache.
	Env map[string]string
	// Artifacts are the files this job publishes as the run's outputs.
	Artifacts []Artifact
	// Pages, when set, publishes a directory as the repository's site. It is on the
	// job because a site is a build, and the job is the thing that builds.
	Pages *Pages
}

// Pages declares a site deploy: one directory, published as the site branch's tree.
// A directory rather than a glob, because "which tree is the site" has to have one
// answer.
type Pages struct {
	Path string
}

type Workflow struct {
	Path string
	// Name is the display name from `name:`, or the workflow file's base name when
	// it does not declare one. The path stays the identity; this is what a reader
	// sees.
	Name string
	// Description is an optional one-line summary of what the workflow is for.
	Description string
	// BlobSHA identifies the exact file contents queued for a run, so a workflow
	// edited after enqueue cannot change what an already-queued job executes.
	BlobSHA  string
	Version  int
	Branches []string
	// Tags are the tag patterns that trigger this ci. A tag run is how a
	// release build happens: the tag names what is being released.
	Tags []string
	Jobs []Job
}

// AppliesToTag reports whether this workflow should run for a tag push.
func (w *Workflow) AppliesToTag(tag string) bool {
	for _, pattern := range w.Tags {
		if ok, err := path.Match(pattern, tag); err == nil && ok {
			return true
		}
	}
	return false
}

// Applies reports whether this workflow should run for a push to branch.
//
// "*" means every branch, including names with slashes. path.Match would treat it
// as one path segment, which silently excluded contributor branches such as
// contrib/<account-name>/fix. Other patterns keep path.Match's one-segment rule, so
// "release/*" does not accidentally become "release/anything/at/all".
func (w *Workflow) Applies(branch string) bool {
	for _, pattern := range w.Branches {
		if pattern == "*" {
			return true
		}
		if ok, err := path.Match(pattern, branch); err == nil && ok {
			return true
		}
	}
	return false
}

type rawStep struct {
	Name    string `yaml:"name"`
	Run     string `yaml:"run"`
	Timeout string `yaml:"timeout"`
}

type rawArtifact struct {
	Path    string `yaml:"path"`
	Release bool   `yaml:"release"`
}

type rawPages struct {
	Path string `yaml:"path"`
}

type rawJob struct {
	Name        string            `yaml:"name"`
	Description string            `yaml:"description"`
	Steps       []rawStep         `yaml:"steps"`
	RunsOn      rawLabels         `yaml:"runs-on"`
	Image       string            `yaml:"image"`
	ImageFile   string            `yaml:"image-file"`
	Artifacts   []rawArtifact     `yaml:"artifacts"`
	Pages       *rawPages         `yaml:"pages"`
	Env         map[string]string `yaml:"env"`
}

// rawLabels accepts both spellings of runs-on, because both are the obvious way to
// write it: `runs-on: linux` when there is one label and `runs-on: [linux, arm64]`
// when there are several. Making the scalar a decode error would be a dialect
// difference with no purpose — the dialect is separate from GitHub's already, so it
// should not also fail on the spelling a person guessed.
type rawLabels []string

func (l *rawLabels) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		var s string
		if err := node.Decode(&s); err != nil {
			return err
		}
		*l = []string{s}
		return nil
	case yaml.SequenceNode:
		var v []string
		if err := node.Decode(&v); err != nil {
			return err
		}
		*l = v
		return nil
	}
	return fmt.Errorf("runs-on takes a label or a list of labels (runs-on: linux, or runs-on: [linux, arm64])")
}

type rawWorkflow struct {
	Version     int    `yaml:"version"`
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	On          struct {
		Push struct {
			// Pointers, so "absent" and "empty" stay different: a workflow with tags
			// and no branches runs only on tags, while one with neither runs on every
			// branch.
			Branches *[]string `yaml:"branches"`
			Tags     *[]string `yaml:"tags"`
		} `yaml:"push"`
	} `yaml:"on"`
	Jobs map[string]rawJob `yaml:"jobs"`
}

// Parse validates one workflow file. Every problem is reported, not just the first.
func Parse(file string, content string) (*Workflow, []string) {
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", file, fmt.Sprintf(format, args...)))
	}

	if len(content) > MaxFileBytes {
		bad("file is %d bytes, limit %d", len(content), MaxFileBytes)
		return nil, problems
	}

	var rw rawWorkflow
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
		bad("version is required (currently %d)", Version)
	} else if rw.Version != Version {
		bad("version %d is not supported; this server runs version %d", rw.Version, Version)
	}

	wf := &Workflow{Path: file, Version: rw.Version}
	if name, problem := displayText("name", rw.Name, MaxNameBytes); problem != "" {
		bad("%s", problem)
	} else if name != "" {
		wf.Name = name
	} else {
		// A workflow whose file does not declare a name is still called something:
		// the file's base name is the identity the path already gives it.
		wf.Name = workflowStem(file)
	}
	if desc, problem := displayText("description", rw.Description, MaxDescriptionBytes); problem != "" {
		bad("%s", problem)
	} else {
		wf.Description = desc
	}
	switch {
	case rw.On.Push.Branches != nil:
		wf.Branches = *rw.On.Push.Branches
	case rw.On.Push.Tags == nil:
		// Nothing was said, so this workflow is an ordinary push ci. Saying
		// "tags:" is saying what it triggers on, so it does not also mean branches.
		wf.Branches = []string{"*"}
	}
	for _, b := range wf.Branches {
		if strings.TrimSpace(b) == "" || !branchGlob.MatchString(b) || strings.Contains(b, "..") {
			bad("on.push.branches: %q is not a branch pattern", b)
		}
	}
	// Tags have no default: a workflow that runs on a tag push has to say so, or a
	// release build would fire on every push.
	if rw.On.Push.Tags != nil {
		for _, tg := range *rw.On.Push.Tags {
			if strings.TrimSpace(tg) == "" || !branchGlob.MatchString(tg) || strings.Contains(tg, "..") {
				bad("on.push.tags: %q is not a tag pattern", tg)
			}
			wf.Tags = append(wf.Tags, tg)
		}
	}

	if len(rw.Jobs) == 0 {
		bad("at least one job is required")
	}
	if len(rw.Jobs) > MaxJobs {
		bad("%d jobs, limit %d", len(rw.Jobs), MaxJobs)
	}

	// One site, one publisher: a second job declaring pages would race the first,
	// and the winner would depend on which runner finished last.
	pagesJobs := 0
	ids := make([]string, 0, len(rw.Jobs))
	for id := range rw.Jobs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		jr := rw.Jobs[id]
		if !jobIDRE.MatchString(id) {
			bad("jobs.%s: job names are 1-32 characters, lowercase letters, digits, - and _, starting with a letter", id)
		}
		if len(jr.Steps) == 0 {
			bad("jobs.%s: at least one step is required", id)
			continue
		}
		if len(jr.Steps) > MaxSteps {
			bad("jobs.%s: %d steps, limit %d", id, len(jr.Steps), MaxSteps)
		}
		job := Job{ID: id, Name: id}
		if name, problem := displayText("jobs."+id+".name", jr.Name, MaxNameBytes); problem != "" {
			bad("%s", problem)
		} else if name != "" {
			job.Name = name
		}
		if desc, problem := displayText("jobs."+id+".description", jr.Description, MaxDescriptionBytes); problem != "" {
			bad("%s", problem)
		} else {
			job.Description = desc
		}
		// Every job names the environment it runs in. Either a registry image or a
		// definition under .vole/images; one or the other, never both and never
		// neither. The definition content is resolved in CheckWithImages, where the
		// rest of the tree is available.
		image := strings.TrimSpace(jr.Image)
		imageFile := strings.TrimSpace(jr.ImageFile)
		switch {
		case image != "" && imageFile != "":
			bad("jobs.%s: image and image-file are mutually exclusive", id)
		case image == "" && imageFile == "":
			bad("jobs.%s: image or image-file is required", id)
		case image != "":
			if err := ValidImageRef(image); err != nil {
				bad("jobs.%s.image: %v", id, err)
			} else {
				job.Image = image
			}
		default:
			name, err := ImageName(imageFile)
			if err != nil {
				bad("jobs.%s.image-file: %v", id, err)
			} else {
				job.ImageFile = name
				job.Image = "file:" + name
			}
		}
		// runs-on is validated here rather than at lease time: a label a job asks for and
		// no runner can ever carry leaves the job queued forever, which looks like a busy
		// pool rather than a mistake. A typo fails the push that introduced it.
		if len(jr.RunsOn) > MaxLabels {
			bad("jobs.%s: %d runs-on labels, limit %d", id, len(jr.RunsOn), MaxLabels)
		}
		seenLabels := map[string]bool{}
		for _, raw := range jr.RunsOn {
			label := strings.TrimSpace(raw)
			if label == "" {
				bad("jobs.%s.runs-on: an empty label names no runner", id)
				continue
			}
			if err := ValidLabel(label); err != nil {
				bad("jobs.%s.runs-on: %v", id, err)
				continue
			}
			if seenLabels[label] {
				continue // a repeated label asks for nothing more than one does
			}
			seenLabels[label] = true
			job.Labels = append(job.Labels, label)
		}
		for i, sr := range jr.Steps {
			where := fmt.Sprintf("jobs.%s.steps[%d]", id, i)
			run := strings.TrimSpace(sr.Run)
			if run == "" {
				bad("%s: run is required (this runs a shell command)", where)
				continue
			}
			if len(sr.Run) > MaxStepBytes {
				bad("%s: run is %d bytes, limit %d", where, len(sr.Run), MaxStepBytes)
			}
			step := Step{Name: strings.TrimSpace(sr.Name), Run: run, Timeout: DefaultTimeout}
			if sr.Timeout != "" {
				d, err := time.ParseDuration(sr.Timeout)
				switch {
				case err != nil:
					bad("%s.timeout: %q is not a duration (try 90s, 10m)", where, sr.Timeout)
				case d <= 0:
					bad("%s.timeout: must be positive", where)
				case d > MaxTimeout:
					bad("%s.timeout: %s exceeds the %s limit", where, d, MaxTimeout)
				default:
					step.Timeout = d
				}
			}
			if step.Name == "" {
				step.Name = firstLine(run)
			}
			job.Steps = append(job.Steps, step)
		}
		if len(jr.Artifacts) > MaxArtifacts {
			bad("jobs.%s: %d artifact declarations, limit %d", id, len(jr.Artifacts), MaxArtifacts)
		}
		for i, ar := range jr.Artifacts {
			where := fmt.Sprintf("jobs.%s.artifacts[%d]", id, i)
			p := strings.TrimSpace(ar.Path)
			if err := ValidateArtifactPath(p); err != nil {
				bad("%s: %v", where, err)
				continue
			}
			if ar.Release && len(wf.Tags) == 0 {
				bad("%s: release artifacts need a tag trigger; add on.push.tags so the build "+
					"knows which release it is publishing", where)
				continue
			}
			job.Artifacts = append(job.Artifacts, Artifact{Path: p, Release: ar.Release})
		}
		// The job's own environment. The runner sets a small fixed set (CI,
		// VOLE_CI, HOME, TMPDIR, GIT_TERMINAL_PROMPT) that the sandbox depends on,
		// so a workflow cannot replace those: the refusal names the variable rather
		// than letting docker's last-wins rule silently disagree with the sandbox.
		if len(jr.Env) > MaxEnv {
			bad("jobs.%s: %d environment variables, limit %d", id, len(jr.Env), MaxEnv)
		}
		names := make([]string, 0, len(jr.Env))
		for name := range jr.Env {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			value := jr.Env[name]
			switch {
			case !envNameRE.MatchString(name):
				bad("jobs.%s.env: %q is not a variable name (letters, digits and _, not starting with a digit)", id, name)
				continue
			case reservedEnv[name]:
				bad("jobs.%s.env: %s is set by the runner and cannot be replaced", id, name)
				continue
			case strings.ContainsAny(value, "\r\n"):
				bad("jobs.%s.env.%s: the value must be one line", id, name)
				continue
			case len(value) > MaxEnvValue:
				bad("jobs.%s.env.%s: the value is %d bytes, limit %d", id, name, len(value), MaxEnvValue)
				continue
			}
			if job.Env == nil {
				job.Env = map[string]string{}
			}
			job.Env[name] = value
		}
		if jr.Pages != nil {
			where := fmt.Sprintf("jobs.%s.pages.path", id)
			p := strings.TrimSpace(jr.Pages.Path)
			if err := ValidatePagesPath(p); err != nil {
				bad("%s: %v", where, err)
			} else {
				job.Pages = &Pages{Path: strings.TrimSuffix(p, "/")}
				if pagesJobs++; pagesJobs > 1 {
					bad("jobs.%s: only one job per workflow may publish the site; two jobs would "+
						"race to be the site's tree", id)
				}
			}
		}
		wf.Jobs = append(wf.Jobs, job)
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return wf, nil
}

// Check validates workflow files given as path to contents, e.g. a pushed tree. It
// has no image definitions to resolve, so a workflow that uses image-file is
// reported as missing its definition. Callers with a tree use CheckWithImages.
func Check(files map[string]string) ([]*Workflow, []string) {
	return CheckWithImages(files, nil)
}

// CheckWithImages validates workflows and the .vole/images definitions they
// reference. Every image file is parsed, even when unreferenced, so a broken
// definition fails the push that introduced it rather than a later build.
func CheckWithImages(files, images map[string]string) ([]*Workflow, []string) {
	var out []*Workflow
	var problems []string

	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, p := range paths {
		if !strings.HasPrefix(p, Dir+"/") {
			continue
		}
		rel := strings.TrimPrefix(p, Dir+"/")
		if strings.Contains(rel, "/") {
			problems = append(problems, fmt.Sprintf(
				"%s: workflows live directly in %s, not in subdirectories", p, Dir))
			continue
		}
		if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
			problems = append(problems, fmt.Sprintf(
				"%s: a workflow file must end in .yaml or .yml", p))
			continue
		}
		wf, probs := Parse(p, files[p])
		problems = append(problems, probs...)
		if wf != nil {
			out = append(out, wf)
		}
	}

	// One name per definition. A go.yaml and a go.yml would make image-file: go
	// ambiguous, which is a mistake better caught here than at build time.
	type foundImage struct {
		path    string
		content string
	}
	byName := map[string]foundImage{}
	imagePaths := make([]string, 0, len(images))
	for p := range images {
		imagePaths = append(imagePaths, p)
	}
	sort.Strings(imagePaths)
	for _, p := range imagePaths {
		if !strings.HasPrefix(p, ImageDir+"/") {
			continue
		}
		rel := strings.TrimPrefix(p, ImageDir+"/")
		if strings.Contains(rel, "/") {
			problems = append(problems, fmt.Sprintf(
				"%s: image definitions live directly in %s, not in subdirectories", p, ImageDir))
			continue
		}
		if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
			problems = append(problems, fmt.Sprintf(
				"%s: an image definition must end in .yaml or .yml", p))
			continue
		}
		name, err := ImageName(rel)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		def, probs := ParseImage(p, images[p])
		problems = append(problems, probs...)
		if def == nil {
			continue
		}
		if prev, exists := byName[name]; exists {
			problems = append(problems, fmt.Sprintf(
				"%s: image name %q is already defined by %s", p, name, prev.path))
			continue
		}
		byName[name] = foundImage{path: p, content: images[p]}
	}

	for _, wf := range out {
		for i := range wf.Jobs {
			job := &wf.Jobs[i]
			if job.ImageFile == "" {
				continue
			}
			found, ok := byName[job.ImageFile]
			if !ok {
				problems = append(problems, fmt.Sprintf(
					"%s: jobs.%s.image-file: %q has no %s",
					wf.Path, job.ID, job.ImageFile, ImagePath(job.ImageFile)))
				continue
			}
			job.ImageDefinition = found.content
			job.ImageSHA = ImageDigest(found.content)
		}
	}
	return out, problems
}

// tidyYAMLError drops the Go type name yaml.v3 leaks into its messages, which
// means nothing to someone editing a ci.
func tidyYAMLError(err error) string {
	msg := err.Error()
	msg = strings.ReplaceAll(msg, "yaml: unmarshal errors:\n  ", "")
	for _, suffix := range []string{
		" not found in type ci.rawJob",
		" not found in type ci.rawStep",
		" not found in type ci.rawWorkflow",
		" not found in type ci.rawImageDef",
		" not found in type ci.raw",
	} {
		msg = strings.ReplaceAll(msg, suffix, " is not a known key here")
	}
	msg = strings.ReplaceAll(msg, "yaml: ", "")
	return strings.TrimSpace(msg)
}

// displayText trims a display name or description and reports why it cannot be
// shown on a page. An absent value is not a problem: the caller supplies the
// default, such as the job ID.
func displayText(where, value string, max int) (text, problem string) {
	text = strings.TrimSpace(value)
	switch {
	case text == "":
		return "", ""
	case len(text) > max:
		return "", fmt.Sprintf("%s: %d bytes, limit %d", where, len(text), max)
	case strings.ContainsFunc(text, func(r rune) bool {
		return r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029'
	}):
		return "", fmt.Sprintf("%s: must be one line of text", where)
	}
	return text, ""
}

// workflowStem is the display name a workflow gets when it declares none: the
// file's base name without its .yaml or .yml extension.
func workflowStem(file string) string {
	base := file
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	return strings.TrimSuffix(strings.TrimSuffix(base, ".yaml"), ".yml")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len(s) > 60 {
		s = s[:57] + "..."
	}
	return s
}

// At loads and validates the workflows in a git tree, with the blob id of each
// file so a run can be pinned to the version it was queued from.
func At(g *git.Repo, commit string) ([]*Workflow, []string) {
	if commit == "" || commit == git.ZeroSHA {
		return nil, nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return nil, []string{fmt.Sprintf("cannot read %s: %v", Dir, err)}
	}
	files := map[string]string{}
	images := map[string]string{}
	shas := map[string]string{}
	for _, e := range blobs {
		switch {
		case strings.HasPrefix(e.Name, Dir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return nil, []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			files[e.Name] = string(data)
			shas[e.Name] = e.SHA
		case strings.HasPrefix(e.Name, ImageDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return nil, []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			images[e.Name] = string(data)
		}
	}
	wfs, problems := CheckWithImages(files, images)
	for _, wf := range wfs {
		wf.BlobSHA = shas[wf.Path]
	}
	return wfs, problems
}

// ValidateTree checks the workflows in a git tree. Called from pre-receive, so a
// bad workflow fails the push that introduced it.
func ValidateTree(g *git.Repo, commit string) []string {
	if commit == "" || commit == git.ZeroSHA {
		return nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return []string{fmt.Sprintf("cannot read %s: %v", Dir, err)}
	}
	files := map[string]string{}
	images := map[string]string{}
	for _, e := range blobs {
		switch {
		case strings.HasPrefix(e.Name, Dir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			files[e.Name] = string(data)
		case strings.HasPrefix(e.Name, ImageDir+"/"):
			data, err := g.BlobBySHA(e.SHA)
			if err != nil {
				return []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
			}
			images[e.Name] = string(data)
		}
	}
	_, problems := CheckWithImages(files, images)
	return problems
}

// CheckDir validates the workflows in a working tree, for `vole workflow check`.
func CheckDir(root string) ([]*Workflow, []string, error) {
	read := func(dir string, into map[string]string) error {
		return filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir)), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".yaml") && !strings.HasSuffix(d.Name(), ".yml") {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				rel = p
			}
			into[filepath.ToSlash(rel)] = string(data)
			return nil
		})
	}
	files := map[string]string{}
	images := map[string]string{}
	if err := read(Dir, files); err != nil {
		return nil, nil, err
	}
	if err := read(ImageDir, images); err != nil {
		return nil, nil, err
	}
	wfs, problems := CheckWithImages(files, images)
	return wfs, problems, nil
}

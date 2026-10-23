// Package workflow validates Vole's CI workflow files.
//
//	.vole/workflows/<name>.yaml
//
// The format is deliberately small: jobs of shell steps, filtered by branch. It
// is validated when it is pushed, so a broken workflow fails the push that
// introduced it instead of silently never running — which is the failure mode
// that wastes the most of a person's afternoon.
package workflow

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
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
	// MaxArtifactPathBytes bounds one pattern. A declaration is a path, not a
	// manifest: the files it matches are discovered when the job runs.
	MaxArtifactPathBytes = 256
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
)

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
	ID    string
	Steps []Step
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
	// BlobSHA identifies the exact file contents queued for a run, so a workflow
	// edited after enqueue cannot change what an already-queued job executes.
	BlobSHA  string
	Version  int
	Branches []string
	// Tags are the tag patterns that trigger this workflow. A tag run is how a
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
func (w *Workflow) Applies(branch string) bool {
	for _, pattern := range w.Branches {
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
	Steps     []rawStep     `yaml:"steps"`
	Artifacts []rawArtifact `yaml:"artifacts"`
	Pages     *rawPages     `yaml:"pages"`
}

type rawWorkflow struct {
	Version int `yaml:"version"`
	On      struct {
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
	switch {
	case rw.On.Push.Branches != nil:
		wf.Branches = *rw.On.Push.Branches
	case rw.On.Push.Tags == nil:
		// Nothing was said, so this workflow is an ordinary push workflow. Saying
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
		job := Job{ID: id}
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
			switch {
			case p == "":
				bad("%s: path is required (a glob relative to the checkout, e.g. dist/*)", where)
				continue
			case len(p) > MaxArtifactPathBytes:
				bad("%s: path is %d bytes, limit %d", where, len(p), MaxArtifactPathBytes)
				continue
			case strings.HasPrefix(p, "/") || filepath.IsAbs(p):
				bad("%s: %q must be relative to the checkout", where, p)
				continue
			case strings.Contains("/"+p+"/", "/../") || p == "..":
				bad("%s: %q climbs out of the checkout", where, p)
				continue
			case strings.HasSuffix(p, "/"):
				bad("%s: %q names a directory; declare the files, e.g. %s*", where, p, p)
				continue
			case strings.Contains(p, "**"):
				bad("%s: %q uses **, which does not mean what it does elsewhere; use %s*",
					where, p, strings.SplitN(p, "**", 2)[0])
				continue
			}
			if _, err := path.Match(p, "probe"); err != nil {
				bad("%s: %q is not a glob", where, p)
				continue
			}
			if ar.Release && len(wf.Tags) == 0 {
				bad("%s: release artifacts need a tag trigger; add on.push.tags so the build "+
					"knows which release it is publishing", where)
				continue
			}
			job.Artifacts = append(job.Artifacts, Artifact{Path: p, Release: ar.Release})
		}
		if jr.Pages != nil {
			where := fmt.Sprintf("jobs.%s.pages.path", id)
			p := strings.TrimSpace(jr.Pages.Path)
			switch {
			case p == "":
				bad("%s: a directory is required, e.g. site/ or dist", where)
			case len(p) > MaxArtifactPathBytes:
				bad("%s: path is %d bytes, limit %d", where, len(p), MaxArtifactPathBytes)
			case strings.HasPrefix(p, "/") || filepath.IsAbs(p):
				bad("%s: %q must be relative to the checkout", where, p)
			case strings.Contains("/"+p+"/", "/../") || p == "..":
				bad("%s: %q climbs out of the checkout", where, p)
			case strings.ContainsAny(p, "*?["):
				bad("%s: %q is a glob; a site is one directory, not a set of them", where, p)
			default:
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

// Check validates workflow files given as path to contents, e.g. a pushed tree.
func Check(files map[string]string) ([]*Workflow, []string) {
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
	return out, problems
}

// tidyYAMLError drops the Go type name yaml.v3 leaks into its messages, which
// means nothing to someone editing a workflow.
func tidyYAMLError(err error) string {
	msg := err.Error()
	msg = strings.ReplaceAll(msg, "yaml: unmarshal errors:\n  ", "")
	for _, suffix := range []string{
		" not found in type workflow.rawJob",
		" not found in type workflow.rawStep",
		" not found in type workflow.rawWorkflow",
		" not found in type workflow.raw",
	} {
		msg = strings.ReplaceAll(msg, suffix, " is not a known key here")
	}
	msg = strings.ReplaceAll(msg, "yaml: ", "")
	return strings.TrimSpace(msg)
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
func At(g *gitx.Repo, commit string) ([]*Workflow, []string) {
	if commit == "" || commit == gitx.ZeroSHA {
		return nil, nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return nil, []string{fmt.Sprintf("cannot read %s: %v", Dir, err)}
	}
	files := map[string]string{}
	shas := map[string]string{}
	for _, e := range blobs {
		if !strings.HasPrefix(e.Name, Dir+"/") {
			continue
		}
		data, err := g.BlobBySHA(e.SHA)
		if err != nil {
			return nil, []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
		}
		files[e.Name] = string(data)
		shas[e.Name] = e.SHA
	}
	wfs, problems := Check(files)
	for _, wf := range wfs {
		wf.BlobSHA = shas[wf.Path]
	}
	return wfs, problems
}

// ValidateTree checks the workflows in a git tree. Called from pre-receive, so a
// bad workflow fails the push that introduced it.
func ValidateTree(g *gitx.Repo, commit string) []string {
	if commit == "" || commit == gitx.ZeroSHA {
		return nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return []string{fmt.Sprintf("cannot read %s: %v", Dir, err)}
	}
	files := map[string]string{}
	for _, e := range blobs {
		if !strings.HasPrefix(e.Name, Dir+"/") {
			continue
		}
		data, err := g.BlobBySHA(e.SHA)
		if err != nil {
			return []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
		}
		files[e.Name] = string(data)
	}
	_, problems := Check(files)
	return problems
}

// CheckDir validates the workflows in a working tree, for `vole workflow check`.
func CheckDir(root string) ([]*Workflow, []string, error) {
	pattern := filepath.Join(root, filepath.FromSlash(Dir), "*.y*ml")
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return nil, nil, err
	}
	files := map[string]string{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, nil, err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			rel = p
		}
		files[filepath.ToSlash(rel)] = string(data)
	}
	wfs, problems := Check(files)
	return wfs, problems, nil
}

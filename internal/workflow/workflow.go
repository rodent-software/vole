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

type Job struct {
	ID    string
	Steps []Step
}

type Workflow struct {
	Path string
	// BlobSHA identifies the exact file contents queued for a run, so a workflow
	// edited after enqueue cannot change what an already-queued job executes.
	BlobSHA  string
	Version  int
	Branches []string
	Jobs     []Job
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

type rawJob struct {
	Steps []rawStep `yaml:"steps"`
}

type rawWorkflow struct {
	Version int `yaml:"version"`
	On      struct {
		Push struct {
			Branches []string `yaml:"branches"`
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
	wf.Branches = rw.On.Push.Branches
	if len(wf.Branches) == 0 {
		wf.Branches = []string{"*"}
	}
	for _, b := range wf.Branches {
		if strings.TrimSpace(b) == "" || !branchGlob.MatchString(b) || strings.Contains(b, "..") {
			bad("on.push.branches: %q is not a branch pattern", b)
		}
	}

	if len(rw.Jobs) == 0 {
		bad("at least one job is required")
	}
	if len(rw.Jobs) > MaxJobs {
		bad("%d jobs, limit %d", len(rw.Jobs), MaxJobs)
	}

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

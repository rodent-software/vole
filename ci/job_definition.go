package ci

// Shared job definitions from pinned public library repositories.
//
// A caller job names one definition file in another repository at a commit or
// branch/tag ref:
//
//	uses: factory/.vole/jobs/review.yaml@<40-char-commit-sha>
//	uses: factory/.vole/jobs/review.yaml@refs/heads/main
//
// The definition is a single job with optional typed inputs and declared secrets,
// stored directly under .vole/jobs/ in the library repository. The server resolves
// the requested ref once to an exact commit and pins that commit, the definition
// and the library's whole .vole/ tree into the queued job. The runner materializes those pinned bytes read-only and
// exposes their root as $VOLE_LIBRARY_ROOT. It never re-resolves a ref, and the
// caller repository remains the working checkout.

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// JobDefinitionDir is where shared job definitions live, relative to the library
// repository root.
const JobDefinitionDir = ".vole/jobs"

// MaxJobDefinitionSecrets bounds the secret names a shared job definition may
// declare.
const MaxJobDefinitionSecrets = 20

// JobDefinitionSecret is one secret a shared job definition accepts from its
// caller. The name is the alias the definition's job sees; the caller supplies an
// explicit source secret name in its own repository.
type JobDefinitionSecret struct {
	Required bool
}

// JobDefinition is a single job template that another workflow can call with
// `uses:`. Inputs use the same schema and limits as manual dispatch inputs, and
// Secrets are the names a caller may map, each with an optional required flag.
type JobDefinition struct {
	Path        string
	Version     int
	Name        string
	Description string
	Inputs      map[string]DispatchInput
	Secrets     map[string]JobDefinitionSecret
	Job         Job
}

// rawJobDefinition strictly decodes the root of a shared job definition. Only
// version, name, description, inputs, secrets and job are accepted; the old
// callable-workflow shape is refused with a message pointing at .vole/jobs.
type rawJobDefinition struct {
	Version     int
	VersionSet  bool
	Name        string
	Description string
	Inputs      map[string]rawDispatchInput
	Secrets     map[string]rawJobDefinitionSecret
	Job         yaml.Node
	JobSet      bool
}

type rawJobDefinitionSecret struct {
	Required bool
}

func (d *rawJobDefinition) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expects a mapping with version, optional name and description, inputs, secrets and job")
	}
	seenTop := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		if seenTop[key] {
			return fmt.Errorf("field %s is specified more than once", key)
		}
		seenTop[key] = true
		value := node.Content[i+1]
		switch key {
		case "version":
			if err := value.Decode(&d.Version); err != nil {
				return fmt.Errorf("version: %w", err)
			}
			d.VersionSet = true
		case "name":
			if value.Tag == "!!null" {
				continue
			}
			if err := value.Decode(&d.Name); err != nil {
				return fmt.Errorf("name: %w", err)
			}
		case "description":
			if value.Tag == "!!null" {
				continue
			}
			if err := value.Decode(&d.Description); err != nil {
				return fmt.Errorf("description: %w", err)
			}
		case "inputs":
			if value.Tag == "!!null" {
				continue
			}
			if value.Kind != yaml.MappingNode {
				return fmt.Errorf("inputs expects a mapping of names to input definitions")
			}
			d.Inputs = map[string]rawDispatchInput{}
			for j := 0; j < len(value.Content); j += 2 {
				name := value.Content[j].Value
				if _, dup := d.Inputs[name]; dup {
					return fmt.Errorf("inputs.%s is specified more than once", name)
				}
				in, err := decodeDispatchInput(value.Content[j+1])
				if err != nil {
					return fmt.Errorf("inputs.%s: %w", name, err)
				}
				d.Inputs[name] = in
			}
		case "secrets":
			if value.Tag == "!!null" {
				continue
			}
			if value.Kind != yaml.MappingNode {
				return fmt.Errorf("secrets expects a mapping of names to declarations like {required: true}")
			}
			d.Secrets = map[string]rawJobDefinitionSecret{}
			for j := 0; j < len(value.Content); j += 2 {
				name := value.Content[j].Value
				if _, dup := d.Secrets[name]; dup {
					return fmt.Errorf("secrets.%s is specified more than once", name)
				}
				declNode := value.Content[j+1]
				decl := rawJobDefinitionSecret{}
				if declNode.Tag != "!!null" {
					if declNode.Kind != yaml.MappingNode {
						return fmt.Errorf("secrets.%s expects a mapping like {required: true}", name)
					}
					seen := map[string]bool{}
					for k := 0; k < len(declNode.Content); k += 2 {
						field := declNode.Content[k].Value
						if seen[field] {
							return fmt.Errorf("secrets.%s.%s is specified more than once", name, field)
						}
						seen[field] = true
						if field != "required" {
							return fmt.Errorf("field %s is not a known key here", field)
						}
						if err := declNode.Content[k+1].Decode(&decl.Required); err != nil {
							return fmt.Errorf("secrets.%s.required: %w", name, err)
						}
					}
				}
				d.Secrets[name] = decl
			}
		case "job":
			d.JobSet = true
			d.Job = *value
		case "on":
			if nodeHasKey(value, "workflow-call") {
				return fmt.Errorf("on.workflow-call is no longer supported; shared job definitions live under %s/ and declare inputs, secrets and a single job: at the top level", JobDefinitionDir)
			}
			return fmt.Errorf("on is not allowed in a shared job definition; triggers belong to workflows, and shared job definitions live under %s/", JobDefinitionDir)
		case "jobs":
			return fmt.Errorf("jobs is not allowed in a shared job definition; shared job definitions live under %s/ and declare the single job under job", JobDefinitionDir)
		case "concurrency":
			return fmt.Errorf("concurrency is not allowed in a shared job definition")
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	return nil
}

func nodeHasKey(node *yaml.Node, key string) bool {
	if node == nil || node.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return true
		}
	}
	return false
}

func mappingNodeKeys(node yaml.Node) map[string]bool {
	keys := map[string]bool{}
	if node.Kind != yaml.MappingNode {
		return keys
	}
	for i := 0; i < len(node.Content); i += 2 {
		keys[node.Content[i].Value] = true
	}
	return keys
}

// ParseJobDefinition validates one shared job definition file. The definition's
// single `job:` uses the normal single-job schema and validation; nested `uses:`
// and `with:`, job-level concurrency, and secrets not declared at the root are
// refused.
func ParseJobDefinition(file string, content string) (*JobDefinition, []string) {
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", file, fmt.Sprintf(format, args...)))
	}
	if len(content) > MaxFileBytes {
		bad("file is %d bytes, limit %d", len(content), MaxFileBytes)
		return nil, problems
	}

	var raw rawJobDefinition
	dec := yaml.NewDecoder(strings.NewReader(content))
	if err := dec.Decode(&raw); err != nil {
		if err.Error() == "EOF" {
			bad("file is empty")
			return nil, problems
		}
		bad("%s", tidyYAMLError(err))
		return nil, problems
	}
	if !raw.VersionSet {
		bad("version is required (currently %d)", Version)
	} else if raw.Version != Version {
		bad("version %d is not supported; this server runs version %d", raw.Version, Version)
	}

	def := &JobDefinition{Path: file, Version: raw.Version}
	if name, problem := displayText("name", raw.Name, MaxNameBytes); problem != "" {
		bad("%s", problem)
	} else {
		def.Name = name
	}
	if desc, problem := displayText("description", raw.Description, MaxDescriptionBytes); problem != "" {
		bad("%s", problem)
	} else {
		def.Description = desc
	}

	inputs, inputProblems := parseInputMap("inputs", raw.Inputs)
	for _, problem := range inputProblems {
		bad("%s", problem)
	}
	def.Inputs = inputs

	secrets, secretProblems := parseJobDefinitionSecrets(raw.Secrets)
	for _, problem := range secretProblems {
		bad("%s", problem)
	}
	def.Secrets = secrets

	if !raw.JobSet || raw.Job.Kind == 0 || raw.Job.Tag == "!!null" {
		bad("job is required")
	} else if raw.Job.Kind != yaml.MappingNode {
		bad("job expects a mapping with the job's fields")
	} else {
		keys := mappingNodeKeys(raw.Job)
		forbidden := false
		if keys["uses"] {
			bad("job.uses: a shared job definition may not call another shared job definition")
			forbidden = true
		}
		if keys["with"] {
			bad("job.with: only a job using uses may declare with")
			forbidden = true
		}
		if keys["concurrency"] {
			bad("job.concurrency: a shared job definition may not declare concurrency")
			forbidden = true
		}
		if !forbidden {
			jobYAML, err := yaml.Marshal(&raw.Job)
			if err != nil {
				bad("job: %v", err)
			} else {
				var b strings.Builder
				b.WriteString("version: 1\njobs:\n  job:\n")
				for _, line := range strings.Split(strings.TrimRight(string(jobYAML), "\n"), "\n") {
					b.WriteString("    ")
					b.WriteString(line)
					b.WriteString("\n")
				}
				wf, probs := Parse(file, b.String())
				for _, p := range probs {
					problems = append(problems, remapJobDefinitionProblem(file, p))
				}
				if wf != nil && len(wf.Jobs) == 1 {
					job := wf.Jobs[0]
					// Check parsed fields as well as raw keys: YAML merge keys can
					// expand uses, with or concurrency after the raw mapping is
					// inspected.
					if job.Uses != nil {
						bad("job.uses: a shared job definition may not call another shared job definition")
						forbidden = true
					}
					if job.With != nil {
						bad("job.with: only a job using uses may declare with")
						forbidden = true
					}
					if job.Concurrency != nil {
						bad("job.concurrency: a shared job definition may not declare concurrency")
						forbidden = true
					}
					if !forbidden {
						for _, name := range job.Secrets {
							if _, ok := secrets[name]; !ok {
								bad("job.secrets: %s is not declared under secrets", name)
							}
						}
						def.Job = job
					}
				}
			}
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return def, nil
}

func remapJobDefinitionProblem(file, problem string) string {
	problem = strings.ReplaceAll(problem, file+": jobs.job", file+": job")
	problem = strings.ReplaceAll(problem, "jobs.job", "job")
	return problem
}

func parseJobDefinitionSecrets(raw map[string]rawJobDefinitionSecret) (map[string]JobDefinitionSecret, []string) {
	var problems []string
	secrets := map[string]JobDefinitionSecret{}
	if len(raw) > MaxJobDefinitionSecrets {
		problems = append(problems, fmt.Sprintf("secrets: %d secrets, limit %d",
			len(raw), MaxJobDefinitionSecrets))
	}
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		where := "secrets." + name
		if err := ValidateSecretName(name); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", where, err))
			continue
		}
		if reservedEnv[name] {
			problems = append(problems, fmt.Sprintf("%s: %s is set by the runner, so a job definition secret cannot replace it", where, name))
			continue
		}
		secrets[name] = JobDefinitionSecret{Required: raw[name].Required}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return secrets, nil
}

// ResolveInputs applies the shared job definition's declared types, defaults and
// required flags to the caller's literal with values.
func (d *JobDefinition) ResolveInputs(given map[string]string) (map[string]string, []string) {
	if d == nil {
		return nil, []string{"this shared job definition is missing"}
	}
	return resolveInputValues(d.Inputs, given)
}

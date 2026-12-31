package ci

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Concurrency policy values. Queue serializes one active run per group; Latest
// treats the newest run as the only work worth doing and retires older queued runs,
// optionally asking a running job to stop.
const (
	ConcurrencyQueue  = "queue"
	ConcurrencyLatest = "latest"

	// Concurrency scope records where the block was declared. A workflow-level
	// group locks workflow occurrences; jobs inside one occurrence may run in
	// parallel. A job-level group locks the individual jobs that name it.
	ConcurrencyScopeWorkflow = "workflow"
	ConcurrencyScopeJob      = "job"

	// MaxConcurrencyGroupParts bounds one group key. A key is a short identity, not
	// a query language.
	MaxConcurrencyGroupParts = 8
	// MaxConcurrencyLiteralBytes bounds a literal group name.
	MaxConcurrencyLiteralBytes = 128
	// MaxConcurrencyKeyBytes bounds the resolved key stored on a run.
	MaxConcurrencyKeyBytes = 1024
)

// Concurrency groups runs across jobs and workflow occurrences. Group holds the
// ordered set of typed selectors that make the key; Policy decides whether later
// runs queue behind an active one or supersede older work. CancelInProgress only
// has meaning with Policy Latest and asks an interruptible running job to stop.
type Concurrency struct {
	Group            []string
	Policy           string
	CancelInProgress bool
}

// ConcurrencyContext is the pinned run data selectors resolve against. Values are
// optional by trigger: validation rejects a selector a workflow's triggers cannot
// guarantee, and Resolve still refuses an empty value rather than silently
// collapsing unrelated runs into one group.
type ConcurrencyContext struct {
	Ref        string
	Branch     string
	Workflow   string
	Job        string
	Trigger    string
	Subject    string
	Entity     string
	CommentID  string
	TriggerRun string
}

// rawConcurrency accepts `concurrency:` as a mapping with group, policy and
// cancel-in-progress. Set records that the key was present so an empty value is an
// error rather than "not configured".
type rawConcurrency struct {
	Set              bool
	Group            []string
	Policy           string
	CancelInProgress bool
}

func (c *rawConcurrency) UnmarshalYAML(node *yaml.Node) error {
	c.Set = true
	if node.Tag == "!!null" || node.Kind != yaml.MappingNode {
		return fmt.Errorf("expects a mapping like {group: issue, policy: latest}")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "group":
			if value.Tag == "!!null" {
				return fmt.Errorf("group is required")
			}
			switch value.Kind {
			case yaml.ScalarNode:
				var one string
				if err := value.Decode(&one); err != nil {
					return fmt.Errorf("group: %w", err)
				}
				c.Group = []string{one}
			case yaml.SequenceNode:
				var list []string
				if err := value.Decode(&list); err != nil {
					return fmt.Errorf("group: %w", err)
				}
				c.Group = list
			default:
				return fmt.Errorf("group takes a selector or a list of selectors")
			}
		case "policy":
			if err := value.Decode(&c.Policy); err != nil {
				return fmt.Errorf("policy: %w", err)
			}
		case "cancel-in-progress":
			if err := value.Decode(&c.CancelInProgress); err != nil {
				return fmt.Errorf("cancel-in-progress: %w", err)
			}
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	return nil
}

// parseConcurrency validates one concurrency block against the workflow's triggers.
// A selector has to be available for every trigger that can queue this workflow;
// otherwise a tag run or manual dispatch would resolve an empty key at admission.
func parseConcurrency(raw rawConcurrency, where string, wf *Workflow, bad func(string, ...any)) *Concurrency {
	if !raw.Set {
		return nil
	}
	if len(raw.Group) == 0 {
		bad("%s.group is required; use a selector such as ref, branch, workflow, job, entity, subject, workflow-run, or literal:<name>", where)
		return nil
	}
	if len(raw.Group) > MaxConcurrencyGroupParts {
		bad("%s.group: %d selectors, limit %d", where, len(raw.Group), MaxConcurrencyGroupParts)
	}
	seen := map[string]bool{}
	var group []string
	for _, rawSelector := range raw.Group {
		selector := strings.TrimSpace(rawSelector)
		if err := validateConcurrencySelector(selector); err != nil {
			bad("%s.group: %v", where, err)
			continue
		}
		if seen[selector] {
			continue
		}
		seen[selector] = true
		group = append(group, selector)
	}
	policy := strings.TrimSpace(raw.Policy)
	if policy == "" {
		policy = ConcurrencyQueue
	}
	switch policy {
	case ConcurrencyQueue, ConcurrencyLatest:
	default:
		bad("%s.policy: %q is not a concurrency policy; use %q or %q", where, policy, ConcurrencyQueue, ConcurrencyLatest)
	}
	if raw.CancelInProgress && policy != ConcurrencyLatest {
		bad("%s.cancel-in-progress: true requires policy: latest; policy: queue only serializes runs", where)
	}
	if len(group) == 0 {
		return nil
	}
	sort.Strings(group)
	c := &Concurrency{Group: group, Policy: policy, CancelInProgress: raw.CancelInProgress}
	if wf != nil {
		for _, selector := range group {
			name := concurrencySelectorName(selector)
			if name == "literal" {
				continue
			}
			for _, trigger := range workflowConcurrencyTriggers(wf) {
				if !trigger.selectors[name] {
					bad("%s.group: %s is not available for %s runs; use a selector available to every trigger or add it to a job-level concurrency block", where, selector, trigger.name)
					break
				}
			}
		}
	}
	return c
}

func validateConcurrencySelector(selector string) error {
	switch selector {
	case "ref", "branch", "workflow", "job", "trigger", "entity", "issue", "change-request", "comment", "subject", "workflow-run":
		return nil
	}
	if name, ok := strings.CutPrefix(selector, "literal:"); ok {
		if name == "" {
			return fmt.Errorf("literal: needs a non-empty name")
		}
		if len(name) > MaxConcurrencyLiteralBytes {
			return fmt.Errorf("literal name is %d bytes, limit %d", len(name), MaxConcurrencyLiteralBytes)
		}
		for _, r := range name {
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("literal name may not contain control characters")
			}
		}
		return nil
	}
	return fmt.Errorf("%q is not a concurrency selector; use ref, branch, workflow, job, trigger, entity, issue, change-request, comment, subject, workflow-run, or literal:<name>", selector)
}

func concurrencySelectorName(selector string) string {
	if _, ok := strings.CutPrefix(selector, "literal:"); ok {
		return "literal"
	}
	return selector
}

type concurrencyTriggerAvailability struct {
	name      string
	selectors map[string]bool
}

// workflowConcurrencyTriggers returns the selector sets each trigger that can
// queue this workflow makes available. A workflow with several triggers narrows to
// the intersection of these sets.
func workflowConcurrencyTriggers(wf *Workflow) []concurrencyTriggerAvailability {
	base := func(extra ...string) map[string]bool {
		out := map[string]bool{"ref": true, "workflow": true, "job": true, "trigger": true}
		for _, s := range extra {
			out[s] = true
		}
		return out
	}
	var triggers []concurrencyTriggerAvailability
	if len(wf.Branches) > 0 {
		triggers = append(triggers, concurrencyTriggerAvailability{"push branch", base("branch")})
	}
	if len(wf.Tags) > 0 {
		triggers = append(triggers, concurrencyTriggerAvailability{"push tag", base()})
	}
	if wf.ChangeRequest != nil {
		triggers = append(triggers, concurrencyTriggerAvailability{"change-request", base("branch", "entity", "change-request", "subject")})
	}
	if wf.ChangeRequestReview != nil {
		triggers = append(triggers, concurrencyTriggerAvailability{"change-request-review", base("branch", "entity", "subject")})
	}
	if wf.Issues != nil {
		triggers = append(triggers, concurrencyTriggerAvailability{"issue", base("branch", "entity", "issue", "subject")})
	}
	if wf.Comments != nil {
		triggers = append(triggers, concurrencyTriggerAvailability{"comment", base("branch", "entity", "comment", "subject")})
	}
	if wf.WorkflowsDone != nil {
		triggers = append(triggers, concurrencyTriggerAvailability{"workflow-run", base("workflow-run")})
	}
	if len(wf.Schedules) > 0 {
		triggers = append(triggers, concurrencyTriggerAvailability{"schedule", base("branch")})
	}
	if wf.Dispatch != nil {
		triggers = append(triggers, concurrencyTriggerAvailability{"workflow-dispatch", base("branch")})
	}
	return triggers
}

// Resolve turns the configured selectors into the canonical group key stored on a
// run. Selectors are sorted at parse time and each value is escaped so a branch name
// containing a delimiter cannot collide with another group's components.
func (c *Concurrency) Resolve(ctx ConcurrencyContext) (string, error) {
	if c == nil || len(c.Group) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(c.Group))
	for _, selector := range c.Group {
		name := concurrencySelectorName(selector)
		var value string
		if name == "literal" {
			value = strings.TrimPrefix(selector, "literal:")
		} else {
			switch selector {
			case "ref":
				value = ctx.Ref
			case "branch":
				value = ctx.Branch
			case "workflow":
				value = ctx.Workflow
			case "job":
				value = ctx.Job
			case "trigger":
				value = ctx.Trigger
			case "entity":
				value = ctx.Entity
			case "issue", "change-request":
				value = ctx.Entity
			case "comment":
				value = ctx.CommentID
			case "subject":
				value = ctx.Subject
			case "workflow-run":
				value = ctx.TriggerRun
			}
		}
		if value == "" {
			return "", fmt.Errorf("concurrency selector %q has no value for this run", selector)
		}
		parts = append(parts, name+"="+escapeConcurrencyPart(value))
	}
	key := strings.Join(parts, ";")
	if len(key) > MaxConcurrencyKeyBytes {
		return "", fmt.Errorf("concurrency group key is %d bytes, limit %d", len(key), MaxConcurrencyKeyBytes)
	}
	return key, nil
}

func escapeConcurrencyPart(value string) string {
	replacer := strings.NewReplacer("%", "%25", ";", "%3B", "=", "%3D", "\x1f", "%1F")
	return replacer.Replace(value)
}

package ci

import (
	"strings"
	"testing"
)

func TestParseConcurrencyValidatesAndSorts(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/agent.yaml", `version: 1
name: agent
on:
  issue:
    types: [assigned]
concurrency:
  group: [workflow, issue, issue]
  policy: latest
  cancel-in-progress: true
jobs:
  agent:
    guest: linux-amd64
    image-file: base
    steps:
      - run: echo hi
`)
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	if wf.Concurrency == nil {
		t.Fatal("workflow concurrency was not parsed")
	}
	if got := strings.Join(wf.Concurrency.Group, ","); got != "issue,workflow" {
		t.Fatalf("group = %q, want sorted unique issue,workflow", got)
	}
	if wf.Concurrency.Policy != ConcurrencyLatest || !wf.Concurrency.CancelInProgress {
		t.Fatalf("concurrency = %+v", wf.Concurrency)
	}
	if wf.Jobs[0].Interruptible != true {
		t.Fatal("jobs are interruptible by default")
	}
}

func TestParseJobConcurrencyAndInterruptible(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/deploy.yaml", `version: 1
on:
  workflow-dispatch:
concurrency:
  group: ref
  policy: queue
jobs:
  deploy:
    guest: linux-amd64
    image-file: base
    interruptible: false
    concurrency:
      group:
        - workflow
        - job
        - literal:production
      policy: latest
      cancel-in-progress: true
    steps:
      - run: echo deploy
`)
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	job := wf.Jobs[0]
	if job.Interruptible {
		t.Fatal("interruptible: false was not applied")
	}
	if job.Concurrency == nil {
		t.Fatal("job concurrency was not parsed")
	}
	if got := strings.Join(job.Concurrency.Group, ","); got != "job,literal:production,workflow" {
		t.Fatalf("job group = %q", got)
	}
	if job.Concurrency.Policy != ConcurrencyLatest || !job.Concurrency.CancelInProgress {
		t.Fatalf("job concurrency = %+v", job.Concurrency)
	}
}

func TestParseConcurrencyRejectsInvalidBlocks(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"missing group": `concurrency:
  policy: queue`,
		"unknown field": `concurrency:
  group: ref
  typo: true`,
		"bad policy": `concurrency:
  group: ref
  policy: newest`,
		"cancel with queue": `concurrency:
  group: ref
  policy: queue
  cancel-in-progress: true`,
		"bad selector": `concurrency:
  group: brnch`,
		"empty literal": `concurrency:
  group: "literal:"`,
		"too many selectors": `concurrency:
  group: [ref, ref, ref, ref, ref, ref, ref, ref, ref]`,
		"null block": `concurrency:`,
	}
	for name, block := range cases {
		t.Run(name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/ci.yaml", "version: 1\non:\n  push:\njobs:\n  test:\n    guest: linux-amd64\n    image-file: base\n    steps:\n      - run: true\n"+block+"\n")
			if len(problems) == 0 {
				t.Fatal("invalid concurrency block was accepted")
			}
		})
	}
}

func TestParseConcurrencySelectorAvailability(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		on         string
		group      string
		wantBad    bool
		wantDetail string
	}{
		{"tag with branch", "  push:\n    tags: ['v*']", "branch", true, "push tag"},
		{"branch with entity", "  push:\n    branches: [main]", "entity", true, "push branch"},
		{"issue with comment", "  issue:", "comment", true, "issue"},
		{"comment with issue", "  comment:", "issue", true, "comment"},
		{"comment entity subject", "  comment:", "[entity, subject, comment, branch]", false, ""},
		{"workflow run with branch", "  workflow-run:", "branch", true, "workflow-run"},
		{"workflow run valid", "  workflow-run:", "[ref, workflow, workflow-run]", false, ""},
		{"push and issue with issue", "  push:\n    branches: [main]\n  issue:", "issue", true, "push branch"},
		{"issue with entity and issue", "  issue:", "[workflow, issue, entity, subject]", false, ""},
		{"multiple events with entity", "  issue:\n  comment:", "[entity, subject, workflow]", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := "version: 1\non:\n" + tc.on + "\nconcurrency:\n  group: " + tc.group +
				"\njobs:\n  test:\n    guest: linux-amd64\n    image-file: base\n    steps:\n      - run: true\n"
			_, problems := Parse(".vole/workflows/ci.yaml", text)
			if tc.wantBad && len(problems) == 0 {
				t.Fatalf("selector %q was accepted for %s", tc.group, tc.name)
			}
			if !tc.wantBad && len(problems) > 0 {
				t.Fatalf("valid selector %q failed for %s: %v", tc.group, tc.name, problems)
			}
			if tc.wantBad && tc.wantDetail != "" {
				joined := strings.Join(problems, "\n")
				if !strings.Contains(joined, tc.wantDetail) {
					t.Fatalf("problems %q do not name trigger %q", joined, tc.wantDetail)
				}
			}
		})
	}
}

func TestConcurrencyResolveIsCanonicalAndEscaped(t *testing.T) {
	t.Parallel()
	c := &Concurrency{Group: []string{"branch", "literal:deploy;=x"}, Policy: ConcurrencyLatest}
	key, err := c.Resolve(ConcurrencyContext{Branch: "release/v1;=2", Workflow: ".vole/workflows/deploy.yaml", Job: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	want := "branch=release/v1%3B%3D2;literal=deploy%3B%3Dx"
	if key != want {
		t.Fatalf("Resolve = %q, want %q", key, want)
	}
	if _, err := (&Concurrency{Group: []string{"issue"}}).Resolve(ConcurrencyContext{}); err == nil {
		t.Fatal("missing selector value was accepted")
	}
	if _, err := (&Concurrency{Group: []string{"literal:" + strings.Repeat("a", MaxConcurrencyKeyBytes+1)}}).
		Resolve(ConcurrencyContext{}); err == nil {
		t.Fatal("oversized key was accepted")
	}
	if key, err := (*Concurrency)(nil).Resolve(ConcurrencyContext{}); err != nil || key != "" {
		t.Fatalf("nil concurrency = %q, %v", key, err)
	}
}

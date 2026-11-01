package ci

import (
	"strings"
	"testing"
	"time"
)

const triggerWorkflow = `version: 1
on:
  push:
    branches: ["*", "!main"]
    paths: ["src/**", "cmd/**"]
    paths-ignore: ["**/*.md"]
  change-request:
    types: [opened, ready]
  issue:
  comment:
    types: [created, deleted]
  schedule:
    - cron: "0 3 * * 1-5"
  workflow-dispatch:
    inputs:
      environment:
        description: Where to deploy
        type: choice
        required: true
        default: staging
        options: [staging, production]
      verbose:
        type: boolean
      count:
        type: number
        default: 2
jobs:
  build:
    image: alpine:3.22
    steps:
      - run: echo hi
`

func TestTriggerSchemaParses(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/triggers.yaml", triggerWorkflow)
	if len(problems) > 0 {
		t.Fatalf("valid triggers rejected: %v", problems)
	}
	if wf.Applies("main") {
		t.Fatal("a later !main did not exclude main")
	}
	if !wf.Applies("dev") {
		t.Fatal("branches did not keep the wider * match")
	}
	if !wf.AppliesToPush("dev", "", []string{"src/main.go"}) {
		t.Fatal("a path under src did not match")
	}
	if wf.AppliesToPush("dev", "", []string{"src/readme.md"}) {
		t.Fatal("an ignored path matched")
	}
	if wf.AppliesToPush("dev", "", []string{"docs/guide.md"}) {
		t.Fatal("a path outside paths matched")
	}
	if !wf.AppliesToEvent("change_request", "opened") || wf.AppliesToEvent("change_request", "updated") {
		t.Fatalf("change_request actions = %v", wf.ChangeRequest.Types)
	}
	if !wf.AppliesToEvent("issue", "opened") {
		t.Fatalf("issue default actions = %v", wf.Issues.Types)
	}
	if !wf.AppliesToEvent("comment", "deleted") || wf.AppliesToEvent("comment", "edited") {
		t.Fatalf("comment actions = %v", wf.Comments.Types)
	}
	if !wf.AppliesToEvent("schedule", "scheduled") || !wf.AppliesToEvent("workflow_dispatch", "dispatched") {
		t.Fatal("schedule or dispatch trigger did not match")
	}
	if len(wf.Schedules) != 1 || wf.Schedules[0].Cron != "0 3 * * 1-5" {
		t.Fatalf("schedules = %+v", wf.Schedules)
	}
}

func TestDispatchInputsResolve(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/triggers.yaml", triggerWorkflow)
	if len(problems) > 0 {
		t.Fatalf("rejected: %v", problems)
	}
	values, problems := wf.ResolveDispatchInputs(map[string]string{"environment": "production"})
	if len(problems) > 0 {
		t.Fatalf("valid inputs rejected: %v", problems)
	}
	if values["environment"] != "production" || values["count"] != "2" {
		t.Fatalf("values = %v", values)
	}
	if _, present := values["verbose"]; present {
		t.Fatalf("an unset optional input became %q", values["verbose"])
	}
	for _, given := range []map[string]string{
		{"environment": "elsewhere"},
		{"environment": "staging", "unknown": "x"},
		{"environment": "staging", "verbose": "maybe"},
		{"environment": "staging", "count": "many"},
	} {
		if _, problems := wf.ResolveDispatchInputs(given); len(problems) == 0 {
			t.Fatalf("inputs %v were accepted", given)
		}
	}
}

func TestCronMatchesMinuteAndWeekday(t *testing.T) {
	t.Parallel()
	cron, err := ParseCron("0 3 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	monday := time.Date(2026, 11, 2, 3, 0, 0, 0, time.UTC) // a Monday
	if !cron.Matches(monday) {
		t.Fatal("03:00 on a weekday did not match")
	}
	if cron.Matches(monday.Add(time.Minute)) {
		t.Fatal("03:01 matched a 03:00 schedule")
	}
	saturday := time.Date(2026, 11, 7, 3, 0, 0, 0, time.UTC)
	if cron.Matches(saturday) {
		t.Fatal("Saturday matched a Monday-Friday schedule")
	}
}

func TestInvalidTriggersRejected(t *testing.T) {
	t.Parallel()
	base := "version: 1\non:\n"
	jobs := "\njobs:\n  j:\n    image: alpine:3.22\n    steps:\n      - run: echo\n"
	cases := []struct {
		name string
		on   string
		want string
	}{
		{"unknown event action", "  issue:\n    types: [exploded]\n", "not an action"},
		{"unknown trigger key", "  change-request:\n    actions: [opened]\n", "not a known key"},
		{"bad cron", "  schedule:\n    - cron: \"0 3 * *\"\n", "5 fields"},
		{"bad path", "  push:\n    paths: [\"../outside\"]\n", "must not contain"},
		{"bad dispatch type", "  workflow-dispatch:\n    inputs:\n      x:\n        type: object\n", "not a type"},
		{"choice without options", "  workflow-dispatch:\n    inputs:\n      x:\n        type: choice\n", "needs at least one option"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/x.yaml", base+tc.on+jobs)
			if len(problems) == 0 {
				t.Fatalf("accepted %q", tc.on)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("problems do not mention %q:\n%s", tc.want, joined)
			}
		})
	}
}

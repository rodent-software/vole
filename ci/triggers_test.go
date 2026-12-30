package ci

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/role"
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
    image-file: verify
    guest: linux-amd64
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
	if !wf.AppliesToEvent(EventContext{Kind: "change_request", Action: "opened"}) || wf.AppliesToEvent(EventContext{Kind: "change_request", Action: "updated"}) {
		t.Fatalf("change_request actions = %v", wf.ChangeRequest.Types)
	}
	if !wf.AppliesToEvent(EventContext{Kind: "issue", Action: "opened"}) {
		t.Fatalf("issue default actions = %v", wf.Issues.Types)
	}
	if !wf.AppliesToEvent(EventContext{Kind: "comment", Action: "deleted"}) || wf.AppliesToEvent(EventContext{Kind: "comment", Action: "edited"}) {
		t.Fatalf("comment actions = %v", wf.Comments.Types)
	}
	if !wf.AppliesToEvent(EventContext{Kind: "schedule", Action: "scheduled"}) || !wf.AppliesToEvent(EventContext{Kind: "workflow_dispatch", Action: "dispatched"}) {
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

const filteredTriggerWorkflow = `version: 1
on:
  issue:
    types: [opened, assigned]
    mentioned: [coding-agent]
    assigned-to: [coding-agent]
    author:
      name: [keenan]
  comment:
    types: [created]
    mentioned: [coding-agent]
    replied-to: [coding-agent]
    author:
      name: [keenan, wilbur]
  change-request:
    types: [opened]
    mentioned: [coding-agent]
    author:
      name: [keenan]
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`

func TestEventFilters(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/filters.yaml", filteredTriggerWorkflow)
	if len(problems) > 0 {
		t.Fatalf("valid filters rejected: %v", problems)
	}

	issue := func(sender string, mentions, added []string) EventContext {
		return EventContext{Kind: "issue", Action: "opened", Sender: sender, Mentions: mentions, AssigneesAdded: added}
	}
	if !wf.AppliesToEvent(issue("keenan", []string{"coding-agent"}, []string{"coding-agent"})) {
		t.Fatal("an issue opened by the author and assigned to the agent did not match")
	}
	if wf.AppliesToEvent(issue("coding-agent", []string{"coding-agent"}, []string{"coding-agent"})) {
		t.Fatal("the author allowlist did not reject the agent's own write")
	}
	if wf.AppliesToEvent(issue("keenan", nil, []string{"coding-agent"})) {
		t.Fatal("an issue that was only assigned matched a trigger that also requires a mention")
	}

	comment := func(sender, replyTo string, mentions []string) EventContext {
		return EventContext{Kind: "comment", Action: "created", Sender: sender, Mentions: mentions, ReplyToAuthor: replyTo}
	}
	if !wf.AppliesToEvent(comment("keenan", "", []string{"coding-agent"})) {
		t.Fatal("a mention did not match")
	}
	if !wf.AppliesToEvent(comment("wilbur", "coding-agent", nil)) {
		t.Fatal("a reply to the agent did not match")
	}
	if wf.AppliesToEvent(comment("coding-agent", "coding-agent", []string{"coding-agent"})) {
		t.Fatal("a comment addressed to its own author matched")
	}
	if wf.AppliesToEvent(comment("wilbur", "", []string{"someone-else"})) {
		t.Fatal("a comment that did not address the agent matched")
	}
	if wf.AppliesToEvent(comment("stranger", "", []string{"coding-agent"})) {
		t.Fatal("the author allowlist accepted a stranger")
	}

	if !wf.AppliesToEvent(EventContext{Kind: "change_request", Action: "opened", Sender: "keenan",
		Mentions: []string{"coding-agent"}}) {
		t.Fatal("a change request that mentions the agent did not match")
	}
}

func TestCommentKindFilter(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/kinds.yaml", `version: 1
on:
  comment:
    types: [created]
    mentioned: [coding-agent]
    replied-to: [coding-agent]
    kinds: [finding]
    author:
      name: [keenan]
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`)
	if len(problems) > 0 {
		t.Fatalf("valid kinds filter rejected: %v", problems)
	}
	if len(wf.Comments.Kinds) != 1 || wf.Comments.Kinds[0] != "finding" {
		t.Fatalf("kinds = %v", wf.Comments.Kinds)
	}
	finding := EventContext{Kind: "comment", Action: "created", Sender: "keenan", CommentKind: "finding"}
	if !wf.AppliesToEvent(finding) {
		t.Fatal("a finding comment did not match kinds: [finding]")
	}
	comment := EventContext{Kind: "comment", Action: "created", Sender: "keenan", CommentKind: "comment"}
	if wf.AppliesToEvent(comment) {
		t.Fatal("a plain comment matched kinds: [finding]")
	}
	wrongAuthor := EventContext{Kind: "comment", Action: "created", Sender: "wilbur", CommentKind: "finding"}
	if wf.AppliesToEvent(wrongAuthor) {
		t.Fatal("the author filter did not reject another sender")
	}
	if !wf.AppliesToEvent(EventContext{Kind: "comment", Action: "created", Sender: "keenan",
		Mentions: []string{"coding-agent"}}) {
		t.Fatal("a mention still did not match alongside kinds")
	}
	scalar, problems := Parse(".vole/workflows/kind.yaml", `version: 1
on:
  comment:
    kinds: finding
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`)
	if len(problems) > 0 {
		t.Fatalf("scalar kind rejected: %v", problems)
	}
	if len(scalar.Comments.Kinds) != 1 || scalar.Comments.Kinds[0] != "finding" {
		t.Fatalf("scalar kinds = %v", scalar.Comments.Kinds)
	}
}

// A single-account agent can opt in to mentioning itself so an explicit handoff
// mention starts the next run. Replies to its own comments stay excluded so thread
// replies on its own findings cannot wake it. The default remains off to prevent
// loops.
func TestCommentIncludeSelfOptIn(t *testing.T) {
	t.Parallel()
	src := `version: 1
on:
  comment:
    types: [created]
    mentioned: [coding-agent]
    replied-to: [coding-agent]
    include-self: true
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
	wf, problems := Parse(".vole/workflows/self.yaml", src)
	if len(problems) > 0 {
		t.Fatalf("include-self rejected: %v", problems)
	}
	selfMention := EventContext{Kind: "comment", Action: "created", Sender: "coding-agent", Mentions: []string{"coding-agent"}}
	if !wf.AppliesToEvent(selfMention) {
		t.Fatal("include-self did not accept a self mention")
	}
	selfReply := EventContext{Kind: "comment", Action: "created", Sender: "coding-agent", ReplyToAuthor: "coding-agent"}
	if wf.AppliesToEvent(selfReply) {
		t.Fatal("include-self accepted a self reply")
	}
	humanReply := EventContext{Kind: "comment", Action: "created", Sender: "wilbur", ReplyToAuthor: "coding-agent"}
	if !wf.AppliesToEvent(humanReply) {
		t.Fatal("a reply to the agent did not match")
	}
	bad := `version: 1
on:
  issue:
    types: [opened]
    include-self: true
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
	if _, problems := Parse(".vole/workflows/bad.yaml", bad); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "include-self") {
		t.Fatalf("include-self on issue was not rejected: %v", problems)
	}
}

func TestChangeRequestConflictActionAccepted(t *testing.T) {
	t.Parallel()
	src := `version: 1
on:
  change-request:
    types: [opened, updated, conflicted]
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
	wf, problems := Parse(".vole/workflows/conflict.yaml", src)
	if len(problems) > 0 {
		t.Fatalf("conflicted action rejected: %v", problems)
	}
	if wf.ChangeRequest == nil || !containsString(wf.ChangeRequest.Types, "conflicted") {
		t.Fatalf("change_request actions = %+v", wf.ChangeRequest)
	}
}

func TestInvalidTriggersRejected(t *testing.T) {
	t.Parallel()
	base := "version: 1\non:\n"
	jobs := "\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n"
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
		{"filter on the wrong event", "  issue:\n    replied-to: [coding-agent]\n", "not available on this trigger"},
		{"assignment filter on a comment", "  comment:\n    assigned-to: [coding-agent]\n", "not available on this trigger"},
		{"empty filter", "  comment:\n    mentioned: []\n", "needs at least one account"},
		{"bad account", "  comment:\n    mentioned: [not.an.account]\n", "not an account name"},
		{"empty kinds", "  comment:\n    kinds: []\n", "needs at least one comment kind"},
		{"bad kind", "  comment:\n    kinds: [question]\n", "not a comment kind"},
		{"kinds on issue", "  issue:\n    kinds: [finding]\n", "not available on this trigger"},
		{"unknown filter", "  comment:\n    starred-by: [coding-agent]\n", "not a known key"},
		{"filters is no longer a key", "  comment:\n    filters:\n      mentioned: [coding-agent]\n", "not a known key"},
		{"none is not a role filter", "  comment:\n    author:\n      role: none\n", "use reader, contributor, runner, maintainer or admin"},
		{"unknown role", "  comment:\n    author:\n      role: wizard\n", "unknown role"},
		{"role list", "  comment:\n    author:\n      role: [maintain]\n", "expects one role"},
		{"empty author", "  comment:\n    author: {}\n", "give name, role, or both"},
		{"unknown author field", "  comment:\n    author:\n      nickname: keenan\n", "not a known key"},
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

func TestEventFilterTakesOneAccount(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/one.yaml", `version: 1
on:
  comment:
    mentioned: coding-agent
    author:
      name: "@KEENAN"
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`)
	if len(problems) > 0 {
		t.Fatalf("scalar filters rejected: %v", problems)
	}
	if len(wf.Comments.Mentioned) != 1 || wf.Comments.Mentioned[0] != "coding-agent" {
		t.Fatalf("mentioned = %v", wf.Comments.Mentioned)
	}
	if len(wf.Comments.Author.Names) != 1 || wf.Comments.Author.Names[0] != "keenan" {
		t.Fatalf("author names = %v", wf.Comments.Author.Names)
	}
}

func TestAuthorRoleFilter(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/role.yaml", `version: 1
on:
  comment:
    mentioned: [coding-agent]
    author:
      role: maintainer
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`)
	if len(problems) > 0 {
		t.Fatalf("author role rejected: %v", problems)
	}
	if wf.Comments.Author.Role != role.Maintain {
		t.Fatalf("author role = %v, want maintain", wf.Comments.Author.Role)
	}
	for _, tc := range []struct {
		role role.Role
		want bool
	}{
		{role.None, false},
		{role.Read, false},
		{role.Contribute, false},
		{role.Maintain, true},
		{role.Admin, true},
	} {
		ev := EventContext{Kind: "comment", Action: "created", Sender: "someone",
			SenderRole: tc.role, Mentions: []string{"coding-agent"}}
		if got := wf.AppliesToEvent(ev); got != tc.want {
			t.Errorf("role %v: matched=%v want %v", tc.role, got, tc.want)
		}
	}
}

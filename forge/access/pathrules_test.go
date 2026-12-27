package access

import (
	"strings"
	"testing"
)

func TestPathPatternMatching(t *testing.T) {
	t.Parallel()
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{".vole/workflows/**", ".vole/workflows/ci.yaml", true},
		{".vole/workflows/**", ".vole/workflows/nested/ci.yaml", true},
		{".vole/workflows/**", ".vole/workflows", true},
		{".vole/workflows/**", ".vole/workflowsx/ci.yaml", false},
		{"**/*.yaml", "ci.yaml", true},
		{"**/*.yaml", "a/b/ci.yaml", true},
		{"*.yaml", "ci.yaml", true},
		{"*.yaml", "a/ci.yaml", false},
		{"docs/*.md", "docs/a.md", true},
		{"docs/*.md", "docs/a/b.md", false},
		{"docs/?.md", "docs/a.md", true},
		{"docs/?.md", "docs/ab.md", false},
		{"docs/[ab].md", "docs/a.md", true},
		{"docs/[ab].md", "docs/c.md", false},
		{"release/**/notes.txt", "release/notes.txt", true},
		{"release/**/notes.txt", "release/1/2/notes.txt", true},
		{"release/**/notes.txt", "release/1/notes.md", false},
		{"README.md", "README.md", true},
		{"README.md", "docs/README.md", false},
	}
	for _, c := range cases {
		r := PathRule{Pattern: c.pattern}
		if got := r.MatchPath(c.path); got != c.want {
			t.Errorf("pattern %q path %q = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestValidatePathPatternRejectsAmbiguousForms(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"", "/abs/path", "dir/", "a//b", "a/../b", "./a", "a/./b",
		"has space", "tab\tpath", `back\slash`, "a**b", "a/[",
		strings.Repeat("x", MaxPathPatternBytes+1),
	} {
		if err := ValidatePathPattern(bad); err == nil {
			t.Errorf("ValidatePathPattern(%q) accepted an invalid pattern", bad)
		}
	}
	for _, good := range []string{
		"*.go", "**", "dir/**", "a/**/b.txt", ".vole/workflows/**",
		"docs/[a-z]/?.md", strings.Repeat("x", MaxPathPatternBytes),
	} {
		if err := ValidatePathPattern(good); err != nil {
			t.Errorf("ValidatePathPattern(%q) = %v", good, err)
		}
	}
}

func TestPathRuleLineParsesAndFormats(t *testing.T) {
	t.Parallel()
	cases := []struct {
		line string
		want string
	}{
		{"workflow.yaml", "workflow.yaml approvals=1 role=maintainer"},
		{"workflow.yaml approvals=2", "workflow.yaml approvals=2 role=maintainer"},
		{"workflow.yaml approvals=2 role=admin human", "workflow.yaml approvals=2 role=admin human"},
		{"workflow.yaml approvers=bob,alice role=maintainer", "workflow.yaml approvers=alice,bob role=maintainer"},
		{"workflow.yaml approvers=bob,alice,alice human", "workflow.yaml approvers=alice,bob role=maintainer human"},
		{"  .vole/images/**  approvals=1  ", ".vole/images/** approvals=1 role=maintainer"},
	}
	for _, c := range cases {
		rule, err := ParsePathRuleLine(c.line)
		if err != nil {
			t.Fatalf("ParsePathRuleLine(%q) = %v", c.line, err)
		}
		if got := FormatPathRule(rule); got != c.want {
			t.Errorf("FormatPathRule(%q) = %q, want %q", c.line, got, c.want)
		}
	}
	for _, bad := range []string{
		"", "   ",
		"workflow.yaml approvals=1 approvers=alice",
		"workflow.yaml approvals=0",
		"workflow.yaml approvals=abc",
		"workflow.yaml approvals=999",
		"workflow.yaml approvers=",
		"workflow.yaml approvers=Bad",
		"workflow.yaml role=reader",
		"workflow.yaml role=none",
		"workflow.yaml role=wizard",
		"workflow.yaml human human",
		"workflow.yaml approvals=1 approvals=2",
		"workflow.yaml unknown=1",
		"workflow.yaml nonsense",
		"/abs/path",
	} {
		if _, err := ParsePathRuleLine(bad); err == nil {
			t.Errorf("ParsePathRuleLine(%q) succeeded", bad)
		}
	}
}

func TestNormalizePathRulesRejectsDuplicatesAndPreservesOrder(t *testing.T) {
	t.Parallel()
	rules, err := NormalizePathRules([]PathRule{
		{Pattern: "b.yaml"},
		{Pattern: "a.yaml", Approvals: 2, Role: "maintainer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rules[0].Pattern != "b.yaml" || rules[1].Pattern != "a.yaml" || rules[0].Approvals != 1 || rules[1].Approvals != 2 {
		t.Fatalf("rules = %+v", rules)
	}
	if _, err := NormalizePathRules([]PathRule{{Pattern: "a"}, {Pattern: "a"}}); err == nil {
		t.Fatal("duplicate path rule was accepted")
	}
	many := make([]PathRule, MaxPathRules+1)
	for i := range many {
		many[i] = PathRule{Pattern: strings.Repeat("a", i+1)}
	}
	if _, err := NormalizePathRules(many); err == nil {
		t.Fatal("too many path rules were accepted")
	}
}

func TestACLPathRulesRoundTrip(t *testing.T) {
	t.Parallel()
	a := Empty("owner")
	a.PathRules = []PathRule{
		{Pattern: ".vole/workflows/**", Approvals: 2, Role: "admin", RequireHuman: true},
		{Pattern: ".vole/images/**", Approvers: []string{"bob", "alice"}},
	}
	b, err := a.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PathRules) != 2 || got.PathRules[0].Approvals != 2 || !got.PathRules[0].RequireHuman ||
		got.PathRules[1].Approvers[0] != "alice" || got.PathRules[1].Approvers[1] != "bob" {
		t.Fatalf("path rules round-trip = %+v", got.PathRules)
	}
	if _, err := Parse([]byte(`{"version":1,"default":"none","entries":{},"path_rules":[{"pattern":"/bad"}]}`)); err == nil {
		t.Fatal("Parse accepted an invalid path rule")
	}
}

func TestPathApproverAppliesRoleHumanAndNamedLimits(t *testing.T) {
	t.Parallel()
	a := Empty("owner")
	a.Entries = map[string]string{
		"owner": "admin", "maint": "maintainer", "reader": "reader", "bot": "maintainer",
	}
	a.active = func(name string) bool { return name != "retired" }
	a.isBot = func(name string) bool { return name == "bot" }

	countRule := PathRule{Pattern: "x", Approvals: 1, Role: "maintainer"}
	adminRule := PathRule{Pattern: "x", Approvals: 1, Role: "admin"}
	named := PathRule{Pattern: "x", Approvers: []string{"maint"}, Role: "maintainer"}
	human := PathRule{Pattern: "x", Approvals: 1, Role: "maintainer", RequireHuman: true}

	for _, c := range []struct {
		rule      PathRule
		principal string
		want      bool
	}{
		{countRule, "maint", true},
		{countRule, "owner", true},
		{countRule, "reader", false},
		{countRule, "retired", false},
		{countRule, "", false},
		{adminRule, "maint", false},
		{adminRule, "owner", true},
		{named, "maint", true},
		{named, "owner", false},
		{human, "maint", true},
		{human, "bot", false},
	} {
		if got := a.PathApprover(c.rule, c.principal); got != c.want {
			t.Errorf("PathApprover(%+v, %q) = %v, want %v", c.rule, c.principal, got, c.want)
		}
	}
}

func TestMatchingPathRulesDeduplicatesPerRule(t *testing.T) {
	t.Parallel()
	a := &ACL{PathRules: []PathRule{
		{Pattern: ".vole/**"},
		{Pattern: "README.md"},
		{Pattern: "**/*.yaml"},
	}}
	got := a.MatchingPathRules([]string{".vole/workflows/ci.yaml", ".vole/images/base.yaml", "README.md"})
	if len(got) != 3 || got[0].Pattern != ".vole/**" || got[1].Pattern != "README.md" || got[2].Pattern != "**/*.yaml" {
		t.Fatalf("matching = %+v", got)
	}
	if got := a.MatchingPathRules([]string{"docs/config.yaml"}); len(got) != 1 || got[0].Pattern != "**/*.yaml" {
		t.Fatalf("matching one = %+v", got)
	}
	if got := a.MatchingPathRules(nil); got != nil {
		t.Fatalf("matching no paths = %+v", got)
	}
}

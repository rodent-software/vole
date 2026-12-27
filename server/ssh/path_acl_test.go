package ssh

import (
	"strings"
	"testing"
)

func TestAdminACLPathRules(t *testing.T) {
	f := newAdminFixture(t)
	f.mustRun(t, "", "repo", "create", "pub", "--visibility", "public")
	if out := f.mustRun(t, "", "acl", "path", "list", "pub"); !strings.Contains(out, "path rules: none") {
		t.Fatalf("empty path list = %q", out)
	}
	out := f.mustRun(t, "", "acl", "path", "add", "pub", "config/** approvals=2 role=maintainer human")
	if !strings.Contains(out, "config/** approvals=2 role=maintainer human") {
		t.Fatalf("path add = %q", out)
	}
	out = f.mustRun(t, "", "acl", "path", "add", "pub", "docs/** approvers=bob,alice")
	if !strings.Contains(out, "docs/** approvers=alice,bob role=maintainer") {
		t.Fatalf("path add named = %q", out)
	}
	if out := f.mustRun(t, "", "acl", "path", "list", "pub"); !strings.Contains(out, "config/**") || !strings.Contains(out, "docs/**") {
		t.Fatalf("path list = %q", out)
	}
	if out := f.mustRun(t, "", "acl", "show", "pub"); !strings.Contains(out, "path rule: config/**") {
		t.Fatalf("acl show = %q", out)
	}
	_, response := f.decodeJSON(t, "", "acl", "show", "pub")
	if response["ok"] != true {
		t.Fatalf("acl show JSON = %v", response)
	}
	if out := f.mustRun(t, "", "acl", "path", "remove", "pub", "config/**"); strings.Contains(out, "config/**") {
		t.Fatalf("path remove = %q", out)
	}
	out = f.mustRun(t, "", "acl", "path", "set", "pub", "release/** approvals=1 role=admin")
	if !strings.Contains(out, "release/** approvals=1 role=admin") {
		t.Fatalf("path set = %q", out)
	}
	if out := f.mustRun(t, "", "acl", "path", "clear", "pub"); !strings.Contains(out, "path rules: none") {
		t.Fatalf("path clear = %q", out)
	}

	// A rejected rule changes nothing, and the same guard applies to every edit.
	f.mustRun(t, "", "acl", "path", "add", "pub", "config/** approvals=1")
	for _, bad := range [][]string{
		{"acl", "path"},
		{"acl", "path", "add", "pub"},
		{"acl", "path", "add", "pub", "config/** approvals=1 approvers=alice"},
		{"acl", "path", "add", "pub", "/absolute"},
		{"acl", "path", "add", "pub", "config/** approvals=0"},
		{"acl", "path", "remove", "pub", "missing/**"},
		{"acl", "path", "set", "pub", "good/** approvals=1", "/absolute approvals=1"},
		{"acl", "path", "clear", "pub", "extra"},
		{"acl", "path", "list", "pub", "extra"},
		{"acl", "path", "bogus", "pub"},
	} {
		if code, _, _ := f.run(t, "", bad...); code == 0 {
			t.Errorf("acl %v succeeded", bad)
		}
	}
	m, err := f.ins.Repos.Open("pub")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if len(a.PathRules) != 1 || a.PathRules[0].Pattern != "config/**" || a.PathRules[0].Approvals != 1 ||
		a.PathRules[0].Role != "maintainer" || a.PathRules[0].RequireHuman || len(a.PathRules[0].Approvers) != 0 {
		t.Fatalf("rejected edits changed rules: %+v", a.PathRules)
	}
}

package web

import (
	"testing"

	"github.com/rodent-software/vole/forge/access"
)

// The capability rules are the whole authorization story for the browser, so they
// are tested as rules rather than only through the handlers that call them. A
// change here is a change to what every page offers and every write accepts.

func TestCapabilitiesByRole(t *testing.T) {
	acl := access.Empty("owner")
	for _, entry := range []struct{ name, role string }{
		{"outsider", "none"},
		{"reader", "read"},
		{"contributor", "contribute"},
		{"maintainer", "maintain"},
		{"owner", "admin"},
	} {
		if err := acl.SetEntry(entry.name, entry.role); err != nil {
			t.Fatalf("set %s to %s: %v", entry.name, entry.role, err)
		}
	}

	cases := []struct {
		name        string
		account     string
		discuss     bool
		openRequest bool
		maintain    bool
		admin       bool
	}{
		{"anonymous", "", false, false, false, false},
		{"outsider", "outsider", false, false, false, false},
		{"reader", "reader", false, false, false, false},
		{"contributor", "contributor", true, true, false, false},
		{"maintainer", "maintainer", true, true, true, false},
		{"owner", "owner", true, true, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := canDiscuss(acl, c.account); got != c.discuss {
				t.Errorf("canDiscuss = %v, want %v", got, c.discuss)
			}
			if got := canOpenChangeRequest(acl, c.account); got != c.openRequest {
				t.Errorf("canOpenChangeRequest = %v, want %v", got, c.openRequest)
			}
			if got := canMaintain(acl, c.account); got != c.maintain {
				t.Errorf("canMaintain = %v, want %v", got, c.maintain)
			}
			if got := canAdminister(acl, c.account); got != c.admin {
				t.Errorf("canAdminister = %v, want %v", got, c.admin)
			}
		})
	}
}

// Triaging somebody else's issue is a maintainer's job; managing your own is not
// a privilege. That is the rule the labels, assignees and state forms rely on.
func TestCanTriageAllowsTheAuthorWithoutMaintainer(t *testing.T) {
	acl := access.Empty("owner")
	if err := acl.SetEntry("author", "contribute"); err != nil {
		t.Fatal(err)
	}
	if !canTriage(acl, "author", "author") {
		t.Error("an author cannot manage their own issue")
	}
	if canTriage(acl, "author", "somebody-else") {
		t.Error("a contributor can triage somebody else's issue")
	}
	if !canTriage(acl, "owner", "author") {
		t.Error("a maintainer cannot triage another account's issue")
	}
	// An empty author is not a wildcard: a record with no author must not become
	// manageable by anyone who can triage.
	if canTriage(acl, "", "") {
		t.Error("an empty account was treated as the author")
	}
}

// Approving your own change request is refused as its own rule, so a maintainer
// is told why rather than being called unauthorized.
func TestCanApproveRequestRefusesSelfApproval(t *testing.T) {
	acl := access.Empty("owner")
	if !canApproveRequest(acl, "owner", "someone") {
		t.Error("a maintainer cannot approve another account's request")
	}
	if !canApprove(acl, "owner") {
		t.Error("canApprove dropped the capability for a maintainer")
	}
	if canApproveRequest(acl, "owner", "owner") {
		t.Error("a maintainer was allowed to approve their own request")
	}
	if canApproveRequest(acl, "", "someone") {
		t.Error("an anonymous viewer was allowed to approve")
	}
}

// A contributor's branches live in their own namespace; everybody at maintainer
// or above may name any branch.
func TestContributorOnly(t *testing.T) {
	acl := access.Empty("owner")
	for name, role := range map[string]string{
		"contributor": "contribute",
		"maintainer":  "maintain",
		"reader":      "read",
	} {
		if err := acl.SetEntry(name, role); err != nil {
			t.Fatal(err)
		}
	}
	if !contributorOnly(acl, "contributor") {
		t.Error("a contribute-only account is not limited to its namespace")
	}
	if contributorOnly(acl, "maintainer") || contributorOnly(acl, "owner") {
		t.Error("a maintainer was confined to a contrib namespace")
	}
	if contributorOnly(acl, "reader") || contributorOnly(acl, "") {
		t.Error("an account that cannot open a request was treated as a contributor")
	}
}

// Deleting somebody else's comment needs the admin role; editing your own does
// not.
func TestCanModerateComment(t *testing.T) {
	acl := access.Empty("owner")
	if err := acl.SetEntry("maintainer", "maintain"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, account, author string
		want                  bool
	}{
		{"own comment", "maintainer", "maintainer", true},
		{"another account's comment", "maintainer", "owner", false},
		{"admin repairing a thread", "owner", "maintainer", true},
		{"anonymous", "", "maintainer", false},
		{"no rules", "maintainer", "maintainer", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := canModerateComment(acl, c.account, c.author)
			if got != c.want {
				t.Errorf("canModerateComment(%q, %q) = %v, want %v", c.account, c.author, got, c.want)
			}
		})
	}
	// A nil ACL is a repo whose rules could not be read: deny, do not panic.
	if canModerateComment(nil, "owner", "owner") {
		t.Error("a nil ACL granted moderation")
	}
}

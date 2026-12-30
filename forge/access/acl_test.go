package access

import (
	"strings"
	"testing"
)

func TestRoleOrdering(t *testing.T) {
	t.Parallel()
	if !Admin.AtLeast(Maintain) || !Maintain.AtLeast(Runner) || !Runner.AtLeast(Contribute) ||
		!Contribute.AtLeast(Read) || Read.AtLeast(Contribute) || Contribute.AtLeast(Runner) ||
		Runner.AtLeast(Maintain) || Maintain != Write {
		t.Fatal("role ordering is wrong")
	}
	for _, c := range []struct {
		in   string
		want Role
		ok   bool
	}{
		{"none", None, true},
		{"", None, true},
		{"reader", Read, true},
		{"read", Read, true},
		{"contributor", Contribute, true},
		{"contribute", Contribute, true},
		{"contrib", Contribute, true},
		{"runner", Runner, true},
		{"maintain", Maintain, true},
		{"maintainer", Maintain, true},
		{"write", Maintain, true},
		{"admin", Admin, true},
		{"administrator", Admin, true},
		{"owner", Admin, true},
		{"ADMIN", Admin, true},
		{"root", None, false},
	} {
		got, err := ParseRole(c.in)
		if c.ok != (err == nil) {
			t.Fatalf("ParseRole(%q) err=%v want ok=%v", c.in, err, c.ok)
		}
		if c.ok && got != c.want {
			t.Fatalf("ParseRole(%q)=%v want %v", c.in, got, c.want)
		}
	}
}
func TestWriteIsTheHistoricalSpellingOfMaintain(t *testing.T) {
	t.Parallel()
	if got, err := ParseRole("write"); err != nil || got != Maintain || got.String() != "maintainer" {
		t.Fatalf("ParseRole(write) = %v, %v", got, err)
	}
	a, err := Parse([]byte(`{"version":1,"default":"write","entries":{"alice":"write"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "maintainer" || a.Entries["alice"] != "maintainer" {
		t.Fatalf("old spelling was not normalized: %+v", a)
	}
}

func TestContributorIsTheHistoricalSpellingOfContribute(t *testing.T) {
	t.Parallel()
	if Contributor != Contribute || Contribute.String() != "contributor" {
		t.Fatalf("Contribute = %v, alias = %v", Contribute, Contributor)
	}
	a, err := Parse([]byte(`{"version":1,"default":"contributor","entries":{"alice":"contributor"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "contributor" || a.Entries["alice"] != "contributor" {
		t.Fatalf("old spelling was not normalized: %+v", a)
	}
}

func TestRoleFor(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "none", Entries: map[string]string{
		"owner": "admin", "dev": "write", "guest": "read", "contributor": "contribute",
		"runner": "runner",
	}}
	cases := []struct {
		user string
		want Role
	}{
		{"owner", Admin}, {"dev", Maintain}, {"guest", Read},
		{"contributor", Contribute}, {"stranger", None}, {"", None},
	}
	for _, c := range cases {
		if got := a.RoleFor(c.user); got != c.want {
			t.Errorf("RoleFor(%q)=%v want %v", c.user, got, c.want)
		}
	}
}

func TestInstanceAdminsAreAdminEverywhere(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "none", Entries: map[string]string{
		"owner": "admin", "dev": "write", "guest": "read",
	}}
	for _, c := range []struct {
		user          string
		instanceAdmin bool
		want          Role
	}{
		{"stranger", true, Admin},
		{"guest", true, Admin},
		{"dev", true, Admin},
		{"owner", true, Admin},
		{"stranger", false, None},
		{"", true, None},
	} {
		if got := a.EffectiveRole(c.user, c.instanceAdmin); got != c.want {
			t.Errorf("EffectiveRole(%q, %t)=%v want %v", c.user, c.instanceAdmin, got, c.want)
		}
	}
}

func TestInstanceRolesApplyToPublicReposOnly(t *testing.T) {
	t.Parallel()
	roles := map[string]Role{
		"contributor": Contribute,
		"runner":      Runner,
		"maintainer":  Maintain,
		"admin":       Admin,
	}
	attach := func(a *ACL) *ACL {
		a.instanceRole = func(name string) Role { return roles[name] }
		return a
	}

	private := attach(&ACL{Default: "none", Entries: map[string]string{
		"reader": "read",
	}})
	if got := private.RoleFor("contributor"); got != None {
		t.Fatalf("instance contributor got %v on a private repo, want none", got)
	}
	if got := private.RoleFor("reader"); got != Read {
		t.Fatalf("explicit repo read = %v, want read", got)
	}
	if got := private.RoleFor("runner"); got != None {
		t.Fatalf("instance runner got %v on a private repo, want none", got)
	}
	if got := private.RoleFor("admin"); got != Admin {
		t.Fatalf("instance admin got %v on a private repo, want admin", got)
	}

	public := attach(&ACL{Default: "read"})
	if got := public.RoleFor("contributor"); got != Contribute {
		t.Fatalf("instance contributor on a public repo = %v", got)
	}
	if got := public.RoleFor("runner"); got != Runner {
		t.Fatalf("instance runner on a public repo = %v", got)
	}
	if got := public.RoleFor("maintainer"); got != Maintain {
		t.Fatalf("instance maintainer on a public repo = %v", got)
	}
	if !public.CanReport("maintainer") {
		t.Fatal("a maintainer is not a trusted runner on a public repo")
	}
	if got := public.RoleFor("stranger"); got != Read {
		t.Fatalf("repository default on a public repo = %v", got)
	}

	raised := attach(&ACL{Default: "read", Entries: map[string]string{"maintainer": "admin"}})
	if got := raised.RoleFor("maintainer"); got != Admin {
		t.Fatalf("repo entry did not raise the instance role: %v", got)
	}
	if got := raised.RepositoryRoleFor("contributor"); got != Read {
		t.Fatalf("repository-only role for a global contributor = %v, want the default read", got)
	}
}

func TestCapabilitiesFollowTheRole(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "read", Entries: map[string]string{
		"owner": "admin", "dev": "write", "guest": "read", "contributor": "contribute",
		"runner": "runner",
	}}
	for _, c := range []struct {
		user                           string
		discuss, push, triage, approve bool
	}{
		{"owner", true, true, true, true},
		{"dev", true, true, true, true},
		{"contributor", true, true, false, false},
		{"runner", true, true, false, false},
		{"guest", false, false, false, false},
		{"stranger", false, false, false, false},
	} {
		if got := a.CanDiscuss(c.user); got != c.discuss {
			t.Errorf("CanDiscuss(%q)=%v want %v", c.user, got, c.discuss)
		}
		if got := a.CanOpenRequest(c.user); got != c.discuss {
			t.Errorf("CanOpenRequest(%q)=%v want %v", c.user, got, c.discuss)
		}
		if got := a.CanPush(c.user); got != c.push {
			t.Errorf("CanPush(%q)=%v want %v", c.user, got, c.push)
		}
		if got := a.CanTriage(c.user); got != c.triage {
			t.Errorf("CanTriage(%q)=%v want %v", c.user, got, c.triage)
		}
		if got := a.CanApprove(c.user); got != c.approve {
			t.Errorf("CanApprove(%q)=%v want %v", c.user, got, c.approve)
		}
	}
}

func TestContributorRefNamespace(t *testing.T) {
	t.Parallel()
	own := "refs/heads/contrib/alice/topic"
	if name, ok := ContributorRefName(own); !ok || name != "alice" {
		t.Fatalf("ContributorRefName(%q)=%q,%v", own, name, ok)
	}
	if _, ok := ContributorRefName("refs/heads/contrib/alice"); ok {
		t.Fatal("an empty contributor namespace parsed as a branch")
	}
	if !IsContributorRef("alice", own) {
		t.Fatalf("alice cannot push %s", own)
	}
	for _, ref := range []string{
		"refs/heads/main",
		"refs/heads/contrib/bob/topic",
		"refs/heads/contrib/alice",
		"refs/tags/contrib/alice/v1",
		"refs/heads/vole",
	} {
		if IsContributorRef("alice", ref) {
			t.Errorf("alice was allowed to push %s", ref)
		}
	}
	if IsContributorRef("bob", own) {
		t.Fatal("a different account could push alice's namespace")
	}
	// A name is a whole path component: alice's namespace is not alice-b's.
	if IsContributorRef("alice", "refs/heads/contrib/alice-b/topic") {
		t.Fatal("the namespace prefix matched a longer account name")
	}
	if got := ContributorBranchPrefix("alice"); got != "refs/heads/contrib/alice/" {
		t.Fatalf("ContributorBranchPrefix = %q", got)
	}
}

func TestDefaultAppliesToUnknownUsers(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "read", Entries: map[string]string{"owner": "admin"}}
	if !a.Can("anyone", Read) {
		t.Fatal("default read should grant read to an unknown user")
	}
	if a.Can("anyone", Maintain) {
		t.Fatal("default read must not grant write")
	}
	if !a.Can("owner", Maintain) {
		t.Fatal("explicit entry should win")
	}
}
func TestIsProtected(t *testing.T) {
	t.Parallel()
	a := &ACL{Protected: []string{"refs/heads/main", "refs/heads/release/*"}}
	for ref, want := range map[string]bool{
		"refs/heads/main":        true,
		"refs/heads/mainline":    false,
		"refs/heads/release/1.0": true,
		"refs/heads/release":     false,
		"refs/heads/feature/x":   false,
	} {
		if got := a.IsProtected(ref); got != want {
			t.Errorf("IsProtected(%q)=%v want %v", ref, got, want)
		}
	}
}

// A pattern IsProtected cannot match must be refused where it is written: today
// the repository reads as protected while the branch is open.
func TestValidateProtectedPattern(t *testing.T) {
	t.Parallel()
	valid := []string{
		"refs/heads/main",
		"refs/heads/release/*",
		"refs/heads/release",
		"refs/tags/v1.*",
		"refs/*",
		"refs/heads/*",
	}
	for _, pattern := range valid {
		if err := ValidateProtectedPattern(pattern); err != nil {
			t.Errorf("ValidateProtectedPattern(%q) = %v, want it accepted", pattern, err)
		}
	}
	invalid := map[string]string{
		"":                     "empty",
		"refs/head/main":       "refs/heads/main",
		"refs/tag/v1.0":        "refs/tags/v1.0",
		"heads/main":           "refs/heads/main",
		"main":                 "refs/",
		" refs/heads/main":     "whitespace",
		"refs/heads/ma in":     "space",
		"refs/heads/":          "refs/heads/*",
		"refs/heads":           "refs/heads/*",
		"refs":                 "refs/",
		"refs/heads/ma*in":     `"*"`,
		"refs/heads/ma**":      `"*"`,
		"refs/heads/../main":   `".."`,
		"refs/heads/main.lock": ".lock",
		"refs/heads/main.":     "dot",
		"refs/heads//main":     "empty path component",
	}
	for pattern, want := range invalid {
		err := ValidateProtectedPattern(pattern)
		if err == nil {
			t.Errorf("ValidateProtectedPattern(%q) was accepted", pattern)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateProtectedPattern(%q) = %q, want it to mention %q", pattern, err, want)
		}
	}
}

// Every accepted pattern must round-trip unchanged and still protect what the
// operator asked for, or validation has only moved the bug.
func TestAcceptedPatternsRoundTrip(t *testing.T) {
	t.Parallel()
	patterns := []string{"refs/heads/main", "refs/heads/release/*", "refs/tags/v1.*"}
	if err := ValidateProtectedPatterns(patterns); err != nil {
		t.Fatal(err)
	}
	a := &ACL{Protected: append([]string(nil), patterns...)}
	if got := strings.Join(a.Protected, ","); got != strings.Join(patterns, ",") {
		t.Fatalf("patterns = %q", got)
	}
	for _, ref := range []string{"refs/heads/main", "refs/heads/release/1.0", "refs/tags/v1.2"} {
		if !a.IsProtected(ref) {
			t.Errorf("%q is not protected", ref)
		}
	}
	if a.IsProtected("refs/heads/mainline") {
		t.Error("an accepted exact pattern protects a longer ref")
	}
}

func TestJSONRoundTrip(t *testing.T) {
	t.Parallel()
	a := Empty("keenan")
	a.Protected = []string{"refs/heads/main"}
	a.RequireLinkedIssue = true
	no := false
	a.RequireResolvedFindings = &no
	b, err := a.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.RoleFor("keenan") != Admin {
		t.Fatalf("owner lost admin: %s", b)
	}
	if !got.IsProtected("refs/heads/main") {
		t.Fatal("protection lost")
	}
	if !got.RequiresLinkedIssue() {
		t.Fatal("linked-issue rule lost")
	}
	if got.RequiresResolvedFindings() {
		t.Fatal("resolved-findings opt-out lost")
	}
	var def ACL
	if !def.RequiresResolvedFindings() {
		t.Fatal("resolved-findings gate must default to required")
	}
}
func TestParseRejectsBadRoles(t *testing.T) {
	t.Parallel()
	if _, err := Parse([]byte(`{"version":1,"default":"root"}`)); err == nil {
		t.Fatal("expected error for unknown default role")
	}
	if _, err := Parse([]byte(`{"version":1,"entries":{"x":"king"}}`)); err == nil {
		t.Fatal("expected error for unknown entry role")
	}
}

// A combined result derived from a contributor head is still untrusted code. The
// runner's cache namespace has to treat it as the contributor's, or that build could
// seed the cache a protected branch uses.
func TestTrustNamespaceFollowsAContributorCandidate(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"refs/heads/main":                                     "direct",
		"refs/heads/feature":                                  "direct",
		"refs/tags/v1.0.0":                                    "direct",
		"refs/heads/contrib/alice/fix":                        "contrib-alice",
		"refs/vole/candidates/REQ/main-abc":                   "direct",
		"refs/vole/candidates/contrib/alice/REQ/main-abc-def": "contrib-alice",
		"refs/vole/candidates/contrib/alice":                  "direct",
		"refs/vole/candidates/contrib/alice/":                 "contrib-alice",
	}
	for ref, want := range cases {
		if got := TrustNamespace(ref); got != want {
			t.Errorf("TrustNamespace(%q) = %q, want %q", ref, got, want)
		}
	}
}

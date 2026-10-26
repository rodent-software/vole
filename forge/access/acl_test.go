package access

import "testing"

func TestRoleOrdering(t *testing.T) {
	t.Parallel()
	if !Admin.AtLeast(Maintain) || !Maintain.AtLeast(Contributor) || !Contributor.AtLeast(Read) ||
		Read.AtLeast(Contributor) || Contributor.AtLeast(Maintain) || Maintain != Write {
		t.Fatal("role ordering is wrong")
	}
	for _, c := range []struct {
		in   string
		want Role
		ok   bool
	}{
		{"none", None, true},
		{"", None, true},
		{"read", Read, true},
		{"contributor", Contributor, true},
		{"contribute", Contributor, true},
		{"contrib", Contributor, true},
		{"maintain", Maintain, true},
		{"maintainer", Maintain, true},
		{"write", Maintain, true},
		{"admin", Admin, true},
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
	if got, err := ParseRole("write"); err != nil || got != Maintain || got.String() != "maintain" {
		t.Fatalf("ParseRole(write) = %v, %v", got, err)
	}
	a, err := Parse([]byte(`{"version":1,"default":"write","entries":{"alice":"write"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "maintain" || a.Entries["alice"] != "maintain" {
		t.Fatalf("old spelling was not normalized: %+v", a)
	}
}

func TestRoleFor(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "none", Entries: map[string]string{
		"owner": "admin", "dev": "write", "guest": "read", "contributor": "contributor",
	}}
	cases := []struct {
		user string
		want Role
	}{
		{"owner", Admin}, {"dev", Maintain}, {"guest", Read},
		{"contributor", Contributor}, {"stranger", None}, {"", None},
	}
	for _, c := range cases {
		if got := a.RoleFor(c.user); got != c.want {
			t.Errorf("RoleFor(%q)=%v want %v", c.user, got, c.want)
		}
	}
}

func TestEffectiveRoleRaisesInstanceAdminsToRead(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "none", Entries: map[string]string{
		"owner": "admin", "dev": "write", "guest": "read",
	}}
	for _, c := range []struct {
		user          string
		instanceAdmin bool
		want          Role
	}{
		{"stranger", true, Read},
		{"guest", true, Read},
		{"dev", true, Maintain},
		{"owner", true, Admin},
		{"stranger", false, None},
		{"", true, None},
	} {
		if got := a.EffectiveRole(c.user, c.instanceAdmin); got != c.want {
			t.Errorf("EffectiveRole(%q, %t)=%v want %v", c.user, c.instanceAdmin, got, c.want)
		}
	}
}
func TestCapabilitiesFollowTheRole(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "read", Entries: map[string]string{
		"owner": "admin", "dev": "write", "guest": "read", "contributor": "contributor",
	}}
	for _, c := range []struct {
		user                           string
		discuss, push, triage, approve bool
	}{
		{"owner", true, true, true, true},
		{"dev", true, true, true, true},
		{"contributor", true, true, false, false},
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
func TestJSONRoundTrip(t *testing.T) {
	t.Parallel()
	a := Empty("keenan")
	a.Protected = []string{"refs/heads/main"}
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

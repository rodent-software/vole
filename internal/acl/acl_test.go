package acl

import "testing"

func TestRoleOrdering(t *testing.T) {
	t.Parallel()
	if !Admin.AtLeast(Write) || !Write.AtLeast(Read) || Read.AtLeast(Write) {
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
		{"write", Write, true},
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

func TestRoleFor(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "none", Entries: map[string]string{
		"owner": "admin", "dev": "write", "guest": "read",
	}}
	cases := []struct {
		user string
		want Role
	}{
		{"owner", Admin}, {"dev", Write}, {"guest", Read},
		{"stranger", None}, {"", None},
	}
	for _, c := range cases {
		if got := a.RoleFor(c.user); got != c.want {
			t.Errorf("RoleFor(%q)=%v want %v", c.user, got, c.want)
		}
	}
}

func TestDefaultAppliesToUnknownUsers(t *testing.T) {
	t.Parallel()
	a := &ACL{Default: "read", Entries: map[string]string{"owner": "admin"}}
	if !a.Can("anyone", Read) {
		t.Fatal("default read should grant read to an unknown user")
	}
	if a.Can("anyone", Write) {
		t.Fatal("default read must not grant write")
	}
	if !a.Can("owner", Write) {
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

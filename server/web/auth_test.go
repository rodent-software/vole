package web

import (
	"strings"
	"testing"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
)

func TestNewAuthRequiresHTTPS(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		url  string
		want bool
	}{
		{"", false},
		{"http://forge.example.com", false},
		{"https://forge.example.com", true},
		{"https://forge.example.com:8443", true},
	} {
		cfg := &config.Config{PublicURL: c.url}
		a, err := newAuth(cfg)
		if err != nil {
			t.Fatalf("%q: %v", c.url, err)
		}
		if a.Enabled() != c.want {
			t.Fatalf("%q: Enabled=%v want %v (%s)", c.url, a.Enabled(), c.want, a.Disabled)
		}
	}
	a, err := newAuth(&config.Config{PublicURL: "https://Forge.Example.com:8443/path"})
	if err != nil {
		t.Fatal(err)
	}
	if a.RPID != "forge.example.com" || a.Origin != "https://Forge.Example.com:8443" {
		t.Fatalf("RPID/Origin = %q/%q", a.RPID, a.Origin)
	}
}

func TestRegistrationRoleCopyMatchesTheGrantedRole(t *testing.T) {
	t.Parallel()
	cases := []struct {
		role access.Role
		want string
	}{
		{access.Contribute, "push your own branches under contrib/<name>/"},
		{access.Read, "read code, issues, and change requests"},
		{access.None, "no instance-wide role"},
	}
	for _, c := range cases {
		if got := registrationRoleCopy(c.role); !strings.Contains(got, c.want) {
			t.Errorf("registrationRoleCopy(%s) = %q, want it to mention %q", c.role, got, c.want)
		}
	}
}

func TestSafeNextOnlyAllowsLocalPaths(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "//evil.example", "https://evil.example", `/\evil`, "/\r\n"} {
		if got := safeNext(in); got != "/" {
			t.Errorf("safeNext(%q)=%q, want /", in, got)
		}
	}
	for _, in := range []string{"/", "/demo", "/demo?x=1#c-2"} {
		if got := safeNext(in); got != in {
			t.Errorf("safeNext(%q)=%q, want itself", in, got)
		}
	}
}

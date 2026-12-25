package ssh

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/secret"
)

func lfsPointer(oid string, size int64) lfs.Pointer { return lfs.Pointer{OID: oid, Size: size} }

func TestSecretAndChannelHelpers(t *testing.T) {
	t.Parallel()
	info := secret.Info{Name: "TOKEN", Version: 2, UpdatedBy: "alice", Updated: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)}
	if got := secretDetail(info); !strings.Contains(got, "updated 2026-01-02 03:04 by alice") || !strings.Contains(got, "never read") {
		t.Fatalf("never-read secretDetail = %q", got)
	}
	info.LastRead = time.Date(2026, 1, 3, 4, 5, 0, 0, time.UTC)
	if got := secretDetail(info); !strings.Contains(got, "last read 2026-01-03T04:05:00Z") {
		t.Fatalf("read secretDetail = %q", got)
	}
	if got := secretProblem(secret.ErrNotFound, "TOKEN", "demo"); got != "demo has no secret TOKEN" {
		t.Fatalf("secretProblem not found = %q", got)
	}
	if got := secretProblem(errors.New("boom"), "TOKEN", "demo"); got != "boom" {
		t.Fatalf("secretProblem other = %q", got)
	}
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	if channelTargetOK(g, channel.Channel{Release: "v1", ReleaseObject: "abc"}) {
		t.Fatal("missing tag considered a valid channel target")
	}
}

func TestCredentialTTLAndRunnerHelpers(t *testing.T) {
	t.Parallel()
	cases := map[string]time.Duration{
		"":      credentialMin + credentialGrace,
		"30m":   time.Hour,
		"2h":    2*time.Hour + credentialGrace,
		"10h":   credentialMax,
		"bogus": credentialMin + credentialGrace,
		"-1h":   credentialMin + credentialGrace,
	}
	for budget, want := range cases {
		if got := credentialTTL(budget); got != want {
			t.Errorf("credentialTTL(%q) = %v, want %v", budget, got, want)
		}
	}
	for _, status := range []string{runs.StatusRunning, runs.StatusSuccess, runs.StatusFailed, runs.StatusCanceled} {
		if !validStepStatus(status) {
			t.Errorf("validStepStatus(%q) = false", status)
		}
	}
	for _, status := range []string{"", "queued", "error", "bogus"} {
		if validStepStatus(status) {
			t.Errorf("validStepStatus(%q) = true", status)
		}
	}
	if got := narrow([]string{"a", "b", "c"}, nil); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("narrow unfiltered = %v", got)
	}
	if got := narrow([]string{"a", "b", "c"}, []string{"c", "a", "missing"}); strings.Join(got, ",") != "a,c" {
		t.Fatalf("narrow filtered = %v", got)
	}
	if got := narrow([]string{"a"}, []string{"b"}); len(got) != 0 {
		t.Fatalf("narrow disjoint = %v", got)
	}
	if err := checkPointer(nil, "demo", lfsPointer("abc", 1)); err == nil || !strings.Contains(err.Error(), "no object store") {
		t.Fatalf("checkPointer nil = %v", err)
	}
	if err := checkRecordPointers(nil, "demo", runs.Record{}); err != nil {
		t.Fatalf("checkRecordPointers empty = %v", err)
	}
	if err := checkRecordPointers(nil, "demo", runs.Record{Artifacts: []runs.Artifact{{Name: "a", OID: "abc", Size: 1}}}); err == nil || !strings.Contains(err.Error(), "artifact a") {
		t.Fatalf("checkRecordPointers missing artifact = %v", err)
	}
	run := &runs.Run{Repo: "demo", SHA: "abc"}
	if got := parseCoverage(Config{}, run, runs.Record{}); got != nil {
		t.Fatalf("nil coverage = %+v", got)
	}
	if got := parseCoverage(Config{}, run, runs.Record{Coverage: &runs.CoverageRef{OID: "abc", Size: 1, Format: "go"}}); got == nil || !strings.Contains(got.Err, "no object store") {
		t.Fatalf("coverage without LFS = %+v", got)
	}
	if got := parseCoverage(Config{LFS: nil}, run, runs.Record{Coverage: &runs.CoverageRef{OID: "abc", Size: 1, Format: "go"}}); got == nil {
		t.Fatal("parseCoverage returned nil with coverage record")
	}
	// writeRunLines is a no-op without a queue or commit.
	writeRunLines(io.Discard, nil, "demo", "abc", "head")
	writeRunLines(io.Discard, nil, "demo", "", "head")
}

func TestAdminFlagAndKeyHelpers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		argv []string
		json bool
		rest []string
	}{
		{[]string{"account", "list"}, false, []string{"account", "list"}},
		{[]string{"--json", "account", "list"}, true, []string{"account", "list"}},
		{[]string{"account", "--json", "list"}, true, []string{"account", "list"}},
		{[]string{"--", "--json", "list"}, false, []string{"--json", "list"}},
	} {
		out, rest, err := splitAdminJSON(tc.argv)
		if err != nil || out != tc.json || strings.Join(rest, " ") != strings.Join(tc.rest, " ") {
			t.Errorf("splitAdminJSON(%v) = %v %v %v", tc.argv, out, rest, err)
		}
	}
	specs := []adminFlagSpec{{long: "all", short: "a", boolean: true}, {long: "name", short: "n"}}
	flags, err := parseAdminFlags([]string{"--all", "--name=value", "-a", "--", "-rest"}, specs...)
	if err != nil {
		t.Fatal(err)
	}
	if !flags.has("all") || !flags.given("name") || flags.one("name") != "value" || len(flags.rest) != 1 || flags.rest[0] != "-rest" {
		t.Fatalf("parseAdminFlags = %+v", flags)
	}
	shortFlags, err := parseAdminFlags([]string{"-n", "short"}, specs...)
	if err != nil || shortFlags.one("name") != "short" {
		t.Fatalf("parseAdminFlags short = %+v, %v", shortFlags, err)
	}
	for _, bad := range [][]string{
		{"--unknown"}, {"--all=1"}, {"--name"}, {"-x"}, {"-a=1"}, {"-n"},
	} {
		if _, err := parseAdminFlags(bad, specs...); err == nil {
			t.Errorf("parseAdminFlags(%v) accepted", bad)
		}
	}
	if _, err := readAdminKey(strings.NewReader("")); err == nil {
		t.Fatal("empty admin key accepted")
	}
	if _, err := readAdminKey(strings.NewReader(strings.Repeat("x", maxAdminKeyBytes+1))); err == nil {
		t.Fatal("oversized admin key accepted")
	}
	key, err := readAdminKey(strings.NewReader("ssh-ed25519 AAA\n"))
	if err != nil || key != "ssh-ed25519 AAA\n" {
		t.Fatalf("readAdminKey = %q, %v", key, err)
	}
	if got := accountData(nil); got != nil {
		t.Fatalf("accountData(nil) = %v", got)
	}
	// A real account exposes the same fields to JSON and text output.
	root := t.TempDir()
	db := filepath.Join(root, "instance.db")
	if err := identity.Init(db); err != nil {
		t.Fatal(err)
	}
	store, err := identity.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.AuditPath = filepath.Join(root, "audit.log")
	acct, _, err := store.CreateWithInvite("alice", "setup", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	data := accountData(acct)
	if data["name"] != "alice" || data["role"] != acct.Role.String() || data["status"] != acct.Status {
		t.Fatalf("accountData = %v", data)
	}
	s := &Server{cfg: Config{PublicURL: "https://forge.example/"}}
	inv := &identity.Invite{Token: "tok", Expires: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
	if got := s.inviteData(inv); got["url"] != "https://forge.example/-/invite#tok" {
		t.Fatalf("inviteData = %v", got)
	}
	var out bytes.Buffer
	s.renderInvite(inv, &out)
	if !strings.Contains(out.String(), "enrollment: https://forge.example/invite#tok") {
		t.Fatalf("renderInvite = %q", out.String())
	}
	s.cfg.PublicURL = ""
	out.Reset()
	s.renderInvite(inv, &out)
	if !strings.Contains(out.String(), "enrollment token: tok") {
		t.Fatalf("renderInvite no base = %q", out.String())
	}
}

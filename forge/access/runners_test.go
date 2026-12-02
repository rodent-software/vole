package access

// Who may report a CI result is the runner role: it answers "may this account's
// build be believed about this repository", not "may this account push to it".
// Maintainers and admins sit above it, so they count without an explicit entry.
// These tests pin the role and the migration from the retired allowlist.
import (
	"bytes"
	"testing"
)

func TestRunnerRoleAndThoseAboveItCount(t *testing.T) {
	t.Parallel()
	a := Empty("owner-id")
	a.Entries["maintainer-id"] = "maintain"
	a.Entries["runner-id"] = "runner"
	a.Entries["reader-id"] = "read"
	for _, tc := range []struct {
		account string
		want    bool
		why     string
	}{
		{"owner-id", true, "an admin is above the runner role"},
		{"maintainer-id", true, "a maintainer is above the runner role"},
		{"runner-id", true, "the runner role is the grant"},
		{"reader-id", false, "read access is not trust in a build"},
		{"stranger", false, "nobody"},
		{"", false, "an unattributed result is answerable to nobody"},
	} {
		if got := a.CanReport(tc.account); got != tc.want {
			t.Fatalf("CanReport(%q) = %v, want %v (%s)", tc.account, got, tc.want, tc.why)
		}
	}
}

// A new repository has no explicit entries, but its owner is an admin and admins
// are runners. The rule is about the role, not about the row being present.
func TestAnEmptyRuleSetStillLetsMaintainersAndAdminsReport(t *testing.T) {
	t.Parallel()
	a := Empty("owner-id")
	if !a.CanReport("owner-id") {
		t.Fatal("the owner of a new repository cannot report CI results")
	}
	a.Entries["maintainer"] = "maintain"
	if !a.CanReport("maintainer") {
		t.Fatal("a maintainer's result did not count")
	}
	a.Entries["reader"] = "read"
	if a.CanReport("reader") {
		t.Fatal("a read-only account's result counted")
	}
}

// The retired allowlist is read once and folded into the role. An account named
// there becomes a runner; one that already holds a higher role keeps it, because
// the migration must never lower a permission.
func TestLegacyRunnerAllowlistBecomesTheRole(t *testing.T) {
	t.Parallel()
	parsed, err := Parse([]byte(`{"version":1,"default":"none","entries":{"lower":"read","higher":"maintain"},"runners":["lower","higher","new-runner","new-runner",""]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Entries["lower"]; got != "runner" {
		t.Fatalf("allowlisted read entry = %q, want runner", got)
	}
	if got := parsed.Entries["higher"]; got != "maintainer" {
		t.Fatalf("allowlisted maintainer entry = %q, want maintainer", got)
	}
	if got := parsed.Entries["new-runner"]; got != "runner" {
		t.Fatalf("allowlisted account = %q, want runner", got)
	}
	if !parsed.CanReport("lower") || !parsed.CanReport("higher") || !parsed.CanReport("new-runner") {
		t.Fatalf("Migrated roles do not report: %#v", parsed.Entries)
	}
	// The retired field is not written back. The next read sees only roles.
	data, err := parsed.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"runners"`)) {
		t.Fatalf("the retired allowlist was written back:\n%s", data)
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if back.Entries["lower"] != "runner" || back.Entries["higher"] != "maintainer" {
		t.Fatalf("roles did not survive a round trip: %#v", back.Entries)
	}
}

// A rule set with the new role has to survive the same round trip: it is the only
// copy of the repository's rules.
func TestRunnerRoleRoundTrips(t *testing.T) {
	t.Parallel()
	a := Empty("owner-id")
	a.Entries["ci-runner"] = "runner"
	a.Protected = []string{"refs/heads/main"}
	data, err := a.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if back.Entries["ci-runner"] != "runner" || !back.CanReport("ci-runner") {
		t.Fatalf("the runner role did not survive: %#v", back.Entries)
	}
}

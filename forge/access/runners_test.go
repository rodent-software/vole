package access

// Who may report a CI result is an allowlist, not a role: it answers "may this
// account's build be believed about this repository", not "may this account push to
// it". These tests pin the two halves of that rule — the list, and the admins who are
// implicit in it.
import "testing"

func TestOnlyRunnersAndAdminsCount(t *testing.T) {
	t.Parallel()
	a := Empty("owner-id")
	a.Entries["writer-id"] = "maintain"
	a.Entries["reader-id"] = "read"
	a.SetRunners([]string{"ci-runner", "writer-id"})
	for _, tc := range []struct {
		account string
		want    bool
		why     string
	}{
		{"owner-id", true, "an admin can rewrite this list, so restricting them here is theatre"},
		{"writer-id", true, "named as a runner"},
		{"ci-runner", true, "named as a runner, with no role at all"},
		{"reader-id", false, "read access is not trust in a build"},
		{"stranger", false, "nobody"},
		{"", false, "an unattributed result is answerable to nobody"},
	} {
		if got := a.CanReport(tc.account); got != tc.want {
			t.Fatalf("CanReport(%q) = %v, want %v (%s)", tc.account, got, tc.want, tc.why)
		}
	}
}

// An empty list is not "nobody can report": it is "nobody beyond the admins", and the
// distinction matters because every repository starts with an empty list.
func TestAnEmptyRunnerListStillLetsAdminsReport(t *testing.T) {
	t.Parallel()
	a := Empty("owner-id")
	if !a.CanReport("owner-id") {
		t.Fatal("the owner of a new repository cannot report CI results")
	}
	if a.CanReport("writer-id") {
		t.Fatal("a stranger's result counted")
	}
}
func TestRunnerListIsNormalised(t *testing.T) {
	t.Parallel()
	a := Empty("owner-id")
	a.SetRunners([]string{"b", "  a  ", "a", "", "c"})
	if len(a.Runners) != 3 || a.Runners[0] != "a" || a.Runners[1] != "b" || a.Runners[2] != "c" {
		t.Fatalf("runners = %#v, want a b c with no blanks or duplicates", a.Runners)
	}
	// The same rule on the way in from disk, so a hand-edited file cannot leave a
	// list that reads differently from how it behaves.
	parsed, err := Parse([]byte(`{"version":1,"default":"none","runners":["b","a","b",""]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Runners) != 2 || parsed.Runners[0] != "a" || parsed.Runners[1] != "b" {
		t.Fatalf("parsed runners = %#v", parsed.Runners)
	}
}

// The list has to survive a round trip through the ref it is stored on, since that is
// the only copy.
func TestRunnerListRoundTrips(t *testing.T) {
	t.Parallel()
	a := Empty("owner-id")
	a.SetRunners([]string{"ci-runner"})
	a.Protected = []string{"refs/heads/main"}
	data, err := a.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Runners) != 1 || back.Runners[0] != "ci-runner" || !back.CanReport("ci-runner") {
		t.Fatalf("runners did not survive: %#v", back.Runners)
	}
}

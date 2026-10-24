package agent

// A runner started with --repos narrows the work it will take. The narrowing itself is
// the server's job (see sshserver's narrow), but the *mistake* is the client's, and a
// filter that matches nothing has no symptom: it connects, it waits, and nothing ever
// arrives. So it is refused at startup, next to the signing-key check, for the same
// reason — finding out after a build that never ran is finding out far too late.

import (
	"strings"
	"testing"
)

func TestRepoFilterThatCanNeverMatchIsRefused(t *testing.T) {
	who := runnerReply{Name: "keenan", Repos: []string{"demo", "docs"}}

	// Anything that intersects the grant is fine, and extra names are simply dropped:
	// an operator may reasonably name a repository before it exists.
	for _, asked := range [][]string{
		{"demo"},
		{"docs", "not-yet"},
		{"demo", "docs"},
	} {
		if err := checkRepoFilter(asked, who); err != nil {
			t.Fatalf("--repos %v was refused: %v", asked, err)
		}
	}

	// A filter entirely outside the grant is the typo this check exists for.
	err := checkRepoFilter([]string{"dmeo"}, who)
	if err == nil {
		t.Fatal("a filter naming nothing the account may run was accepted")
	}
	for _, want := range []string{"dmeo", "keenan", "demo, docs"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not mention %q: %v", want, err)
		}
	}

	// With no grant at all, any filter is refused, and the message says there is
	// nothing to narrow rather than listing an empty allowed set.
	err = checkRepoFilter([]string{"demo"}, runnerReply{Name: "keenan"})
	if err == nil {
		t.Fatal("a filter was accepted for an account that may run nothing")
	}
	if !strings.Contains(err.Error(), "allowed: none") {
		t.Fatalf("the refusal does not say the grant is empty: %v", err)
	}
}

func TestNoRepoFilterNeedsNoCheck(t *testing.T) {
	// A runner without --repos takes everything its account may run, so an empty grant
	// is a waiting state rather than a mistake: an allowlist can be written later and
	// takes effect without a restart. Refusing here would force a restart to fix it.
	if err := checkRepoFilter(nil, runnerReply{Name: "keenan"}); err != nil {
		t.Fatalf("an unfiltered runner was refused while its grant is empty: %v", err)
	}
	if err := checkRepoFilter(nil, runnerReply{Name: "keenan", Repos: []string{"demo"}}); err != nil {
		t.Fatalf("an unfiltered runner was refused: %v", err)
	}
}

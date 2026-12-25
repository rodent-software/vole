package server_test

// The title and description are prose, not what a review names: an approval
// names the base and head. `change update --title` and `-m`/`-F` therefore
// correct a request without starting the review over, and they stay possible
// after the request closes. The metadata writer already had this property; this
// holds the command line to it.

import (
	"strings"
	"testing"

	"rodent.software/vole/metadata"
)

func TestChangeUpdateEditsProseWithoutTouchingReview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}

	work, head := f.cloneWithChange(t, map[string]string{"readme.md": "v2\n"}, "feature")
	if _, errs, err := runGit(t, work, "checkout", "-q", "-b", "feature"); err != nil {
		t.Fatalf("branch: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "feature:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	out, errs, err := f.cli(work, "change", "new", "--title", "Teh typo", //nolint:misspell // the typo is test data
		"--base", "main", "--head", "feature", "-m", "the first try")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	id := strings.Fields(out)[0]

	// A maintainer approves the exact commit, so the edit has something to leave
	// alone: the approval names the base and head, not the prose.
	meta := f.newMetaRepo(t)
	meta.key = writerKey
	if err := meta.apply(map[string]string{
		"changes/" + id + "/approvals/" + f.accountName("wilbur") + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approval push: %v", err)
	}

	out, errs, err = f.cli(work, "change", "update", id, "--title", "The typo", "-m", "the real reason")
	if err != nil {
		t.Fatalf("change update: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "The typo") {
		t.Fatalf("updated request was not printed:\n%s", out)
	}

	m := mustRepo(t, f)
	got, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "The typo" {
		t.Fatalf("title = %q, want %q", got.Title, "The typo")
	}
	if strings.TrimSpace(got.Description) != "the real reason" {
		t.Fatalf("description = %q", got.Description)
	}
	if got.Base != "main" || got.Head != head {
		t.Fatalf("the prose edit moved the review: base=%q head=%q, want main/%s", got.Base, got.Head, head)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Head != head || got.Approvals[0].Base != "main" {
		t.Fatalf("the prose edit changed the approvals: %+v", got.Approvals)
	}

	// The same edit is allowed after the request closes: a record with a typo is
	// still worth fixing, and SetRequestDetails says so deliberately.
	if _, errs, err := f.cli(work, "change", "close", id); err != nil {
		t.Fatalf("change close: %v\n%s", err, errs)
	}
	if _, errs, err := f.cli(work, "change", "update", id, "--title", "The typo, fixed"); err != nil {
		t.Fatalf("change update on a closed request: %v\n%s", err, errs)
	}
	got, err = metadata.GetRequest(m.Git(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "closed" {
		t.Fatalf("state = %q, want closed", got.State)
	}
	if got.Title != "The typo, fixed" {
		t.Fatalf("closed title = %q", got.Title)
	}

	// A title cannot be emptied, and an edit that says nothing is a usage error
	// rather than a commit that rewrites the record with the same bytes.
	if _, errs, err := f.cli(work, "change", "update", id, "--title", " "); err == nil {
		t.Fatalf("a blank title was accepted:\n%s", errs)
	}
	if _, errs, err := f.cli(work, "change", "update", id, "--title", "The typo, fixed"); err == nil {
		t.Fatalf("an edit that changed nothing was accepted:\n%s", errs)
	}
}

package hook

// A job's credential is not the account's key: it may add to the issues branch, and
// only what the account could already do through the browser. These tests are the
// boundary that makes handing a bot a key safe, so they are written as refusals
// first and permissions second.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/metadata"
)

// scopedFixture is a repository with a metadata branch containing one issue, a bot
// account that may contribute, and a live run credential for it.
type scopedFixture struct {
	*fixture
	bot     string
	credFP  string
	runsDB  string
	issueID string
	base    string // the metadata tip before the push under test
}

func newScopedFixture(t *testing.T) *scopedFixture {
	t.Helper()
	f := newFixture(t, "# demo\n")
	// The bot gets exactly the contributor role, which is the interesting case: it is
	// the role that may not push the issues branch with a key.
	f.setACL(func(a *access.ACL) {
		if err := a.SetEntry("coding-agent", "contribute"); err != nil {
			t.Fatal(err)
		}
	})
	g := f.m.Git()
	iss, err := metadata.NewIssue("Fix the thing", "It is broken.", "coding-agent", nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "coding-agent"); err != nil {
		t.Fatal(err)
	}

	s := &scopedFixture{
		fixture: f,
		bot:     "coding-agent",
		credFP:  "SHA256:credential-for-this-run",
		runsDB:  filepath.Join(filepath.Dir(f.instanceDB), "runs.db"),
		issueID: iss.ID,
	}
	store, err := runs.Open(s.runsDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetRunCredential(runs.RunCredential{
		Fingerprint: s.credFP, Account: s.bot, Repo: f.m.Name, RunID: "01M6FFY0BARR9YDQ3KK64VQ0MG",
		Expires: time.Now().Add(time.Hour),
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.base = s.metadataTip()
	return s
}

func (s *scopedFixture) metadataTip() string {
	s.t.Helper()
	tip, err := s.m.Git().RevParse(metadata.Ref)
	if err != nil || tip == "" {
		s.t.Fatalf("metadata tip: %q %v", tip, err)
	}
	return tip
}

// addAccount puts a name in the roster. The hook asks the roster whether an
// account is active before trusting its runner role, so a test that wants a
// runner to count has to create the account, not only the ACL entry.
func (s *scopedFixture) addAccount(name string) {
	s.t.Helper()
	ident, err := identity.Open(s.instanceDB)
	if err != nil {
		s.t.Fatal(err)
	}
	defer ident.Close()
	ident.AuditPath = filepath.Join(filepath.Dir(s.instanceDB), "audit.log")
	if _, err := ident.CreateBot(name, access.None, "", "test"); err != nil {
		s.t.Fatal(err)
	}
}

// push runs pre-receive as the job, with the credential fingerprint the server would
// have supplied. It pushes everything since before the writer ran.
func (s *scopedFixture) push(after func()) (int, string) {
	s.t.Helper()
	return s.pushAs(s.bot, s.credFP, after)
}

// pushAs is the same push by any account, with or without a run credential. An empty
// keyID is an ordinary key session, which is how the browser's rules and the CLI's
// are compared.
func (s *scopedFixture) pushAs(actor, keyID string, after func()) (int, string) {
	s.t.Helper()
	before := s.metadataTip()
	after()
	s.head = s.metadataTip()
	code, out := s.runFrom(Config{
		Actor:        actor,
		KeyID:        keyID,
		RunsDB:       s.runsDB,
		MaxBlobBytes: 1 << 20,
	}, before, metadata.Ref)
	return code, out
}

// A runner attaches the artifacts its job built. The pointer lives on the issues
// branch under releases/, which the contributor rules otherwise refuse.
func TestARunnerMayAttachReleaseArtifacts(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	s.addAccount("release-runner")
	s.setACL(func(a *access.ACL) { a.Entries["release-runner"] = "runner" })
	code, out := s.pushAs("release-runner", "", func() {
		if err := metadata.WriteReleasePointers(s.m.Git(), metadata.Ref, "v1",
			[]metadata.Artifact{{Name: "tool", OID: strings.Repeat("a", 64), Size: 10}},
			"attach", "release-runner"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a runner could not attach a release artifact: %s", out)
	}
}

// The same path is not a contributor's to write: the role is the grant, not the
// ability to reach the metadata branch.
func TestAContributorCannotAttachReleaseArtifacts(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	code, out := s.pushAs("contributor", "", func() {
		if err := metadata.WriteReleasePointers(s.m.Git(), metadata.Ref, "v1",
			[]metadata.Artifact{{Name: "tool", OID: strings.Repeat("a", 64), Size: 10}},
			"attach", "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor attached a release artifact")
	}
	if !strings.Contains(out, "may not attach release artifacts") {
		t.Fatalf("the refusal does not name the rule: %s", out)
	}
}

func TestAJobMayAddItsOwnComment(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	cm, err := metadata.NewIssueComment("Looking at it now.", s.bot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out := s.push(func() {
		if err := metadata.AddIssueComment(s.m.Git(), s.issueID, cm, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a bot could not add its own comment: %s", out)
	}
}

// The comment's author is a name in a file, so a job must not be able to write one
// as somebody else.
func TestAJobCannotCommentAsSomebodyElse(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	cm, err := metadata.NewIssueComment("Signed, the maintainer.", "writer", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out := s.push(func() {
		if err := metadata.AddIssueComment(s.m.Git(), s.issueID, cm, "writer"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a job's push wrote a comment as another account")
	}
	if !strings.Contains(out, "this comment says writer") {
		t.Fatalf("refusal does not explain the author: %s", out)
	}
}

// A contributor may manage the items it wrote: that is the rule the browser applies,
// and a credential inherits it rather than inventing a narrower one.
func TestAJobManagesItsOwnIssue(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	code, out := s.push(func() {
		if _, err := metadata.UpdateIssue(s.m.Git(), s.issueID, func(i *metadata.Issue) error {
			i.State = "closed"
			i.Labels = []string{"done"}
			return nil
		}, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a contributor could not close the issue it filed: %s", out)
	}
}

// Somebody else's issue is a maintainer's to triage, and a contributor's credential
// does not make it one.
func TestAJobCannotManageSomebodyElsesIssue(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	theirs, err := metadata.NewIssue("Their thing", "body", "writer", nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(s.m.Git(), theirs, "writer"); err != nil {
		t.Fatal(err)
	}
	code, out := s.push(func() {
		if _, err := metadata.UpdateIssue(s.m.Git(), theirs.ID, func(i *metadata.Issue) error {
			i.State = "closed"
			return nil
		}, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor closed an issue filed by somebody else")
	}
	if !strings.Contains(out, "may not change an issue filed by writer") {
		t.Fatalf("refusal does not explain the author: %s", out)
	}
}

// A maintainer's credential is a maintainer's key: it may do everything a maintainer
// may do, because the role is the grant.
func TestAMaintainerJobManagesAnyIssue(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	s.setACL(func(a *access.ACL) {
		if err := a.SetEntry(s.bot, "maintain"); err != nil {
			t.Fatal(err)
		}
	})
	theirs, err := metadata.NewIssue("Their thing", "body", "writer", nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(s.m.Git(), theirs, "writer"); err != nil {
		t.Fatal(err)
	}
	code, out := s.push(func() {
		if _, err := metadata.UpdateIssue(s.m.Git(), theirs.ID, func(i *metadata.Issue) error {
			i.State = "closed"
			return nil
		}, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a maintainer credential could not triage an issue: %s", out)
	}
}

// A contributor's change request follows a branch that contributor could have pushed.
func TestAJobOpensAChangeForItsOwnBranch(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Fix the thing", "body", s.bot, "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "contrib/coding-agent/fix"
	code, out := s.push(func() {
		if err := metadata.CreateRequest(s.m.Git(), req, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a bot could not open a change for its own branch: %s", out)
	}

	// The same request naming somebody else's branch is refused.
	other, err := metadata.NewRequest("Fix the thing", "body", s.bot, "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other.HeadRef = "contrib/somebody-else/fix"
	code, out = s.push(func() {
		if err := metadata.CreateRequest(s.m.Git(), other, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a job opened a change for a branch it cannot push")
	}
	if !strings.Contains(out, "may only propose a branch under") {
		t.Fatalf("refusal does not explain the namespace: %s", out)
	}
}

// An approval file is an account's statement about its own review, and a job may only
// make one when its role could. A contribute bot cannot, which is the same rule the
// browser applies.
func TestAJobCannotApproveWithoutTheRole(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Fix the thing", "body", "writer", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "contrib/coding-agent/fix"
	if err := metadata.CreateRequest(s.m.Git(), req, "writer"); err != nil {
		t.Fatal(err)
	}
	code, out := s.push(func() {
		if _, err := metadata.ApproveRequest(s.m.Git(), req.ID, s.bot, req.Base, req.Head, time.Now(), s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contribute job approved a change")
	}
	if !strings.Contains(out, "may not approve changes here") {
		t.Fatalf("refusal does not explain the role: %s", out)
	}
}

// A credential names one repository and one run. A second repository, or one whose
// row has expired, is not the same job.
func TestACredentialIsBoundToItsRepository(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	store, err := runs.Open(s.runsDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetRunCredential(runs.RunCredential{
		Fingerprint: s.credFP, Account: s.bot, Repo: "somewhere-else", RunID: "01M6FFY0BARR9YDQ3KK64VQ0MG",
		Expires: time.Now().Add(time.Hour),
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	cm, err := metadata.NewIssueComment("hello", s.bot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out := s.push(func() {
		if err := metadata.AddIssueComment(s.m.Git(), s.issueID, cm, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a credential for another repository was accepted")
	}
	if !strings.Contains(out, "credential is for") {
		t.Fatalf("refusal does not name the repository: %s", out)
	}
}

// An expired row is not a credential: the session is the account's own, and it may do
// exactly what a key session may do — no more, because expiry is not a grant.
func TestAnExpiredCredentialIsJustTheAccount(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	store, err := runs.Open(s.runsDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.ExpiredCredentials(time.Now().Add(2 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if cred, err := store.RunCredential(s.credFP, time.Now()); err != nil || cred != nil {
		t.Fatalf("an expired credential still resolves: %+v %v", cred, err)
	}
	// What the role allows still works...
	cm, err := metadata.NewIssueComment("hello", s.bot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out := s.push(func() {
		if err := metadata.AddIssueComment(s.m.Git(), s.issueID, cm, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("an expired credential lost the account's own capability: %s", out)
	}
	// ...and what it does not allow is still refused: nobody else's issue.
	theirs, err := metadata.NewIssue("Their thing", "body", "writer", nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(s.m.Git(), theirs, "writer"); err != nil {
		t.Fatal(err)
	}
	code, out = s.push(func() {
		if _, err := metadata.UpdateIssue(s.m.Git(), theirs.ID, func(i *metadata.Issue) error {
			i.State = "closed"
			return nil
		}, s.bot); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("an expired credential triaged somebody else's issue")
	}
	if !strings.Contains(out, "may not change an issue filed by writer") {
		t.Fatalf("refusal does not explain the role: %s", out)
	}
}

// The browser and the CLI have to offer the same account the same actions. These are
// the push-path half: a contributor's key may file an issue, comment, manage the item
// it wrote, and open a change from its own branch, which is what the browser's forms
// let the same account do.

func TestAContributorKeyMayComment(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	cm, err := metadata.NewIssueComment("Working on it.", "contributor", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out := s.pushAs("contributor", "", func() {
		if err := metadata.AddIssueComment(s.m.Git(), s.issueID, cm, "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a contributor could not comment with its key: %s", out)
	}
}

func TestAContributorKeyMayFileAnIssue(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	iss, err := metadata.NewIssue("A new thing", "body", "contributor", []string{"bug"}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out := s.pushAs("contributor", "", func() {
		if err := metadata.CreateIssue(s.m.Git(), iss, "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a contributor could not file an issue: %s", out)
	}

	// The author is this account, as the browser fills it in from the session.
	s = newScopedFixture(t)
	theirs, err := metadata.NewIssue("A new thing", "body", "writer", nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out = s.pushAs("contributor", "", func() {
		if err := metadata.CreateIssue(s.m.Git(), theirs, "writer"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor filed an issue under another account")
	}
	if !strings.Contains(out, "this push files the issue as contributor") {
		t.Fatalf("refusal does not explain the author: %s", out)
	}
}

func TestAContributorKeyManagesTheIssueItFiled(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	iss, err := metadata.NewIssue("Mine", "body", "contributor", nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(s.m.Git(), iss, "contributor"); err != nil {
		t.Fatal(err)
	}
	code, out := s.pushAs("contributor", "", func() {
		if _, err := metadata.UpdateIssue(s.m.Git(), iss.ID, func(i *metadata.Issue) error {
			i.State = "closed"
			i.Labels = []string{"wontfix"}
			return nil
		}, "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a contributor could not close its own issue: %s", out)
	}
}

func TestAContributorKeyOpensAChangeForItsBranch(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Mine", "body", "contributor", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "contrib/contributor/fix"
	code, out := s.pushAs("contributor", "", func() {
		if err := metadata.CreateRequest(s.m.Git(), req, "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a contributor could not open a change from its own branch: %s", out)
	}

	// Somebody else's branch is not its to propose, with a key or a credential.
	other, err := metadata.NewRequest("Mine", "body", "contributor", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other.HeadRef = "contrib/writer/fix"
	code, out = s.pushAs("contributor", "", func() {
		if err := metadata.CreateRequest(s.m.Git(), other, "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor proposed a branch it cannot push")
	}
	if !strings.Contains(out, "may only propose a branch under") {
		t.Fatalf("refusal does not explain the namespace: %s", out)
	}
}

// A change request's author is set by the authenticated opener and must not be
// editable afterwards.
func TestAChangeRequestAuthorIsImmutable(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Mine", "body", "contributor", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "contrib/contributor/fix"
	if err := metadata.CreateRequest(s.m.Git(), req, "contributor"); err != nil {
		t.Fatal(err)
	}
	// A follow-up metadata push tries to rewrite the author to another account.
	d := metadata.NewDoc()
	d.Text("title", req.Title)
	d.Word("state", "open")
	d.Word("author", "writer")
	d.Word("base", req.Base)
	d.Word("head", req.Head)
	d.Word("head_ref", req.HeadRef)
	d.Word("created", req.Created.UTC().Format(time.RFC3339))
	raw, err := d.Bytes("body")
	if err != nil {
		t.Fatal(err)
	}
	path := metadata.ChangesDir + "/" + req.ID + "/change.md"
	code, out := s.pushAs("contributor", "", func() {
		if _, err := git.CommitFiles(s.m.Git(), metadata.Ref, func(files map[string][]byte) error {
			files[path] = raw
			return nil
		}, "forge author", "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor changed a change request's author")
	}
	if !strings.Contains(out, "author of a change request cannot be changed") {
		t.Fatalf("refusal does not explain the immutable author: %s", out)
	}
}

func TestAContributorKeyCannotApprove(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Theirs", "body", "writer", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(s.m.Git(), req, "writer"); err != nil {
		t.Fatal(err)
	}
	code, out := s.pushAs("contributor", "", func() {
		if _, err := metadata.ApproveRequest(s.m.Git(), req.ID, "contributor", req.Base, req.Head, time.Now(), "contributor"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor approved a change")
	}
	if !strings.Contains(out, "may not approve changes here") {
		t.Fatalf("refusal does not explain the role: %s", out)
	}
}

func TestAContributorCannotApproveThroughAReview(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Theirs", "body", "writer", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(s.m.Git(), req, "writer"); err != nil {
		t.Fatal(err)
	}
	code, out := s.pushAs("contributor", "", func() {
		if _, err := metadata.WriteRequestReview(s.m.Git(), req.ID, metadata.RequestReviewBatch{
			Review: &metadata.Review{State: metadata.ReviewStateApproved, Body: "Approved"},
		}, "contributor", time.Now()); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor approved a change through a review")
	}
	if !strings.Contains(out, "may not approve changes here") {
		t.Fatalf("refusal does not explain the role: %s", out)
	}
}

// A maintainer keeps everything a maintainer has, and gains the one rule the browser
// applies to everyone: a review is somebody else's judgement.
func TestAMaintainerKeyApprovesSomebodyElsesChange(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Mine", "body", "contributor", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "contrib/contributor/fix"
	if err := metadata.CreateRequest(s.m.Git(), req, "contributor"); err != nil {
		t.Fatal(err)
	}
	code, out := s.pushAs("writer", "", func() {
		if _, err := metadata.ApproveRequest(s.m.Git(), req.ID, "writer", req.Base, req.Head, time.Now(), "writer"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a maintainer could not approve somebody else's change: %s", out)
	}
}

func TestAMaintainerCannotApproveItsOwnChange(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	req, err := metadata.NewRequest("Mine", "body", "writer", "main", s.head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(s.m.Git(), req, "writer"); err != nil {
		t.Fatal(err)
	}
	// The metadata writer refuses self-approval too, so this is written by hand: the
	// hook is the boundary for a push that did not come from the CLI.
	path := metadata.ChangesDir + "/" + req.ID + "/approvals/writer.md"
	raw := []byte("---\nbase: main\nhead: " + s.head + "\ncreated: " +
		time.Now().UTC().Format(time.RFC3339) + "\n---\n")
	code, out := s.pushAs("writer", "", func() {
		if _, err := git.CommitFiles(s.m.Git(), metadata.Ref, func(files map[string][]byte) error {
			files[path] = raw
			return nil
		}, "hand-written approval", "writer"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a maintainer approved its own change")
	}
	if !strings.Contains(out, "cannot approve their own request") {
		t.Fatalf("refusal does not explain self-approval: %s", out)
	}
}

func TestAContributorMayResolveAFindingButNotSpoofTheResolver(t *testing.T) {
	t.Parallel()
	s := newScopedFixture(t)
	g := s.m.Git()
	head := s.head
	req, err := metadata.NewRequest("Change", "body", "alice", "main", head, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(g, req, "alice"); err != nil {
		t.Fatal(err)
	}
	finding, err := metadata.NewReviewComment("Fix this", "alice", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	finding.Head = head
	res, err := metadata.WriteRequestReview(g, req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{finding},
	}, "alice", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	finding = res.Comments[0]
	code, out := s.pushAs("coding-agent", "", func() {
		if _, err := metadata.SetRequestThreadState(g, req.ID, finding.ID, metadata.ThreadResolved, "coding-agent", time.Now()); err != nil {
			t.Fatal(err)
		}
	})
	if code != 0 {
		t.Fatalf("a contributor could not resolve a finding: %s", out)
	}

	// A resolution record claiming somebody else as the resolver is refused.
	spoof := "---\nstate: resolved\nby: alice\nhead: " + head + "\ncreated: 2026-11-02T12:00:00Z\n---\n"
	code, out = s.pushAs("coding-agent", "", func() {
		if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
			files[metadata.RequestThreadPath(req.ID, finding.ID)] = []byte(spoof)
			return nil
		}, "spoof resolution", "coding-agent"); err != nil {
			t.Fatal(err)
		}
	})
	if code == 0 {
		t.Fatal("a contributor spoofed the resolver name")
	}
	if !strings.Contains(out, "this resolution says alice") {
		t.Fatalf("spoof refusal = %s", out)
	}
}

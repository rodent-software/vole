package ssh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

func writeRepoFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitRepo(t *testing.T, h *harness, dir, message string) string {
	t.Helper()
	if _, errs, err := h.git(dir, h.keyPath, "add", "-A"); err != nil {
		t.Fatalf("git add: %v\n%s", err, errs)
	}
	if _, errs, err := h.git(dir, h.keyPath, "commit", "-qm", message); err != nil {
		t.Fatalf("git commit: %v\n%s", err, errs)
	}
	out, errs, err := h.git(dir, h.keyPath, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("rev-parse: %v\n%s", err, errs)
	}
	return strings.TrimSpace(out)
}

func pushRepo(t *testing.T, h *harness, dir, repoName, refspec string) {
	t.Helper()
	url := "ssh://git@" + h.addr + "/" + repoName + ".git"
	if _, errs, err := h.git(dir, h.keyPath, "push", "-q", url, refspec); err != nil {
		t.Fatalf("push %s to %s: %v\n%s", refspec, repoName, err, errs)
	}
}

func newConsumer(t *testing.T, h *harness, name string, role string, body func(pin string) string, pin string) {
	t.Helper()
	m, err := h.repos.Create(name, repo.CreateOptions{Owner: h.writerID})
	if err != nil {
		t.Fatal(err)
	}
	work := workRepo(t)
	writeRepoFile(t, work, ".vole/dependencies.yaml", "version: 1\nlibraries:\n  - repo: demo\n    paths:\n      - .vole/workflows/agent.yaml\n")
	writeRepoFile(t, work, ".vole/workflows/agent.yaml", body(pin))
	commitRepo(t, h, work, "consumer base")
	pushRepo(t, h, work, name, "main:refs/heads/main")
	if role != "" {
		a, err := m.ACL()
		if err != nil {
			t.Fatal(err)
		}
		if err := a.SetEntry("writer", role); err != nil {
			t.Fatal(err)
		}
		if err := m.SetACL(a, "test"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLibraryPinUpdateCreatesContributorBranchAndRequest(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	// The library repository (demo) carries a shared job definition at two commits.
	lib := workRepo(t)
	writeRepoFile(t, lib, ".vole/images/agent.yaml", `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`)
	writeRepoFile(t, lib, ".vole/jobs/agent.yaml", `version: 1
name: Agent
job:
  guest: linux-amd64
  image-file: agent
  steps:
    - run: true
`)
	oldSHA := commitRepo(t, h, lib, "library one")
	writeRepoFile(t, lib, ".vole/jobs/agent.yaml", `version: 1
name: Agent v2
job:
  guest: linux-amd64
  image-file: agent
  steps:
    - run: true
`)
	newSHA := commitRepo(t, h, lib, "library two")
	pushRepo(t, h, lib, "demo", "main:refs/heads/main")

	newConsumer(t, h, "consumer", "contributor", func(pin string) string {
		return "version: 1\non:\n  issue:\njobs:\n  agent:\n    uses: demo/.vole/jobs/agent.yaml@" + pin + "\n"
	}, oldSHA)
	// A second consumer has the declaration but grants writer no access.
	newConsumer(t, h, "readonly", "none", func(pin string) string {
		return "version: 1\non:\n  issue:\njobs:\n  agent:\n    uses: demo/.vole/jobs/agent.yaml@" + pin + "\n"
	}, oldSHA)

	credKey, credPub := keypair(t, filepath.Join(h.dir, "library-credential"))
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint(t, credPub),
		Account:     "writer",
		Repo:        "demo",
		RunID:       "run-1",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatal(err)
	}

	// The library repo's own job sees the declared consumer through its credential.
	out, errs, code := runOverSSH(t, h, credKey, "vole-library-consumers 'demo.git'", "")
	if code != 0 || !strings.Contains(out, "consumer\t.vole/workflows/agent.yaml") {
		t.Fatalf("consumers = code %d stdout %q stderr %q", code, out, errs)
	}
	if strings.Contains(out, "readonly") {
		t.Fatalf("a repository the account cannot read was disclosed: %q", out)
	}

	command := "vole-library-pin-update 'demo.git' 'consumer.git' '.vole/workflows/agent.yaml' '" +
		newSHA + "' 'Update demo pin' '-'"
	out, errs, code = runOverSSH(t, h, credKey, command, "Bump the shared agent definition.\n")
	if code != 0 {
		t.Fatalf("pin update = code %d stdout %q stderr %q", code, out, errs)
	}
	if !strings.Contains(out, "proposed request ") {
		t.Fatalf("pin update answer = %q", out)
	}
	consumer, err := h.repos.Open("consumer")
	if err != nil {
		t.Fatal(err)
	}
	branch := libraryProposalBranch("writer", "demo", ".vole/workflows/agent.yaml", newSHA)
	commit, err := consumer.Git().RevParse("refs/heads/" + branch)
	if err != nil || commit == "" {
		t.Fatalf("contributor branch %s missing: %v", branch, err)
	}
	content, err := consumer.Git().BlobAt(commit, ".vole/workflows/agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "demo/.vole/jobs/agent.yaml@"+newSHA) ||
		strings.Contains(string(content), oldSHA) {
		t.Fatalf("branch content = %s", content)
	}
	reqs, err := metadata.LoadRequests(consumer.Git(), metadata.Ref)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("requests = %+v, %v", reqs, err)
	}
	req := reqs[0]
	if req.Author != "writer" || req.Base != "main" || req.Head != commit || req.HeadRef != branch ||
		!strings.Contains(req.Description, "Bump the shared agent definition") {
		t.Fatalf("request = %+v", req)
	}
	auditRaw, err := os.ReadFile(filepath.Join(h.dir, "audit.log"))
	if err != nil || !strings.Contains(string(auditRaw), "library.propose_update") {
		t.Fatalf("audit log missing proposal: %v %s", err, auditRaw)
	}

	// A consumer that does not grant writer contributor access refuses the proposal.
	readonly := "vole-library-pin-update 'demo.git' 'readonly.git' '.vole/workflows/agent.yaml' '" +
		newSHA + "' 'Update demo pin in readonly' '-'"
	out, errs, code = runOverSSH(t, h, credKey, readonly, "body\n")
	if code == 0 || !strings.Contains(out+errs, "may not open change requests") {
		t.Fatalf("readonly consumer = code %d stdout %q stderr %q", code, out, errs)
	}

	// A run credential scoped to another repository cannot use the library verb.
	otherKey, otherPub := keypair(t, filepath.Join(h.dir, "consumer-credential"))
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint(t, otherPub),
		Account:     "writer",
		Repo:        "consumer",
		RunID:       "run-2",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatal(err)
	}
	out, errs, code = runOverSSH(t, h, otherKey, command, "body\n")
	if code == 0 || !strings.Contains(out+errs, `credential is for "consumer"`) {
		t.Fatalf("cross-scoped credential = code %d stdout %q stderr %q", code, out, errs)
	}

	// An undeclared path is refused even when the library and consumer are known.
	undeclared := "vole-library-pin-update 'demo.git' 'consumer.git' '.vole/images/agent.yaml' '" +
		newSHA + "' 'Undeclared path' '-'"
	out, errs, code = runOverSSH(t, h, credKey, undeclared, "body\n")
	if code == 0 || !strings.Contains(out+errs, "does not declare library demo for .vole/images/agent.yaml") {
		t.Fatalf("undeclared path = code %d stdout %q stderr %q", code, out, errs)
	}
}

func TestLibraryProposalRateLimit(t *testing.T) {
	t.Parallel()
	s := &Server{}
	now := time.Now().UTC()
	for i := 0; i < libraryProposalMaxPair; i++ {
		if !s.allowLibraryProposal("bot", "lemming", "vole", now.Add(time.Duration(i)*time.Second)) {
			t.Fatalf("proposal %d was limited too early", i+1)
		}
	}
	if s.allowLibraryProposal("bot", "lemming", "vole", now.Add(4*time.Second)) {
		t.Fatal("proposal past the pair limit was allowed")
	}
	// Another consumer still has its own pair window.
	if !s.allowLibraryProposal("bot", "lemming", "paca", now.Add(5*time.Second)) {
		t.Fatal("a different consumer was blocked by the first pair")
	}
	// After the window slides, the same pair is allowed again.
	if !s.allowLibraryProposal("bot", "lemming", "vole", now.Add(libraryProposalWindow+time.Minute)) {
		t.Fatal("window did not expire")
	}
}

// TestLibraryConsumersDoesNotDisclosePrivateRepositories: listing consults the
// caller's read capability on each consumer, not just on the library.
func TestLibraryConsumersDoesNotDisclosePrivateRepositories(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	lib := workRepo(t)
	writeRepoFile(t, lib, "readme.md", "# lib\n")
	libSHA := commitRepo(t, h, lib, "lib")
	pushRepo(t, h, lib, "demo", "main:refs/heads/main")
	_ = libSHA
	// consumer is readable by reader only through the explicit entry we add;
	// secret has a declaration but no entry for reader.
	newConsumer(t, h, "consumer", "", func(pin string) string {
		return "version: 1\non:\n  issue:\njobs:\n  noop:\n    uses: demo/.vole/jobs/agent.yaml@" + pin + "\n"
	}, strings.Repeat("0", 40))
	// newConsumer sets writer role; grant reader read on consumer.
	consumer, err := h.repos.Open("consumer")
	if err != nil {
		t.Fatal(err)
	}
	a, err := consumer.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry("reader", "read"); err != nil {
		t.Fatal(err)
	}
	if err := consumer.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	// Demo library is private, so even writer would not list consumer unless it
	// can read demo. Grant library read to reader through an entry on demo.
	demo, err := h.repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	da, err := demo.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := da.SetEntry("reader", "read"); err != nil {
		t.Fatal(err)
	}
	if err := demo.SetACL(da, "test"); err != nil {
		t.Fatal(err)
	}
	out, errs, code := runOverSSH(t, h, h.roKey, "vole-library-consumers 'demo.git'", "")
	if code != 0 || !strings.Contains(out, "consumer\t.vole/workflows/agent.yaml") {
		t.Fatalf("reader consumers = code %d stdout %q stderr %q", code, out, errs)
	}
	// Make consumer private again and ensure reader no longer sees it.
	a, _ = consumer.ACL()
	_ = a.SetEntry("reader", "none")
	if err := consumer.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	out, _, code = runOverSSH(t, h, h.roKey, "vole-library-consumers 'demo.git'", "")
	if code != 0 || strings.Contains(out, "consumer") {
		t.Fatalf("private consumer disclosed: code %d stdout %q", code, out)
	}
}

func TestPushRejectsMalformedLibraryDependencies(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	work := workRepo(t)
	writeRepoFile(t, work, ".vole/dependencies.yaml", "version: 1\nlibraries:\n  - repo: lemming\n    paths: [../escape]\n")
	if _, errs, err := h.git(work, h.keyPath, "add", "-A"); err != nil {
		t.Fatalf("add: %v\n%s", err, errs)
	}
	if _, errs, err := h.git(work, h.keyPath, "commit", "-qm", "bad deps"); err != nil {
		t.Fatalf("commit: %v\n%s", err, errs)
	}
	_, errs, err := h.git(work, h.keyPath, "push", h.url(), "main:refs/heads/main")
	if err == nil || !strings.Contains(errs, ".vole/dependencies.yaml") {
		t.Fatalf("malformed dependencies push = %v stderr %q", err, errs)
	}
}

func TestLibraryPinUpdateIgnoresUnmergedDeclaration(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	lib := workRepo(t)
	writeRepoFile(t, lib, ".vole/images/agent.yaml", `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`)
	writeRepoFile(t, lib, ".vole/jobs/agent.yaml", `version: 1
name: Agent
job:
  guest: linux-amd64
  image-file: agent
  steps:
    - run: true
`)
	oldSHA := commitRepo(t, h, lib, "lib one")
	writeRepoFile(t, lib, ".vole/agents/agent.sh", "#!/bin/sh\ntrue\n")
	newSHA := commitRepo(t, h, lib, "lib two")
	pushRepo(t, h, lib, "demo", "main:refs/heads/main")

	if _, err := h.repos.Create("consumer", repo.CreateOptions{Owner: h.writerID}); err != nil {
		t.Fatal(err)
	}
	work := workRepo(t)
	pushRepo(t, h, work, "consumer", "main:refs/heads/main")
	// Put the declaration only on an unmerged contributor branch, not on main.
	writeRepoFile(t, work, ".vole/dependencies.yaml", "version: 1\nlibraries:\n  - repo: demo\n    paths: [.vole/workflows/agent.yaml]\n")
	writeRepoFile(t, work, ".vole/workflows/agent.yaml", "version: 1\non:\n  issue:\njobs:\n  agent:\n    uses: demo/.vole/jobs/agent.yaml@"+oldSHA+"\n")
	commitRepo(t, h, work, "unmerged declaration")
	pushRepo(t, h, work, "consumer", "HEAD:refs/heads/contrib/writer/add-deps")

	credKey, credPub := keypair(t, filepath.Join(h.dir, "library-credential"))
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint(t, credPub),
		Account:     "writer",
		Repo:        "demo",
		RunID:       "run-1",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatal(err)
	}
	command := "vole-library-pin-update 'demo.git' 'consumer.git' '.vole/workflows/agent.yaml' '" +
		newSHA + "' 'Should refuse' '-'"
	out, errs, code := runOverSSH(t, h, credKey, command, "body\n")
	if code == 0 || !strings.Contains(out+errs, "does not declare library dependencies") {
		t.Fatalf("unmerged declaration = code %d stdout %q stderr %q", code, out, errs)
	}
}

func TestLibraryProposalBranchDistinguishesDeclaredPaths(t *testing.T) {
	sha := strings.Repeat("a", 40)
	a := libraryProposalBranch("writer", "demo", ".vole/workflows/a.yaml", sha)
	b := libraryProposalBranch("writer", "demo", ".vole/workflows/b.yaml", sha)
	if a == b {
		t.Fatalf("two declared paths collided on branch %s", a)
	}
	if a != libraryProposalBranch("writer", "demo", ".vole/workflows/a.yaml", sha) {
		t.Fatal("the same path did not produce a stable branch name")
	}
}

func setupPinProposalForPolicy(t *testing.T) (h *harness, credKey, newSHA string) {
	t.Helper()
	h = newHarness(t)
	lib := workRepo(t)
	writeRepoFile(t, lib, ".vole/images/agent.yaml", `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`)
	writeRepoFile(t, lib, ".vole/jobs/agent.yaml", `version: 1
name: Agent
job:
  guest: linux-amd64
  image-file: agent
  steps:
    - run: true
`)
	oldSHA := commitRepo(t, h, lib, "library one")
	writeRepoFile(t, lib, ".vole/jobs/agent.yaml", `version: 1
name: Agent v2
job:
  guest: linux-amd64
  image-file: agent
  steps:
    - run: true
`)
	newSHA = commitRepo(t, h, lib, "library two")
	pushRepo(t, h, lib, "demo", "main:refs/heads/main")
	newConsumer(t, h, "consumer", "contributor", func(pin string) string {
		return "version: 1\non:\n  issue:\njobs:\n  agent:\n    uses: demo/.vole/jobs/agent.yaml@" + pin + "\n"
	}, oldSHA)
	var credPub string
	credKey, credPub = keypair(t, filepath.Join(h.dir, "library-credential"))
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint(t, credPub),
		Account:     "writer",
		Repo:        "demo",
		RunID:       "run-policy",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatal(err)
	}
	return h, credKey, newSHA
}

func TestLibraryPinUpdateAppliesQuotaSizeAndLockChecks(t *testing.T) {
	t.Parallel()
	h, credKey, newSHA := setupPinProposalForPolicy(t)
	command := "vole-library-pin-update 'demo.git' 'consumer.git' '.vole/workflows/agent.yaml' '" +
		newSHA + "' 'Update demo pin' '-'"
	refuse := func(want string) {
		t.Helper()
		out, errs, code := runOverSSH(t, h, credKey, command, "body\n")
		if code == 0 || !strings.Contains(out+errs, want) {
			t.Fatalf("proposal = code %d stdout %q stderr %q, want %q", code, out, errs, want)
		}
	}
	consumer, err := h.repos.Open("consumer")
	if err != nil {
		t.Fatal(err)
	}
	branch := libraryProposalBranch("writer", "demo", ".vole/workflows/agent.yaml", newSHA)

	h.srv.cfg.MaxRefs = 1
	refuse("over the limit of 1")
	h.srv.cfg.MaxRefs = 0

	h.srv.cfg.MaxRepoBytes = 1
	refuse("over the limit of")
	h.srv.cfg.MaxRepoBytes = 0

	h.srv.cfg.MaxBlobBytes = 1
	refuse("byte limit")
	h.srv.cfg.MaxBlobBytes = 0

	locks, err := lfs.OpenLocks(h.ident.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { locks.Close() })
	h.srv.cfg.Locks = locks
	if _, err := locks.Create(consumer.ID, ".vole/workflows/agent.yaml", "", "reader", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	refuse("locked by reader")

	if got, _ := consumer.Git().RevParse("refs/heads/" + branch); got != "" {
		t.Fatalf("a refused proposal still created branch %s", branch)
	}
	reqs, err := metadata.LoadRequests(consumer.Git(), metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 0 {
		t.Fatalf("a refused proposal still created requests: %+v", reqs)
	}
}

package runs

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/lfs"
	"golang.org/x/crypto/ssh"
)

const testRef = "refs/heads/vole"

// bareRepo makes an empty bare repository, which is all a record needs: no
// worktree, no checkout, one ref.
func bareRepo(t *testing.T) *gitx.Repo {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("init --bare: %v: %s", err, out)
	}
	return gitx.Open(dir)
}

// ciKey writes an OpenSSH key pair the way a runner has one, and returns the private
// path, the public path and the fingerprint. git signs a commit with the public key
// and finds the private half by stripping ".pub".
func ciKey(t *testing.T) (priv, pub, fingerprint string) {
	t.Helper()
	dir := t.TempDir()
	priv = filepath.Join(dir, "ci")
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blk, err := ssh.MarshalPrivateKey(key, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(priv, pem.EncodeToMemory(blk), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(priv+".pub", ssh.MarshalAuthorizedKey(sshPub), 0o644); err != nil {
		t.Fatal(err)
	}
	return priv, priv + ".pub", ssh.FingerprintSHA256(sshPub)
}

// testRecord is what a runner would write for one attempt, minus the key, which the
// caller supplies so the stated key and the signing key always agree.
func testRecord(t *testing.T, fingerprint string) Record {
	t.Helper()
	return Record{
		RunID:       "01M5MSC3V6Z0Y8Q0R0S0T0V0W0",
		Attempt:     2,
		Repo:        "demo",
		Ref:         "refs/heads/main",
		SHA:         strings.Repeat("a", 40),
		Workflow:    ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("b", 40),
		Job:         "test",
		StepsSHA:    strings.Repeat("c", 64),
		Exit:        0,
		Finished:    time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC),
		Signer:      "01M5ACCNT00000000000000000X",
		Key:         fingerprint,
		OS:          "linux",
		Arch:        "amd64",
		Log:         &lfs.Pointer{OID: strings.Repeat("d", 64), Size: 128},
		Artifacts:   []Artifact{{Name: "tool-linux", OID: strings.Repeat("e", 64), Size: 4096}},
	}
}

// A record survives the trip through git, and the commit that carries it is signed by
// the runner: that signature is the whole attestation, so it is checked here the way
// `pre-receive` checks it.
func TestRecordRoundTripsAsASignedCommit(t *testing.T) {
	t.Parallel()
	g := bareRepo(t)
	_, pub, fp := ciKey(t)
	want := testRecord(t, fp)
	commit, err := WriteRecord(g, testRef, want, "keenan", pub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if commit == "" {
		t.Fatal("WriteRecord returned no commit")
	}

	got, err := ReadRecord(g, testRef, want.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("no record after writing one")
	}
	if !got.Same(want) {
		t.Fatalf("record came back different:\n%+v\nwant\n%+v", got, want)
	}
	if got.Commit != commit {
		t.Fatalf("record names commit %s, want %s", got.Commit, commit)
	}

	// The allowed-signers file holds only this account's key, which is exactly what the
	// hook hands git: a good signature is then one this account could have made.
	line, err := os.ReadFile(pub)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(line))
	allowed := filepath.Join(t.TempDir(), "allowed")
	if err := os.WriteFile(allowed, []byte(want.Signer+" "+fields[0]+" "+fields[1]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	principal, fingerprint, err := g.VerifyCommitSignature(commit, allowed)
	if err != nil {
		t.Fatalf("the commit is not verifiable: %v", err)
	}
	if principal != want.Signer || fingerprint != want.Key {
		t.Fatalf("signed by %s with %s, want %s with %s", principal, fingerprint, want.Signer, want.Key)
	}

	// The paths are the documented shape: one file of fields and one pointer per object.
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, b := range blobs {
		names[b.Name] = true
	}
	for _, want := range []string{
		"runs/01M5MSC3V6Z0Y8Q0R0S0T0V0W0/2/record.md",
		"runs/01M5MSC3V6Z0Y8Q0R0S0T0V0W0/2/log",
		"runs/01M5MSC3V6Z0Y8Q0R0S0T0V0W0/2/artifacts/tool-linux",
	} {
		if !names[want] {
			t.Fatalf("%s is missing from the record tree; have:\n%s", want, strings.Join(sortedNames(names), "\n"))
		}
	}
}

// An unsigned record is a claim nobody can check, so it is never written in the first
// place.
func TestRecordMustBeSigned(t *testing.T) {
	t.Parallel()
	g := bareRepo(t)
	_, _, fp := ciKey(t)
	if _, err := WriteRecord(g, testRef, testRecord(t, fp), "keenan", "", nil); err == nil {
		t.Fatal("a record was written without a signature")
	} else if !strings.Contains(err.Error(), "signed") {
		t.Fatalf("error does not say why: %v", err)
	}
}

// A record written before the machine was recorded still reads. The two fields are
// optional rather than required: records are never rewritten, so history that
// predates a field has to stay readable, and a writer with nothing to say about the
// machine writes no keys at all rather than empty ones.
func TestRecordWithoutMachineStillReads(t *testing.T) {
	t.Parallel()
	g := bareRepo(t)
	_, pub, fp := ciKey(t)
	rec := testRecord(t, fp)
	rec.OS, rec.Arch = "", ""

	commit, err := WriteRecord(g, testRef, rec, "keenan", pub, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadRecord(g, testRef, rec.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("no record after writing one")
	}
	if got.OS != "" || got.Arch != "" {
		t.Fatalf("machine = %q/%q, want empty", got.OS, got.Arch)
	}
	// Same reports false when only the machine differs, or a re-applied record would
	// look like a rewrite of evidence.
	different := rec
	different.OS, different.Arch = "openbsd", "riscv64"
	if got.Same(different) {
		t.Fatal("two records that name different machines compared equal")
	}

	blobs, err := g.LsTreeR(commit)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blobs {
		if !strings.HasSuffix(b.Name, "/"+recordFile) {
			continue
		}
		data, err := g.BlobBySHA(b.SHA)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"os:", "arch:"} {
			if strings.Contains(string(data), "\n"+key) {
				t.Fatalf("a record with no machine still wrote %s:\n%s", key, data)
			}
		}
	}
}

// A record is evidence, so it is never rewritten — but re-applying the same bytes,
// which is what a retried push does after a lost race, is not a rewrite.
func TestRecordIsNeverRewrittenButMayBeReapplied(t *testing.T) {
	t.Parallel()
	g := bareRepo(t)
	_, pub, fp := ciKey(t)
	rec := testRecord(t, fp)
	first, err := WriteRecord(g, testRef, rec, "keenan", pub, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := WriteRecord(g, testRef, rec, "keenan", pub, nil)
	if err != nil {
		t.Fatalf("re-applying the same record failed: %v", err)
	}
	if again != "" {
		t.Fatalf("re-applying the same record made a commit %s", again)
	}
	if tip, _ := g.RevParseRaw(testRef); tip != first {
		t.Fatalf("the branch moved from %s to %s", first, tip)
	}

	changed := rec
	changed.Exit = 1
	if _, err := WriteRecord(g, testRef, changed, "keenan", pub, nil); err == nil {
		t.Fatal("a second, different record for the same attempt was accepted")
	} else if !strings.Contains(err.Error(), "never rewritten") {
		t.Fatalf("error does not say why: %v", err)
	}
}

// The gate refuses a push that edits a record, and says nothing about one that leaves
// the records alone.
func TestCheckPushIsAppendOnly(t *testing.T) {
	t.Parallel()
	g := bareRepo(t)
	_, pub, fp := ciKey(t)
	commit, err := WriteRecord(g, testRef, testRecord(t, fp), "keenan", pub, nil)
	if err != nil {
		t.Fatal(err)
	}
	added, problems, err := CheckPush(g, "", commit)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 || len(added) != 1 {
		t.Fatalf("first push: added %d, problems %v", len(added), problems)
	}
	if added[0].Commit != commit {
		t.Fatalf("the added record names commit %q, want %q", added[0].Commit, commit)
	}

	// An unrelated commit that leaves the records alone reports nothing.
	files, err := g.FlatTree(commit)
	if err != nil {
		t.Fatal(err)
	}
	files["issues/01M5MSC3V6Z0Y8Q0R0S0T0V0W0/issue.md"] = []byte("---\ntitle: \"x\"\nstate: open\n---\nbody\n")
	tree, err := gitx.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := g.CommitTreeAs(tree, commit, "issue: new", "keenan")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(testRef, issue); err != nil {
		t.Fatal(err)
	}
	if added, problems, err := CheckPush(g, commit, issue); err != nil || len(added) != 0 || len(problems) != 0 {
		t.Fatalf("an issue push touched the records: %v %v", added, problems)
	}

	// Editing one is a rewrite of evidence.
	files["runs/01M5MSC3V6Z0Y8Q0R0S0T0V0W0/2/record.md"] = []byte("---\nrun: 01M5MSC3V6Z0Y8Q0R0S0T0V0W0\nexit: 0\n---\n")
	tree, err = gitx.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := g.CommitTreeAs(tree, issue, "runs: pretend it passed", "keenan")
	if err != nil {
		t.Fatal(err)
	}
	added, problems, err = CheckPush(g, issue, edited)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 0 || len(problems) == 0 {
		t.Fatalf("an edited record was accepted: added %d", len(added))
	}
	if !strings.Contains(strings.Join(problems, " "), "never rewritten or deleted") {
		t.Fatalf("problems = %v", problems)
	}
}

func sortedNames(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

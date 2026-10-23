package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/releases"
	"github.com/rodent-software/vole/internal/runs"
	"github.com/rodent-software/vole/internal/workflow"
	"golang.org/x/crypto/ssh"
	"sync"
	"syscall"
	"time"
)

// leaseWait is how long an idle runner parks on the lease before asking again. It is
// below the 60-second cap the server applies and long enough that a quiet pool is
// invisible in the queue's load.
const leaseWait = 25 * time.Second

func runnerUsage() string {
	return `usage: vole runner --remote ssh://git@host[:port] [--once] [--dir path] [--key path]
                     [--repos name]... [--label name]...

Leases CI jobs from a Vole instance and runs them. Authentication is the SSH key
you would push with, so there is no token to configure. A runner may only run jobs
for repositories whose runner allowlist its account is on (admins are implicit):
running a job executes that repository's code, which is a bigger power than
writing to it.

Every finished attempt is signed with --key and committed to the repository's
metadata branch, together with the artifacts the build published, in one push: the
runner is the party that did the work, so the runner is the party that states the
result. The key must belong to the account the connection authenticated as, and is
checked on connect rather than after the build. An account that is not on the
repository's runner allowlist (vole acl runners) cannot report at all.

  --once   run one job, then exit (useful for a container that is scheduled per job)
  --dir    where to keep checkouts (default: os.UserCacheDir()/vole-runner)
  --key    private key to sign results with (default: -i from $VOLE_SSH_COMMAND or
           $GIT_SSH_COMMAND, else ~/.ssh/id_ed25519)
  --repos  only take jobs for these repositories (repeatable). It narrows what the
           account's runner allowlist grants; it can never add to it. Without it a
           runner takes any repository it is allowed to run.
  --label  what this machine is, e.g. linux or arm64 (repeatable). A workflow asks
           for a machine with runs-on, and a job is only given to a runner carrying
           every label it asks for. Without labels a runner only takes jobs that ask
           for nothing, which is what every job did before runs-on existed.`
}

type runnerStep struct {
	Name    string `json:"name"`
	Run     string `json:"run"`
	Timeout string `json:"timeout"`
}

type runnerJob struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
	SHA  string `json:"sha"`
	// Attempt is which try at this job this is. The record lives under it, so the
	// runner has to know the number it is reporting.
	Attempt int `json:"attempt"`
	// Ref, WorkflowSHA and StepsSHA are part of what this runner signs when the
	// attempt ends: the exact revision, the exact workflow file, and the digest of
	// the steps that were pinned when the job was queued.
	Ref         string       `json:"ref"`
	WorkflowSHA string       `json:"workflow_sha"`
	StepsSHA    string       `json:"steps_sha"`
	Branch      string       `json:"branch"`
	Workflow    string       `json:"workflow"`
	Job         string       `json:"job"`
	Steps       []runnerStep `json:"steps"`
	// Artifacts are path patterns, expanded in the checkout after the steps pass.
	Artifacts []string `json:"artifacts,omitempty"`
	// Tag is set for a tag-triggered run; TagAnnotated says whether it carries
	// notes, which is what makes it a release. ReleaseArtifacts are the patterns
	// that also publish to that release.
	Tag              string   `json:"tag,omitempty"`
	TagAnnotated     bool     `json:"tag_annotated,omitempty"`
	ReleaseArtifacts []string `json:"release_artifacts,omitempty"`
	// Pages is the site deploy this run performs, if any.
	Pages *runnerPages `json:"pages,omitempty"`
}

type runnerPages struct {
	Path string `json:"path"`
	Ref  string `json:"ref"`
}

type runnerArtifact struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

// runnerRequest is the wire. A finish carries nothing but the run id: the result
// went up as a git push before this was sent, because the record is the runner's
// statement and the push is what the gate checks. This channel only closes the lease.
type runnerRequest struct {
	Op  string `json:"op"`
	Run string `json:"run"`
	// Repos is the --repos filter, sent with every lease. The server intersects it
	// with what the account's allowlists grant, so it can only narrow.
	Repos []string `json:"repos,omitempty"`
	// Labels are what this machine is, sent with every lease so the server can match
	// them against the runs-on a job asked for.
	Labels []string `json:"labels,omitempty"`
	// Wait is how many seconds an idle lease may park before answering "nothing to
	// do"; the server caps it. It is what makes an idle runner cost a parked channel
	// rather than a query every couple of seconds.
	Wait int `json:"wait,omitempty"`
}

type runnerReply struct {
	Op    string     `json:"op"`
	Error string     `json:"error,omitempty"`
	Run   *runnerJob `json:"run,omitempty"`
	OK    bool       `json:"ok"`
	Lease int        `json:"lease,omitempty"`
	// The account this session authenticated as and the fingerprints of its keys,
	// which is how a runner finds out before it starts work whether the key it will
	// sign with is one the server will accept.
	Account string   `json:"account,omitempty"`
	Name    string   `json:"name,omitempty"`
	Keys    []string `json:"keys,omitempty"`
	// Repos are the repositories this account may run jobs for. A runner answers the
	// "ping" with these so a --repos filter can be checked against them at startup:
	// a filter that matches nothing would otherwise look exactly like a quiet instance.
	Repos []string `json:"repos,omitempty"`
}

// cmdRunner leases and executes CI jobs. The protocol runs over an SSH channel
// opened with the user's own key, so a runner is identified exactly the way a push
// is: no separate credential, nothing stored.
func cmdRunner(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "remote", short: "r"}, flagSpec{long: "dir"},
		flagSpec{long: "key"}, flagSpec{long: "repos"}, flagSpec{long: "label"},
		flagSpec{long: "once", boolean: true})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stderr, runnerUsage())
		return nil
	}
	remote := f.one("remote")
	if remote == "" {
		return usagef("--remote is required, e.g. --remote ssh://git@example.com:2222")
	}
	cache := f.one("dir")
	if cache == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			base = os.TempDir()
		}
		cache = filepath.Join(base, "vole-runner")
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return err
	}

	// A label has to be one the workflow validator would accept, or the machine would
	// advertise something no job can ask for — a typo with no symptom at all.
	labels := f.all("label")
	for _, label := range labels {
		if err := workflow.ValidLabel(label); err != nil {
			return fmt.Errorf("--label %w", err)
		}
	}

	sess, err := dialRunner(remote)
	if err != nil {
		return err
	}
	defer sess.close()

	key, fingerprint, pubKeyPath, err := loadSigningKey(f.one("key"))
	if err != nil {
		return err
	}
	sess.key, sess.pubKeyPath = key, pubKeyPath

	// Ask who the server thinks this is, and refuse to start work if the key we sign
	// with is not one that account can answer for: learning that after a long build
	// is a wasted build.
	who, err := sess.call(runnerRequest{Op: "ping"})
	if err != nil {
		return err
	}
	if who.Error != "" {
		return errors.New(who.Error)
	}
	if err := checkSigningKey(who, fingerprint); err != nil {
		return err
	}
	// --repos narrows the account's grant. Check it against the grant now: a filter that
	// matches nothing is indistinguishable from a quiet instance, so it would idle
	// forever while looking healthy. This is the same class of refusal as the key check
	// above — cheaper to find at startup than after a build that never arrives.
	if err := checkRepoFilter(f.all("repos"), who); err != nil {
		return err
	}
	sess.account, sess.name, sess.fingerprint = who.Account, who.Name, fingerprint
	sess.repos, sess.labels = f.all("repos"), labels
	fmt.Fprintf(os.Stderr, "vole runner: %s\n", sess.describe(who.Name, fingerprint))
	for {
		// A resident runner parks on the server's lease: the reply arrives when work is
		// queued, not on a fixed beat, so an idle pool costs one open channel per
		// runner instead of a query every couple of seconds. A one-shot runner asks
		// once and leaves.
		req := runnerRequest{Op: "lease", Repos: sess.repos, Labels: sess.labels}
		if !f.has("once") {
			req.Wait = int(leaseWait.Seconds())
		}
		rep, err := sess.call(req)
		if err != nil {
			return err
		}
		if rep.Error != "" {
			return errors.New(rep.Error)
		}
		if rep.Run == nil {
			if f.has("once") {
				return nil
			}
			// Either the wait expired with nothing to do, or the server answered at
			// once because it is older than this client and ignores `wait`. The sleep
			// keeps the second case at a polite two requests per second instead of a
			// spin.
			time.Sleep(2 * time.Second)
			continue
		}
		lease := time.Duration(rep.Lease) * time.Second
		if lease <= 0 {
			lease = 60 * time.Second
		}
		sess.run(remote, cache, rep.Run, lease)
		if f.has("once") {
			return nil
		}
	}
}

// ---------- connection ----------

type runnerSession struct {
	cmd *exec.Cmd
	in  *bufio.Writer
	out *bufio.Reader
	enc *json.Encoder
	dec *json.Decoder
	mu  sync.Mutex
	// key signs every record this session pushes, and fingerprint is the key's
	// fingerprint, recorded next to the signature. Neither is an instance secret:
	// the record names the party that did the work.
	key         ed25519.PrivateKey
	fingerprint string
	// pubKeyPath is the OpenSSH public key git signs commits with.
	pubKeyPath string
	// account is the account id the server resolved from the connection. A record
	// names it, and the gate refuses a record whose signer is not the pusher.
	account string
	name    string
	// repos is the --repos filter, sent with every lease. It is what the operator
	// asked for, not the effective list: the server intersects it with the grant on
	// each request, so an allowlist edit takes effect without a restart.
	repos []string
	// labels is what this machine is (--label). A job is only given to a runner that
	// carries every label the job asked for, so an unlabelled runner only sees jobs
	// that ask for nothing.
	labels []string
}

// describe is the one line a runner prints when it starts work, because "why is
// nothing running" is answered by reading what it says it will take. Both filters are
// named when they are set and omitted when they are not, so the common case stays one
// short line.
func (s *runnerSession) describe(name, fingerprint string) string {
	out := "connected as " + name + ", signing with " + fingerprint
	if len(s.labels) > 0 {
		out += ", taking jobs that ask for " + strings.Join(s.labels, ", ")
	}
	if len(s.repos) > 0 {
		out += ", only in " + strings.Join(s.repos, ", ")
	}
	return out + "; waiting for work"
}

// checkRepoFilter refuses a --repos filter that can never match. A name the server
// did not grant is dropped by the intersection rather than refused — an operator may
// reasonably name a repository before it exists — but a filter whose names are *all*
// outside the grant is a typo or a permissions problem, and it would otherwise present
// as a runner that connected happily and never did anything.
func checkRepoFilter(asked []string, who runnerReply) error {
	if len(asked) == 0 {
		if len(who.Repos) == 0 {
			// Not an error: an allowlist nobody has written yet is a normal state, and it
			// takes effect without a restart. Say so instead of idling silently.
			fmt.Fprintf(os.Stderr, "vole runner: %s may not run jobs for any repository yet; "+
				"waiting (an admin allows it with `vole acl runners <repo> --add %s`)\n",
				who.Name, who.Name)
		}
		return nil
	}
	granted := make(map[string]bool, len(who.Repos))
	for _, r := range who.Repos {
		granted[r] = true
	}
	for _, r := range asked {
		if granted[r] {
			return nil
		}
	}
	allowed := "none"
	if len(who.Repos) > 0 {
		allowed = strings.Join(who.Repos, ", ")
	}
	return fmt.Errorf("--repos %s matches nothing %s may run (allowed: %s); "+
		"a runner can only narrow what its account is allowed",
		strings.Join(asked, ", "), who.Name, allowed)
}

// checkSigningKey is the refusal that has to happen before work, not after it: the
// server verifies a finish against the keys of the account the connection
// authenticated as, so a runner holding any other key would run a job it cannot then
// report.
func checkSigningKey(who runnerReply, fingerprint string) error {
	if slices.Contains(who.Keys, fingerprint) {
		return nil
	}
	return fmt.Errorf("this runner signs with %s, which is not a key of %s; "+
		"pass --key with a key that account holds (it has %d key(s))", fingerprint, who.Name, len(who.Keys))
}

// loadSigningKey finds and reads the key a runner signs with: --key, then the -i of
// the ssh command the session itself is started with, then the usual default. An
// agent holds keys but does not sign arbitrary bytes, so a CI runner keeps its key
// on disk — which is the one place it already has it.
// loadSigningKey reads the private key a runner signs with and reports the key, its
// fingerprint and the OpenSSH *public* key file git needs to sign a commit.
//
// Git's ssh signing takes the public key as `user.signingkey` and finds the private
// half through ssh-keygen, so a key that arrived without a .pub gets one written
// beside it in a temp file. A runner that names its key with --key should not also have
// to know that git wants the other half.
func loadSigningKey(flag string) (ed25519.PrivateKey, string, string, error) {
	key, fp, pubPath, err := loadPrivateKey(flag)
	return key, fp, pubPath, err
}

func loadPrivateKey(flag string) (ed25519.PrivateKey, string, string, error) {
	path := flag
	if path == "" {
		path = keyFromSSHCommand()
	}
	if path == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cand := filepath.Join(home, ".ssh", "id_ed25519")
			if _, err := os.Stat(cand); err == nil {
				path = cand
			}
		}
	}
	if path == "" {
		return nil, "", "", errors.New("no signing key: pass --key with the private key of the account this runner connects as")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", "", fmt.Errorf("reading the signing key: %w", err)
	}
	raw, err := ssh.ParseRawPrivateKey(data)
	if err != nil {
		return nil, "", "", fmt.Errorf("%s: %w (a runner needs an unencrypted key: nothing is there to type a passphrase)", path, err)
	}
	var key ed25519.PrivateKey
	switch k := raw.(type) {
	case *ed25519.PrivateKey:
		key = *k
	case ed25519.PrivateKey:
		key = k
	default:
		return nil, "", "", fmt.Errorf("%s is a %T key; a runner signs with ed25519", path, raw)
	}
	pub, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		return nil, "", "", err
	}
	pubPath, err := publicKeyFile(path, pub)
	if err != nil {
		return nil, "", "", err
	}
	return key, ssh.FingerprintSHA256(pub), pubPath, nil
}

// publicKeyFile is where git reads the key it signs with. git signs an ssh commit by
// running ssh-keygen on the key named in user.signingkey with the ".pub" suffix
// stripped, so the public key has to sit exactly beside the private one — a temp file
// elsewhere would point git at a private key that does not exist.
//
// A key file that arrived without its .pub is the normal case for a mounted CI secret,
// so the public half is written next to it. If that directory is read-only the error
// says what to create rather than failing later inside ssh-keygen.
func publicKeyFile(privatePath string, pub ssh.PublicKey) (string, error) {
	cand := privatePath + ".pub"
	if fileExists(cand) {
		return cand, nil
	}
	if err := os.WriteFile(cand, ssh.MarshalAuthorizedKey(pub), 0o644); err != nil {
		return "", fmt.Errorf("writing %s (git signs a commit with the public key beside the private one): %w", cand, err)
	}
	return cand, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// keyFromSSHCommand reads -i out of the ssh command this runner is started with, so
// `VOLE_SSH_COMMAND="ssh -i /path/ci" vole runner` signs with the same key it
// connects with instead of making the operator say it twice.
func keyFromSSHCommand() string {
	for _, env := range []string{"VOLE_SSH_COMMAND", "GIT_SSH_COMMAND"} {
		fields := strings.Fields(os.Getenv(env))
		for i, a := range fields {
			if a == "-i" && i+1 < len(fields) {
				return fields[i+1]
			}
			if strings.HasPrefix(a, "-i") && len(a) > 2 {
				return a[2:]
			}
		}
	}
	return ""
}

func dialRunner(remote string) (*runnerSession, error) {
	u, err := url.Parse(remote)
	if err != nil {
		return nil, fmt.Errorf("%q is not an ssh URL: %w", remote, err)
	}
	if u.Scheme != "ssh" || u.Hostname() == "" {
		return nil, fmt.Errorf("%q is not an ssh URL (expected ssh://user@host:port)", remote)
	}
	user := u.User.Username()
	if user == "" {
		user = "git"
	}
	// VOLE_SSH_COMMAND mirrors GIT_SSH_COMMAND so a runner can point at a
	// specific key without an ssh config; git operations read GIT_SSH_COMMAND.
	base := []string{"ssh"}
	if v := os.Getenv("VOLE_SSH_COMMAND"); strings.TrimSpace(v) != "" {
		base = strings.Fields(v)
	}
	args := append([]string{}, base[1:]...)
	args = append(args, "-T", "-o", "BatchMode=yes")
	if p := u.Port(); p != "" {
		args = append(args, "-p", p)
	}
	args = append(args, user+"@"+u.Hostname(), "vole-runner")

	cmd := exec.Command(base[0], args...)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh: %w", err)
	}
	s := &runnerSession{cmd: cmd, in: bufio.NewWriter(stdin), out: bufio.NewReader(stdout)}
	s.enc = json.NewEncoder(s.in)
	s.dec = json.NewDecoder(s.out)
	return s, nil
}

func (s *runnerSession) call(req runnerRequest) (runnerReply, error) {
	var rep runnerReply
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enc.Encode(req); err != nil {
		return rep, fmt.Errorf("connection lost: %w", err)
	}
	if err := s.in.Flush(); err != nil {
		return rep, fmt.Errorf("connection lost: %w", err)
	}
	if err := s.dec.Decode(&rep); err != nil {
		return rep, fmt.Errorf("connection lost: %w", err)
	}
	return rep, nil
}

func (s *runnerSession) close() {
	s.mu.Lock()
	_ = s.enc.Encode(runnerRequest{Op: "bye"})
	_ = s.in.Flush()
	s.mu.Unlock()
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	_ = s.cmd.Wait()
}

// ---------- execution ----------

// run executes a leased job and reports the outcome. A lost lease ends the job
// without reporting a result: another runner owns it now.
func (s *runnerSession) run(remote, cache string, job *runnerJob, lease time.Duration) {
	log := &strings.Builder{}
	work, err := prepareWorktree(remote, cache, job.Repo, job.SHA)
	if err != nil {
		// No checkout means no branch to commit a record to, so there is nothing to
		// report: the lease expires and the queue gives the job to a runner that can.
		fmt.Fprintf(os.Stderr, "vole runner: cannot prepare a checkout of %s at %s: %v\n",
			job.Repo, shortSHA(job.SHA), err)
		return
	}
	fail := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		fmt.Fprintf(os.Stderr, "vole runner: %s\n", msg)
		fmt.Fprintf(log, "\n%s\n", msg)
		s.finish(remote, work, job, log, 1, nil, nil)
	}
	fmt.Fprintf(log, "=== %s · %s · %s @ %s\n", job.Repo, job.Job, job.Branch, shortSHA(job.SHA))

	for _, step := range job.Steps {
		fmt.Fprintf(log, "\n--- %s\n", step.Name)
		code, chunk, lost := s.execStep(job.ID, work, step, lease)
		log.WriteString(chunk)
		if lost {
			fmt.Fprintf(os.Stderr, "vole runner: lease lost while running %q; stopping\n", step.Name)
			return // no finish: the queue already gave it to somebody else
		}
		if code != 0 {
			fmt.Fprintf(log, "\nstep %q exited %d\n", step.Name, code)
			s.finish(remote, work, job, log, code, nil, nil)
			return
		}
	}
	arts, releaseArts, err := publishArtifacts(remote, work, job, log)
	if err != nil {
		fail("%s", err)
		return
	}
	if len(releaseArts) > 0 {
		// The pointers ride the record's push, but a declaration that cannot name a
		// release is a mistake worth failing on before the push rather than after it.
		if err := checkReleaseJob(job); err != nil {
			fail("%s", err)
			return
		}
	}
	if err := publishSite(remote, work, job, log); err != nil {
		fail("%s", err)
		return
	}
	s.finish(remote, work, job, log, 0, arts, releaseArts)
}

// finish uploads this attempt's log, commits its record and pushes it, and only then
// tells the server it is done.
//
// The bytes go in first, the same rule artifacts follow: a record is a set of
// pointers, and a pointer to an object the store does not have would fail the push
// that carries it. Then one signed commit carries the whole run — the record and any
// release pointers the build published — and one push lands it. The server creates
// nothing here: `pre-receive` checks the signature and the runner allowlist, and the
// finish message only closes the lease.
//
// A log that cannot be stored does not lose the result: the record then names no log
// and the failure is reported on stderr rather than swallowed. A record that cannot be
// pushed is not reported at all, because there is nothing for the server to read.
func (s *runnerSession) finish(remote, work string, job *runnerJob, log *strings.Builder, exit int, arts, releaseArts []runnerArtifact) {
	oid, size, err := uploadLog(remote, job.Repo, log.String())
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: could not upload the log for %s: %v\n", job.ID, err)
	}
	artifacts := make([]runs.Artifact, 0, len(arts))
	for _, a := range arts {
		artifacts = append(artifacts, runs.Artifact{Name: a.Name, OID: a.OID, Size: a.Size})
	}
	rec := runs.Record{
		RunID: job.ID, Attempt: job.Attempt, Repo: job.Repo, Ref: job.Ref, SHA: job.SHA,
		Workflow: job.Workflow, WorkflowSHA: job.WorkflowSHA, Job: job.Job,
		StepsSHA: job.StepsSHA, Exit: exit, Finished: time.Now().UTC(),
		Signer: s.account, Key: s.fingerprint, Artifacts: artifacts,
		// The machine this attempt ran on. The runner binary's own build target,
		// which is the honest thing it can say: a live probe would add a subprocess
		// and a platform quirk for a fact the binary already knows.
		OS: runtime.GOOS, Arch: runtime.GOARCH,
	}
	if oid != "" {
		rec.Log = &lfs.Pointer{OID: oid, Size: size}
	}

	// Keep the lease through the push: the record is checked against it, and a slow
	// upload must not turn a finished job into one that expired mid-report.
	if rep, err := s.call(runnerRequest{Op: "heartbeat", Run: job.ID}); err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: lost the connection while finishing %s: %v\n", job.ID, err)
		return
	} else if !rep.OK {
		fmt.Fprintf(os.Stderr, "vole runner: the lease for %s is gone; the result was not published\n", job.ID)
		return
	}

	if err := publishRecord(remote, work, job, rec, releaseArts, log, s.pubKeyPath); err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: could not publish the record for %s: %v\n", job.ID, err)
		return
	}

	rep, err := s.call(runnerRequest{Op: "finish", Run: job.ID})
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "vole runner: connection lost after publishing %s; it is on the branch\n", job.ID)
	case rep.Error != "":
		fmt.Fprintf(os.Stderr, "vole runner: %s\n", rep.Error)
	case !rep.OK:
		fmt.Fprintf(os.Stderr, "vole runner: the lease for %s moved; the record is on the branch but the queue did not take it\n", job.ID)
	}
}

// publishRecord commits the attempt's record, with the release pointers the build
// published beside it, and pushes once.
//
// One push per run is the point: the result and the artifacts it produced are one
// commit, so a release cannot carry bytes whose build has no record and a run does not
// pay a push per output. A lost race against somebody else's issue is re-applied on
// the new tip, the same way every other metadata write is.
func publishRecord(remote, work string, job *runnerJob, rec runs.Record, rel []runnerArtifact, log *strings.Builder, signingKey string) error {
	url, err := repoURL(remote, job.Repo)
	if err != nil {
		return err
	}
	gitDir, err := gitDirOf(work)
	if err != nil {
		return err
	}
	c, err := openBranchCLI(gitDir, url, strings.TrimPrefix(issues.Ref, "refs/heads/"), "vole-runner")
	if err != nil {
		return err
	}
	add := func(files map[string][]byte) error {
		for _, a := range rel {
			files[releases.Path(job.Tag, a.Name)] = lfs.Pointer{OID: a.OID, Size: a.Size}.Encode()
		}
		return nil
	}
	write := func() error {
		_, err := runs.WriteRecord(c.git, issues.Ref, rec, c.author, signingKey, add)
		return err
	}
	if err := write(); err != nil {
		return err
	}
	if err := c.commitAndPush(false, write); err != nil {
		return err
	}
	if rec.Attempt > 0 {
		fmt.Fprintf(log, "\nrecord: pushed %s\n", runs.RecordPath(rec.RunID, rec.Attempt))
	}
	if len(rel) > 0 {
		fmt.Fprintf(log, "\nrelease: attached %d artifact(s) to %s\n", len(rel), job.Tag)
	}
	return nil
}

// checkReleaseJob refuses a workflow that publishes to a release it cannot name. It
// runs before the push so the refusal lands in the job's log, where somebody will see
// it, rather than as a push error after a successful build.
func checkReleaseJob(job *runnerJob) error {
	if job.Tag == "" {
		return fmt.Errorf("this job declares release artifacts but ran on a branch; a release " +
			"is built by a tag push (add on.push.tags and push a tag)")
	}
	if !job.TagAnnotated {
		return fmt.Errorf("%s is a lightweight tag; a release needs an annotated tag with notes "+
			"(git tag -a %s -F notes.md)", job.Tag, job.Tag)
	}
	return nil
}

// uploadLog puts the log's bytes in the instance's object store over the same SSH
// transfer the artifacts use, and returns the id the store computed. An empty log
// uploads nothing and reports no object, so a run with no output has no log rather
// than an empty file.
func uploadLog(remote, repo, text string) (oid string, size int64, err error) {
	if text == "" {
		return "", 0, nil
	}
	url, err := repoURL(remote, repo)
	if err != nil {
		return "", 0, err
	}
	tx, err := dialTransfer(url, "upload")
	if err != nil {
		return "", 0, err
	}
	defer tx.Close()

	f, err := os.CreateTemp("", "vole-log-*")
	if err != nil {
		return "", 0, err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		return "", 0, err
	}
	ptr, err := tx.Upload(name)
	if err != nil {
		return "", 0, err
	}
	return ptr.OID, ptr.Size, nil
}

// publishArtifacts expands the job's declared patterns in the checkout and uploads
// what they match through the same SSH object transfer git-lfs uses. The bytes go
// in before the finish, so the server can refuse a claim it cannot serve.
// publishArtifacts uploads every declared output and returns them twice: once as
// the run's outputs, once as the subset that belongs to the tag's release.
func publishArtifacts(remote, work string, job *runnerJob, log *strings.Builder) (all, release []runnerArtifact, err error) {
	if len(job.Artifacts) == 0 {
		return nil, nil, nil
	}
	files, err := collectArtifactFiles(work, job.Artifacts)
	if err != nil {
		return nil, nil, err
	}
	isRelease := map[string]bool{}
	for _, pat := range job.ReleaseArtifacts {
		isRelease[pat] = true
	}
	url, err := repoURL(remote, job.Repo)
	if err != nil {
		return nil, nil, err
	}
	tx, err := dialTransfer(url, "upload")
	if err != nil {
		return nil, nil, fmt.Errorf("connect to publish %d artifact(s): %w", len(files), err)
	}
	defer tx.Close()

	all = make([]runnerArtifact, 0, len(files))
	for _, f := range files {
		ptr, err := tx.Upload(filepath.Join(work, filepath.FromSlash(f.Path)))
		if err != nil {
			return nil, nil, fmt.Errorf("upload %s: %w", f.Path, err)
		}
		art := runnerArtifact{Name: f.Name, OID: ptr.OID, Size: ptr.Size}
		fmt.Fprintf(log, "\nartifact %s (%s) sha256:%s\n", f.Name, humanSize(ptr.Size), ptr.OID)
		all = append(all, art)
		if isRelease[f.Pattern] {
			release = append(release, art)
		}
	}
	return all, release, nil
}

// publishSite deploys the job's declared directory as the repository's site, using
// the same snapshot code the pages CLI uses.
//
// The staleness check first: a site is a snapshot, so a run that finishes after a
// newer commit has landed would quietly revert the site to an older build. Refusing
// is the honest outcome — the log says why, and the job fails instead of publishing
// a stale tree that nobody notices for a week.
func publishSite(remote, work string, job *runnerJob, log *strings.Builder) error {
	if job.Pages == nil || job.Pages.Path == "" {
		return nil
	}
	url, err := repoURL(remote, job.Repo)
	if err != nil {
		return err
	}
	tip, err := lsRemote(work, url, "refs/heads/"+job.Branch)
	if err != nil {
		return fmt.Errorf("check %s before deploying the site: %w", job.Branch, err)
	}
	switch {
	case tip == "":
		return fmt.Errorf("%s no longer exists, so there is no site to deploy to", job.Branch)
	case tip != job.SHA:
		return fmt.Errorf("this run built %s but %s is at %s now; the site was not deployed",
			shortSHA(job.SHA), job.Branch, shortSHA(tip))
	}

	gitDir, err := gitDirOf(work)
	if err != nil {
		return err
	}
	c, err := openBranchCLI(gitDir, url, job.Pages.Ref, "vole-runner")
	if err != nil {
		return err
	}
	dir := filepath.Join(work, filepath.FromSlash(job.Pages.Path))
	msg := fmt.Sprintf("site: %s from run %s (%s)", job.Branch, shortSHA(job.SHA), job.ID)
	if len(msg) > 200 {
		msg = fmt.Sprintf("site: %s from run %s", job.Branch, job.ID)
	}
	diff, files, deployed, err := deploySite(c, job.Pages.Ref, dir, msg, false)
	if err != nil {
		return err
	}
	if deployed {
		fmt.Fprintf(log, "\nsite: published %d file(s) to %s (%s)\n", files, job.Pages.Ref, diff)
	} else {
		fmt.Fprintf(log, "\nsite: %s already matches %s\n", job.Pages.Ref, job.Pages.Path)
	}
	return nil
}

// gitDirOf asks the checkout where its git directory is, so the deploy can commit
// into it without changing directory.
func gitDirOf(work string) (string, error) {
	out, err := exec.Command("git", "-C", work, "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return "", fmt.Errorf("%s is not a git checkout", work)
	}
	return strings.TrimSpace(string(out)), nil
}

// artifactFile is one matched output. Pattern is the declaration that matched it,
// because a pattern can also mean "publish this to the release".
type artifactFile struct {
	Path    string // slash-separated, relative to the checkout
	Name    string // the download name: the file's base name
	Pattern string // the declaration that matched
}

// collectArtifactFiles expands patterns against a checkout. A pattern that matches
// nothing is an error rather than an empty artifact list: a build that stopped
// producing the file is the failure a declaration is supposed to catch, and a
// silent publish of nothing is how that goes unnoticed for a week.
func collectArtifactFiles(root string, patterns []string) ([]artifactFile, error) {
	matched := make([]int, len(patterns))
	var files []artifactFile
	byName := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for i, pat := range patterns {
			if ok, err := path.Match(pat, rel); err != nil || !ok {
				continue
			}
			matched[i]++
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil // a symlink or device: not an artifact
			}
			name := path.Base(rel)
			if prev, dup := byName[name]; dup {
				return fmt.Errorf("two files would be published as %q (%s and %s); rename one "+
					"or narrow the patterns", name, prev, rel)
			}
			byName[name] = rel
			files = append(files, artifactFile{Path: rel, Name: name, Pattern: pat})
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, n := range matched {
		if n == 0 {
			return nil, fmt.Errorf("artifact pattern %q matched nothing in the checkout", patterns[i])
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

// repoURL builds the SSH URL for one repository from the instance base, so the
// upload lands where the job's push would.
func repoURL(remote, repo string) (string, error) {
	u, err := url.Parse(remote)
	if err != nil {
		return "", err
	}
	if u.Scheme != "ssh" || u.Host == "" {
		return "", fmt.Errorf("%q is not an ssh URL (expected ssh://user@host:port)", remote)
	}
	return fmt.Sprintf("%s://%s/%s.git", u.Scheme, u.Host, repo), nil
}

// logBuffer collects a step's output. It is a sync buffer because os/exec copies
// stdout and stderr in separate goroutines. Nothing is shipped while the step runs:
// the whole log is uploaded once, when the attempt is over.
type logBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (w *logBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *logBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// execStep runs one shell step, heartbeating while it works. It returns the exit
// code, the output produced, and whether the lease was lost.
func (s *runnerSession) execStep(runID, work string, step runnerStep, lease time.Duration) (int, string, bool) {
	timeout := 10 * time.Minute
	if d, err := time.ParseDuration(step.Timeout); err == nil && d > 0 {
		timeout = d
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", "-c", step.Run)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "CI=true", "VOLE_CI=1")
	// Own process group: a step that spawns children must not outlive its timeout.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	w := &logBuffer{}
	cmd.Stdout, cmd.Stderr = w, w

	if err := cmd.Start(); err != nil {
		return 1, fmt.Sprintf("cannot start: %v\n", err), false
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	interval := lease / 3
	if interval < time.Second {
		interval = time.Second
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()

	for {
		select {
		case err := <-done:
			chunk := w.String()
			if ctx.Err() == context.DeadlineExceeded {
				// The heartbeat will have extended the lease this far; report the
				// timeout as a failure rather than leaving the job hanging.
				return 1, chunk + fmt.Sprintf("\nstep timed out after %s\n", timeout), false
			}
			if err == nil {
				return 0, chunk, false
			}
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return ee.ExitCode(), chunk, false
			}
			return 1, chunk + fmt.Sprintf("\n%v\n", err), false
		case <-ctx.Done():
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			// Wait for the reader goroutine before returning the output.
			<-done
			return 1, w.String() + fmt.Sprintf("\nstep timed out after %s\n", timeout), false
		case <-tick.C:
			// The lease is the only thing a heartbeat carries.
			rep, err := s.call(runnerRequest{Op: "heartbeat", Run: runID})
			if err != nil || !rep.OK {
				return 1, "", true
			}
		}
	}
}

// prepareWorktree fetches the commit to run and checks it out, from a cache that
// persists between jobs so a second run of the same repository is cheap.
func prepareWorktree(remote, cache, repo, sha string) (string, error) {
	cloneURL, err := repoURL(remote, repo)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, repo)

	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := os.RemoveAll(dir); err != nil {
			return "", err
		}
		if out, err := exec.Command("git", "clone", "--quiet", cloneURL, dir).CombinedOutput(); err != nil {
			return "", fmt.Errorf("git clone: %v: %s", err, out)
		}
	} else {
		cmd := exec.Command("git", "-C", dir, "fetch", "--quiet", "--prune", "origin",
			"+refs/heads/*:refs/remotes/origin/*")
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("git fetch: %v: %s", err, out)
		}
	}
	// Start from the exact commit, with no leftovers from a previous run.
	for _, args := range [][]string{
		{"checkout", "--quiet", "--force", "--detach", sha},
		{"clean", "-qffdx"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			// The commit may not be reachable from any branch yet: fetch it by id.
			if args[0] == "checkout" {
				if out2, err2 := exec.Command("git", "-C", dir, "fetch", "--quiet", "origin", sha).CombinedOutput(); err2 == nil {
					if out3, err3 := exec.Command("git", "-C", dir, "checkout", "--quiet", "--force", "--detach", sha).CombinedOutput(); err3 == nil {
						_ = out2
						_ = out3
						continue
					}
				}
			}
			return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	return dir, nil
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

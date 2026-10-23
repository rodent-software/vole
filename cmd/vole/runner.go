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
	"slices"
	"sort"
	"strings"

	"github.com/rodent-software/vole/internal/releases"
	"github.com/rodent-software/vole/internal/runs"
	"golang.org/x/crypto/ssh"
	"sync"
	"syscall"
	"time"
)

func runnerUsage() string {
	return `usage: vole runner --remote ssh://git@host[:port] [--once] [--dir path] [--key path]

Leases CI jobs from a Vole instance and runs them. Authentication is the SSH key
you would push with, so there is no token to configure. A runner may only run jobs
for repositories where its account has admin.

Every finished attempt is signed with --key, because the runner is the party that
did the work: an unattributed result is what the queue already had. The key must
belong to the account the connection authenticated as, and is checked on connect
rather than after the build.

  --once   run one job, then exit (useful for a container that is scheduled per job)
  --dir    where to keep checkouts (default: os.UserCacheDir()/vole-runner)
  --key    private key to sign results with (default: -i from $VOLE_SSH_COMMAND or
           $GIT_SSH_COMMAND, else ~/.ssh/id_ed25519)`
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

type runnerRequest struct {
	Op   string `json:"op"`
	Run  string `json:"run"`
	Exit int    `json:"exit"`
	// LogOID names the object this attempt's log was uploaded as, and LogSize is
	// its length. The runner uploads the bytes itself — the same put-object path
	// artifacts use — so the object id is computed from content by the party that
	// produced it. Nothing is streamed: a log the server assembles is a log the
	// server cannot be shown to have received.
	LogOID  string `json:"log_oid,omitempty"`
	LogSize int64  `json:"log_size,omitempty"`
	// Artifacts ride the finish so the result and the outputs are one message.
	Artifacts []runnerArtifact `json:"artifacts,omitempty"`
	// Finished is this runner's own unix time for the end of the attempt, and
	// Signature covers the claim built from this message and the job: what was run,
	// what came of it, and the objects it left behind.
	Finished  int64  `json:"finished,omitempty"`
	Signature []byte `json:"signature,omitempty"`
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
}

// cmdRunner leases and executes CI jobs. The protocol runs over an SSH channel
// opened with the user's own key, so a runner is identified exactly the way a push
// is: no separate credential, nothing stored.
func cmdRunner(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "remote", short: "r"}, flagSpec{long: "dir"},
		flagSpec{long: "key"}, flagSpec{long: "once", boolean: true})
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

	sess, err := dialRunner(remote)
	if err != nil {
		return err
	}
	defer sess.close()

	key, fingerprint, err := loadSigningKey(f.one("key"))
	if err != nil {
		return err
	}
	sess.key = key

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
	fmt.Fprintf(os.Stderr, "vole runner: connected as %s, signing with %s; waiting for work\n",
		who.Name, fingerprint)
	for {
		rep, err := sess.call(runnerRequest{Op: "lease"})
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
	// key signs every finish this session sends. It is the runner's own key, not an
	// instance secret: the record names the party that did the work.
	key ed25519.PrivateKey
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
func loadSigningKey(flag string) (ed25519.PrivateKey, string, error) {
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
		return nil, "", errors.New("no signing key: pass --key with the private key of the account this runner connects as")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("reading the signing key: %w", err)
	}
	raw, err := ssh.ParseRawPrivateKey(data)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w (a runner needs an unencrypted key: nothing is there to type a passphrase)", path, err)
	}
	var key ed25519.PrivateKey
	switch k := raw.(type) {
	case *ed25519.PrivateKey:
		key = *k
	case ed25519.PrivateKey:
		key = k
	default:
		return nil, "", fmt.Errorf("%s is a %T key; a runner signs with ed25519", path, raw)
	}
	pub, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		return nil, "", err
	}
	return key, ssh.FingerprintSHA256(pub), nil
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
	fail := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		fmt.Fprintf(os.Stderr, "vole runner: %s\n", msg)
		fmt.Fprintf(log, "\n%s\n", msg)
		s.finish(remote, job, log, 1, nil)
	}

	work, err := prepareWorktree(remote, cache, job.Repo, job.SHA)
	if err != nil {
		fail("cannot prepare a checkout of %s at %s: %v", job.Repo, shortSHA(job.SHA), err)
		return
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
			s.finish(remote, job, log, code, nil)
			return
		}
	}
	arts, releaseArts, err := publishArtifacts(remote, work, job, log)
	if err != nil {
		fail("%s", err)
		return
	}
	if len(releaseArts) > 0 {
		if err := attachToRelease(remote, work, job, releaseArts, log); err != nil {
			fail("%s", err)
			return
		}
	}
	if err := publishSite(remote, work, job, log); err != nil {
		fail("%s", err)
		return
	}
	s.finish(remote, job, log, 0, arts)
}

// finish uploads this attempt's log, signs the result and reports it.
//
// The bytes go in first, the same rule artifacts follow: the server refuses a log it
// cannot serve, and the object id is one this runner computed from the content — so
// the log is a fact the signature can cover.
//
// A log that cannot be stored does not lose the result: the claim then names no log
// and the failure is reported on stderr rather than swallowed. A claim that cannot be
// signed is not sent at all, because the server would refuse it.
func (s *runnerSession) finish(remote string, job *runnerJob, log *strings.Builder, exit int, arts []runnerArtifact) {
	oid, size, err := uploadLog(remote, job.Repo, log.String())
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: could not upload the log for %s: %v\n", job.ID, err)
	}
	artifacts := make([]runs.Artifact, 0, len(arts))
	for _, a := range arts {
		artifacts = append(artifacts, runs.Artifact{Name: a.Name, OID: a.OID, Size: a.Size})
	}
	now := time.Now().UTC()
	payload, err := runs.Claim{
		RunID:       job.ID,
		Repo:        job.Repo,
		Ref:         job.Ref,
		SHA:         job.SHA,
		Workflow:    job.Workflow,
		WorkflowSHA: job.WorkflowSHA,
		Job:         job.Job,
		StepsSHA:    job.StepsSHA,
		Exit:        exit,
		LogOID:      oid,
		LogSize:     size,
		Artifacts:   artifacts,
		Finished:    now.Unix(),
	}.Canonical()
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: cannot describe the result of %s: %v\n", job.ID, err)
		return
	}
	_, _ = s.call(runnerRequest{
		Op: "finish", Run: job.ID, Exit: exit,
		LogOID: oid, LogSize: size, Artifacts: arts,
		Finished: now.Unix(), Signature: ed25519.Sign(s.key, payload),
	})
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

// attachToRelease publishes CI-built files as artifacts of the tag's release, by
// committing the same pointers a person would commit with `vole release attach`.
// The run is named in the commit, so a clone says which build produced the bytes.
func attachToRelease(remote, work string, job *runnerJob, rel []runnerArtifact, log *strings.Builder) error {
	if job.Tag == "" {
		return fmt.Errorf("this job declares release artifacts but ran on a branch; a release " +
			"is built by a tag push (add on.push.tags and push a tag)")
	}
	if !job.TagAnnotated {
		return fmt.Errorf("%s is a lightweight tag; a release needs an annotated tag with notes "+
			"(git tag -a %s -F notes.md)", job.Tag, job.Tag)
	}
	url, err := repoURL(remote, job.Repo)
	if err != nil {
		return err
	}
	gitDir, err := gitDirOf(work)
	if err != nil {
		return err
	}
	c, err := openBranchCLI(gitDir, url, "vole", "vole-runner")
	if err != nil {
		return err
	}
	arts := make([]releases.Artifact, 0, len(rel))
	for _, a := range rel {
		arts = append(arts, releases.Artifact{Name: a.Name, OID: a.OID, Size: a.Size})
	}
	message := fmt.Sprintf("release: %s artifacts from run %s (%s)", job.Tag, shortSHA(job.SHA), job.ID)
	write := func() error { return writePointers(c.git, job.Tag, arts, message, c.author) }
	if err := write(); err != nil {
		return err
	}
	if err := c.commitAndPush(false, write); err != nil {
		return err
	}
	fmt.Fprintf(log, "\nrelease: attached %d artifact(s) to %s\n", len(arts), job.Tag)
	return nil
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

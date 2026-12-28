package client

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/core/role"
)

// HostKeys is how this process verifies the SSH host key of the instance it talks
// to. The zero value is strict: ssh checks the key against the caller's known_hosts
// and refuses a host it has not been told to trust. A loose known_hosts, or a
// command line that disables the check, is what lets a man in the middle feed a
// runner jobs — the runner executes repository code, so the host it trusts is a
// security boundary, not a convenience.
type HostKeys struct {
	// KnownHosts is a known_hosts file to check against. Empty uses ssh's own
	// defaults (~/.ssh/known_hosts and the system file).
	KnownHosts string
	// Insecure turns verification off. It exists for tests and for a disposable
	// development instance, and a caller that sets it is saying out loud that it
	// does not care which host answers.
	Insecure bool
}

var hostKeys HostKeys

// SetHostKeys replaces the host-key policy for this process. It is expected to be
// called once, before any command that talks to an instance.
func SetHostKeys(h HostKeys) { hostKeys = h }

// HostKeysFromEnv reads VOLE_KNOWN_HOSTS and VOLE_INSECURE_HOST_KEY, which are how
// a command that has no flag of its own opts into a policy.
func HostKeysFromEnv() HostKeys {
	h := HostKeys{KnownHosts: strings.TrimSpace(os.Getenv("VOLE_KNOWN_HOSTS"))}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("VOLE_INSECURE_HOST_KEY"))) {
	case "1", "true", "yes":
		h.Insecure = true
	}
	return h
}

// HostKeyArgs are the ssh options that apply the current policy.
func HostKeyArgs() []string {
	if hostKeys.Insecure {
		return []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null"}
	}
	args := []string{"-o", "StrictHostKeyChecking=yes"}
	if hostKeys.KnownHosts != "" {
		args = append(args, "-o", "UserKnownHostsFile="+hostKeys.KnownHosts)
	}
	return args
}

// GitSSHCommand is the GIT_SSH_COMMAND that gives git's own ssh calls the same
// policy, keeping whatever program and key options the operator configured. A
// command sets it for its children, which is how a checkout, a push and an
// ssh-keyscan in a workflow all verify the same host.
func GitSSHCommand() string {
	base := []string{"ssh"}
	if v := strings.TrimSpace(os.Getenv("GIT_SSH_COMMAND")); v != "" {
		base = strings.Fields(v)
	} else if v := strings.TrimSpace(os.Getenv("VOLE_SSH_COMMAND")); v != "" {
		base = strings.Fields(v)
	}
	// Git runs GIT_SSH_COMMAND through a shell. A Windows known_hosts path or
	// any path with a space would otherwise be split or have its backslashes
	// consumed as escapes before ssh sees it.
	parts := append([]string{base[0]}, quoteShellArgs(HostKeyArgs())...)
	parts = append(parts, base[1:]...)
	return strings.Join(parts, " ")
}

// quoteShellArgs quotes arguments that a POSIX shell would split, expand, or
// treat as escapes. Plain tokens are left unchanged so the command stays
// readable.
func quoteShellArgs(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = quoteShellArg(arg)
	}
	return out
}

func quoteShellArg(arg string) string {
	if arg == "" {
		return "''"
	}
	if strings.IndexFunc(arg, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-", r)
	}) < 0 {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// SSHCommand builds an ssh invocation for host, honouring GIT_SSH_COMMAND (which
// git itself uses, and which a runner therefore already sets) and then
// VOLE_SSH_COMMAND. The returned command's stderr is left for the caller.
//
// The host-key options go in before the configured ones: ssh takes the first value
// it is given for an option, so an environment variable cannot loosen the check by
// adding StrictHostKeyChecking=no after it. The explicit HostKeys policy is the only
// way to do that.
func SSHCommand(host, port string, args ...string) *exec.Cmd {
	base := []string{"ssh"}
	if v := strings.TrimSpace(os.Getenv("GIT_SSH_COMMAND")); v != "" {
		base = strings.Fields(v)
	} else if v := strings.TrimSpace(os.Getenv("VOLE_SSH_COMMAND")); v != "" {
		base = strings.Fields(v)
	}
	argv := append([]string{}, HostKeyArgs()...)
	argv = append(argv, base[1:]...)
	argv = append(argv, "-T", "-o", "BatchMode=yes")
	if port != "" {
		argv = append(argv, "-p", port)
	}
	argv = append(argv, host)
	argv = append(argv, args...)
	return exec.Command(base[0], argv...)
}

// windowsDrivePath reports whether s begins with a Windows drive letter and
// colon, such as C:/repos/demo.git or C:\repos\demo.git.
func windowsDrivePath(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	return (s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')
}

// ParseSSHRemote turns a git remote URL into the pieces ssh needs. It accepts
// the URL form (ssh://git@host:port/repo.git) and git's scp-like shorthand
// (git@host:repo.git), because a clone URL may be either.
func ParseSSHRemote(remote string) (host, port, path string, err error) {
	// A Windows drive path (C:/repos/demo.git) has a colon but is a local
	// repository, not the scp-like user@host:path shorthand.
	if windowsDrivePath(remote) {
		return "", "", "", fmt.Errorf("%q is not an SSH remote", remote)
	}
	if !strings.Contains(remote, "://") {
		i := strings.Index(remote, ":")
		if i < 0 {
			return "", "", "", fmt.Errorf("%q is not an SSH remote", remote)
		}
		user, h := remote[:i], remote[i+1:]
		if user == "" || h == "" || strings.ContainsAny(user, `/\`) || strings.HasPrefix(user, ".") {
			return "", "", "", fmt.Errorf("%q is not an SSH remote", remote)
		}
		return user, "", "/" + strings.TrimPrefix(h, "/"), nil
	}
	u, err := url.Parse(remote)
	if err != nil {
		return "", "", "", fmt.Errorf("%q is not a URL: %w", remote, err)
	}
	if u.Scheme != "ssh" {
		return "", "", "", fmt.Errorf("%q is not an SSH remote: the instance answers over SSH only, "+
			"so add an ssh one and pass --remote", remote)
	}
	if u.Hostname() == "" {
		return "", "", "", fmt.Errorf("%q has no host", remote)
	}
	user := u.User.Username()
	if user == "" {
		user = "git"
	}
	p := u.Path
	if p == "" {
		return "", "", "", fmt.Errorf("%q names no repository", remote)
	}
	return user + "@" + u.Hostname(), u.Port(), p, nil
}

// SSHTarget turns a remote name or an ssh:// URL into what ssh needs, plus the
// path the remote names. Both forms have to work: `--remote ssh://…` is how a
// repository with no configured remote writes at all.
func SSHTarget(gitDir, remote string) (host, port, path string, err error) {
	target, err := RemoteURL(gitDir, remote)
	if err != nil {
		return "", "", "", err
	}
	return ParseSSHRemote(target)
}

// RunSSH runs one of the instance's read-only verbs over the key the caller
// already pushes with. No new endpoint, no second credential.
func RunSSH(host, port, verb string) (string, error) {
	return runSSH(host, port, verb, nil)
}

// runSSH is RunSSH with an optional stdin. The secret verbs carry their value
// this way: an exec line is visible to every process on both hosts, and the
// instance keeps the command it ran.
func runSSH(host, port, verb string, stdin io.Reader) (string, error) {
	cmd := SSHCommand(host, port, verb)
	cmd.Stdin = stdin
	var out, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		// A refusal is written to the channel by the server, so the useful reason
		// is on stdout with a "vole:" prefix; ssh's own complaints are on stderr.
		if reason, ok := strings.CutPrefix(strings.TrimSpace(out.String()), "vole:"); ok {
			return "", errors.New(strings.TrimSpace(reason))
		}
		return "", fmt.Errorf("%s: %w: %s", host, err, strings.TrimSpace(stderr.String()))
	}
	// The output is returned as it arrived. A verb that answers with a value must
	// not have a byte trimmed off it, and a verb that answers with lines has its
	// whitespace handled by the caller that knows what the lines are.
	return out.String(), nil
}

// Roster is the client's read of the instance's user roster: the active account
// names. The roster is a server-side SQLite database, so the client asks the
// instance for the one view it needs over the same key-authenticated SSH channel
// it already pushes with (`ssh host vole-roster`).
type Roster struct {
	names map[string]bool
}

// LoadRoster asks the instance for its roster and indexes the names.
func LoadRoster(gitDir, remote string) (*Roster, error) {
	host, port, _, err := SSHTarget(gitDir, remote)
	if err != nil {
		return nil, err
	}
	out, err := RunSSH(host, port, "vole-roster")
	if err != nil {
		return nil, fmt.Errorf("cannot read the instance roster from %s: %w", host, err)
	}
	r := &Roster{names: map[string]bool{}}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// A roster row is one name. Taking the last field also accepts a line
		// from an instance that still prints two columns.
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		r.names[f[len(f)-1]] = true
	}
	return r, nil
}

// Has reports whether name is an active account.
func (r *Roster) Has(name string) bool {
	return r != nil && r.names[name]
}

// Actor is who a write will be attributed to. The name and URL come from the
// instance; Repo comes from the remote the command was given.
type Actor struct {
	Name, URL, Repo string
	// Guessed means the instance could not be asked and the name came from git
	// config. It is never silent: the caller warns, and commands that need an
	// active account (`vole change new`) refuse instead of writing a random name.
	Guessed bool
}

// AskIdentity runs `vole-whoami` and returns the account behind the key that
// just authenticated, plus where the instance is served (empty when public_url
// is unset). This is the only correct source of "who am I": git config holds a
// name somebody typed.
func AskIdentity(gitDir, remote string) (*Actor, error) {
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return nil, err
	}
	out, err := RunSSH(host, port, "vole-whoami")
	if err != nil {
		return nil, fmt.Errorf("cannot ask %s who you are: %w", host, err)
	}
	f := strings.SplitN(strings.TrimSpace(out), "\t", 2)
	if len(f) < 1 || f[0] == "" {
		return nil, fmt.Errorf("whoami: cannot parse %q", strings.TrimSpace(out))
	}
	a := &Actor{Name: f[0], Repo: RepoNameFromPath(path)}
	if len(f) == 2 {
		a.URL = strings.TrimRight(f[1], "/")
	}
	return a, nil
}

// AskRole asks the instance for the effective role the key holds on the
// repository named by remote. The default whoami answer stays the account name
// alone; this is the explicit query for the role that decides where the account
// may push and whether it may approve.
func AskRole(gitDir, remote string) (role.Role, error) {
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return role.None, err
	}
	if RepoNameFromPath(path) == "" {
		return role.None, fmt.Errorf("%s does not name a repository", remote)
	}
	out, err := RunSSH(host, port, "vole-whoami "+quoteSSHArg(path))
	if err != nil {
		return role.None, err
	}
	fields := strings.Split(strings.TrimSpace(out), "\t")
	if len(fields) < 3 {
		return role.None, fmt.Errorf("whoami: the instance did not answer with a role; it may be older than this client")
	}
	r, err := role.Parse(fields[2])
	if err != nil {
		return role.None, fmt.Errorf("whoami: %w", err)
	}
	return r, nil
}

// ResolveActor asks the instance who the pushing key is, falling back to the name
// git config suggests so that `--no-push` on a train still commits something. The
// fallback is loudly reported: a wrong author is worse than a slow command.
func ResolveActor(b *Branch) (*Actor, error) {
	a, err := AskIdentity(b.Repo.Dir, b.Remote)
	if err == nil {
		return a, nil
	}
	fmt.Fprintf(os.Stderr, "vole: %v\nvole: committing as %q from git config; run `vole whoami` once you are online\n",
		err, b.Author)
	return &Actor{Name: b.Author, Repo: b.RepoName(), Guessed: true}, err
}

// Page is where a browser reads what a command just wrote, or "" when the
// operator has not told the instance where it is served.
func (a *Actor) Page(kind, id, anchor string) string {
	if a == nil || a.URL == "" || a.Repo == "" {
		return ""
	}
	u := fmt.Sprintf("%s/%s/%s/%s", a.URL, url.PathEscape(a.Repo), kind, id)
	if anchor != "" {
		u += "#" + anchor
	}
	return u
}

// ChangeStatus asks the instance whether the combined result for a change request
// has been tested. It answers one line per fact ("combined: ...", "merge: ..."),
// which the show command prints as it received them.
func ChangeStatus(gitDir, remote, id string) (string, error) {
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return "", err
	}
	if RepoNameFromPath(path) == "" {
		return "", fmt.Errorf("%s does not name a repository", remote)
	}
	out, err := RunSSH(host, port, "vole-change-status "+path+" "+id)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// MergeChange asks the instance to land a change request, and returns the server's
// one-line answer.
//
// Landing moves a branch, so it cannot be done from a clone: the rules that decide
// it — the repository's ACL, the approvals filed against the request, and the run
// results — live in the instance. The CLI asks over the key it already pushes with,
// and the server runs the same operation the browser's merge button runs.
func MergeChange(gitDir, remote, id string) (string, error) {
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return "", err
	}
	if RepoNameFromPath(path) == "" {
		return "", fmt.Errorf("%s does not name a repository", remote)
	}
	// The path goes as the remote names it ("/demo.git"), which is the shape the
	// server's own repository-path check accepts for the git verbs. One check, one
	// shape, so a name that would be refused on a push is refused here too.
	out, err := RunSSH(host, port, "vole-change-merge "+path+" "+id)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// CancelRun cancels one queued run, or asks a running one to stop. The queue lives
// on the instance, so the CLI asks over the key it pushes with; the server checks the
// maintainer capability, records the audit line, and says which of the two happened.
// The id is the 26-character one the run page shows in its URL.
func CancelRun(gitDir, remote, runID string) (string, error) {
	return runVerb(gitDir, remote, runID, "vole-run-cancel")
}

// RerunRun queues a finished run again with the same pinned job. Attempts keep their
// history; the run is a rerun of the job it already named, not a new row. The server
// checks the maintainer capability and records the audit line.
func RerunRun(gitDir, remote, runID string) (string, error) {
	return runVerb(gitDir, remote, runID, "vole-run-rerun")
}

// RunSummary is one row of `vole run list`. The server answers with the fields in
// this order, tab-separated; the CLI formats them. Keeping the wire this small means
// the listing does not grow a second serialization of the queue's row.
type RunSummary struct {
	ID     string
	Status string
	// Workflow and Job are the stable keys. The titles are pinned with the run, but a
	// line is a place for the thing a command takes, not a paragraph.
	Workflow string
	Job      string
	Branch   string
	SHA      string
	Trigger  string
	// TriggerTitle is Trigger in the words the web uses ("pushed to main").
	TriggerTitle string
	ExitCode     int
	Attempts     int
	HasLog       bool
	Created      time.Time
}

// listRunFields is the number of tab-separated fields serveRunList writes. A change
// to one side without the other is a parse error rather than a silently wrong column.
const listRunFields = 12

// ListRuns asks the instance for the newest runs in this repository. status, branch
// and sha are filters; an empty string means no filter. The server bounds limit.
func ListRuns(gitDir, remote, status, branch, sha string, limit int) ([]RunSummary, error) {
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return nil, err
	}
	if RepoNameFromPath(path) == "" {
		return nil, fmt.Errorf("%s does not name a repository", remote)
	}
	args := []string{"vole-run-list", path,
		valueOrDash(status), valueOrDash(branch), valueOrDash(sha), strconv.Itoa(limit)}
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteSSHArg(arg)
	}
	out, err := RunSSH(host, port, strings.Join(quoted, " "))
	if err != nil {
		return nil, err
	}
	return parseRunSummaries(out)
}

// ShowRun asks the instance for one run the way its page would answer. The result is
// display text, like `vole change show`'s status block: the server owns the words so
// the CLI and the browser cannot disagree about what a run did.
func ShowRun(gitDir, remote, runID string) (string, error) {
	host, port, command, err := runCommand(gitDir, remote, runID, "vole-run-show")
	if err != nil {
		return "", err
	}
	out, err := RunSSH(host, port, command)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(out, "\n"), nil
}

// StreamRunLog copies one attempt's log to w. attempt 0 means the attempt the run is
// on (or its newest logged one), and step 0 means the whole attempt. The bytes are
// written as they arrive, so a large log is not held in memory just to be printed;
// a refusal arrives on stderr and never at the top of the log.
func StreamRunLog(gitDir, remote, runID string, attempt, step int, w io.Writer) error {
	host, port, command, err := runCommand(gitDir, remote, runID, "vole-run-log",
		strconv.Itoa(attempt), strconv.Itoa(step))
	if err != nil {
		return err
	}
	cmd := SSHCommand(host, port, command)
	cmd.Stdout = w
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		reason := strings.TrimSpace(stderr.String())
		if msg, ok := strings.CutPrefix(reason, "vole:"); ok {
			return errors.New(strings.TrimSpace(msg))
		}
		if reason != "" {
			return fmt.Errorf("%s: %w: %s", host, err, reason)
		}
		return fmt.Errorf("%s: %w", host, err)
	}
	return nil
}

// parseRunSummaries reads the tab-separated rows serveRunList writes. An answer with
// the wrong width is a protocol mismatch, not an empty listing, because dropping it
// would make an upgraded server look like a repository with no runs.
func parseRunSummaries(out string) ([]RunSummary, error) {
	var list []RunSummary
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != listRunFields {
			return nil, fmt.Errorf("the instance answered a run list with %d fields, want %d; upgrade the client and server together", len(f), listRunFields)
		}
		exitCode, err := strconv.Atoi(f[8])
		if err != nil {
			return nil, fmt.Errorf("run %s: exit %q is not a number", f[0], f[8])
		}
		attempts, err := strconv.Atoi(f[9])
		if err != nil {
			return nil, fmt.Errorf("run %s: attempts %q is not a number", f[0], f[9])
		}
		created, err := time.Parse(time.RFC3339, f[11])
		if err != nil {
			return nil, fmt.Errorf("run %s: created %q is not a time", f[0], f[11])
		}
		list = append(list, RunSummary{
			ID: f[0], Status: f[1], Workflow: f[2], Job: f[3], Branch: f[4],
			SHA: f[5], Trigger: f[6], TriggerTitle: f[7], ExitCode: exitCode,
			Attempts: attempts, HasLog: f[10] == "yes", Created: created,
		})
	}
	return list, nil
}

// valueOrDash keeps an empty filter in its argument position, so the server can tell
// "unset" from a value that starts with a dash.
func valueOrDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}

// runCommand resolves the instance and repository for a run verb and builds the one
// command line the server parses. The caller has already decided which verb; this is
// only the wire.
func runCommand(gitDir, remote, runID, verb string, extra ...string) (host, port, command string, err error) {
	runID = strings.ToUpper(strings.TrimSpace(runID))
	if !voleid.Valid(runID) {
		return "", "", "", fmt.Errorf("%q is not a run id; use the 26-character id from the run page", runID)
	}
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return "", "", "", err
	}
	if RepoNameFromPath(path) == "" {
		return "", "", "", fmt.Errorf("%s does not name a repository", remote)
	}
	args := append([]string{verb, path, runID}, extra...)
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteSSHArg(arg)
	}
	return host, port, strings.Join(quoted, " "), nil
}

// runVerb resolves the instance and repository for one run-management verb and runs
// it. The caller has already decided which verb; this is only the wire.
func runVerb(gitDir, remote, runID, verb string) (string, error) {
	host, port, command, err := runCommand(gitDir, remote, runID, verb)
	if err != nil {
		return "", err
	}
	out, err := RunSSH(host, port, command)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// DispatchWorkflow queues a manual run of a workflow that declares
// workflow_dispatch. It is a write to the instance's queue, so the CLI asks over
// the same key-authenticated channel it pushes with; the server resolves the
// workflow, validates the inputs and checks the maintainer capability.
func DispatchWorkflow(gitDir, remote, workflow, ref string, inputs map[string]string) (string, error) {
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return "", err
	}
	if RepoNameFromPath(path) == "" {
		return "", fmt.Errorf("%s does not name a repository", remote)
	}
	if ref == "" {
		ref = "-"
	}
	args := []string{"vole-workflow-dispatch", path, workflow, ref}
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		args = append(args, name+"="+inputs[name])
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteSSHArg(arg)
	}
	out, err := RunSSH(host, port, strings.Join(quoted, " "))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

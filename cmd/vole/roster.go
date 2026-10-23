package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// roster is the client's read of the instance's user roster.
//
// The roster is a server-side SQLite database, so the CLI asks the instance for
// the one view it needs — active account id and name — over the same
// key-authenticated SSH channel it already pushes with (`ssh host vole-roster`).
// No new endpoint, no second credential, and nothing the client can write.
//
// The CLI uses it to turn a name typed on the command line into the account id
// that ACL entries and approvals actually store.
type roster struct {
	byName map[string]string // active name -> id
	byID   map[string]string // id -> current name
}

// loadRoster asks the instance for its roster and indexes it both ways.
func loadRoster(gitDir, remote string) (*roster, error) {
	host, port, _, err := sshTarget(gitDir, remote)
	if err != nil {
		return nil, err
	}
	out, err := runRoster(host, port)
	if err != nil {
		return nil, err
	}
	r := &roster{byName: map[string]string{}, byID: map[string]string{}}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, "\t", 2)
		if len(f) != 2 || f[0] == "" || f[1] == "" {
			return nil, fmt.Errorf("roster: cannot parse %q", line)
		}
		r.byName[f[1]] = f[0]
		r.byID[f[0]] = f[1]
	}
	return r, nil
}

// sshTarget turns a remote name or an ssh:// URL into what `ssh` needs, plus the
// path the remote names. Both forms have to work: `--remote ssh://…` is how a
// repository with no configured remote writes at all.
func sshTarget(gitDir, remote string) (host, port, path string, err error) {
	target := remote
	if !isRemoteURL(target) {
		raw, err := gitOut(gitDir, "remote", "get-url", target)
		if err != nil {
			return "", "", "", fmt.Errorf("no remote named %q; pass --remote or add one", target)
		}
		target = strings.TrimSpace(raw)
	}
	if strings.Contains(target, "://") && !strings.HasPrefix(target, "ssh://") {
		return "", "", "", fmt.Errorf("%s is not an ssh remote: the instance answers over SSH only, "+
			"so add an ssh one and pass --remote", target)
	}
	host, port, path, err = parseSSHRemote(target)
	if err != nil {
		return "", "", "", err
	}
	return host, port, path, nil
}

// currentGitDir is the clone the CLI is working in. Every metadata write happens here,
// on a branch nobody has checked out.
func currentGitDir() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return "", fmt.Errorf("not inside a git repository")
	}
	return strings.TrimSpace(string(out)), nil
}

// idFor resolves a name or a full id to an account id.
func (r *roster) idFor(nameOrID string) (string, error) {
	if id, ok := r.byName[nameOrID]; ok {
		return id, nil
	}
	if _, ok := r.byID[nameOrID]; ok {
		return nameOrID, nil
	}
	return "", fmt.Errorf("no active account %q in the instance roster (see `vole user list` on the server)", nameOrID)
}

// nameFor renders an account id as a name when the roster knows it.
func (r *roster) nameFor(accountID string) string {
	if n, ok := r.byID[accountID]; ok {
		return n
	}
	return accountID
}

// askIdentity runs `vole-whoami` and returns the account behind the key that just
// authenticated, plus where the instance is served (empty when public_url is
// unset). This is the only correct source of "who am I": git config holds a name
// somebody typed.
func askIdentity(gitDir, remote string) (*actor, error) {
	host, port, path, err := sshTarget(gitDir, remote)
	if err != nil {
		return nil, err
	}
	out, err := runSSH(host, port, "vole-whoami")
	if err != nil {
		return nil, fmt.Errorf("cannot ask %s who you are: %w", host, err)
	}
	f := strings.SplitN(strings.TrimSpace(out), "\t", 3)
	if len(f) < 2 || f[0] == "" || f[1] == "" {
		return nil, fmt.Errorf("whoami: cannot parse %q", strings.TrimSpace(out))
	}
	a := &actor{ID: f[0], Name: f[1], Repo: repoNameFromPath(path)}
	if len(f) == 3 {
		a.URL = strings.TrimRight(f[2], "/")
	}
	return a, nil
}

// actor is who a write will be attributed to. The id comes from the instance, the
// URL from its configuration, and Repo from the remote the command was given.
type actor struct {
	ID, Name, URL, Repo string
	// Guessed means the instance could not be asked and the name came from git
	// config. It is never silent: the caller warns, and commands that need an
	// account id (`vole request new`) refuse instead of writing a random name.
	Guessed bool
}

// resolveActor asks the instance who the pushing key is, falling back to the name
// git config suggests so that `--no-push` on a train still commits something. The
// fallback is loudly reported: a wrong author is worse than a slow command.
func resolveActor(c *branchCLI) (*actor, error) {
	a, err := askIdentity(c.git.Dir, c.remote)
	if err == nil {
		return a, nil
	}
	fmt.Fprintf(os.Stderr, "vole: %v\nvole: committing as %q from git config; run `vole whoami` once you are online\n",
		err, c.author)
	return &actor{Name: c.author, Repo: c.repoName(), Guessed: true}, err
}

// page is where a browser reads what a command just wrote, or "" when the
// operator has not told the instance where it is served.
func (a *actor) page(kind, id string, anchor string) string {
	if a == nil || a.URL == "" || a.Repo == "" {
		return ""
	}
	u := fmt.Sprintf("%s/r/%s/%s/%s", a.URL, url.PathEscape(a.Repo), kind, id)
	if anchor != "" {
		u += "#" + anchor
	}
	return u
}

// repoNameFromPath is the repository a remote path names: /demo.git -> demo.
func repoNameFromPath(path string) string {
	name := strings.TrimSuffix(strings.TrimPrefix(path, "/"), ".git")
	if i := strings.IndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// repoName is the repository this clone's remote names, for building page URLs.
func (c *branchCLI) repoName() string {
	if _, _, path, err := sshTarget(c.git.Dir, c.remote); err == nil {
		return repoNameFromPath(path)
	}
	return ""
}

// runRoster runs `vole-roster` on the instance. The ssh command mirrors the one
// the push uses — GIT_SSH_COMMAND, then VOLE_SSH_COMMAND — so a key that makes
// the push work also reads the roster.
func runRoster(host, port string) (string, error) {
	out, err := runSSH(host, port, "vole-roster")
	if err != nil {
		return "", fmt.Errorf("cannot read the instance roster from %s: %w", host, err)
	}
	return out, nil
}

// runSSH runs one of the instance's read-only verbs over the key the caller
// already pushes with. No new endpoint, no second credential.
func runSSH(host, port, verb string) (string, error) {
	base := []string{"ssh"}
	if v := strings.TrimSpace(os.Getenv("GIT_SSH_COMMAND")); v != "" {
		base = strings.Fields(v)
	} else if v := strings.TrimSpace(os.Getenv("VOLE_SSH_COMMAND")); v != "" {
		base = strings.Fields(v)
	}
	args := append([]string{}, base[1:]...)
	args = append(args, "-T", "-o", "BatchMode=yes")
	if port != "" {
		args = append(args, "-p", port)
	}
	args = append(args, host, verb)

	cmd := exec.Command(base[0], args...)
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
	return out.String(), nil
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

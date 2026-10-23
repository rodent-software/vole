package main

import (
	"fmt"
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
	raw, err := gitOut(gitDir, "remote", "get-url", remote)
	if err != nil {
		return nil, fmt.Errorf("no remote named %q; pass --remote or add one", remote)
	}
	url := strings.TrimSpace(raw)
	if strings.Contains(url, "://") && !strings.HasPrefix(url, "ssh://") {
		return nil, fmt.Errorf("the roster is read over SSH, but %q is not an ssh remote; add one and pass --remote", url)
	}
	host, port, _, err := parseSSHRemote(url)
	if err != nil {
		return nil, fmt.Errorf("cannot read the instance roster: %w", err)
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

// runRoster runs `vole-roster` on the instance. The ssh command mirrors the one
// the push uses — GIT_SSH_COMMAND, then VOLE_SSH_COMMAND — so a key that makes
// the push work also reads the roster.
func runRoster(host, port string) (string, error) {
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
	args = append(args, host, "vole-roster")

	cmd := exec.Command(base[0], args...)
	var out, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		// A refusal is written to the channel by the server, so the useful reason
		// is on stdout with a "vole:" prefix; ssh's own complaints are on stderr.
		if reason, ok := strings.CutPrefix(strings.TrimSpace(out.String()), "vole:"); ok {
			return "", fmt.Errorf("cannot read the instance roster: %s", strings.TrimSpace(reason))
		}
		return "", fmt.Errorf("cannot read the instance roster from %s: %w: %s", host,
			err, strings.TrimSpace(stderr.String()))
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

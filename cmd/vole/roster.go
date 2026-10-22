package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// roster is the client's read of the instance's user roster.
//
// The roster lives in git (system.git), so a client that can clone a repository
// can also read who its accounts are — no server endpoint, no extra credentials.
// The CLI uses it to turn a name typed on the command line into the account id
// that ACL entries and approvals actually store.
type roster struct {
	byName map[string]string // active name -> id
	byID   map[string]string // id -> current name
}

const rosterRef = "refs/remotes/vole-system/main"

// loadRoster fetches the system repository into this clone and parses it.
func loadRoster(gitDir, remote string) (*roster, error) {
	url, err := systemURL(gitDir, remote)
	if err != nil {
		return nil, err
	}
	if err := gitRun(gitDir, "fetch", "--quiet", url, "+refs/heads/main:"+rosterRef); err != nil {
		return nil, fmt.Errorf("cannot read the instance roster from %s: %w", url, err)
	}
	out, err := gitOut(gitDir, "ls-tree", "-r", "--name-only", rosterRef)
	if err != nil {
		return nil, err
	}
	r := &roster{byName: map[string]string{}, byID: map[string]string{}}
	for _, p := range strings.Split(strings.TrimSpace(out), "\n") {
		if !strings.HasPrefix(p, "users/") || !strings.HasSuffix(p, "/meta.json") {
			continue
		}
		accountID := strings.TrimSuffix(strings.TrimPrefix(p, "users/"), "/meta.json")
		raw, err := gitOut(gitDir, "show", rosterRef+":"+p)
		if err != nil {
			return nil, err
		}
		var m struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, fmt.Errorf("roster: %s: %w", p, err)
		}
		if m.Status != "" && m.Status != "active" {
			continue
		}
		r.byName[m.Name] = accountID
		r.byID[accountID] = m.Name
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

// systemURL derives the instance's system repository from the origin remote:
// the roster sits beside the repositories it serves.
func systemURL(gitDir, remote string) (string, error) {
	raw, err := gitOut(gitDir, "remote", "get-url", remote)
	if err != nil {
		return "", fmt.Errorf("no remote named %q; pass --remote or add one", remote)
	}
	u := strings.TrimSpace(raw)
	cut := -1
	for _, sep := range []byte{'/', ':'} {
		if i := strings.LastIndexByte(u, sep); i > cut {
			cut = i
		}
	}
	if cut < 0 {
		return "", fmt.Errorf("cannot derive the system repository from remote %q", u)
	}
	// Keep scp-style (git@host:path) and URL-style (ssh://host:port/path) shapes.
	if strings.HasPrefix(u, "ssh://") || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return strings.TrimSuffix(u[:cut+1], "/") + "/system.git", nil
	}
	return u[:cut+1] + "system.git", nil
}

func gitRun(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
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

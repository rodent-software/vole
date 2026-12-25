package client

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// AdminExitError is a remote admin command that exited non-zero. It carries the
// code so the CLI can preserve a usage error instead of turning everything into
// exit 1.
type AdminExitError struct{ Code int }

func (e *AdminExitError) Error() string {
	return fmt.Sprintf("remote admin command exited with status %d", e.Code)
}

// ExitCode lets main preserve the remote command's status without printing a
// second error over the one the server already wrote.
func (e *AdminExitError) ExitCode() int { return e.Code }

// AdminTarget turns a Git remote name or an SSH URL into the host and port the
// admin command should connect to. Unlike a Git remote, an admin URL may name
// only the instance: there is no repository path when you are creating one.
func AdminTarget(gitDir, remote string) (host, port string, err error) {
	if remote == "" {
		remote = "origin"
	}
	target, err := RemoteURL(gitDir, remote)
	if err != nil {
		return "", "", err
	}
	return ParseSSHServer(target)
}

// ParseSSHServer is ParseSSHRemote without the repository requirement. It
// accepts ssh://user@host:port[/path] and git's scp-like user@host:path form.
func ParseSSHServer(remote string) (host, port string, err error) {
	if !strings.Contains(remote, "://") {
		i := strings.Index(remote, ":")
		if i < 0 {
			return "", "", fmt.Errorf("%q is not an SSH address", remote)
		}
		host = remote[:i]
		if host == "" {
			return "", "", fmt.Errorf("%q has no host", remote)
		}
		return host, "", nil
	}
	u, err := url.Parse(remote)
	if err != nil {
		return "", "", fmt.Errorf("%q is not a URL: %w", remote, err)
	}
	if u.Scheme != "ssh" {
		return "", "", fmt.Errorf("%q is not an SSH URL", remote)
	}
	if u.Hostname() == "" {
		return "", "", fmt.Errorf("%q has no host", remote)
	}
	user := u.User.Username()
	if user == "" {
		user = "git"
	}
	return user + "@" + u.Hostname(), u.Port(), nil
}

// RunAdmin runs one `vole-admin` command over SSH. Output goes straight to the
// terminal; the server decides whether that output is human-readable text or
// JSON, based on jsonOut.
func RunAdmin(host, port string, args []string, jsonOut bool, stdin io.Reader) error {
	remoteArgs := []string{"vole-admin"}
	if jsonOut {
		remoteArgs = append(remoteArgs, "--json")
	}
	remoteArgs = append(remoteArgs, args...)
	quoted := make([]string, len(remoteArgs))
	for i, arg := range remoteArgs {
		quoted[i] = quoteSSHArg(arg)
	}
	cmd := SSHCommand(host, port, strings.Join(quoted, " "))
	cmd.Stdin = stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return &AdminExitError{Code: ee.ExitCode()}
		}
		return err
	}
	return nil
}

// quoteSSHArg quotes one argument for the server's exec command parser. The
// server does not use a shell, so this only has to survive splitCommand.
func quoteSSHArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r == '\\' || r == '"' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

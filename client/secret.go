package client

// Repository secrets over the instance's SSH verb.
//
// The values live in the instance's own store, not in a clone, so every question
// about them is a question for the server: the CLI sends `vole-secret` and the
// server checks the maintainer capability and records the read. The value of a
// `set` travels on stdin, never in the command line, because the exec line is
// visible to every process on both hosts and the instance records the command it
// ran.

import (
	"fmt"
	"strings"
)

// SetSecret stores a value and returns the server's one-line answer.
func SetSecret(gitDir, remote, repoName, name string, value []byte) (string, error) {
	host, port, verb, err := secretTarget(gitDir, remote, "set", repoName, name)
	if err != nil {
		return "", err
	}
	return runSSH(host, port, verb, strings.NewReader(string(value)))
}

// GetSecret returns a stored value exactly as it was written, with nothing
// appended. A caller that redirects it to a file gets the bytes that were stored.
func GetSecret(gitDir, remote, repoName, name string) (string, error) {
	host, port, verb, err := secretTarget(gitDir, remote, "get", repoName, name)
	if err != nil {
		return "", err
	}
	return runSSH(host, port, verb, nil)
}

// ListSecrets returns the instance's rendering of a repository's secret names,
// versions and read times. It never includes a value.
func ListSecrets(gitDir, remote, repoName string) (string, error) {
	host, port, verb, err := secretTarget(gitDir, remote, "list", repoName, "")
	if err != nil {
		return "", err
	}
	return runSSH(host, port, verb, nil)
}

// RemoveSecret forgets one value and returns the server's one-line answer.
func RemoveSecret(gitDir, remote, repoName, name string) (string, error) {
	host, port, verb, err := secretTarget(gitDir, remote, "rm", repoName, name)
	if err != nil {
		return "", err
	}
	return runSSH(host, port, verb, nil)
}

// secretTarget resolves the instance from the remote and names the repository on
// it. The remote supplies the host and port; the repository is an argument, so a
// maintainer of two repositories can manage either from one clone, and the server
// checks the capability for the repository that was named.
func secretTarget(gitDir, remote, op, repoName, name string) (host, port, verb string, err error) {
	if remote == "" {
		// A developer's clone already names the instance they push to, so the
		// default is the remote they would push to as well.
		remote = "origin"
	}
	host, port, _, err = SSHTarget(gitDir, remote)
	if err != nil {
		return "", "", "", err
	}
	if !validRepoArgument(repoName) {
		return "", "", "", fmt.Errorf("%q is not a repository name", repoName)
	}
	args := []string{"vole-secret", op, "/" + repoName + ".git"}
	if name != "" {
		args = append(args, name)
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteSSHArg(arg)
	}
	return host, port, strings.Join(quoted, " "), nil
}

// validRepoArgument is the cheap shape check: the instance's own name rule is the
// authority, and it reports the problem in the server's words.
func validRepoArgument(name string) bool {
	return name != "" && !strings.ContainsAny(name, "/\\ \t\n\x00") && !strings.Contains(name, "..")
}

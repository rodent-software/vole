package agent

// The environment a job acting as a bot gets.
//
// The credential is a file in the run directory, and git and the `vole` CLI both
// already honour an ssh command, so a step needs no special handling: `git push` and
// `vole issue comment` authenticate as the account because the environment points at
// the key. The names are reserved in the workflow format, so a workflow cannot
// replace them.

import (
	"fmt"
	"net/url"
	"strings"

	"rodent.software/vole/ci"
)

// RunCredentialPath is where the key is written inside the job's container.
const RunCredentialPath = "/run/vole/id_bot"

// RunKnownHostsPath is where the instance's host key is written.
const RunKnownHostsPath = "/run/vole/known_hosts"

// withCredentialEnv returns a copy of the job's environment with the variables that
// point git and the CLI at the run credential. It copies rather than editing the
// pinned map, which belongs to the run record.
func withCredentialEnv(env map[string]string, remote string, job *runnerJob) (map[string]string, error) {
	sshCommand, err := credentialSSHCommand(remote, job.Platform)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(env)+5)
	for name, value := range env {
		out[name] = value
	}
	out["VOLE_RUN_ID"] = job.ID
	out["VOLE_REPO"] = job.Repo
	out["VOLE_SSH_COMMAND"] = sshCommand
	out["GIT_SSH_COMMAND"] = sshCommand
	out["VOLE_KNOWN_HOSTS"] = ci.PathsFor(job.Platform).KnownHosts
	return out, nil
}

// credentialSSHCommand pins the key and the known_hosts file. IdentitiesOnly keeps
// ssh from offering an agent key that happens to be in the container, so the run
// credential is the only identity a step can present.
func credentialSSHCommand(remote, platform string) (string, error) {
	if _, _, err := splitRemote(remote); err != nil {
		return "", err
	}
	paths := ci.PathsFor(platform)
	// Git for Windows invokes ssh through an MSYS shell, where a backslash is an
	// escape. Forward-slash drive paths are accepted by Windows OpenSSH and keep
	// the command intact.
	key := strings.ReplaceAll(paths.Credential, `\`, "/")
	knownHosts := strings.ReplaceAll(paths.KnownHosts, `\`, "/")
	return "ssh -i " + key + " -o IdentitiesOnly=yes -o UserKnownHostsFile=" + knownHosts, nil
}

// knownHostsLine is the entry that lets the job verify the instance it pushes to.
// OpenSSH brackets a host whose port is not the default.
func knownHostsLine(remote, hostKey string) (string, error) {
	host, port, err := splitRemote(remote)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(hostKey) == "" {
		return "", fmt.Errorf("the instance sent no host key with the job, so the credential has nothing to verify it against")
	}
	if port == "" || port == "22" {
		return host + " " + strings.TrimSpace(hostKey) + "\n", nil
	}
	return "[" + host + "]:" + port + " " + strings.TrimSpace(hostKey) + "\n", nil
}

func splitRemote(remote string) (host, port string, err error) {
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "ssh" || u.Hostname() == "" {
		return "", "", fmt.Errorf("%q is not an ssh URL, so the job cannot be told how to reach the instance", remote)
	}
	return u.Hostname(), u.Port(), nil
}

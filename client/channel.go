package client

// Release channels over the instance's SSH verb.
//
// A channel is server-side state, not a metadata file: the CLI asks the instance
// it pushes to. The server resolves the repository role, validates the annotated
// tag, writes the channel database, and records the move in the audit log.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Channel is one server-side release alias.
type Channel struct {
	Name          string    `json:"name"`
	Release       string    `json:"release"`
	ReleaseObject string    `json:"release_object"`
	UpdatedBy     string    `json:"updated_by"`
	UpdatedAt     time.Time `json:"updated_at"`
	Description   string    `json:"description"`
	Dangling      bool      `json:"dangling"`
}

// channelCommand resolves the instance and repository for a channel verb and
// builds the command line the server parses.
func channelCommand(gitDir, remote, op string, extra ...string) (host, port, command string, err error) {
	if strings.TrimSpace(remote) == "" {
		remote = "origin"
	}
	host, port, path, err := SSHTarget(gitDir, remote)
	if err != nil {
		return "", "", "", err
	}
	if RepoNameFromPath(path) == "" {
		return "", "", "", fmt.Errorf("%s does not name a repository", remote)
	}
	args := append([]string{"vole-channel", op, path}, extra...)
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteSSHArg(arg)
	}
	return host, port, strings.Join(quoted, " "), nil
}

// SetChannel points a channel at an annotated tag. The description is sent on
// stdin so it never becomes part of a command line or the audit log.
func SetChannel(gitDir, remote, name, tag, description string) (string, error) {
	host, port, command, err := channelCommand(gitDir, remote, "set", name, tag)
	if err != nil {
		return "", err
	}
	out, err := runSSH(host, port, command, strings.NewReader(description))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ClearChannel removes a channel pointer.
func ClearChannel(gitDir, remote, name string) (string, error) {
	host, port, command, err := channelCommand(gitDir, remote, "clear", name)
	if err != nil {
		return "", err
	}
	out, err := runSSH(host, port, command, nil)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ListChannels reads the repository's channels. The server answers JSON so a
// description containing a tab or newline survives the wire.
func ListChannels(gitDir, remote string) ([]Channel, error) {
	host, port, command, err := channelCommand(gitDir, remote, "list")
	if err != nil {
		return nil, err
	}
	out, err := runSSH(host, port, command, nil)
	if err != nil {
		return nil, err
	}
	var list []Channel
	if strings.TrimSpace(out) == "" {
		return list, nil
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, fmt.Errorf("read channels: %w", err)
	}
	return list, nil
}

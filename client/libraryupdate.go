package client

import (
	"fmt"
	"strings"
)

// LibraryConsumer is one declared, permitted consumer path for a library.
type LibraryConsumer struct {
	Repo string
	Path string
}

// LibraryConsumers lists the repositories and paths whose base branch declares
// library may propose pin updates. The server filters to repositories the
// caller can read, so private consumers are not disclosed to unrelated accounts.
func LibraryConsumers(gitDir, remote, library string) ([]LibraryConsumer, error) {
	if strings.TrimSpace(library) == "" {
		return nil, fmt.Errorf("a library repository name is required")
	}
	host, port, _, err := SSHTarget(gitDir, remote)
	if err != nil {
		return nil, err
	}
	out, err := RunSSH(host, port, "vole-library-consumers "+quoteSSHArg(library+".git"))
	if err != nil {
		return nil, err
	}
	var consumers []LibraryConsumer
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		repo, path, ok := strings.Cut(line, "\t")
		if !ok || repo == "" || path == "" {
			return nil, fmt.Errorf("the instance answered with an unreadable consumer line %q", line)
		}
		consumers = append(consumers, LibraryConsumer{Repo: repo, Path: path})
	}
	return consumers, nil
}

// ProposeLibraryPinUpdate asks the instance to create a contributor branch and
// change request in consumer that moves library job definition pins in path to
// commit. The description travels on stdin so it never appears on the exec line.
func ProposeLibraryPinUpdate(gitDir, remote, library, consumer, path, commit, title, body string, closes []string) (string, error) {
	if strings.TrimSpace(library) == "" {
		return "", fmt.Errorf("a library repository name is required")
	}
	if strings.TrimSpace(consumer) == "" {
		return "", fmt.Errorf("a consumer repository name is required")
	}
	host, port, _, err := SSHTarget(gitDir, remote)
	if err != nil {
		return "", err
	}
	closesArg := "-"
	if len(closes) > 0 {
		closesArg = strings.Join(closes, ",")
	}
	args := []string{
		"vole-library-pin-update",
		library + ".git",
		consumer + ".git",
		path,
		commit,
		title,
		closesArg,
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteSSHArg(arg)
	}
	out, err := runSSH(host, port, strings.Join(quoted, " "), strings.NewReader(body))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

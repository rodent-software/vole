package ssh

// A repository's secrets over SSH.
//
//	vole-secret list <repository>
//	vole-secret get  <repository> <name>
//	vole-secret set  <repository> <name>   (the value is the whole of stdin)
//	vole-secret rm   <repository> <name>
//
// The value travels on stdin and never in the command line: an exec line is
// visible to every process on both hosts, and the instance records the command it
// ran. What comes back is the value and nothing else, so `vole secret get` can be
// redirected without stripping a banner first.
//
// The capability is the maintainer one: the accounts that can approve work,
// manage releases and allow CI are the accounts that own the credentials the
// repository's jobs use.

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/forge/secret"
)

// maxSecretInput bounds what `set` will read from the client. It is one
// NAME=value entry plus room for a name, which is the most a value can be; a
// larger body is refused before it reaches the store.
const maxSecretInput = secret.MaxEntryBytes + 64

func (s *Server) serveSecret(ch xssh.Channel, argv []string, user string) int {
	if len(argv) < 3 {
		fmt.Fprint(ch, "vole: usage: vole-secret list <repository>\n"+
			"vole:        vole-secret get|set|rm <repository> <name>\n")
		return 129
	}
	op := argv[1]
	name, ok := repoName(argv[2])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	if s.cfg.Instance == nil || s.cfg.Instance.Secrets == nil {
		fmt.Fprint(ch, "vole: this instance has no secret store\n")
		return 1
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	acl, err := m.ACL()
	if err != nil || acl == nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", name)
		return 1
	}
	if !acl.CanTriage(user) {
		fmt.Fprintf(ch, "vole: %s may not manage secrets in %s\n", user, name)
		return 1
	}
	store := s.cfg.Instance.Secrets

	if op == "list" {
		infos, err := store.List(m.ID)
		if err != nil {
			fmt.Fprintf(ch, "vole: %v\n", err)
			return 1
		}
		if len(infos) == 0 {
			fmt.Fprintf(ch, "no secrets are stored for %s\n", name)
			return 0
		}
		for _, info := range infos {
			fmt.Fprintf(ch, "%-32s v%-3d %s\n", info.Name, info.Version, secretDetail(info))
		}
		return 0
	}

	if len(argv) < 4 {
		fmt.Fprintf(ch, "vole: usage: vole-secret %s <repository> <name>\n", op)
		return 129
	}
	secretName := strings.TrimSpace(argv[3])
	if err := secret.ValidateName(secretName); err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}

	switch op {
	case "get":
		value, _, err := store.Read(m.ID, secretName, user, "cli")
		if err != nil {
			fmt.Fprintf(ch, "vole: %v\n", secretProblem(err, secretName, name))
			return 1
		}
		// The value is the whole answer, with nothing appended: a caller that
		// redirects it to a file must get the bytes that were stored.
		fmt.Fprint(ch, value)
		return 0

	case "set":
		body, err := io.ReadAll(io.LimitReader(ch, maxSecretInput+1))
		if err != nil {
			fmt.Fprintf(ch, "vole: %v\n", err)
			return 1
		}
		if len(body) > maxSecretInput {
			fmt.Fprintf(ch, "vole: %s is larger than one environment variable can hold (%d bytes)\n",
				secretName, secret.MaxEntryBytes)
			return 1
		}
		version, err := store.Set(m.ID, secretName, string(body), user)
		if err != nil {
			fmt.Fprintf(ch, "vole: %v\n", err)
			return 1
		}
		fmt.Fprintf(ch, "saved %s v%d for %s\n", secretName, version, name)
		return 0

	case "rm":
		if err := store.Delete(m.ID, secretName, user); err != nil {
			fmt.Fprintf(ch, "vole: %v\n", secretProblem(err, secretName, name))
			return 1
		}
		fmt.Fprintf(ch, "deleted %s from %s\n", secretName, name)
		return 0
	}
	fmt.Fprintf(ch, "vole: %s is not a secret command\n", op)
	return 129
}

// secretDetail says what a list line is about: which version this is, who wrote
// it, and whether anybody has read it.
func secretDetail(info secret.Info) string {
	read := "never read"
	if !info.LastRead.IsZero() {
		read = "last read " + info.LastRead.Format(time.RFC3339)
	}
	return fmt.Sprintf("updated %s by %s, %s", info.Updated.Format("2006-01-02 15:04"), info.UpdatedBy, read)
}

// secretProblem turns the store's two refusals into the sentence a person needed:
// a missing name is about this repository, and everything else is passed through.
func secretProblem(err error, secretName, repoName string) string {
	if errors.Is(err, secret.ErrNotFound) {
		return fmt.Sprintf("%s has no secret %s", repoName, secretName)
	}
	return err.Error()
}

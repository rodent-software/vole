package ssh

import (
	"fmt"
	"io"

	"github.com/rodent-software/vole/forge/access"
)

// serveWhoAmI answers the identity query. Without a repository it is the account
// name and the public URL, as it has always been. With one it also reports the
// account's effective role there, after applying the same private-repository rule
// as a fetch: a repository the account cannot read is reported as not found, not
// as a role.
func (s *Server) serveWhoAmI(ch io.Writer, user, repoArg string) int {
	if repoArg == "" {
		fmt.Fprintf(ch, "%s\t%s\n", user, s.cfg.PublicURL)
		return 0
	}
	name, ok := repoName(repoArg)
	if !ok {
		fmt.Fprintln(ch, "vole: invalid repository path")
		return 1
	}
	m, err := s.cfg.Repos.Meta(name)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", name)
		return 1
	}
	a, err := m.ACL()
	if err != nil {
		s.cfg.Log.Warn("ssh: cannot read access rules", "user", user, "repo", name, "err", err)
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", name)
		return 1
	}
	var admin bool
	if s.cfg.Identity != nil {
		admin = s.cfg.Identity.IsAdmin(user)
	}
	effective := a.EffectiveRole(user, admin)
	if !a.Public() && !effective.AtLeast(access.Read) {
		fmt.Fprintf(ch, "vole: repository %q not found\n", name)
		return 1
	}
	fmt.Fprintf(ch, "%s\t%s\t%s\n", user, s.cfg.PublicURL, effective)
	return 0
}

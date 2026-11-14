package ssh

// Release channels over the SSH verb.
//
//	vole-channel list  <repository>
//	vole-channel set   <repository> <name> <tag>    (description on stdin)
//	vole-channel clear <repository> <name>
//
// The channel store is server-side source state, so the CLI asks the instance
// over the same key it pushes with. The verbs re-check the repository role:
// listing is a read capability, moving a channel is maintainer work. A move is
// recorded in the audit log before the row is written.

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/internal/audit"
)

type channelLine struct {
	Name          string    `json:"name"`
	Release       string    `json:"release"`
	ReleaseObject string    `json:"release_object"`
	UpdatedBy     string    `json:"updated_by"`
	UpdatedAt     time.Time `json:"updated_at"`
	Description   string    `json:"description"`
	Dangling      bool      `json:"dangling"`
}

func (s *Server) serveChannel(ch xssh.Channel, argv []string, user string) int {
	if s.cfg.Channels == nil {
		fmt.Fprint(ch, "vole: this instance has no channel store\n")
		return 1
	}
	if len(argv) < 3 {
		fmt.Fprint(ch, "vole: usage: vole-channel list|set|clear <repository> [<name> <tag>]\n")
		return 129
	}
	op := argv[1]
	repo, ok := repoName(argv[2])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	m, err := s.cfg.Repos.Open(repo)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", repo)
		return 1
	}
	a, err := m.ACL()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", repo)
		return 1
	}
	role := a.EffectiveRole(user, s.cfg.Identity != nil && s.cfg.Identity.IsAdmin(user))

	switch op {
	case "list":
		if len(argv) != 3 {
			fmt.Fprint(ch, "vole: usage: vole-channel list <repository>\n")
			return 129
		}
		if !role.AtLeast(access.Read) {
			fmt.Fprintf(ch, "vole: %s may not read channels in %s\n", user, repo)
			return 1
		}
		list, err := s.cfg.Channels.List(m.ID)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot read channels: %v\n", err)
			return 1
		}
		lines := make([]channelLine, 0, len(list))
		for _, ch := range list {
			lines = append(lines, channelLine{
				Name:          ch.Name,
				Release:       ch.Release,
				ReleaseObject: ch.ReleaseObject,
				UpdatedBy:     ch.UpdatedBy,
				UpdatedAt:     ch.UpdatedAt,
				Description:   ch.Description,
				Dangling:      !channelTargetOK(m.Git(), ch),
			})
		}
		if err := json.NewEncoder(ch).Encode(lines); err != nil {
			fmt.Fprintf(ch, "vole: cannot write the channel list: %v\n", err)
			return 1
		}
		return 0

	case "set":
		if len(argv) != 5 {
			fmt.Fprint(ch, "vole: usage: vole-channel set <repository> <name> <tag>\n")
			return 129
		}
		if !role.AtLeast(access.Maintain) {
			fmt.Fprintf(ch, "vole: moving a release channel requires maintain access (role: %s)\n", role)
			return 1
		}
		name := argv[3]
		if err := channel.ValidName(name); err != nil {
			fmt.Fprintf(ch, "vole: %v\n", err)
			return 129
		}
		tag := argv[4]
		t, err := m.Git().Tag(tag)
		if err != nil {
			fmt.Fprintf(ch, "vole: no tag %s in %s\n", tag, repo)
			return 1
		}
		if !t.Annotated {
			fmt.Fprintf(ch, "vole: %s is a lightweight tag; a channel names an annotated release\n", tag)
			return 1
		}
		description, err := io.ReadAll(io.LimitReader(ch, channel.MaxDescription+1))
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot read the channel description: %v\n", err)
			return 1
		}
		if len(description) > channel.MaxDescription {
			fmt.Fprintf(ch, "vole: the channel description is larger than %d bytes\n", channel.MaxDescription)
			return 129
		}
		if err := audit.Append(s.cfg.AuditPath, audit.Record{
			Action:  "channel.set",
			Actor:   user,
			Subject: repo,
			Detail:  name + " -> " + tag,
		}); err != nil {
			fmt.Fprintf(ch, "vole: cannot record the channel move, refusing it: %v\n", err)
			return 1
		}
		if err := s.cfg.Channels.Set(m.ID, channel.Channel{
			Name:          name,
			Release:       tag,
			ReleaseObject: t.OID,
			UpdatedBy:     user,
			UpdatedAt:     time.Now().UTC(),
			Description:   string(description),
		}); err != nil {
			fmt.Fprintf(ch, "vole: %v\n", err)
			return 1
		}
		fmt.Fprintf(ch, "channel %s -> %s\n", name, tag)
		return 0

	case "clear":
		if len(argv) != 4 {
			fmt.Fprint(ch, "vole: usage: vole-channel clear <repository> <name>\n")
			return 129
		}
		if !role.AtLeast(access.Maintain) {
			fmt.Fprintf(ch, "vole: moving a release channel requires maintain access (role: %s)\n", role)
			return 1
		}
		name := argv[3]
		if err := channel.ValidName(name); err != nil {
			fmt.Fprintf(ch, "vole: %v\n", err)
			return 129
		}
		if _, found, err := s.cfg.Channels.Get(m.ID, name); err != nil {
			fmt.Fprintf(ch, "vole: cannot read the channel: %v\n", err)
			return 1
		} else if !found {
			fmt.Fprintf(ch, "vole: no channel %s\n", name)
			return 1
		}
		if err := audit.Append(s.cfg.AuditPath, audit.Record{
			Action:  "channel.clear",
			Actor:   user,
			Subject: repo,
			Detail:  name,
		}); err != nil {
			fmt.Fprintf(ch, "vole: cannot record the channel change, refusing it: %v\n", err)
			return 1
		}
		if _, err := s.cfg.Channels.Clear(m.ID, name); err != nil {
			fmt.Fprintf(ch, "vole: %v\n", err)
			return 1
		}
		fmt.Fprintf(ch, "cleared channel %s\n", name)
		return 0
	}
	fmt.Fprintf(ch, "vole: unknown channel command %q; use list, set, or clear\n", op)
	return 129
}

// channelTargetOK is the server's dangling check: an annotated tag whose object
// id is still the one the row recorded.
func channelTargetOK(g *git.Repo, ch channel.Channel) bool {
	t, err := g.Tag(ch.Release)
	return err == nil && t.Annotated && strings.EqualFold(t.OID, ch.ReleaseObject)
}

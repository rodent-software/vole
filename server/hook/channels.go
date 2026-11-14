package hook

// Channel moves are privileged: a channel is what a client follows, so pointing
// it at a different release changes every download under that name. The pointer
// itself is a metadata file, which contributors may write for issues; this is the
// path-level rule that keeps a contributor from moving stable.

import (
	"fmt"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/metadata"
)

// changedChannels lists the channel files a metadata push adds, changes, or
// deletes. A new metadata branch is all additions, so it is read from the tree
// rather than diffed against the empty tree.
func changedChannels(g *git.Repo, c change) (map[string]string, error) {
	if c.ref != metadata.Ref || c.new == "" || c.new == git.ZeroSHA {
		return nil, nil
	}
	if c.old == "" || c.old == git.ZeroSHA {
		entries, err := g.LsTreeR(c.new)
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for _, e := range entries {
			if strings.HasPrefix(e.Name, metadata.ChannelsDir+"/") {
				out[e.Name] = "A"
			}
		}
		return out, nil
	}
	return g.DiffStatusPaths(c.old, c.new, metadata.ChannelsDir)
}

// channelFindings enforces the role and records the move. A malformed channel
// file is left to the metadata validator; this only needs enough of it to make
// the audit entry useful.
func channelFindings(g *git.Repo, c change, role access.Role, actor, repo, auditPath string) []string {
	changes, err := changedChannels(g, c)
	if err != nil {
		return []string{fmt.Sprintf("%s: cannot check channel changes: %v", c.ref, err)}
	}
	if len(changes) == 0 {
		return nil
	}
	if !role.AtLeast(access.Maintain) {
		return []string{fmt.Sprintf(
			"%s: moving a release channel requires maintain access (role: %s)", c.ref, role)}
	}
	paths := make([]string, 0, len(changes))
	for path := range changes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var problems []string
	for _, path := range paths {
		name, validName := metadata.ChannelNameFromPath(path)
		action := "channel.set"
		detail := path
		if changes[path] == "D" {
			action = "channel.clear"
			if validName {
				detail = name
			}
		} else if validName {
			if raw, err := g.BlobAt(c.new, path); err == nil {
				if ch, err := metadata.ParseChannel(name, raw); err == nil {
					detail = name + " -> " + ch.Release
				}
			}
		}
		if err := auditLine(auditPath, audit.Record{
			Action:  action,
			Actor:   actor,
			Subject: repo,
			Detail:  detail,
		}); err != nil {
			problems = append(problems, fmt.Sprintf(
				"%s: cannot record the channel change, refusing it: %v", c.ref, err))
		}
	}
	return problems
}

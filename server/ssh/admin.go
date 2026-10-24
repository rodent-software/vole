package ssh

// Remote administration over SSH. The command grammar is fixed; nothing here
// goes through a shell. Authorization is the account id from the SSH handshake,
// and every successful or rejected command is recorded with that identity.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/repo"
)

const maxAdminKeyBytes = 1 << 20

type adminResponse struct {
	OK    bool        `json:"ok"`
	Data  any         `json:"data,omitempty"`
	Error *adminError `json:"error,omitempty"`
}

type adminError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type adminUsageError struct{ msg string }

func (e *adminUsageError) Error() string { return e.msg }

type adminRender func(stdout, stderr io.Writer)

// serveAdmin runs one `vole-admin` command and returns the process exit code.
func (s *Server) serveAdmin(ch xssh.Channel, argv []string, user, accountID, remote string) int {
	jsonOut, args, err := splitAdminJSON(argv)
	if err != nil {
		return s.adminError(ch, jsonOut, "usage", err, user, accountID, remote)
	}
	if !s.cfg.Identity.IsAdmin(accountID) {
		return s.adminError(ch, jsonOut, "permission_denied",
			fmt.Errorf("instance admin required for %s", user), user, accountID, remote)
	}
	if s.cfg.Instance == nil {
		return s.adminError(ch, jsonOut, "unavailable",
			errors.New("admin API is not wired into this server"), user, accountID, remote)
	}
	if len(args) < 2 {
		return s.adminError(ch, jsonOut, "usage", &adminUsageError{msg: "usage: vole-admin <resource> <action> [args]"},
			user, accountID, remote)
	}

	data, render, err := s.runAdmin(args, user, ch)
	if err != nil {
		return s.adminError(ch, jsonOut, "failed", err, user, accountID, remote)
	}
	if jsonOut {
		_ = json.NewEncoder(ch).Encode(adminResponse{OK: true, Data: data})
	} else if render != nil {
		render(ch, ch.Stderr())
	}
	s.auditAdmin(user, accountID, remote, strings.Join(args, " ")+" ok")
	return 0
}

func (s *Server) adminError(ch xssh.Channel, jsonOut bool, code string, err error, user, accountID, remote string) int {
	exitCode := 1
	if _, ok := err.(*adminUsageError); ok {
		exitCode = 129
	}
	if jsonOut {
		_ = json.NewEncoder(ch).Encode(adminResponse{OK: false, Error: &adminError{Code: code, Message: err.Error()}})
	} else {
		fmt.Fprintf(ch.Stderr(), "vole: %v\n", err)
	}
	s.auditAdmin(user, accountID, remote, "failed: "+err.Error())
	return exitCode
}

func splitAdminJSON(argv []string) (jsonOut bool, rest []string, err error) {
	terminated := false
	for _, a := range argv {
		if terminated {
			rest = append(rest, a)
			continue
		}
		switch a {
		case "--":
			terminated = true
		case "--json":
			jsonOut = true
		default:
			rest = append(rest, a)
		}
	}
	return
}

func (s *Server) runAdmin(args []string, actor string, in io.Reader) (any, adminRender, error) {
	resource, action, rest := args[0], args[1], args[2:]
	switch resource {
	case "user":
		return s.adminUser(action, rest, actor, in)
	case "repo":
		return s.adminRepo(action, rest, actor)
	case "acl":
		return s.adminACL(action, rest, actor)
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown admin resource %q", resource)}
}

func (s *Server) adminUser(action string, args []string, actor string, in io.Reader) (any, adminRender, error) {
	switch action {
	case "list":
		all := s.cfg.Identity.All()
		data := make([]map[string]any, 0, len(all))
		for _, a := range all {
			data = append(data, userData(a))
		}
		return data, func(out, _ io.Writer) {
			if len(all) == 0 {
				fmt.Fprintln(out, "no users")
				return
			}
			for _, a := range all {
				role := ""
				if a.Admin {
					role = " admin"
				}
				display := a.Display
				if display == "" {
					display = "-"
				}
				fmt.Fprintf(out, "%-16s %s  %-24s %-8s%s keys=%d\n", a.Name, a.ID, display, a.Status, role, len(a.Keys))
				for _, k := range a.Keys {
					fmt.Fprintf(out, "  %s  %s %s\n", k.Fingerprint, k.Type, k.Comment)
				}
			}
		}, nil

	case "show":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user show <name|id>"}
		}
		a, err := s.cfg.Identity.Find(args[0])
		if err != nil {
			return nil, nil, err
		}
		return userData(a), func(out, _ io.Writer) {
			display := a.Display
			if display == "" {
				display = "-"
			}
			fmt.Fprintf(out, "name:    %s\ndisplay: %s\nid:      %s\nstatus:  %s\nadmin:   %t\ncreated: %s\n",
				a.Name, display, a.ID, a.Status, a.Admin, a.Created.Format(time.RFC3339))
			for _, k := range a.Keys {
				fmt.Fprintf(out, "key:     %s %s %s\n", k.Fingerprint, k.Type, k.Comment)
			}
		}, nil

	case "create":
		f, err := parseAdminFlags(args, adminFlagSpec{long: "no-key", boolean: true}, adminFlagSpec{long: "display"})
		if err != nil {
			return nil, nil, err
		}
		if len(f.rest) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user create [--no-key] [--display <label>] <name> (public key on stdin unless --no-key)"}
		}
		display := f.one("display")
		if f.has("no-key") {
			a, inv, err := s.cfg.Identity.CreateWithInvite(f.rest[0], display, actor, 0)
			if err != nil {
				return nil, nil, err
			}
			data := map[string]any{"account": userData(a), "invite": s.inviteData(inv)}
			return data, func(out, errOut io.Writer) {
				fmt.Fprintf(out, "%s\t%s\n", a.Name, a.ID)
				s.renderInvite(inv, out)
			}, nil
		}
		key, err := readAdminKey(in)
		if err != nil {
			return nil, nil, err
		}
		a, err := s.cfg.Identity.Create(f.rest[0], display, key, actor)
		if err != nil {
			return nil, nil, err
		}
		return userData(a), func(out, errOut io.Writer) {
			fmt.Fprintf(out, "%s\t%s\n", a.Name, a.ID)
			if len(a.Keys) > 0 {
				fmt.Fprintf(errOut, "key %s\n", a.Keys[0].Fingerprint)
			}
		}, nil

	case "invite":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user invite <name|id>"}
		}
		inv, err := s.cfg.Identity.Invite(args[0], actor, 0)
		if err != nil {
			return nil, nil, err
		}
		return s.inviteData(inv), func(out, _ io.Writer) {
			s.renderInvite(inv, out)
		}, nil

	case "credentials":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user credentials <name|id>"}
		}
		creds, err := s.cfg.Identity.Credentials(args[0])
		if err != nil {
			return nil, nil, err
		}
		data := make([]map[string]any, 0, len(creds))
		for _, c := range creds {
			data = append(data, map[string]any{
				"id": identity.CredentialIDString(c.ID), "label": c.Label,
				"created": c.Created, "last_used": c.LastUsed,
			})
		}
		return data, func(out, _ io.Writer) {
			if len(creds) == 0 {
				fmt.Fprintln(out, "no passkeys")
				return
			}
			for _, c := range creds {
				label := c.Label
				if label == "" {
					label = "passkey"
				}
				fmt.Fprintf(out, "%s  %-16s created %s\n", identity.CredentialIDString(c.ID), label, c.Created.Format(time.RFC3339))
			}
		}, nil

	case "rm-credential":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user rm-credential <name|id> <credential-id>"}
		}
		id, err := identity.ParseCredentialID(args[1])
		if err != nil {
			return nil, nil, err
		}
		if err := s.cfg.Identity.RemoveCredential(args[0], id, actor); err != nil {
			return nil, nil, err
		}
		return map[string]any{"credential": args[1]}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "revoked passkey %s\n", args[1])
		}, nil

	case "sessions":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user sessions <name|id>"}
		}
		a, err := s.cfg.Identity.Find(args[0])
		if err != nil {
			return nil, nil, err
		}
		if s.cfg.Instance == nil || s.cfg.Instance.Sessions == nil {
			return nil, nil, errors.New("session store is not wired into this server")
		}
		list, err := s.cfg.Instance.Sessions.List(a.ID)
		if err != nil {
			return nil, nil, err
		}
		return list, func(out, _ io.Writer) {
			if len(list) == 0 {
				fmt.Fprintf(out, "no sessions for %s\n", a.Name)
				return
			}
			for _, sess := range list {
				fmt.Fprintf(out, "created %s  last %s  expires %s  %s\n",
					sess.Created.Format(time.RFC3339), sess.LastSeen.Format(time.RFC3339),
					sess.Expires.Format(time.RFC3339), sess.UserAgent)
			}
		}, nil

	case "revoke-sessions":
		f, err := parseAdminFlags(args, adminFlagSpec{long: "all", boolean: true})
		if err != nil {
			return nil, nil, err
		}
		if s.cfg.Instance == nil || s.cfg.Instance.Sessions == nil {
			return nil, nil, errors.New("session store is not wired into this server")
		}
		if f.has("all") {
			if len(f.rest) != 0 {
				return nil, nil, &adminUsageError{msg: "usage: vole-admin user revoke-sessions [--all | <name|id>]"}
			}
			n, err := s.cfg.Instance.Sessions.RevokeAll()
			if err != nil {
				return nil, nil, err
			}
			return map[string]any{"revoked": n}, func(out, _ io.Writer) {
				fmt.Fprintf(out, "revoked %d session(s)\n", n)
			}, nil
		}
		if len(f.rest) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user revoke-sessions [--all | <name|id>]"}
		}
		a, err := s.cfg.Identity.Find(f.rest[0])
		if err != nil {
			return nil, nil, err
		}
		n, err := s.cfg.Instance.Sessions.RevokeAccount(a.ID)
		if err != nil {
			return nil, nil, err
		}
		return map[string]any{"revoked": n, "account": userData(a)}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "revoked %d session(s) for %s\n", n, a.Name)
		}, nil

	case "add-key":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user add-key <name|id>"}
		}
		key, err := readAdminKey(in)
		if err != nil {
			return nil, nil, err
		}
		fp, err := s.cfg.Identity.AddKey(args[0], key, actor)
		if err != nil {
			return nil, nil, err
		}
		a, _ := s.cfg.Identity.Find(args[0])
		data := map[string]any{"fingerprint": fp, "account": userData(a)}
		return data, func(out, _ io.Writer) {
			fmt.Fprintf(out, "added key %s for %s\n", fp, a.Name)
		}, nil

	case "rm-key":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user rm-key <name|id> <fingerprint>"}
		}
		if err := s.cfg.Identity.RemoveKey(args[0], args[1], actor); err != nil {
			return nil, nil, err
		}
		return map[string]any{"fingerprint": args[1]}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "revoked %s\n", args[1])
		}, nil

	case "rename":
		return nil, nil, &adminUsageError{msg: "account names are permanent; use vole-admin user display <name|id> <display-name>"}

	case "display":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user display <name|id> <display-name>"}
		}
		a, err := s.cfg.Identity.SetDisplay(args[0], args[1], actor)
		if err != nil {
			return nil, nil, err
		}
		return userData(a), func(out, _ io.Writer) {
			if a.Display == "" {
				fmt.Fprintf(out, "cleared the display name for %s; showing %s\n", a.Name, a.Name)
			} else {
				fmt.Fprintf(out, "%s now shows as %s\n", a.Name, a.Display)
			}
		}, nil

	case "retire", "rm", "delete":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user retire <name|id>"}
		}
		a, err := s.cfg.Identity.Retire(args[0], actor)
		if err != nil {
			return nil, nil, err
		}
		return userData(a), func(out, errOut io.Writer) {
			fmt.Fprintf(out, "retired %s\t%s\n", a.Name, a.ID)
			fmt.Fprintln(errOut, "keys stop working within 5s; the name is never reissued")
		}, nil

	case "backup":
		return nil, nil, &adminUsageError{msg: "user backup writes to the server's filesystem; run it locally"}

	case "grant-admin", "revoke-admin":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin user " + action + " <name|id>"}
		}
		a, err := s.cfg.Identity.SetAdmin(args[0], action == "grant-admin", actor)
		if err != nil {
			return nil, nil, err
		}
		return userData(a), func(out, _ io.Writer) {
			if action == "grant-admin" {
				fmt.Fprintf(out, "granted instance admin to %s\t%s\n", a.Name, a.ID)
			} else {
				fmt.Fprintf(out, "revoked instance admin from %s\t%s\n", a.Name, a.ID)
			}
		}, nil
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown user command %q", action)}
}

func (s *Server) adminRepo(action string, args []string, actor string) (any, adminRender, error) {
	switch action {
	case "list":
		repos, err := s.cfg.Instance.Repos.List()
		if err != nil {
			return nil, nil, err
		}
		data := make([]map[string]any, 0, len(repos))
		views := make([]*repo.Meta, 0, len(repos))
		for _, m := range repos {
			d, _, err := s.repoData(m)
			if err != nil {
				return nil, nil, err
			}
			data = append(data, d)
			views = append(views, m)
		}
		return data, func(out, _ io.Writer) {
			for _, d := range data {
				vis := "private"
				if d["public"].(bool) {
					vis = "public"
				}
				fmt.Fprintf(out, "%-32s id=%s principals=%d %s\n", d["name"], d["id"], d["principals"], vis)
			}
			if len(views) == 0 {
				fmt.Fprintln(out, "no repositories")
			}
		}, nil

	case "show":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin repo show <name>"}
		}
		m, err := s.cfg.Instance.Repos.Open(args[0])
		if err != nil {
			return nil, nil, fmt.Errorf("repository %q not found", args[0])
		}
		data, a, err := s.repoData(m)
		if err != nil {
			return nil, nil, err
		}
		return data, func(out, _ io.Writer) {
			vis := "private"
			if a.Can("", access.Read) {
				vis = "public"
			}
			fmt.Fprintf(out, "name:           %s\nid:             %s\nvisibility:     %s\ndefault branch: %s\ndescription:    %s\n",
				m.Name, m.ID, vis, m.DefaultBranch, m.Description)
		}, nil

	case "create":
		f, err := parseAdminFlags(args,
			adminFlagSpec{long: "owner", short: "o"},
			adminFlagSpec{long: "description", short: "d"})
		if err != nil {
			return nil, nil, err
		}
		if len(f.rest) != 1 || f.one("owner") == "" {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin repo create --owner <user> <name> [--description <text>]"}
		}
		owner, err := s.cfg.Identity.Find(f.one("owner"))
		if err != nil {
			return nil, nil, err
		}
		if !owner.Active() {
			return nil, nil, fmt.Errorf("owner %q is retired", owner.Name)
		}
		m, err := s.cfg.Instance.Repos.Create(f.rest[0], owner.ID, f.one("description"))
		if err != nil {
			return nil, nil, err
		}
		if err := s.cfg.Instance.Index.Upsert(m); err != nil {
			return nil, nil, err
		}
		data, _, err := s.repoData(m)
		if err != nil {
			return nil, nil, err
		}
		return data, func(out, errOut io.Writer) {
			fmt.Fprintf(out, "created %s (id %s)\n", m.Name, m.ID)
			fmt.Fprintf(errOut, "new repositories are private; publish with: vole admin acl default %s read\n", m.Name)
		}, nil

	case "rename":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin repo rename <old> <new>"}
		}
		if err := s.cfg.Instance.RenameRepo(args[0], args[1]); err != nil {
			return nil, nil, err
		}
		return map[string]any{"old": args[0], "name": args[1]}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "renamed %s -> %s\n", args[0], args[1])
		}, nil

	case "delete":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin repo delete <name>"}
		}
		if err := s.cfg.Instance.DeleteRepo(args[0]); err != nil {
			return nil, nil, err
		}
		return map[string]any{"name": args[0]}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "deleted %s\n", args[0])
		}, nil
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown repo command %q", action)}
}

func (s *Server) adminACL(action string, args []string, actor string) (any, adminRender, error) {
	if len(args) == 0 {
		return nil, nil, &adminUsageError{msg: "usage: vole-admin acl <show|set|default|protect|approvals|checks|runners> <repo> ..."}
	}
	repoName := args[0]
	m, err := s.cfg.Instance.Repos.Open(repoName)
	if err != nil {
		return nil, nil, fmt.Errorf("repository %q not found", repoName)
	}
	a, err := m.ACL()
	if err != nil {
		return nil, nil, err
	}
	finish := func() (any, adminRender, error) {
		if err := m.SetACL(a, actor); err != nil {
			return nil, nil, err
		}
		if err := s.cfg.Instance.Index.Upsert(m); err != nil {
			return nil, nil, err
		}
		return s.aclResult(m, a)
	}

	switch action {
	case "show":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl show <repo>"}
		}
		return s.aclResult(m, a)

	case "set":
		if len(args) != 3 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl set <repo> <user> <none|read|contributor|maintain|admin>"}
		}
		role, err := access.ParseRole(args[2])
		if err != nil {
			return nil, nil, err
		}
		account, err := s.cfg.Identity.Find(args[1])
		if err != nil {
			return nil, nil, err
		}
		if err := a.SetEntry(account.ID, role.String()); err != nil {
			return nil, nil, err
		}
		return finish()

	case "default":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl default <repo> <none|read|contributor|maintain|admin>"}
		}
		role, err := access.ParseRole(args[1])
		if err != nil {
			return nil, nil, err
		}
		a.Default = role.String()
		return finish()

	case "protect":
		if len(args) < 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl protect <repo> <ref-pattern>..."}
		}
		a.Protected = append([]string{}, args[1:]...)
		return finish()

	case "approvals":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl approvals <repo> <n>"}
		}
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 0 {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("%q is not a number of approvals", args[1])}
		}
		a.ApprovalsRequired = &n
		return finish()

	case "checks":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl checks <repo> <on|off>"}
		}
		switch strings.ToLower(args[1]) {
		case "on", "true", "yes", "1":
			v := true
			a.ChecksRequired = &v
		case "off", "false", "no", "0":
			v := false
			a.ChecksRequired = &v
		default:
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("%q is not on or off", args[1])}
		}
		return finish()

	case "runners":
		f, err := parseAdminFlags(args[1:],
			adminFlagSpec{long: "add", boolean: true},
			adminFlagSpec{long: "remove", boolean: true},
			adminFlagSpec{long: "clear", boolean: true})
		if err != nil {
			return nil, nil, err
		}
		names := f.rest
		edits := 0
		for _, b := range []string{"add", "remove", "clear"} {
			if f.has(b) {
				edits++
			}
		}
		if edits > 1 {
			return nil, nil, &adminUsageError{msg: "use one of --add, --remove or --clear"}
		}
		if len(names) == 0 && !f.has("clear") && !f.has("add") && !f.has("remove") {
			return s.aclResult(m, a)
		}
		var next []string
		resolve := func(name string) (string, error) {
			account, err := s.cfg.Identity.Find(name)
			if err != nil {
				return "", err
			}
			return account.ID, nil
		}
		switch {
		case f.has("clear"):
			if len(names) > 0 {
				return nil, nil, &adminUsageError{msg: "--clear takes no names"}
			}
		case f.has("add"), f.has("remove"):
			if len(names) == 0 {
				return nil, nil, &adminUsageError{msg: "--add and --remove need at least one account"}
			}
			next = append(next, a.Runners...)
			for _, name := range names {
				id, err := resolve(name)
				if err != nil {
					return nil, nil, err
				}
				if !f.has("remove") {
					next = append(next, id)
					continue
				}
				kept, found := next[:0], false
				for _, r := range next {
					if r == id {
						found = true
						continue
					}
					kept = append(kept, r)
				}
				if !found {
					return nil, nil, fmt.Errorf("%s is not a runner for %s", name, m.Name)
				}
				next = kept
			}
		default:
			for _, name := range names {
				id, err := resolve(name)
				if err != nil {
					return nil, nil, err
				}
				next = append(next, id)
			}
		}
		a.SetRunners(next)
		return finish()
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown acl command %q", action)}
}

func (s *Server) repoData(m *repo.Meta) (map[string]any, *access.ACL, error) {
	a, err := m.ACL()
	if err != nil {
		return nil, nil, err
	}
	return map[string]any{
		"id":             m.ID,
		"name":           m.Name,
		"description":    m.Description,
		"default_branch": m.DefaultBranch,
		"public":         a.Can("", access.Read),
		"principals":     len(a.Entries),
		"created":        m.Created,
	}, a, nil
}

func (s *Server) aclResult(m *repo.Meta, a *access.ACL) (any, adminRender, error) {
	entries := make([]map[string]string, 0, len(a.Entries))
	for _, principal := range a.Principals() {
		entries = append(entries, map[string]string{
			"id":      principal,
			"name":    s.cfg.Identity.Name(principal),
			"display": s.cfg.Identity.Label(principal),
			"role":    a.Entries[principal],
		})
	}
	runners := make([]map[string]string, 0, len(a.Runners))
	for _, runner := range a.Runners {
		runners = append(runners, map[string]string{
			"id":      runner,
			"name":    s.cfg.Identity.Name(runner),
			"display": s.cfg.Identity.Label(runner),
		})
	}
	data := map[string]any{
		"repo":               m.Name,
		"public":             a.Can("", access.Read),
		"default":            a.Default,
		"entries":            entries,
		"protected":          a.Protected,
		"approvals_required": a.RequiredApprovals(),
		"checks_required":    a.RequiresChecks(),
		"runners":            runners,
	}
	return data, func(out, _ io.Writer) {
		vis := "private"
		if a.Can("", access.Read) {
			vis = "public"
		}
		fmt.Fprintf(out, "repo:    %s (%s)\n", m.Name, vis)
		fmt.Fprintf(out, "default: %s\n", a.Default)
		for _, e := range entries {
			fmt.Fprintf(out, "  %-16s %-28s %s\n", e["display"], e["id"], e["role"])
		}
		if len(a.Protected) > 0 {
			fmt.Fprintf(out, "protected: %s\n", strings.Join(a.Protected, ", "))
		}
		fmt.Fprintf(out, "approvals: %d required on protected branches\n", a.RequiredApprovals())
		if a.RequiresChecks() {
			fmt.Fprintln(out, "checks: required on protected branches")
		} else {
			fmt.Fprintln(out, "checks: not required")
		}
		if len(a.Runners) == 0 {
			fmt.Fprintln(out, "runners: none named (admins may report CI results)")
			return
		}
		for _, r := range runners {
			fmt.Fprintf(out, "runner %-28s %s\n", r["id"], r["display"])
		}
		fmt.Fprintln(out, "(admins may also report CI results)")
	}, nil
}

func readAdminKey(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxAdminKeyBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxAdminKeyBytes {
		return "", fmt.Errorf("public key is larger than %d bytes", maxAdminKeyBytes)
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", errors.New("no public key on stdin")
	}
	return string(data), nil
}

func (s *Server) inviteData(inv *identity.Invite) map[string]any {
	url := ""
	if base := strings.TrimRight(s.cfg.PublicURL, "/"); base != "" {
		url = base + "/invite/" + inv.Token
	}
	return map[string]any{"token": inv.Token, "url": url, "expires": inv.Expires}
}

func (s *Server) renderInvite(inv *identity.Invite, out io.Writer) {
	if base := strings.TrimRight(s.cfg.PublicURL, "/"); base != "" {
		fmt.Fprintf(out, "enrollment: %s/invite/%s\n", base, inv.Token)
	} else {
		fmt.Fprintf(out, "enrollment token: %s (set public_url to print a link)\n", inv.Token)
	}
	fmt.Fprintf(out, "expires:    %s\n", inv.Expires.Format(time.RFC3339))
}

func userData(a *identity.Account) map[string]any {
	if a == nil {
		return nil
	}
	return map[string]any{
		"id":      a.ID,
		"name":    a.Name,
		"display": a.Display,
		"status":  a.Status,
		"admin":   a.Admin,
		"keys":    a.Keys,
		"created": a.Created,
	}
}

func (s *Server) auditAdmin(user, accountID, remote, detail string) {
	if s.cfg.AuditPath == "" {
		return
	}
	// A command argument may contain a newline or tab; keep it on one audit line.
	detail = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(detail)
	f, err := os.OpenFile(s.cfg.AuditPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s\tadmin\t%s\t%s\t%s\t%s\n",
		time.Now().UTC().Format(time.RFC3339), user, accountID, remote, detail)
}

// adminFlagSpec and parseAdminFlags are a small local flag parser for the
// server side. The client CLI already parsed its own flags; this parses only the
// flags that cross the SSH boundary.
type adminFlagSpec struct {
	long    string
	short   string
	boolean bool
}

type adminFlags struct {
	vals  map[string][]string
	bools map[string]bool
	rest  []string
}

func parseAdminFlags(args []string, specs ...adminFlagSpec) (*adminFlags, error) {
	f := &adminFlags{vals: map[string][]string{}, bools: map[string]bool{}}
	byLong := map[string]adminFlagSpec{}
	byShort := map[string]adminFlagSpec{}
	for _, s := range specs {
		byLong[s.long] = s
		if s.short != "" {
			byShort[s.short] = s
		}
	}
	terminated := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if terminated {
			f.rest = append(f.rest, a)
			continue
		}
		if a == "--" {
			terminated = true
			continue
		}
		switch {
		case strings.HasPrefix(a, "--"):
			name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			spec, ok := byLong[name]
			if !ok {
				return nil, &adminUsageError{msg: fmt.Sprintf("unknown option --%s", name)}
			}
			if spec.boolean {
				if hasValue {
					return nil, &adminUsageError{msg: fmt.Sprintf("option --%s takes no value", name)}
				}
				f.bools[spec.long] = true
				continue
			}
			if !hasValue {
				i++
				if i >= len(args) {
					return nil, &adminUsageError{msg: fmt.Sprintf("option --%s requires a value", name)}
				}
				value = args[i]
			}
			f.vals[spec.long] = append(f.vals[spec.long], value)
		case strings.HasPrefix(a, "-") && a != "-":
			short := a[1:2]
			spec, ok := byShort[short]
			if !ok {
				return nil, &adminUsageError{msg: fmt.Sprintf("unknown option -%s", short)}
			}
			if spec.boolean {
				if len(a) > 2 {
					return nil, &adminUsageError{msg: fmt.Sprintf("option -%s takes no value", short)}
				}
				f.bools[spec.long] = true
				continue
			}
			value := a[2:]
			if value == "" {
				i++
				if i >= len(args) {
					return nil, &adminUsageError{msg: fmt.Sprintf("option -%s requires a value", short)}
				}
				value = args[i]
			}
			f.vals[spec.long] = append(f.vals[spec.long], value)
		default:
			f.rest = append(f.rest, a)
		}
	}
	return f, nil
}

func (f *adminFlags) one(name string) string {
	v := f.vals[name]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

func (f *adminFlags) has(name string) bool { return f.bools[name] }

package ssh

// Remote administration over SSH. The command grammar is fixed; nothing here
// goes through a shell. Authorization is the account name from the SSH handshake,
// and every successful or rejected command is recorded with that identity.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/audit"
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
func (s *Server) serveAdmin(ch Session, argv []string, user, remote string) int {
	jsonOut, args, err := splitAdminJSON(argv)
	if err != nil {
		return s.adminError(ch, jsonOut, "usage", err, user, remote)
	}
	if !s.cfg.Identity.IsAdmin(user) {
		return s.adminError(ch, jsonOut, "permission_denied",
			fmt.Errorf("instance admin required for %s", user), user, remote)
	}
	if s.cfg.Instance == nil {
		return s.adminError(ch, jsonOut, "unavailable",
			errors.New("admin API is not wired into this server"), user, remote)
	}
	if len(args) < 2 {
		return s.adminError(ch, jsonOut, "usage", &adminUsageError{msg: "usage: vole-admin <resource> <action> [args]"},
			user, remote)
	}

	// The command is recorded before it runs. An administrative change that cannot
	// be recorded is not made: the log is the only history of the roster and the
	// access rules, so a silent success would be a change nobody can explain.
	if err := s.auditAdmin(user, remote, strings.Join(args, " ")); err != nil {
		return s.adminUnavailable(ch, jsonOut, err)
	}
	data, render, err := s.runAdmin(args, user, ch)
	if err != nil {
		return s.adminError(ch, jsonOut, "failed", err, user, remote)
	}
	if jsonOut {
		_ = json.NewEncoder(ch).Encode(adminResponse{OK: true, Data: data})
	} else if render != nil {
		render(ch, ch.Stderr())
	}
	s.auditAdminOutcome(user, remote, strings.Join(args, " ")+" ok")
	return 0
}

// adminUnavailable answers a command that was not run because it could not be
// recorded. It does not try to record the refusal: that is the thing that failed.
func (s *Server) adminUnavailable(ch Session, jsonOut bool, err error) int {
	if jsonOut {
		_ = json.NewEncoder(ch).Encode(adminResponse{OK: false, Error: &adminError{
			Code: "audit_unavailable", Message: "the audit log could not be written: " + err.Error()}})
	} else {
		fmt.Fprintf(ch.Stderr(), "vole: the audit log could not be written, so nothing was changed: %v\n", err)
	}
	s.cfg.Log.Error("admin command refused: audit log unwritable", "error", err)
	return 1
}

func (s *Server) adminError(ch Session, jsonOut bool, code string, err error, user, remote string) int {
	exitCode := 1
	var usage *adminUsageError
	if errors.As(err, &usage) {
		exitCode = 129
	}
	if jsonOut {
		_ = json.NewEncoder(ch).Encode(adminResponse{OK: false, Error: &adminError{Code: code, Message: err.Error()}})
	} else {
		fmt.Fprintf(ch.Stderr(), "vole: %v\n", err)
	}
	s.auditAdminOutcome(user, remote, "failed: "+err.Error())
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
	case "account", "user":
		// "user" is the historical spelling of this resource.
		return s.adminAccount(action, rest, actor, in)
	case "repo":
		return s.adminRepo(action, rest, actor)
	case "acl":
		return s.adminACL(action, rest, actor)
	case "migrate":
		return s.adminMigrate(action, rest, actor)
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown admin resource %q", resource)}
}

func (s *Server) adminAccount(action string, args []string, actor string, in io.Reader) (any, adminRender, error) {
	switch action {
	case "list":
		f, err := parseAdminFlags(args, adminFlagSpec{long: "all", boolean: true})
		if err != nil {
			return nil, nil, err
		}
		if len(f.rest) > 0 {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("unexpected argument %q", f.rest[0])}
		}
		roster := s.cfg.Identity.All()
		all := make([]*identity.Account, 0, len(roster))
		for _, a := range roster {
			if !f.has("all") && !a.Active() {
				continue
			}
			all = append(all, a)
		}
		data := make([]map[string]any, 0, len(all))
		for _, a := range all {
			data = append(data, accountData(a))
		}
		return data, func(out, _ io.Writer) {
			if len(all) == 0 {
				if len(roster) == 0 {
					fmt.Fprintln(out, "no accounts")
				} else {
					fmt.Fprintln(out, "no active accounts (use --all to include retired)")
				}
				return
			}
			for _, a := range all {
				fmt.Fprintf(out, "%-32s %-8s %-12s keys=%d\n", a.Name, a.Status, a.Role, len(a.Keys))
				for _, k := range a.Keys {
					fmt.Fprintf(out, "  %s  %s %s\n", k.Fingerprint, k.Type, k.Comment)
				}
			}
		}, nil

	case "show":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account show <name>"}
		}
		a, err := s.cfg.Identity.Find(args[0])
		if err != nil {
			return nil, nil, err
		}
		return accountData(a), func(out, _ io.Writer) {
			fmt.Fprintf(out, "name:    %s\nstatus:  %s\nrole:    %s\nadmin:   %t\ncreated: %s\n",
				a.Name, a.Status, a.Role, a.Admin, a.Created.Format(time.RFC3339))
			for _, k := range a.Keys {
				fmt.Fprintf(out, "key:     %s %s %s\n", k.Fingerprint, k.Type, k.Comment)
			}
		}, nil

	case "create":
		f, err := parseAdminFlags(args,
			adminFlagSpec{long: "no-key", boolean: true},
			adminFlagSpec{long: "bot", boolean: true},
			adminFlagSpec{long: "role"})
		if err != nil {
			return nil, nil, err
		}
		if len(f.rest) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account create [--no-key] [--bot] [--role <role>] <name> (public key on stdin unless --no-key)"}
		}
		role, err := access.ParseRole(f.one("role"))
		if err != nil {
			return nil, nil, err
		}
		// A bot has no browser sign-in, so an invitation would be a secret it could
		// never use. The local CLI refuses this too; refuse it here rather than
		// create an account nobody can act as.
		if f.has("bot") && f.has("no-key") {
			return nil, nil, &adminUsageError{msg: "a bot account has no browser sign-in, so it needs a key: send a public key on stdin instead of passing --no-key"}
		}
		create := s.cfg.Identity.CreateWithRole
		if f.has("bot") {
			create = s.cfg.Identity.CreateBot
		}
		if f.has("no-key") {
			a, inv, err := s.cfg.Identity.CreateWithInviteRole(f.rest[0], role, actor, 0)
			if err != nil {
				return nil, nil, err
			}
			data := map[string]any{"account": accountData(a), "invite": s.inviteData(inv)}
			return data, func(out, errOut io.Writer) {
				fmt.Fprintln(out, a.Name)
				s.renderInvite(inv, out)
			}, nil
		}
		key, err := readAdminKey(in)
		if err != nil {
			return nil, nil, err
		}
		a, err := create(f.rest[0], role, key, actor)
		if err != nil {
			return nil, nil, err
		}
		return accountData(a), func(out, errOut io.Writer) {
			fmt.Fprintln(out, a.Name)
			if len(a.Keys) > 0 {
				fmt.Fprintf(errOut, "key %s\n", a.Keys[0].Fingerprint)
			}
		}, nil

	case "role":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account role <name> <none|reader|contributor|runner|maintainer|admin>"}
		}
		role, err := access.ParseRole(args[1])
		if err != nil {
			return nil, nil, err
		}
		a, err := s.cfg.Identity.SetInstanceRole(args[0], role, actor)
		if err != nil {
			return nil, nil, err
		}
		return accountData(a), func(out, _ io.Writer) {
			fmt.Fprintf(out, "%s: %s\n", a.Name, a.Role)
		}, nil

	case "invite":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account invite <name>"}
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
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account credentials <name>"}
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
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account rm-credential <name> <credential-id>"}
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
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account sessions <name>"}
		}
		a, err := s.cfg.Identity.Find(args[0])
		if err != nil {
			return nil, nil, err
		}
		if s.cfg.Instance == nil || s.cfg.Instance.Sessions == nil {
			return nil, nil, errors.New("session store is not wired into this server")
		}
		list, err := s.cfg.Instance.Sessions.List(a.Name)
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
				return nil, nil, &adminUsageError{msg: "usage: vole-admin account revoke-sessions [--all | <name>]"}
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
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account revoke-sessions [--all | <name>]"}
		}
		a, err := s.cfg.Identity.Find(f.rest[0])
		if err != nil {
			return nil, nil, err
		}
		n, err := s.cfg.Instance.Sessions.RevokeAccount(a.Name)
		if err != nil {
			return nil, nil, err
		}
		return map[string]any{"revoked": n, "account": accountData(a)}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "revoked %d session(s) for %s\n", n, a.Name)
		}, nil

	case "add-key":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account add-key <name>"}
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
		data := map[string]any{"fingerprint": fp, "account": accountData(a)}
		return data, func(out, _ io.Writer) {
			fmt.Fprintf(out, "added key %s for %s\n", fp, a.Name)
		}, nil

	case "rm-key":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account rm-key <name> <fingerprint>"}
		}
		if err := s.cfg.Identity.RemoveKey(args[0], args[1], actor); err != nil {
			return nil, nil, err
		}
		return map[string]any{"fingerprint": args[1]}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "revoked %s\n", args[1])
		}, nil

	case "rename", "display":
		return nil, nil, &adminUsageError{msg: "account names are permanent and are the only identifier an account has"}

	case "retire", "rm", "delete":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account retire <name>"}
		}
		a, err := s.cfg.Identity.Retire(args[0], actor)
		if err != nil {
			return nil, nil, err
		}
		return accountData(a), func(out, errOut io.Writer) {
			fmt.Fprintln(out, "retired "+a.Name)
			fmt.Fprintln(errOut, "keys stop working within 5s; the name is never reissued")
		}, nil

	case "backup":
		return nil, nil, &adminUsageError{msg: "backing up writes to the server's filesystem; run `vole admin db backup <dir>` on the host"}

	case "grant-admin", "revoke-admin":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin account " + action + " <name>"}
		}
		a, err := s.cfg.Identity.SetAdmin(args[0], action == "grant-admin", actor)
		if err != nil {
			return nil, nil, err
		}
		return accountData(a), func(out, _ io.Writer) {
			if action == "grant-admin" {
				fmt.Fprintln(out, "granted instance admin to "+a.Name)
			} else {
				fmt.Fprintln(out, "revoked instance admin from "+a.Name)
			}
		}, nil
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown account command %q", action)}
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
				if public, ok := d["public"].(bool); ok && public {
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
			adminFlagSpec{long: "visibility"},
			adminFlagSpec{long: "description", short: "d"})
		if err != nil {
			return nil, nil, err
		}
		if len(f.rest) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin repo create <name> [--description <text>] [--visibility private|public]"}
		}
		visibilityName := f.one("visibility")
		if visibilityName == "" {
			visibilityName = string(repo.Private)
		}
		visibility, err := repo.ParseVisibility(visibilityName)
		if err != nil {
			return nil, nil, &adminUsageError{msg: err.Error()}
		}
		m, err := s.cfg.Instance.Repos.Create(f.rest[0], repo.CreateOptions{
			Description: f.one("description"),
			Visibility:  visibility,
			Actor:       actor,
		})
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
			fmt.Fprintf(out, "created %s (id %s, %s)\n", m.Name, m.ID, visibility)
			if visibility == repo.Public {
				fmt.Fprintf(errOut, "anyone may read it; grant access with: vole admin acl set-role %s <account> contribute\n", m.Name)
				return
			}
			fmt.Fprintf(errOut, "new repositories are private; grant access with: vole admin acl set-role %s <account> admin\n", m.Name)
			fmt.Fprintf(errOut, "publish for anonymous reads with: vole admin acl set-default-role %s read\n", m.Name)
		}, nil

	case "edit":
		f, err := parseAdminFlags(args,
			adminFlagSpec{long: "visibility"},
			adminFlagSpec{long: "description", short: "d"},
			adminFlagSpec{long: "default-branch"})
		if err != nil {
			return nil, nil, err
		}
		if len(f.rest) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin repo edit <name> [--description <text>] [--default-branch <branch>] [--visibility private|public]"}
		}
		if !f.given("description") && !f.given("default-branch") && !f.given("visibility") {
			return nil, nil, &adminUsageError{msg: "repo edit needs at least one of --description, --default-branch, or --visibility"}
		}
		if s.cfg.Instance == nil {
			return nil, nil, errors.New("repository settings are not wired into this server")
		}
		var settings forge.RepoSettings
		if f.given("description") {
			description := f.one("description")
			settings.Description = &description
		}
		if f.given("default-branch") {
			branch := f.one("default-branch")
			settings.DefaultBranch = &branch
		}
		if f.given("visibility") {
			visibility, err := repo.ParseVisibility(f.one("visibility"))
			if err != nil {
				return nil, nil, &adminUsageError{msg: err.Error()}
			}
			settings.Visibility = &visibility
		}
		m, err := s.cfg.Instance.EditRepo(f.rest[0], actor, settings)
		if err != nil {
			return nil, nil, err
		}
		data, _, err := s.repoData(m)
		if err != nil {
			return nil, nil, err
		}
		return data, func(out, _ io.Writer) {
			fmt.Fprintf(out, "updated %s\n", m.Name)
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
		if err := s.cfg.Instance.DeleteRepo(args[0], actor); err != nil {
			return nil, nil, err
		}
		return map[string]any{"name": args[0]}, func(out, _ io.Writer) {
			fmt.Fprintf(out, "deleted %s\n", args[0])
		}, nil
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown repo command %q", action)}
}

func (s *Server) adminACL(action string, args []string, actor string) (any, adminRender, error) {
	var (
		repoName    string
		mode        string
		accountName string
		roleName    string
		approvals   int
		values      []string
	)
	switch action {
	case "show":
		if len(args) != 1 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl show <repo>"}
		}
		repoName = args[0]

	case "set-role":
		if len(args) != 3 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl set-role <repo> <account> <none|reader|contributor|runner|maintainer|admin>"}
		}
		repoName, accountName, roleName = args[0], args[1], args[2]

	case "set-default-role":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl set-default-role <repo> <none|reader|contributor|runner|maintainer|admin>"}
		}
		repoName, roleName = args[0], args[1]

	case "set-approvals":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl set-approvals <repo> <n>"}
		}
		repoName = args[0]
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 0 {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("%q is not a number of approvals", args[1])}
		}
		approvals = n

	case "checks":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl checks enable|disable <repo>"}
		}
		mode, repoName = args[0], args[1]
		if mode != "enable" && mode != "disable" {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("checks takes enable or disable, not %q", mode)}
		}

	case "require-findings":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl require-findings enable|disable <repo>"}
		}
		mode, repoName = args[0], args[1]
		if mode != "enable" && mode != "disable" {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("require-findings takes enable or disable, not %q", mode)}
		}

	case "require-issues":
		if len(args) != 2 {
			return nil, nil, &adminUsageError{msg: "usage: vole-admin acl require-issues enable|disable <repo>"}
		}
		mode, repoName = args[0], args[1]
		if mode != "enable" && mode != "disable" {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("require-issues takes enable or disable, not %q", mode)}
		}

	case "protect":
		if len(args) < 2 {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("usage: vole-admin acl %s list|add|remove|set|clear <repo> ...", action)}
		}
		mode, repoName, values = args[0], args[1], args[2:]
		switch mode {
		case "list", "clear":
			if len(values) > 0 {
				return nil, nil, &adminUsageError{msg: fmt.Sprintf("acl %s %s takes only a repository", action, mode)}
			}
		case "add", "remove", "set":
			if len(values) == 0 {
				return nil, nil, &adminUsageError{msg: fmt.Sprintf("acl protect %s needs at least one ref pattern", mode)}
			}
		default:
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown acl %s command %q", action, mode)}
		}

	case "path":
		if len(args) < 2 {
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("usage: vole-admin acl %s list|add|remove|set|clear <repo> ...", action)}
		}
		mode, repoName, values = args[0], args[1], args[2:]
		switch mode {
		case "list", "clear":
			if len(values) > 0 {
				return nil, nil, &adminUsageError{msg: fmt.Sprintf("acl %s %s takes only a repository", action, mode)}
			}
		case "add", "remove", "set":
			if len(values) == 0 {
				return nil, nil, &adminUsageError{msg: fmt.Sprintf("acl path %s needs at least one path rule or pattern", mode)}
			}
		default:
			return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown acl %s command %q", action, mode)}
		}

	default:
		return nil, nil, &adminUsageError{msg: "usage: vole-admin acl <show|set-role|set-default-role|set-approvals|checks|require-findings|require-issues|protect|path> <repo> ..."}
	}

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
		return s.aclResult(m, a)

	case "set-role":
		role, err := access.ParseRole(roleName)
		if err != nil {
			return nil, nil, err
		}
		account, err := s.cfg.Identity.Find(accountName)
		if err != nil {
			return nil, nil, err
		}
		if err := a.SetEntry(account.Name, role.String()); err != nil {
			return nil, nil, err
		}
		return finish()

	case "set-default-role":
		role, err := access.ParseRole(roleName)
		if err != nil {
			return nil, nil, err
		}
		a.Default = role.String()
		return finish()

	case "set-approvals":
		a.ApprovalsRequired = &approvals
		return finish()

	case "checks":
		v := mode == "enable"
		a.ChecksRequired = &v
		return finish()

	case "require-findings":
		v := mode == "enable"
		a.RequireResolvedFindings = &v
		return finish()

	case "require-issues":
		a.RequireLinkedIssue = mode == "enable"
		return finish()

	case "path":
		return s.aclPathResult(m, a, actor, mode, values)

	case "protect":
		if mode == "list" {
			return s.aclProtectedResult(m, a)
		}
		// A pattern IsProtected cannot match protects nothing, so it is refused
		// here rather than stored and echoed back by `acl show` as if it worked.
		if mode == "add" || mode == "set" {
			if err := access.ValidateProtectedPatterns(values); err != nil {
				return nil, nil, err
			}
		}
		switch mode {
		case "clear":
			a.Protected = nil
		case "set":
			a.Protected = append([]string(nil), values...)
		case "add":
			for _, pattern := range values {
				found := false
				for _, existing := range a.Protected {
					if existing == pattern {
						found = true
						break
					}
				}
				if !found {
					a.Protected = append(a.Protected, pattern)
				}
			}
		case "remove":
			next := append([]string(nil), a.Protected...)
			for _, pattern := range values {
				kept := make([]string, 0, len(next))
				found := false
				for _, existing := range next {
					if existing == pattern {
						found = true
						continue
					}
					kept = append(kept, existing)
				}
				if !found {
					return nil, nil, fmt.Errorf("%q is not protected for %s", pattern, m.Name)
				}
				next = kept
			}
			a.Protected = next
		}
		return finish()
	}
	return nil, nil, &adminUsageError{msg: fmt.Sprintf("unknown acl command %q", action)}
}

func (s *Server) aclProtectedResult(m *repo.Meta, a *access.ACL) (any, adminRender, error) {
	protected := append([]string(nil), a.Protected...)
	data := map[string]any{"repo": m.Name, "protected": protected}
	return data, func(out, _ io.Writer) {
		if len(a.Protected) == 0 {
			fmt.Fprintf(out, "protected: none for %s\n", m.Name)
			return
		}
		fmt.Fprintf(out, "protected: %s\n", strings.Join(a.Protected, ", "))
	}, nil
}

func (s *Server) aclPathResult(m *repo.Meta, a *access.ACL, actor, mode string, values []string) (any, adminRender, error) {
	if mode == "list" {
		return pathRulesResult(m.Name, a)
	}
	next := append([]access.PathRule(nil), a.PathRules...)
	switch mode {
	case "clear":
		next = nil
	case "set":
		next = next[:0]
		for _, line := range values {
			rule, err := access.ParsePathRuleLine(line)
			if err != nil {
				return nil, nil, err
			}
			next = append(next, rule)
		}
	case "add":
		for _, line := range values {
			rule, err := access.ParsePathRuleLine(line)
			if err != nil {
				return nil, nil, err
			}
			next = append(next, rule)
		}
	case "remove":
		for _, pattern := range values {
			kept := make([]access.PathRule, 0, len(next))
			found := false
			for _, rule := range next {
				if rule.Pattern == pattern {
					found = true
					continue
				}
				kept = append(kept, rule)
			}
			if !found {
				return nil, nil, fmt.Errorf("%q has no path rule for %s", m.Name, pattern)
			}
			next = kept
		}
	}
	normalized, err := access.NormalizePathRules(next)
	if err != nil {
		return nil, nil, err
	}
	a.PathRules = normalized
	if err := m.SetACL(a, actor); err != nil {
		return nil, nil, err
	}
	if err := s.cfg.Instance.Index.Upsert(m); err != nil {
		return nil, nil, err
	}
	return pathRulesResult(m.Name, a)
}

func pathRulesResult(repoName string, a *access.ACL) (any, adminRender, error) {
	rules := make([]access.PathRule, 0, len(a.PathRules))
	rules = append(rules, a.PathRules...)
	data := map[string]any{"repo": repoName, "path_rules": rules}
	return data, func(out, _ io.Writer) {
		if len(rules) == 0 {
			fmt.Fprintf(out, "path rules: none for %s\n", repoName)
			return
		}
		for _, r := range rules {
			fmt.Fprintf(out, "path rule: %s\n", access.FormatPathRule(r))
		}
	}, nil
}

func (s *Server) repoData(m *repo.Meta) (map[string]any, *access.ACL, error) {
	a, err := m.ACL()
	if err != nil {
		return nil, nil, err
	}
	visibility := repo.Private
	if a.Can("", access.Read) {
		visibility = repo.Public
	}
	return map[string]any{
		"id":             m.ID,
		"name":           m.Name,
		"description":    m.Description,
		"default_branch": m.DefaultBranch,
		"visibility":     visibility,
		"public":         visibility == repo.Public,
		"principals":     len(a.Entries),
		"created":        m.Created,
	}, a, nil
}

func (s *Server) aclResult(m *repo.Meta, a *access.ACL) (any, adminRender, error) {
	entries := make([]map[string]string, 0, len(a.Entries))
	for _, principal := range a.Principals() {
		entries = append(entries, map[string]string{
			"name": principal,
			"role": a.Entries[principal],
		})
	}
	runners := make([]string, 0)
	for _, principal := range a.Principals() {
		if a.RepositoryRoleFor(principal) == access.Runner {
			runners = append(runners, principal)
		}
	}
	pathRules := append([]access.PathRule(nil), a.PathRules...)
	data := map[string]any{
		"repo":                      m.Name,
		"public":                    a.Can("", access.Read),
		"default":                   a.Default,
		"entries":                   entries,
		"protected":                 a.Protected,
		"path_rules":                pathRules,
		"approvals_required":        a.RequiredApprovals(),
		"checks_required":           a.RequiresChecks(),
		"require_resolved_findings": a.RequiresResolvedFindings(),
		"require_linked_issue":      a.RequiresLinkedIssue(),
		"runners":                   runners,
	}
	return data, func(out, _ io.Writer) {
		vis := "private"
		if a.Can("", access.Read) {
			vis = "public"
		}
		fmt.Fprintf(out, "repo:    %s (%s)\n", m.Name, vis)
		fmt.Fprintf(out, "default: %s\n", a.Default)
		for _, e := range entries {
			fmt.Fprintf(out, "  %-32s %s\n", e["name"], e["role"])
		}
		if len(a.Protected) > 0 {
			fmt.Fprintf(out, "protected: %s\n", strings.Join(a.Protected, ", "))
		}
		for _, r := range a.PathRules {
			fmt.Fprintf(out, "path rule: %s\n", access.FormatPathRule(r))
		}
		fmt.Fprintf(out, "approvals: %d required on protected branches\n", a.RequiredApprovals())
		if a.RequiresChecks() {
			fmt.Fprintln(out, "checks: required on protected branches")
		} else {
			fmt.Fprintln(out, "checks: not required")
		}
		if a.RequiresResolvedFindings() {
			fmt.Fprintln(out, "requested changes: required to be resolved before merging")
		} else {
			fmt.Fprintln(out, "requested changes: open threads do not block merging")
		}
		if a.RequiresLinkedIssue() {
			fmt.Fprintln(out, "linked issues: required for new change requests")
		} else {
			fmt.Fprintln(out, "linked issues: optional for new change requests")
		}
		if len(runners) == 0 {
			fmt.Fprintln(out, "runners: none besides maintainers and admins")
			return
		}
		for _, r := range runners {
			fmt.Fprintf(out, "runner %s\n", r)
		}
		fmt.Fprintln(out, "(maintainers and admins also report CI results)")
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
		url = base + "/-/invite#" + inv.Token
	}
	return map[string]any{"token": inv.Token, "url": url, "expires": inv.Expires}
}

func (s *Server) renderInvite(inv *identity.Invite, out io.Writer) {
	if base := strings.TrimRight(s.cfg.PublicURL, "/"); base != "" {
		fmt.Fprintf(out, "enrollment: %s/invite#%s\n", base, inv.Token)
	} else {
		fmt.Fprintf(out, "enrollment token: %s (set public_url to print a link)\n", inv.Token)
	}
	fmt.Fprintf(out, "expires:    %s\n", inv.Expires.Format(time.RFC3339))
}

func accountData(a *identity.Account) map[string]any {
	if a == nil {
		return nil
	}
	return map[string]any{
		"name":    a.Name,
		"status":  a.Status,
		"admin":   a.Admin,
		"role":    a.Role.String(),
		"keys":    a.Keys,
		"created": a.Created,
	}
}

// auditAdmin records one admin command and reports whether it was written. The
// caller refuses the command when it was not: field escaping is handled by
// internal/audit, so a command argument cannot forge a column or a record.
func (s *Server) auditAdmin(user, remote, detail string) error {
	return audit.Append(s.cfg.AuditPath, audit.Record{
		Action:  "admin",
		Actor:   user,
		Subject: remote,
		Detail:  detail,
	})
}

// auditAdminOutcome records how a command ended. The decision it describes has
// already been made and applied, so this can only report its own failure.
func (s *Server) auditAdminOutcome(user, remote, detail string) {
	if err := s.auditAdmin(user, remote, detail); err != nil {
		s.cfg.Log.Error("audit log write failed", "account", user, "detail", detail, "error", err)
	}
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

// given reports whether a value flag appeared at all, distinguishing "leave
// this field alone" from "set it to empty".
func (f *adminFlags) given(name string) bool { _, ok := f.vals[name]; return ok }

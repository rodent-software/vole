package main

// The two ends of the front door.
//
// sshd authenticates a key with `vole ssh-authorized-keys`, which maps the key to
// a Vole account or a job credential and prints the client's key back with a
// one-use token in a forced command. The forced command is `vole ssh-exec`, run
// as the `git` account: it holds no data and no privilege, so it forwards the
// request to `vole serve` over a local socket and copies the streams.
//
// Neither command is for people. They are documented under Internal because the
// reference is generated from one table, but a person typing either of them gets
// a refusal from something that is not prepared for a terminal.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/sshsession"
	"rodent.software/vole/internal/sshwire"
)

var sshAuthorizedKeysGroup = &group{
	Name:    "ssh-authorized-keys",
	Summary: "sshd's AuthorizedKeysCommand: turn a key into one Vole session",
	Flags: []flagSpec{
		configFlag(),
		{long: "fingerprint", arg: "<sha256>", desc: "the key's fingerprint, from sshd's %f"},
		{long: "type", arg: "<type>", desc: "the key's type, from sshd's %t"},
		{long: "key", arg: "<base64>", desc: "the key itself, from sshd's %k"},
		{long: "connection", arg: "<endpoints>", desc: "the connection endpoints, from sshd's %C"},
	},
	Subs: []subcommand{{
		Synopsis: "ssh-authorized-keys --fingerprint <sha256> --type <type> --key <base64> --connection <endpoints>",
		Flags:    []string{"config", "fingerprint", "type", "key", "connection"},
		Notes: []string{
			"Run by the system sshd, not by hand. On an active key it prints the client's\n" +
				"key back with `restrict,command=` and a token that is good for one session;\n" +
				"on an unknown key, a retired account, or an expired run credential it prints\n" +
				"nothing, so sshd refuses before any Vole process runs.",
			"The token is bound to the connection endpoint sshd reports, because the forced\n" +
				"command's arguments are readable by other local users.",
		},
	}},
}

var sshExecGroup = &group{
	Name:    "ssh-exec",
	Summary: "the front door's forced command: hand a session to vole serve",
	Flags: []flagSpec{
		configFlag(),
		{long: "session", arg: "<token>", desc: "the single-use token from ssh-authorized-keys"},
	},
	Subs: []subcommand{{
		Synopsis: "ssh-exec --session <token>",
		Flags:    []string{"config", "session"},
		Notes: []string{
			"Run as the `git` account by the forced command an authorized_keys line names.\n" +
				"It reads SSH_ORIGINAL_COMMAND and SSH_CONNECTION, sends one request over the\n" +
				"`ssh_socket`, copies the streams, and exits with the session's status. It has\n" +
				"no access to the repositories, the roster, or the host key; vole serve is\n" +
				"still the only process that serves a command.",
		},
	}},
}

var sshShellGroup = &group{
	Name:    "ssh-shell",
	Summary: "the login shell of the front door's account, which runs one command",
	Subs: []subcommand{{
		Synopsis: "ssh-shell",
		Notes: []string{
			"Installed as the `git` account's shell because sshd runs a forced command\n" +
				"through the login shell with `-c`. It recognises the single command\n" +
				"ssh-authorized-keys printed, `vole ssh-exec ...`, and execs it directly;\n" +
				"anything else, including an interactive session with no command, is refused.",
		},
	}},
}

// sessionExit is a remote session's status. main exits with it and prints
// nothing: the session's output is the message the client asked for.
type sessionExit struct{ code int }

func (e sessionExit) Error() string { return fmt.Sprintf("session exited with status %d", e.code) }
func (e sessionExit) ExitCode() int { return e.code }

// cmdSSHAuthorizedKeys is sshd's AuthorizedKeysCommand.
func cmdSSHAuthorizedKeys(args []string) error {
	f, err := parseFlags(args, sshAuthorizedKeysGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(sshAuthorizedKeysGroup))
		return nil
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}

	fingerprint := strings.TrimSpace(f.one("fingerprint"))
	keyType := strings.TrimSpace(f.one("type"))
	keyBody := strings.TrimSpace(f.one("key"))
	connection := strings.TrimSpace(f.one("connection"))
	if fingerprint == "" || keyType == "" || keyBody == "" || connection == "" {
		return usagef("ssh-authorized-keys needs --fingerprint, --type, --key, and --connection")
	}
	// sshd hands over the key in two halves. Rebuild it and parse it, so what goes
	// back is a canonical key line and anything that is not a key is refused here
	// rather than written into an authorized_keys answer.
	pub, _, _, _, err := xssh.ParseAuthorizedKey([]byte(keyType + " " + keyBody))
	if err != nil {
		return fmt.Errorf("the key sshd presented is not readable: %w", err)
	}

	cfg, err := config.Load(config.ResolvePath(f.cfgPath))
	if err != nil {
		return err
	}
	ident, err := identity.OpenReader(cfg.InstanceDB())
	if err != nil {
		return err
	}
	defer ident.Close()

	// The roster first: an account key is the ordinary case. A run credential is
	// the second answer, and it is scoped to one repository and one run.
	session := sshsession.Token{Client: connection, Key: fingerprint}
	if name, ok := ident.Lookup(fingerprint); ok {
		session.Account = name
	} else {
		cred, found, err := runCredential(cfg, fingerprint)
		if err != nil {
			return err
		}
		if found {
			// The account is re-checked because a credential outlives a retired
			// bot only until its expiry, and a retired account must be refused
			// now rather than when the row was written.
			if acct := ident.Snapshot().ByName[cred.Account]; acct != nil && acct.Active() {
				session.Account = cred.Account
				session.Credential = cred.Fingerprint
				session.Repo = cred.Repo
				session.RunID = cred.RunID
			}
		}
	}
	if session.Account == "" {
		// An unknown key, a retired account, or an expired credential. No line, no
		// token, and sshd refuses: there is nothing here for an attacker to
		// distinguish.
		return nil
	}

	store, err := sshsession.Open(cfg.InstanceDB())
	if err != nil {
		return err
	}
	defer store.Close()
	token, err := store.Mint(session, time.Now().UTC())
	if err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cfgPath, err := filepath.Abs(cfg.Path)
	if err != nil {
		return err
	}
	// sshd runs the forced command through the login shell with `-c`, and that
	// shell splits it on whitespace. A config path with whitespace or a quote
	// would either break the command or need quoting inside it, so refuse here,
	// where the operator can see it in sshd's log, instead of minting a token
	// whose command cannot run.
	if strings.ContainsAny(cfgPath, " \t\n\"'\\") {
		return fmt.Errorf("the config path %q cannot be used in a front-door forced command: it contains whitespace or a quote", cfgPath)
	}
	forced, err := quoteCommand(fmt.Sprintf("%s ssh-exec --config %s --session %s", exe, cfgPath, token))
	if err != nil {
		return err
	}
	fmt.Printf("restrict,command=\"%s\" %s\n", forced, strings.TrimSpace(string(xssh.MarshalAuthorizedKey(pub))))
	return nil
}

// cmdSSHExec is the one command the front door's account can run.
func cmdSSHExec(args []string) error {
	f, err := parseFlags(args, sshExecGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(sshExecGroup))
		return nil
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	session := strings.TrimSpace(f.one("session"))
	if session == "" {
		return usagef("ssh-exec needs --session")
	}
	// sshd sets both. An empty command means somebody opened a connection and
	// asked for a shell; there is no shell here, and saying so is the answer.
	command := os.Getenv("SSH_ORIGINAL_COMMAND")
	if strings.TrimSpace(command) == "" {
		return errors.New("this account runs no shell; use git over SSH")
	}
	cfg, err := config.Load(config.ResolvePath(f.cfgPath))
	if err != nil {
		return err
	}
	code, err := sshwire.Exec(cfg.SSHSocket, sshwire.Hello{
		Session: session,
		Command: command,
		Remote:  os.Getenv("SSH_CONNECTION"),
	}, os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		return err
	}
	if code != 0 {
		return sessionExit{code: code}
	}
	return nil
}

// cmdSSHShell is the login shell of the front door's account.
//
// sshd runs a forced command through the account's login shell with `-c`, so this
// is not decoration: without it, every front-door command would fail at the
// shell. Its one job is to recognise the command ssh-authorized-keys printed and
// exec it without putting a shell in between. It is not a shell and has no
// parser — the line is split on whitespace, the shape is fixed, and anything else
// is refused.
func cmdSSHShell(args []string) error {
	if len(args) == 2 && args[0] == "-c" {
		if argv, ok := forcedCommand(args[1]); ok {
			// Replacing this process keeps the streams, the signals, and the exit
			// status sshd set up; a wrapper would have to forward all three.
			if err := syscall.Exec(argv[0], argv, os.Environ()); err != nil {
				fmt.Fprintf(os.Stderr, "vole: cannot run the forced command: %v\n", err)
			}
			return sessionExit{code: 1}
		}
	}
	fmt.Fprintln(os.Stderr, "vole: this account runs no shell; push and fetch with git over SSH")
	return sessionExit{code: 1}
}

// forcedCommand recognises the one command the front door's account may run:
//
//	<vole> ssh-exec --config <path> --session <token>
//
// Both values are generated by ssh-authorized-keys, which refuses a config path
// containing whitespace, so splitting on whitespace is exact and there is no
// quoting here to get wrong.
func forcedCommand(line string) ([]string, bool) {
	fields := strings.Fields(line)
	if len(fields) != 6 || fields[1] != "ssh-exec" || fields[2] != "--config" || fields[4] != "--session" {
		return nil, false
	}
	exe, err := os.Executable()
	if err != nil || fields[0] != exe || fields[3] == "" || fields[5] == "" {
		return nil, false
	}
	return fields, true
}

// runCredential reads the queue's credential row for a fingerprint. It reports
// false when there is no queue, no row, or the row has expired; an unreadable
// database is an error, because that is a broken instance rather than an unknown
// key and the operator should see it in sshd's log.
func runCredential(cfg *config.Config, fingerprint string) (*runs.RunCredential, bool, error) {
	path := cfg.InstanceDB()
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	queue, err := runs.OpenReader(path)
	if err != nil {
		return nil, false, err
	}
	defer queue.Close()
	ready, err := queue.HasQueue()
	if err != nil {
		return nil, false, err
	}
	if !ready {
		return nil, false, nil
	}
	cred, err := queue.RunCredential(fingerprint, time.Now().UTC())
	if err != nil {
		return nil, false, err
	}
	return cred, cred != nil, nil
}

// quoteCommand makes a command safe for the command="..." option of an
// authorized_keys line. Those two characters are the ones its parser interprets;
// a control character would end the line, so a path containing one is refused
// rather than escaped.
func quoteCommand(command string) (string, error) {
	for _, r := range command {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("a path in the forced command contains a control character")
		}
	}
	command = strings.ReplaceAll(command, `\`, `\\`)
	return strings.ReplaceAll(command, `"`, `\"`), nil
}

// Package ssh is Vole's write transport. Identity comes from the SSH key
// presented at handshake; the only thing a session may do is run git's own
// upload-pack or receive-pack against a repository that exists in the store.
//
// The exec surface is a remote shell until it is made not one, so it is
// whitelisted by exact command name and validated path, and everything else is
// refused. A test asserts that `sh -c` cannot get through.
package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"github.com/rodent-software/vole/internal/secure"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/repo"
)

const serverVersion = "SSH-2.0-vole"

type Config struct {
	Identity     *identity.Store
	Repos        *repo.Store
	Instance     *forge.Instance
	Log          *slog.Logger
	HostKeyPath  string
	MaxBlobBytes int64
	// AuditPath is handed to hooks so privileged operations can be recorded.
	AuditPath string
	// SpoolDir is where post-receive drops accepted push events.
	SpoolDir string
	// RunsDB is handed to pre-receive so required checks are enforced there.
	RunsDB string
	// Runs is the CI queue, served to runners over the vole-runner verb.
	Runs *runs.Store
	// LFS is the object store behind git-lfs-transfer.
	LFS *lfs.Store
	// LFSWarnBytes is handed to pre-receive as the threshold for suggesting LFS.
	LFSWarnBytes int64
	// Locks is the Git LFS lock table, keyed by account name. Nil means this server
	// offers no locking, and `git-lfs-transfer` does not advertise the capability.
	Locks *lfs.LockStore
	// Lease is how long a runner may hold a job without a heartbeat.
	Lease time.Duration
	// MaxJobsPerRepo bounds how many jobs one repository may have running at once.
	// Zero means no bound, and fairness is ordering alone.
	MaxJobsPerRepo int
	// PagesRef is the branch a site is served from. The runner needs it because the
	// workflow cannot know instance configuration.
	PagesRef string
	// PublicURL is where a browser reads this instance, handed to `vole-whoami` so
	// the CLI can print a link to what it just created. Empty is fine.
	PublicURL string
}

type Server struct {
	cfg    Config
	sshCfg *xssh.ServerConfig
	mu     sync.Mutex
	ln     net.Listener
}

// New loads or creates the host key and prepares the SSH config.
func New(cfg Config) (*Server, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	signer, err := loadOrCreateHostKey(cfg.HostKeyPath)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg}
	s.sshCfg = &xssh.ServerConfig{
		ServerVersion: serverVersion,
		MaxAuthTries:  6,
		PublicKeyCallback: func(c xssh.ConnMetadata, key xssh.PublicKey) (*xssh.Permissions, error) {
			fp := xssh.FingerprintSHA256(key)
			name, ok := cfg.Identity.Lookup(fp)
			if !ok {
				cfg.Log.Warn("ssh: unknown key", "fingerprint", fp, "remote", c.RemoteAddr().String())
				return nil, fmt.Errorf("key not registered")
			}
			return &xssh.Permissions{Extensions: map[string]string{
				"user":        name,
				"fingerprint": fp,
			}}, nil
		},
	}
	s.sshCfg.AddHostKey(signer)
	return s, nil
}

func (s *Server) ListenAndServe(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve accepts connections until the listener is closed.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if strings.Contains(err.Error(), "use of closed") {
				return nil
			}
			return err
		}
		go s.handleConn(conn)
	}
}

func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return s.ln.Close()
	}
	return nil
}

func (s *Server) handleConn(c net.Conn) {
	sconn, chans, reqs, err := xssh.NewServerConn(c, s.sshCfg)
	if err != nil {
		c.Close()
		return
	}
	defer sconn.Close()
	go xssh.DiscardRequests(reqs)

	// The account name is the authorization identity, resolved from the key at
	// the handshake and used unchanged everywhere downstream.
	user := sconn.Permissions.Extensions["user"]
	fp := sconn.Permissions.Extensions["fingerprint"]
	s.cfg.Log.Info("ssh connect", "user", user, "remote", sconn.RemoteAddr().String())

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			newCh.Reject(xssh.UnknownChannelType, "only session channels are supported")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(ch, chReqs, user, fp, sconn.RemoteAddr().String())
	}
}

func (s *Server) handleSession(ch xssh.Channel, reqs <-chan *xssh.Request, user, fp, remote string) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "exec":
			var payload struct{ Command string }
			xssh.Unmarshal(req.Payload, &payload)
			s.exec(ch, req, payload.Command, user, fp, remote)
			return
		case "shell", "pty-req", "subsystem":
			req.Reply(false, nil)
			fmt.Fprintf(ch, "vole: interactive shells are not available; push and fetch with git\n")
			exit(ch, 1)
			return
		case "env":
			// Accepting client env would let a session rewrite VOLE_ACTOR.
			req.Reply(false, nil)
		default:
			req.Reply(false, nil)
		}
	}
}

func (s *Server) exec(ch xssh.Channel, req *xssh.Request, command, user, fp, remote string) {
	// A refusal is still answered on the channel rather than at the request
	// layer: replying false makes the client print "exec request failed on
	// channel 0" and the reason is lost. Nothing is ever executed on these
	// paths — the message is the whole response.
	refuse := func(format string, args ...any) {
		req.Reply(true, nil)
		fmt.Fprintf(ch, "vole: "+format+"\n", args...)
		exit(ch, 1)
	}

	argv, err := splitCommand(command)
	if err != nil {
		refuse("malformed command")
		return
	}
	// The CI runner is the one non-git verb. It reuses the same key identity rather
	// than introducing a token, and it is a stream: the runner leases jobs and
	// reports results over this channel.
	if len(argv) == 1 && argv[0] == "vole-runner" {
		req.Reply(true, nil)
		s.serveRunner(ch, user)
		exit(ch, 0)
		return
	}
	// `vole change merge` lands a change request. It moves a branch, so the rules
	// and the run results it needs live here, not in the caller's clone; the verb
	// takes a repository name and a request id and answers one line.
	if len(argv) >= 1 && argv[0] == "vole-change-merge" {
		req.Reply(true, nil)
		exit(ch, s.serveChangeMerge(ch, argv, user, remote))
		return
	}
	// The admin API is a fixed command set, not a shell. It is available only to
	// accounts marked as instance admins.
	if len(argv) >= 1 && argv[0] == "vole-admin" {
		req.Reply(true, nil)
		exit(ch, s.serveAdmin(ch, argv[1:], user, remote))
		return
	}
	// git-lfs speaks its own protocol over an SSH remote: the client runs
	// `git-lfs-transfer <repo> upload|download` on the same connection family as
	// the push. No token changes hands; the key is the identity.
	if len(argv) == 3 && argv[0] == "git-lfs-transfer" {
		s.serveLFS(ch, req, argv[1], argv[2], user)
		return
	}
	// The client cannot see the server's database, so the roster is served
	// read-only over the same key-authenticated channel it already uses for git:
	// one account name per line. `vole change` uses it to check a typed name
	// against the active roster, and it is the whole surface — nothing here is
	// writable.
	if len(argv) == 1 && argv[0] == "vole-roster" {
		req.Reply(true, nil)
		for _, name := range s.cfg.Identity.Roster() {
			fmt.Fprintln(ch, name)
		}
		s.cfg.Log.Info("ssh roster", "user", user, "accounts", s.cfg.Identity.Snapshot().Count)
		exit(ch, 0)
		return
	}
	// `vole whoami` asks the instance which account the presented key is. That
	// mapping exists only here: a client's git config holds a name somebody typed,
	// and guessing from it is how an issue ends up filed by an account that does
	// not exist. The second field is where a browser reads this instance, empty
	// when the operator has not set public_url — the caller that asks "who am I"
	// is usually the same one that wants to print a link to what it just wrote.
	if len(argv) == 1 && argv[0] == "vole-whoami" {
		req.Reply(true, nil)
		fmt.Fprintf(ch, "%s\t%s\n", user, s.cfg.PublicURL)
		exit(ch, 0)
		return
	}
	if len(argv) != 2 {
		refuse("only git-upload-pack, git-receive-pack, vole-admin, vole-roster, vole-whoami, vole-runner and vole-change-merge are available")
		return
	}
	verb := argv[0]
	if verb != "git-upload-pack" && verb != "git-receive-pack" {
		s.cfg.Log.Warn("ssh: refused command", "user", user, "command", verb)
		refuse("%q is not permitted; this server only runs git-upload-pack and git-receive-pack", verb)
		return
	}

	name, ok := repoName(argv[1])
	if !ok {
		refuse("invalid repository path")
		return
	}

	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		refuse("repository %q not found", name)
		return
	}
	// Fetching runs the same read rule as the web and HTTP transports. Without
	// this check any authenticated key could clone a private repository just by
	// naming it; with it, an instance administrator still may, because they can
	// already rewrite its rules.
	if verb == "git-upload-pack" {
		a, err := m.ACL()
		if err != nil {
			refuse("cannot read access rules for %s", name)
			return
		}
		role := a.EffectiveRole(user, s.cfg.Identity.IsAdmin(user))
		if !role.AtLeast(access.Read) {
			s.cfg.Log.Warn("ssh: refused read", "user", user, "repo", name, "role", role)
			// The same shape as a missing repository: do not confirm that a
			// private repository exists.
			refuse("repository %q not found", name)
			return
		}
	}
	if err := req.Reply(true, nil); err != nil {
		return
	}

	cmd := exec.Command("git", strings.TrimPrefix(verb, "git-"), m.Dir)
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+m.Dir,
		"VOLE_ACTOR="+user,
		"VOLE_KEY_ID="+fp,
		"VOLE_REPO="+name,
		"VOLE_MAX_BLOB="+strconv.FormatInt(s.cfg.MaxBlobBytes, 10),
		"VOLE_LFS_DIR="+lfsRoot(s.cfg.LFS),
		"VOLE_LFS_MAX="+strconv.FormatInt(lfsMax(s.cfg.LFS), 10),
		"VOLE_LFS_WARN="+strconv.FormatInt(s.cfg.LFSWarnBytes, 10),
		"VOLE_AUDIT="+s.cfg.AuditPath,
		"VOLE_USERS_DB="+s.cfg.Identity.Path(),
		"VOLE_SPOOL="+s.cfg.SpoolDir,
		"VOLE_RUNS_DB="+s.cfg.RunsDB,
	)
	cmd.Stdin = struct{ io.Reader }{ch}
	cmd.Stdout = struct{ io.Writer }{ch}
	cmd.Stderr = struct{ io.Writer }{ch.Stderr()}

	start := time.Now()
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		code = 1
		if ee, ok := runErr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	s.cfg.Log.Info("ssh git", "user", user, "verb", strings.TrimPrefix(verb, "git-"),
		"repo", name, "exit", code, "duration", time.Since(start).String())
	exit(ch, code)
}

// repoName turns a git SSH path argument into a repo name. git sends either
// "/demo.git" (ssh:// URL) or "demo.git" (scp-like), and never anything we
// should trust as a path — so the result is a validated name, not a path.
func repoName(arg string) (string, bool) {
	arg = strings.TrimPrefix(arg, "/")
	arg = strings.TrimSuffix(arg, "/")
	if !strings.HasSuffix(arg, ".git") {
		return "", false
	}
	name := strings.TrimSuffix(arg, ".git")
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return "", false
	}
	if err := repo.ValidateName(name); err != nil {
		return "", false
	}
	return name, true
}

// splitCommand understands the quoting git uses: verb 'path'.
func splitCommand(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	started := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inSingle:
			if c == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(c)
			}
		case inDouble:
			if c == '"' {
				inDouble = false
			} else if c == '\\' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(c)
			}
		case c == '\'':
			inSingle, started = true, true
		case c == '"':
			inDouble, started = true, true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
			started = true
		case c == ' ' || c == '\t':
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteByte(c)
			started = true
		}
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("unterminated quote")
	}
	if started {
		out = append(out, cur.String())
	}
	return out, nil
}

func exit(ch xssh.Channel, code int) {
	ch.SendRequest("exit-status", false, xssh.Marshal(struct{ Status uint32 }{uint32(code)}))
}

func loadOrCreateHostKey(path string) (xssh.Signer, error) {
	if data, err := os.ReadFile(path); err == nil {
		blk, _ := pem.Decode(data)
		if blk == nil {
			return nil, fmt.Errorf("%s: not a PEM file", path)
		}
		key, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return xssh.NewSignerFromKey(key)
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	if err := secure.Mkdir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	blk := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := secure.WriteFile(path, blk); err != nil {
		return nil, err
	}
	return xssh.NewSignerFromKey(priv)
}

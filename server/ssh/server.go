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
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"rodent.software/vole/internal/secure"
	"strconv"
	"strings"
	"sync"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"rodent.software/vole/ci/logs"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/forge/sshsession"
)

const serverVersion = "SSH-2.0-vole"

const (
	// defaultHandshakeTimeout bounds one connection's handshake. A client that opens
	// a socket and says nothing would otherwise hold a connection slot, a goroutine
	// and a file descriptor for as long as it liked. The handshake is a few round
	// trips, so this is generous for a real client and fatal for a slowloris.
	defaultHandshakeTimeout = 20 * time.Second
	// maxChannelsPerConnection bounds the session channels one connection may have
	// open at once. Each accepted channel starts a goroutine and may start a
	// process, so the count is the client's leverage on the instance. Git opens one
	// or two; a session pool opens one per runner.
	maxChannelsPerConnection = 8
	// maxCommandBytes bounds the exec request line. The longest legitimate command
	// is a git verb with a repository path, so anything near this is a client
	// sending a payload it expects the server to parse.
	maxCommandBytes = 4 << 10
	// gitProcessWait is how long a git command waits for a process slot when the
	// instance is at its cap. A short wait absorbs a burst; past it the client is
	// told to come back rather than parked forever.
	gitProcessWait = 30 * time.Second
)

type Config struct {
	Identity     *identity.Store
	Repos        *repo.Store
	Instance     *forge.Instance
	Log          *slog.Logger
	HostKeyPath  string
	MaxBlobBytes int64
	// Quotas for one repository, handed to pre-receive. Zero disables a check.
	MaxRefs            int
	MaxMetadataEntries int
	MaxMetadataBytes   int64
	MaxRepoBytes       int64
	MaxLFSBytes        int64
	// AuditPath is handed to hooks so privileged operations can be recorded.
	AuditPath string
	// SpoolDir is where post-receive drops accepted push events.
	SpoolDir string
	// IndexDB is handed to post-receive so a push refreshes the read model.
	IndexDB string
	// Runs is the CI queue, served to runners over the vole-runner verb.
	Runs *runs.Store
	// Channels is the authoritative release-channel store; the CLI asks for it
	// over the vole-channel verb.
	Channels *channel.Store
	// LFS is the object store behind git-lfs-transfer.
	LFS *lfs.Store
	// Logs holds one file per CI attempt, streamed from the runner.
	Logs *logs.Store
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
	// MaxConnections bounds simultaneous connections on the listener. Zero uses a
	// default; see server/ssh's maxConnections.
	MaxConnections int
	// MaxGitProcesses bounds git processes across all connections. Zero uses a
	// default; see server/ssh's maxGitProcesses.
	MaxGitProcesses int
	// DispatchWorkflow queues a manual run. The server wires it after construction
	// because the dispatcher lives on the instance and the SSH server is one of its
	// callers, not the other way round.
	DispatchWorkflow func(repo, workflow, ref string, inputs map[string]string, actor string) (int, error)
	// RunFinished is called after a run's result is stored, so work that waits on
	// that result (an armed landing) can look now instead of on its next sweep. Nil
	// means nothing waits on results.
	RunFinished func()
	// HandshakeTimeout bounds how long a connection may take to complete the SSH
	// handshake. Zero uses the default.
	HandshakeTimeout time.Duration
	// Sessions is the table of one-use tokens the front door consumes. Nil means
	// this server takes no local requests, which is the direct mode's answer.
	Sessions *sshsession.Store
	// PublicHostKeyPath is sshd's public host key, in the front door's mode. When
	// it is set, a lease carries that key and this process creates no private host
	// key of its own: there is no listener here to present one on.
	PublicHostKeyPath string
}

type Server struct {
	cfg    Config
	sshCfg *xssh.ServerConfig
	mu     sync.Mutex
	// listeners are the sockets this server accepts on: one, unless a caller is
	// running the built-in listener and the front door side by side. Close ends
	// all of them, and removes the file behind a Unix socket.
	listeners []net.Listener

	// conns holds one token per open connection, and gitSlots one per running git
	// process. Both are channels rather than counters because taking a token is
	// also the wait.
	conns    chan struct{}
	gitSlots chan struct{}
	// done closes when the server is closing, so a lease parked on the queue answers
	// instead of sitting out its wait.
	done chan struct{}
	// live is the connections being served, and handlers waits for their goroutines
	// and session goroutines. Close ends them and returns only when nothing this
	// server started is still running: a closed server must not be writing into a
	// directory somebody is about to remove.
	live     map[net.Conn]struct{}
	handlers sync.WaitGroup
	closing  bool
	// hostKey is this instance's public host key as one authorized_keys line. It
	// travels with a lease so a job that acts as a bot can write the known_hosts
	// entry it needs without trusting whatever answers a scan.
	hostKey string

	// proposalMu and proposals rate-limit library pin update proposals. The
	// windows are fixed and process-local; the delegation itself is in each
	// consumer repository's declaration, not here.
	proposalMu sync.Mutex
	proposals  map[string][]time.Time

	// sweepOnce keeps one token sweeper per server, however many listeners ask
	// for one.
	sweepOnce sync.Once
	// refused throttles the "listener is full" warning. A flood is exactly when the
	// log must not become the next unbounded resource.
	refusedMu sync.Mutex
	refusedAt time.Time
}

// SetDispatchWorkflow wires the instance's manual-run operation after the SSH
// server exists. It is a setter rather than a Config field because the two objects
// reference each other through the instance.
func (s *Server) SetDispatchWorkflow(fn func(repo, workflow, ref string, inputs map[string]string, actor string) (int, error)) {
	s.cfg.DispatchWorkflow = fn
}

// SetRunFinished wires the notification for a stored run result. It is a setter for
// the same reason as SetDispatchWorkflow, and it must not block: it runs on the SSH
// session that reported the result.
func (s *Server) SetRunFinished(fn func()) {
	s.cfg.RunFinished = fn
}

// maxConnections is the configured listener cap, or the default when unset.
func (c Config) maxConnections() int {
	if c.MaxConnections > 0 {
		return c.MaxConnections
	}
	return 64
}

// handshakeTimeout is the configured handshake bound, or the default when unset.
func (c *Config) handshakeTimeout() time.Duration {
	if c != nil && c.HandshakeTimeout > 0 {
		return c.HandshakeTimeout
	}
	return defaultHandshakeTimeout
}

// maxGitProcesses is the configured process cap, or the default when unset.
func (c Config) maxGitProcesses() int {
	if c.MaxGitProcesses > 0 {
		return c.MaxGitProcesses
	}
	return 16
}

// New loads or creates the host key and prepares the SSH config.
//
// A front-door instance (PublicHostKeyPath set) has no SSH listener of its own:
// sshd authenticates, and the forced command reaches this process over a Unix
// socket that speaks a local protocol. In that mode the host key is sshd's
// public half, read here so a lease can hand a job the key it will actually see.
// Creating a private key nobody presents would be a secret with no purpose.
func New(cfg Config) (*Server, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	s := &Server{
		cfg:      cfg,
		conns:    make(chan struct{}, cfg.maxConnections()),
		gitSlots: make(chan struct{}, cfg.maxGitProcesses()),
		done:     make(chan struct{}),
		live:     make(map[net.Conn]struct{}),
	}
	var signer xssh.Signer
	if cfg.PublicHostKeyPath != "" {
		line, err := readPublicHostKey(cfg.PublicHostKeyPath)
		if err != nil {
			return nil, err
		}
		s.hostKey = line
	} else {
		var err error
		signer, err = loadOrCreateHostKey(cfg.HostKeyPath, cfg.Log)
		if err != nil {
			return nil, err
		}
		s.hostKey = strings.TrimSpace(string(xssh.MarshalAuthorizedKey(signer.PublicKey())))
	}

	s.sshCfg = &xssh.ServerConfig{
		ServerVersion: serverVersion,
		MaxAuthTries:  6,
		PublicKeyCallback: func(c xssh.ConnMetadata, key xssh.PublicKey) (*xssh.Permissions, error) {
			fp := xssh.FingerprintSHA256(key)
			name, ok := cfg.Identity.Lookup(fp)
			scoped := false
			if !ok && cfg.Runs != nil {
				// A run credential is a key for one job. It resolves to the account the
				// job acts as, but the session it opens is marked, because a job may do
				// less than its account: it may write as that account, not administer it.
				cred, err := cfg.Runs.RunCredential(fp, time.Now().UTC())
				if err == nil && cred != nil {
					if acct := cfg.Identity.Snapshot().ByName[cred.Account]; acct != nil && acct.Active() {
						name, ok, scoped = cred.Account, true, true
					}
				}
			}
			if !ok {
				cfg.Log.Warn("ssh: unknown key", "fingerprint", fp, "remote", c.RemoteAddr().String())
				return nil, fmt.Errorf("key not registered")
			}
			if !scoped {
				// Track the last use of a long-lived account key for the account
				// page. A failed timestamp update must not turn a valid key away.
				if err := cfg.Identity.UpdateKeyLastUsed(fp, time.Now().UTC()); err != nil {
					cfg.Log.Warn("ssh: record key last used", "fingerprint", fp, "error", err)
				}
			}
			ext := map[string]string{"user": name, "fingerprint": fp}
			if scoped {
				ext["credential"] = fp
			}
			return &xssh.Permissions{Extensions: ext}, nil
		},
	}
	if signer != nil {
		s.sshCfg.AddHostKey(signer)
	} else {
		s.sshCfg = nil
	}
	return s, nil
}

// readPublicHostKey turns sshd's public host key file into the one
// authorized_keys line a lease carries. A file that is missing or unreadable is a
// startup failure: a job handed a key that cannot verify its host fails at its
// first push, which is the worst place to learn it.
func readPublicHostKey(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("ssh: read the public host key: %w", err)
	}
	pub, _, _, _, err := xssh.ParseAuthorizedKey(data)
	if err != nil {
		return "", fmt.Errorf("ssh: %s is not an SSH public key: %w", path, err)
	}
	return strings.TrimSpace(string(xssh.MarshalAuthorizedKey(pub))), nil
}

func (s *Server) ListenAndServe(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve accepts SSH connections until the listener is closed.
func (s *Server) Serve(ln net.Listener) error {
	if s.sshCfg == nil {
		return errors.New("ssh: this instance serves the front door and accepts no SSH connections")
	}
	return s.accept(ln, s.handleConn)
}

// accept is the listener loop both transports share: the connection cap, the
// per-connection accounting, and the shutdown wait are the same work whether a
// connection starts with an SSH handshake or a framed request.
func (s *Server) accept(ln net.Listener, handle func(net.Conn)) error {
	s.mu.Lock()
	s.listeners = append(s.listeners, ln)
	s.mu.Unlock()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if strings.Contains(err.Error(), "use of closed") {
				return nil
			}
			return err
		}
		// Past the cap the connection is refused here, before a handshake, a
		// goroutine or a git process can be spent on it. The accept loop keeps
		// running, so the listener is never wedged behind a flood either.
		select {
		case s.conns <- struct{}{}:
		default:
			s.logRefused(conn)
			conn.Close()
			continue
		}
		if !s.track(conn) {
			// Close won the race for this connection: it is not being served.
			<-s.conns
			conn.Close()
			continue
		}
		go func(c net.Conn) {
			defer func() { <-s.conns }()
			defer s.handlers.Done()
			defer s.forget(c)
			handle(c)
		}(conn)
	}
}

// logRefused reports a connection the listener had no room for, at most once every
// ten seconds so a flood cannot fill the disk with the news.
func (s *Server) logRefused(conn net.Conn) {
	s.refusedMu.Lock()
	now := time.Now()
	silent := now.Sub(s.refusedAt) < 10*time.Second
	if !silent {
		s.refusedAt = now
	}
	s.refusedMu.Unlock()
	if silent {
		return
	}
	s.cfg.Log.Warn("ssh: connection refused, listener is at its cap",
		"remote", conn.RemoteAddr().String(), "max", cap(s.conns))
}

// acquireGitProcess takes one of the instance's git process slots. It waits a
// bounded time so a burst queues briefly instead of failing instantly, and reports
// whether it got one; the returned function releases it.
func (s *Server) acquireGitProcess(wait time.Duration) (func(), bool) {
	release := func() { <-s.gitSlots }
	select {
	case s.gitSlots <- struct{}{}:
		return release, true
	default:
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case s.gitSlots <- struct{}{}:
		return release, true
	case <-t.C:
		return nil, false
	}
}

// closeGrace bounds how long Close waits for connection handlers. A handler that is
// still running after this is reported rather than waited for.
const closeGrace = 10 * time.Second

// track records a connection to serve, or reports false when the server is already
// closing. Adding to the WaitGroup under the same lock that sets closing is what
// makes Close's wait well defined: every handler is either registered before the
// wait starts or never started.
func (s *Server) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.live[conn] = struct{}{}
	s.handlers.Add(1)
	return true
}

func (s *Server) forget(conn net.Conn) {
	s.mu.Lock()
	delete(s.live, conn)
	s.mu.Unlock()
}

// Close stops the listener, ends the connections being served, and waits for their
// goroutines. Waiting is the point: a server that has been closed has no handler
// left to write into its data directory, which is what a caller shutting down — or a
// test removing the temporary directory it handed the server — has to be able to
// assume.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closing {
		// Closing a closed server is a no-op rather than an error: every caller is a
		// shutdown path, and none of them can do anything about it.
		s.mu.Unlock()
		return nil
	}
	s.closing = true
	listeners := append([]net.Listener(nil), s.listeners...)
	live := make([]net.Conn, 0, len(s.live))
	for c := range s.live {
		live = append(live, c)
	}
	s.mu.Unlock()

	close(s.done)
	var err error
	for _, ln := range listeners {
		if cerr := ln.Close(); cerr != nil && err == nil {
			err = cerr
		}
		// net.Listen leaves a Unix socket file behind, and the next start has to
		// find the path free.
		if ua, ok := ln.Addr().(*net.UnixAddr); ok {
			_ = os.Remove(ua.Name)
		}
	}
	for _, c := range live {
		_ = c.Close()
	}
	// The wait is bounded because a git process stuck on a dead filesystem must not
	// hold up a shutdown forever. Everything a healthy handler does when its
	// connection ends — noticing the close, writing one last row — takes far less.
	finished := make(chan struct{})
	go func() {
		s.handlers.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(closeGrace):
		s.cfg.Log.Warn("ssh: connections did not finish closing", "grace", closeGrace)
	}
	return err
}

func (s *Server) handleConn(c net.Conn) {
	// The handshake is the one part of a connection with a deadline: a clone copies
	// a repository and a push receives a pack, and both are legitimately slow.
	if err := c.SetDeadline(time.Now().Add(s.cfg.handshakeTimeout())); err != nil {
		c.Close()
		return
	}
	sconn, chans, reqs, err := xssh.NewServerConn(c, s.sshCfg)
	if err != nil {
		c.Close()
		return
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		sconn.Close()
		return
	}
	defer sconn.Close()
	go xssh.DiscardRequests(reqs)

	// The account name is the authorization identity, resolved from the key at
	// the handshake and used unchanged everywhere downstream.
	user := sconn.Permissions.Extensions["user"]
	fp := sconn.Permissions.Extensions["fingerprint"]
	s.cfg.Log.Info("ssh connect", "user", user, "remote", sconn.RemoteAddr().String())

	// One token per open session channel. A flood is rejected at the channel layer
	// rather than spawning a goroutine per request.
	slots := make(chan struct{}, maxChannelsPerConnection)
	// Closed waits for the session goroutines, so a connection handler is not done
	// until the work it started is: Close relies on that.
	var sessions sync.WaitGroup
	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			s.rejectChannel(newCh, xssh.UnknownChannelType, "only session channels are supported")
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			s.rejectChannel(newCh, xssh.Prohibited, fmt.Sprintf(
				"at most %d open channels per connection", maxChannelsPerConnection))
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			<-slots
			continue
		}
		sessions.Add(1)
		go func(ch xssh.Channel, reqs <-chan *xssh.Request) {
			defer sessions.Done()
			defer func() { <-slots }()
			s.handleSession(ch, reqs, user, fp, sconn.RemoteAddr().String())
		}(ch, chReqs)
	}
	sessions.Wait()
}

func (s *Server) handleSession(ch xssh.Channel, reqs <-chan *xssh.Request, user, fp, remote string) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "exec":
			var payload struct{ Command string }
			if err := xssh.Unmarshal(req.Payload, &payload); err != nil {
				s.cfg.Log.Warn("ssh: malformed exec request", "user", user, "err", err)
				s.replyRequest(req, false, nil)
				return
			}
			s.exec(&sshSession{ch: ch, req: req}, payload.Command, user, fp, remote)
			return
		case "shell", "pty-req", "subsystem":
			// The request was refused, so there is no exec request to accept; the
			// exit status is what turns a client's attempt at a shell into a
			// failure instead of a hang.
			s.replyRequest(req, false, nil)
			fmt.Fprintf(ch, "vole: interactive shells are not available; push and fetch with git\n")
			(&sshSession{ch: ch}).Exit(1)
			return
		case "env":
			// Accepting client env would let a session rewrite VOLE_ACTOR.
			s.replyRequest(req, false, nil)
		default:
			s.replyRequest(req, false, nil)
		}
	}
}

func (s *Server) exec(ch Session, command, user, fp, remote string) {
	// A refusal is still answered on the channel rather than at the request
	// layer: replying false makes the client print "exec request failed on
	// channel 0" and the reason is lost. Nothing is ever executed on these
	// paths — the message is the whole response, and which stream it belongs on
	// is the verb's answer, not this closure's.
	refusal := refusalStream(ch, command)
	refuse := func(format string, args ...any) {
		s.acceptSession(ch, user)
		fmt.Fprintf(refusal, "vole: "+format+"\n", args...)
		ch.Exit(1)
	}

	// The exec line is the only client-supplied payload on this path. Refuse an
	// oversized one before parsing it: the longest legitimate command is a git verb
	// and a repository path.
	if len(command) > maxCommandBytes {
		s.cfg.Log.Warn("ssh: refused oversized command", "user", user, "bytes", len(command))
		refuse("command line is longer than %d bytes", maxCommandBytes)
		return
	}

	argv, err := splitCommand(command)
	if err != nil {
		refuse("malformed command")
		return
	}
	// A run credential is a key for one job, and the job may do less than its account:
	// push and fetch for its own repository, and ask who it is. Every other verb —
	// administering the instance, reading secrets, leasing work, landing a change — is
	// an account capability, and a credential that could reach them would be a
	// long-lived key with extra steps.
	cred, credErr := s.cfg.Runs.RunCredential(fp, time.Now().UTC())
	if credErr != nil {
		s.cfg.Log.Warn("ssh: cannot read a run credential", "fingerprint", fp, "err", credErr)
	}
	if cred != nil && !runCredentialAllows(argv) {
		refuse("a job credential may only push, fetch, ask who it is, and use its library's dependency verbs")
		return
	}
	// The CI runner is the one non-git verb. It reuses the same key identity rather
	// than introducing a token, and it is a stream: the runner leases jobs and
	// reports results over this channel.
	if len(argv) == 1 && argv[0] == "vole-runner" {
		s.acceptSession(ch, user)
		s.serveRunner(ch, user)
		ch.Exit(0)
		return
	}
	// `vole change merge` lands a change request. It moves a branch, so the rules
	// and the run results it needs live here, not in the caller's clone; the verb
	// takes a repository name and a request id and answers one line.
	if len(argv) >= 1 && argv[0] == "vole-change-merge" {
		release, ok := s.acquireGitProcess(gitProcessWait)
		if !ok {
			s.cfg.Log.Warn("ssh: no git process slot for a merge", "user", user)
			refuse("the server is busy running other git commands; try again shortly")
			return
		}
		defer release()
		s.acceptSession(ch, user)
		ch.Exit(s.serveChangeMerge(ch, argv, user, remote))
		return
	}
	// `vole change show` asks the instance about the combined result; the clone has
	// the commits but not the approvals or run results that answer it.
	if len(argv) >= 1 && argv[0] == "vole-change-status" {
		release, ok := s.acquireGitProcess(gitProcessWait)
		if !ok {
			s.cfg.Log.Warn("ssh: no git process slot for a status", "user", user)
			refuse("the server is busy running other git commands; try again shortly")
			return
		}
		defer release()
		s.acceptSession(ch, user)
		ch.Exit(s.serveChangeStatus(ch, argv, user, remote))
		return
	}
	// Reading the queue is the CLI counterpart of the runs page and a run's log.
	// The verbs check the repository's read capability and scope a run id to the
	// repository that owns it, exactly as the pages do.
	if len(argv) >= 1 && argv[0] == "vole-run-list" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveRunList(ch, argv, user))
		return
	}
	if len(argv) >= 1 && argv[0] == "vole-run-show" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveRunShow(ch, argv, user))
		return
	}
	if len(argv) >= 1 && argv[0] == "vole-run-log" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveRunLog(ch, argv, user))
		return
	}
	// Canceling and rerunning a run are writes to the repository's CI queue, not to a
	// ref. The verbs are the CLI counterparts of the buttons on the run page, and the
	// handlers ask the same maintainer capability before they touch the queue.
	if len(argv) >= 1 && argv[0] == "vole-run-cancel" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveRunCancel(ch, argv, user))
		return
	}
	if len(argv) >= 1 && argv[0] == "vole-run-rerun" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveRunRerun(ch, argv, user))
		return
	}
	// A manual workflow run is a write to the repository's CI queue, not to a ref.
	// The verb is the CLI counterpart of the browser's Run workflow form; the
	// dispatcher re-checks the maintainer capability before it queues anything.
	if len(argv) >= 1 && argv[0] == "vole-workflow-dispatch" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveWorkflowDispatch(ch, argv, user))
		return
	}
	// `vole workflow check` reads public cross-repository image definitions and
	// pinned library .vole/ trees through the instance, which can read exact
	// commits without asking for private access.
	if len(argv) >= 1 && argv[0] == "vole-workflow-image" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveWorkflowImage(ch, argv))
		return
	}
	// The library resolver was renamed with shared job definitions. Accept the
	// old verb as an alias until the compatibility window ends: older clients
	// still send it, and newer clients send it so they can talk to older servers.
	if len(argv) >= 1 && (argv[0] == "vole-job-definition-library" || argv[0] == "vole-workflow-library") {
		s.acceptSession(ch, user)
		ch.Exit(s.serveJobDefinitionLibrary(ch, argv))
		return
	}
	// Library dependency updates are the one cross-repository write a job may
	// request. A consumer must declare the library and path in its base branch, and
	// the server only creates a contributor branch and change request. A run
	// credential can use these verbs only for the repository it belongs to.
	if len(argv) >= 1 && (argv[0] == "vole-library-consumers" || argv[0] == "vole-library-pin-update") {
		if cred != nil {
			if len(argv) < 2 {
				refuse("a job credential must name its own repository")
				return
			}
			name, ok := repoName(argv[1])
			if !ok {
				refuse("invalid repository path")
				return
			}
			if cred.Repo != name {
				refuse("this job's credential is for %q, not %q", cred.Repo, name)
				return
			}
		}
		if argv[0] == "vole-library-pin-update" {
			release, ok := s.acquireGitProcess(gitProcessWait)
			if !ok {
				s.cfg.Log.Warn("ssh: no git process slot for a library update", "user", user)
				refuse("the server is busy running other git commands; try again shortly")
				return
			}
			defer release()
			s.acceptSession(ch, user)
			ch.Exit(s.serveLibraryPinUpdate(ch, argv, user))
			return
		}
		s.acceptSession(ch, user)
		ch.Exit(s.serveLibraryConsumers(ch, argv, user))
		return
	}
	// Repository secrets are a server-side store, so the CLI asks the instance for
	// them over the same key it pushes with: reading, writing and deleting are all
	// maintainer capabilities, re-checked here rather than trusted from the client.
	if len(argv) >= 1 && argv[0] == "vole-secret" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveSecret(ch, argv, user))
		return
	}
	// Release channels are server-side state, so the CLI asks the instance for
	// them over the same key it pushes with. The verbs re-check the repository
	// role and record the move in the audit log.
	if len(argv) >= 1 && argv[0] == "vole-channel" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveChannel(ch, argv, user))
		return
	}
	// The admin API is a fixed command set, not a shell. It is available only to
	// accounts marked as instance admins.
	if len(argv) >= 1 && argv[0] == "vole-admin" {
		s.acceptSession(ch, user)
		ch.Exit(s.serveAdmin(ch, argv[1:], user, remote))
		return
	}
	// git-lfs speaks its own protocol over an SSH remote: the client runs
	// `git-lfs-transfer <repo> upload|download` on the same connection family as
	// the push. No token changes hands; the key is the identity.
	if len(argv) == 3 && argv[0] == "git-lfs-transfer" {
		if cred != nil {
			name, ok := repoName(argv[1])
			if !ok {
				refuse("invalid repository path")
				return
			}
			if cred.Repo != name {
				refuse("this job's credential is for %q, not %q", cred.Repo, name)
				return
			}
		}
		s.serveLFS(ch, argv[1], argv[2], user)
		return
	}
	// The client cannot see the server's database, so the roster is served
	// read-only over the same key-authenticated channel it already uses for git:
	// one account name per line. `vole change` uses it to check a typed name
	// against the active roster, and it is the whole surface — nothing here is
	// writable.
	if len(argv) == 1 && argv[0] == "vole-roster" {
		s.acceptSession(ch, user)
		for _, name := range s.cfg.Identity.Roster() {
			fmt.Fprintln(ch, name)
		}
		s.cfg.Log.Info("ssh roster", "user", user, "accounts", s.cfg.Identity.Snapshot().Count)
		ch.Exit(0)
		return
	}
	// `vole whoami` asks the instance which account the presented key is. That
	// mapping exists only here: a client's git config holds a name somebody typed,
	// and guessing from it is how an issue ends up filed by an account that does
	// not exist. The second field is where a browser reads this instance, empty
	// when the operator has not set public_url — the caller that asks "who am I"
	// is usually the same one that wants to print a link to what it just wrote.
	// With a repository it also answers the effective role there, which is the
	// question `vole whoami --role` asks.
	if len(argv) >= 1 && argv[0] == "vole-whoami" && len(argv) <= 2 {
		repoArg := ""
		if len(argv) == 2 {
			name, ok := repoName(argv[1])
			if !ok {
				refuse("invalid repository path")
				return
			}
			if cred != nil && cred.Repo != name {
				refuse("this job's credential is for %q, not %q", cred.Repo, name)
				return
			}
			repoArg = argv[1]
		}
		s.acceptSession(ch, user)
		ch.Exit(s.serveWhoAmI(ch, user, repoArg))
		return
	}
	// An ordinary account key can authorize a short-lived link for adding a
	// passkey on another device. Run credentials are refused above with every
	// other server verb, and the identity store refuses bots.
	if len(argv) == 1 && argv[0] == "vole-passkey-enroll" {
		s.acceptSession(ch, user)
		ch.Exit(s.servePasskeyEnroll(ch, user))
		return
	}
	if len(argv) != 2 {
		refuse("only git-upload-pack, git-receive-pack, vole-admin, vole-roster, vole-whoami, vole-passkey-enroll, vole-runner, vole-change-merge, vole-change-status, vole-run-list, vole-run-show, vole-run-log, vole-run-cancel, vole-run-rerun, vole-workflow-dispatch, vole-workflow-image, vole-job-definition-library, vole-workflow-library, vole-library-consumers, vole-library-pin-update and vole-channel are available")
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

	// A credential names one repository. Anything else is a job reaching outside the
	// work it was given, even if its account could reach further.
	if cred != nil && cred.Repo != name {
		refuse("this job's credential is for %q, not %q", cred.Repo, name)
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
	// One process slot per git command, instance-wide. The connection and channel
	// caps bound how many sessions can ask; this bounds what they cost together.
	release, ok := s.acquireGitProcess(gitProcessWait)
	if !ok {
		s.cfg.Log.Warn("ssh: no git process slot", "user", user, "repo", name,
			"max", cap(s.gitSlots), "wait", gitProcessWait.String())
		refuse("the server is busy running other git commands; try again shortly")
		return
	}
	defer release()

	s.acceptSession(ch, user)

	cmd := exec.Command("git", strings.TrimPrefix(verb, "git-"), m.Dir)
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+m.Dir,
		"VOLE_ACTOR="+user,
		"VOLE_KEY_ID="+fp,
		"VOLE_REPO="+name,
		"VOLE_PAGES_REF="+s.cfg.PagesRef,
		"VOLE_MAX_BLOB="+strconv.FormatInt(s.cfg.MaxBlobBytes, 10),
		"VOLE_REPO_ID="+m.ID,
		"VOLE_MAX_REFS="+strconv.Itoa(s.cfg.MaxRefs),
		"VOLE_MAX_METADATA_ENTRIES="+strconv.Itoa(s.cfg.MaxMetadataEntries),
		"VOLE_MAX_METADATA_BYTES="+strconv.FormatInt(s.cfg.MaxMetadataBytes, 10),
		"VOLE_MAX_REPO_BYTES="+strconv.FormatInt(s.cfg.MaxRepoBytes, 10),
		"VOLE_MAX_LFS_BYTES="+strconv.FormatInt(s.cfg.MaxLFSBytes, 10),
		"VOLE_LFS_DIR="+lfsRoot(s.cfg.LFS),
		"VOLE_LFS_MAX="+strconv.FormatInt(lfsMax(s.cfg.LFS), 10),
		"VOLE_LFS_WARN="+strconv.FormatInt(s.cfg.LFSWarnBytes, 10),
		"VOLE_AUDIT="+s.cfg.AuditPath,
		"VOLE_INSTANCE_DB="+s.cfg.Identity.Path(),
		"VOLE_SPOOL="+s.cfg.SpoolDir,
		"VOLE_INDEX_DB="+s.cfg.IndexDB,
	)
	cmd.Stdin = struct{ io.Reader }{ch}
	cmd.Stdout = struct{ io.Writer }{ch}
	cmd.Stderr = struct{ io.Writer }{ch.Stderr()}

	start := time.Now()
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		code = 1
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			code = ee.ExitCode()
		}
	}
	s.cfg.Log.Info("ssh git", "user", user, "verb", strings.TrimPrefix(verb, "git-"),
		"repo", name, "exit", code, "duration", time.Since(start).String())
	ch.Exit(code)
}

// refusalStream is where a refusal for command belongs.
//
// Vole's own verbs are read by its CLI from the channel body, so a refusal
// there is an answer. git-upload-pack and git-receive-pack are reading a
// pkt-line stream from the channel body, where a sentence is not a frame: git
// drops it as "protocol error: bad line length character" and the operator
// learns nothing. Their refusals go to stderr, the SSH extended-data stream,
// which the client shows on its terminal instead of parsing it as protocol.
//
// The verb is decided from the raw first word because the two refusals that
// happen before exec parses the command — an oversized or malformed line —
// cannot know it from argv. A git client always sends git-upload-pack or
// git-receive-pack as that word.
func refusalStream(ch Session, command string) io.Writer {
	word := strings.TrimLeft(command, " \t")
	if i := strings.IndexAny(word, " \t"); i >= 0 {
		word = word[:i]
	}
	if word == "git-upload-pack" || word == "git-receive-pack" {
		return ch.Stderr()
	}
	return ch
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

func loadOrCreateHostKey(path string, log *slog.Logger) (xssh.Signer, error) {
	// The host key is the instance's long-term secret. A copy another account can
	// read is already disclosed, so a loose mode is corrected before the key is
	// used, and a mode that cannot be corrected fails startup: an instance that
	// cannot protect its key must not serve it.
	if changed, err := secure.HardenFileIfExists(path); err != nil {
		return nil, err
	} else if changed {
		log.Warn("tightened the SSH host key permissions", "path", path)
	}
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

func (s *Server) acceptSession(ch Session, user string) {
	if err := ch.Accept(); err != nil {
		s.cfg.Log.Warn("ssh: cannot accept session request", "user", user, "err", err)
	}
}

func (s *Server) replyRequest(req *xssh.Request, ok bool, payload []byte) {
	if err := req.Reply(ok, payload); err != nil {
		s.cfg.Log.Warn("ssh: cannot reply to request", "type", req.Type, "err", err)
	}
}

func (s *Server) rejectChannel(ch xssh.NewChannel, reason xssh.RejectionReason, message string) {
	if err := ch.Reject(reason, message); err != nil {
		s.cfg.Log.Warn("ssh: cannot reject channel", "type", ch.ChannelType(), "err", err)
	}
}

func runCredentialAllows(argv []string) bool {
	switch {
	case len(argv) >= 1 && argv[0] == "vole-whoami" && len(argv) <= 2:
		return true
	case len(argv) == 2 && (argv[0] == "git-upload-pack" || argv[0] == "git-receive-pack"):
		return true
	case len(argv) == 3 && argv[0] == "git-lfs-transfer":
		return true
	case len(argv) == 2 && argv[0] == "vole-library-consumers":
		return true
	case len(argv) == 7 && argv[0] == "vole-library-pin-update":
		return true
	default:
		return false
	}
}

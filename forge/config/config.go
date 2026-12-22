// Package config loads Vole's on-disk TOML configuration. One box, one file.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// The ways an instance may serve SSH. SSHListenTCP is the built-in listener;
// SSHListenSocket is the system sshd in front, with this process reached over a
// local socket; SSHListenAuto asks the boot helper (Linux) or serve startup
// (Windows) to choose on each boot; SSHListenNone serves no SSH surface at all.
const (
	SSHListenTCP    = "tcp"
	SSHListenSocket = "socket"
	SSHListenAuto   = "auto"
	SSHListenNone   = "none"
)

type Config struct {
	DataDir string `toml:"data_dir"`
	// HTTPAddr serves the web UI and anonymous git clone. When HTTPSAddr is
	// set it instead answers ACME HTTP-01 challenges and redirects to HTTPS.
	HTTPAddr string `toml:"http_addr"`
	// HTTPSAddr enables automatic HTTPS with ACME. Empty leaves TLS to a proxy.
	HTTPSAddr string `toml:"https_addr"`
	// ACMEEmail is the contact address given to the certificate authority.
	ACMEEmail string `toml:"acme_email"`
	// ACMEDomains are the host names Vole may obtain certificates for. When
	// empty, the host in PublicURL is used. Each host gets its own certificate.
	ACMEDomains []string `toml:"acme_domains"`
	// ACMECacheDir stores the ACME account key and issued certificates. Empty
	// means <data_dir>/acme.
	ACMECacheDir string `toml:"acme_cache_dir"`
	// ACMEDirectoryURL overrides the certificate authority, for a private ACME
	// server or the Let's Encrypt staging directory while testing.
	ACMEDirectoryURL string `toml:"acme_directory_url"`
	// SSHAddr is the only write githttp.
	SSHAddr string `toml:"ssh_addr"`
	// SSHMaxConnections bounds simultaneous connections on the SSH listener. Past
	// it a connection is closed before the handshake rather than queued, because a
	// queue is the unbounded thing the cap exists to avoid. Zero means 64: enough
	// for a team, small enough that a flood cannot take every file descriptor.
	SSHMaxConnections int `toml:"ssh_max_connections"`
	// SSHMaxGitProcesses bounds git processes across every SSH connection, so a
	// burst of sessions cannot turn into a burst of processes. Zero means 16, the
	// same order as git_http_max_concurrent.
	SSHMaxGitProcesses int `toml:"ssh_max_git_processes"`
	// SSHHandshakeTimeoutSeconds bounds how long a connection may take to finish the
	// SSH handshake, so a client that opens a socket and says nothing cannot hold a
	// connection slot indefinitely. Zero means 20.
	SSHHandshakeTimeoutSeconds int `toml:"ssh_handshake_timeout_seconds"`
	// SSHListen is how the SSH surface is served: "tcp" (this process accepts
	// SSH connections, the default), "socket" (the system sshd authenticates and
	// the forced command reaches this process over ssh_socket), "auto" (the
	// packaged boot helper puts sshd on 22 if it can, otherwise this process binds
	// 22 or falls back to 2222; on Windows serve resolves it directly at startup),
	// or "none".
	SSHListen string `toml:"ssh_listen"`
	// SSHAddrSet reports whether ssh_addr was present in the config file. In auto
	// mode an explicit ssh_addr is the operator's choice and is left alone; an
	// absent one lets the boot helper choose port 22 or its fallback.
	SSHAddrSet bool `toml:"-"`
	// SSHUser is the account name in generated clone URLs and, in the front
	// door's mode, the account sshd runs the forced command as. Changing it is how
	// a host that already has a `git` account for another forge keeps both.
	SSHUser string `toml:"ssh_user"`
	// SSHPublicHostKeyFile is sshd's public host key. In the front door's mode a
	// lease carries this key, because the client now verifies sshd rather than
	// data/ssh_host_ed25519_key. Empty in direct mode, where this process is the
	// SSH server and its own key is the one a job sees.
	SSHPublicHostKeyFile string `toml:"ssh_public_host_key_file"`
	// SSHSocket is the Unix socket `vole serve` listens on for the front door's
	// forced command, and the address `vole ssh-exec` connects to. It sits outside
	// data_dir on purpose: the `git` account must reach the socket without
	// reaching the repositories, the roster, or the host key. It is unused unless
	// the operator has enabled the front door by wiring sshd to it.
	SSHSocket string `toml:"ssh_socket"`
	// MaxBlobBytes rejects individual objects in pre-receive.
	MaxBlobBytes int64 `toml:"max_blob_bytes"`
	// GitHTTP enables the anonymous smart-HTTP read transport: clone, fetch and
	// the LFS downloads that share its URLs. It is on by default because reading a
	// public repository without an account is the point of a public repository.
	// An instance whose repositories are all internal can switch it off and get a
	// smaller anonymous surface; pushes are on SSH either way.
	GitHTTP bool `toml:"git_http"`
	// GitHTTPMaxConcurrent bounds simultaneous reads on that transport. Past it a
	// clone is refused with 503 and Retry-After rather than queued, because a
	// queue is another unbounded thing to hold.
	GitHTTPMaxConcurrent int `toml:"git_http_max_concurrent"`
	// GitHTTPMaxPerClient bounds simultaneous reads from one address. Zero
	// disables the per-client rule and leaves only the concurrency bound.
	GitHTTPMaxPerClient int `toml:"git_http_max_per_client"`
	// GitHTTPClientIPHeader names the request header a trusted proxy sets with the
	// client address, e.g. "X-Forwarded-For". Empty means the connection address is
	// the client, which is right when nothing is in front of Vole. Behind a proxy
	// without this, every visitor shares one identity and one per-client budget.
	GitHTTPClientIPHeader string `toml:"git_http_client_ip_header"`
	// GitHTTPTimeoutSeconds bounds one read, including the git process behind it.
	// A big clone over a slow link is minutes; a stalled one is hours.
	GitHTTPTimeoutSeconds int `toml:"git_http_timeout_seconds"`
	// ReceiveMaxBytes caps a whole push, enforced by git's own
	// receive.maxInputSize in each repo rather than by buffering in the proxy.
	ReceiveMaxBytes int64 `toml:"receive_max_bytes"`
	// RepoMaxRefs bounds the branches and tags in one repository. A contributor
	// can create refs in their own namespace and a maintainer can create tags, so
	// without a bound a repository's ref list is a number somebody else chooses —
	// and every listing, comparison and activity read walks it.
	RepoMaxRefs int `toml:"repo_max_refs"`
	// RepoMaxMetadataEntries bounds the files on the metadata branch: issues,
	// requests, comments and approvals. Every page load parses them, so this is the
	// bound on how slow one repository can make its own pages.
	RepoMaxMetadataEntries int `toml:"repo_max_metadata_entries"`
	// RepoMaxMetadataBytes bounds the total size of those files.
	RepoMaxMetadataBytes int64 `toml:"repo_max_metadata_bytes"`
	// RepoMaxBytes bounds a repository's on-disk objects. A push that would leave
	// the repository over this is refused, so the growth of a repository is bounded
	// by the cap plus one permitted push.
	RepoMaxBytes int64 `toml:"repo_max_bytes"`
	// RepoMaxLFSBytes bounds one repository's LFS objects, CI logs and run
	// artifacts. It is enforced where the bytes arrive, on the upload.
	RepoMaxLFSBytes int64 `toml:"repo_max_lfs_bytes"`
	// ContributorWritesPerHour bounds how many repository writes an untrusted
	// account may make from the browser in an hour: issues, comments, requests,
	// labels, state changes. It is deliberately not a per-account budget for
	// everybody — maintainers and admins are trusted roles that can already change
	// these rules, push shared branches and run the instance, so budgeting them
	// would slow their work without bounding anybody who could not do worse.
	ContributorWritesPerHour int `toml:"contributor_writes_per_hour"`
	// LFSObjectMaxBytes caps a single LFS object.
	LFSObjectMaxBytes int64 `toml:"lfs_object_max_bytes"`
	// LFSWarnBytes makes a push that commits a binary larger than this carry a
	// suggestion to track it with git-lfs. Zero disables the warning.
	LFSWarnBytes int64 `toml:"lfs_warn_bytes"`
	// LeaseSeconds is how long a runner may hold a job without a heartbeat before
	// the job is handed to somebody else.
	LeaseSeconds int `toml:"lease_seconds"`
	// MaxJobsPerRepo bounds how many jobs one repository may have running at once.
	// Zero means no bound: fairness is then ordering alone (the lease serves the
	// least busy repository first), which stops a burst taking the whole fleet but
	// does not limit one repository's footprint. A cap is what an operator wants
	// when they need the bound itself — one repository's build saturating every
	// runner on the instance — and it applies per repository, not per account.
	MaxJobsPerRepo int `toml:"max_jobs_per_repo"`
	// PagesDomain is the suffix a repository's site is served under:
	// <repo>.<pages_domain>. Empty disables site hosting entirely.
	PagesDomain string `toml:"pages_domain"`
	// PagesRef is the branch a site is read from. It is a normal branch, pushed
	// and reviewed like any other, so there is no export step to drift.
	PagesRef string `toml:"pages_ref"`
	// PagesProcs is how many `git cat-file --batch` processes serve blobs.
	// Reads parallelise across processes: measured at 12.1k req/s with one and
	// 24.8k with four.
	PagesProcs int `toml:"pages_procs"`
	// PagesCacheBytes caps the in-memory blob cache. The cache is required, not an
	// optimisation: cold git reads are ~1.2 ms p50, warm ones 0.075 ms.
	PagesCacheBytes int64 `toml:"pages_cache_bytes"`
	// OpenRegistration lets anyone create an account by registering a passkey.
	// Off by default: an instance with no public contribution policy should not
	// grow accounts just because it is reachable.
	OpenRegistration bool `toml:"open_registration"`
	// OpenRegistrationRole is the instance-wide role a self-registered account
	// gets. Empty or "none" preserves the old behaviour: the account has no
	// instance grant and only repository defaults apply. The role applies to
	// public repositories; "admin" is refused for self-registration.
	OpenRegistrationRole string `toml:"open_registration_role"`
	// InstanceName is the heading on the landing page. Empty uses "Vole".
	InstanceName string `toml:"instance_name"`
	// PublicURL is where this instance is reachable from a browser:
	// "https://forge.example.com" behind a proxy, normally. It is optional for a
	// read-only instance; browser login is enabled only when it is an https URL,
	// because WebAuthn is bound to that origin. It is also what the CLI uses to
	// print a link to something it just created.
	PublicURL string `toml:"public_url"`
	// DevLogin is a development-only escape hatch: when set to an account name,
	// a browser request from loopback is signed in as that account. It requires
	// dev_only, a loopback http_addr, and no public_url or https_addr, and the
	// instance logs a warning at startup. Never enable it on a shared instance.
	DevLogin string `toml:"dev_login"`
	// DevOnly acknowledges that this instance is a development instance. It is what
	// makes dev_login an explicit decision rather than a setting somebody copied
	// from an example: without it, dev_login is refused at startup.
	DevOnly bool `toml:"dev_only"`
	// SecretsKey names the file holding the key that seals repository secrets.
	// Empty means <data_dir>/secrets.key. It is a separate setting because the key
	// can then be kept somewhere the data directory's backups do not reach, which
	// is the difference between a backup of secrets and a backup of ciphertext.
	SecretsKey string `toml:"secrets_key"`

	// Path is the file Load was asked to read. Loaded reports whether it found a
	// non-empty file there; false means the built-in defaults are in use, which
	// the status page shows to an instance admin.
	Path   string `toml:"-"`
	Loaded bool   `toml:"-"`
}

func defaults() *Config {
	return &Config{
		DataDir:                    "./data",
		HTTPAddr:                   "127.0.0.1:8080",
		SSHAddr:                    "127.0.0.1:2222",
		SSHMaxConnections:          64,
		SSHMaxGitProcesses:         16,
		SSHHandshakeTimeoutSeconds: 20,
		SSHListen:                  SSHListenTCP,
		SSHUser:                    "git",
		SSHSocket:                  defaultSSHSocket(),
		MaxBlobBytes:               100 << 20, // 100 MiB per blob
		ReceiveMaxBytes:            1 << 30,   // 1 GiB per push

		GitHTTP:               true,
		GitHTTPMaxConcurrent:  16,
		GitHTTPMaxPerClient:   8,
		GitHTTPTimeoutSeconds: 600,

		LFSObjectMaxBytes: 2 << 30, // 2 GiB per LFS object
		LFSWarnBytes:      5 << 20, // flag binaries over 5 MiB that are not in LFS

		PagesRef:             "pages",
		PagesProcs:           4,
		PagesCacheBytes:      32 << 20, // 32 MiB holds several 10k-file sites
		OpenRegistrationRole: "none",
	}
}

// Load reads path, filling in defaults for anything absent, and resolves
// ssh_listen = "auto" from the boot helper's runtime overlay when one is
// present. A missing file is not an error: `vole serve` works out of the box.
func Load(path string) (*Config, error) {
	c, err := LoadRaw(path)
	if err != nil {
		return nil, err
	}
	if err := c.resolveAutoSSH(); err != nil {
		return nil, err
	}
	return c, nil
}

// LoadForServe is Load for a process about to bind the listeners. On Windows,
// where there is no boot helper and no sshd front door, it resolves
// ssh_listen = "auto" in memory: direct on port 22 when free, else 2222.
func LoadForServe(path string) (*Config, error) {
	c, err := LoadRaw(path)
	if err != nil {
		return nil, err
	}
	if err := c.resolveServeAutoSSH(); err != nil {
		return nil, err
	}
	return c, nil
}

// LoadRaw reads the file without resolving ssh_listen = "auto". The boot helper
// uses it because it is the process that decides what the overlay should say.
func LoadRaw(path string) (*Config, error) {
	c := defaults()
	c.Path = path
	if path != "" {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			md, err := toml.DecodeFile(path, c)
			if err != nil {
				return nil, fmt.Errorf("config %s: %w", path, err)
			}
			c.SSHAddrSet = md.IsDefined("ssh_addr")
			c.Loaded = true
		} else if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return c, nil
}

// AutoSSHFile is where the boot helper writes the resolved SSH mode for an
// instance. It lives beside the front-door socket so it is in a directory both
// the helper and the service already own, and it is never part of the operator's
// config file.
func (c *Config) AutoSSHFile() string {
	dir := filepath.Dir(strings.TrimSpace(c.SSHSocket))
	if dir == "" || dir == "." || dir == string(filepath.Separator) {
		return ""
	}
	return filepath.Join(dir, "ssh-auto.toml")
}

// sshAutoConfig is the subset the boot helper resolves. All three fields are
// written together so a stale socket key file cannot leak into direct mode.
type sshAutoConfig struct {
	SSHListen            string `toml:"ssh_listen"`
	SSHAddr              string `toml:"ssh_addr"`
	SSHPublicHostKeyFile string `toml:"ssh_public_host_key_file"`
}

// applyAutoOverlay reads the boot helper's runtime decision when it is present
// and applies it, reporting whether it did. An explicit ssh_listen or ssh_addr
// is handled by the callers before this.
func (c *Config) applyAutoOverlay() (bool, error) {
	if path := c.AutoSSHFile(); path != "" {
		st, err := os.Stat(path)
		switch {
		case err == nil && st.Size() > 0:
			var auto sshAutoConfig
			if _, err := toml.DecodeFile(path, &auto); err != nil {
				return false, fmt.Errorf("resolved SSH mode %s: %w", path, err)
			}
			if auto.SSHListen == "" {
				return false, fmt.Errorf("resolved SSH mode %s: ssh_listen is empty", path)
			}
			// Never let the overlay recurse back into auto.
			if auto.SSHListen == SSHListenAuto {
				return false, fmt.Errorf("resolved SSH mode %s: ssh_listen cannot be %q", path, SSHListenAuto)
			}
			c.SSHListen = auto.SSHListen
			c.SSHAddr = auto.SSHAddr
			c.SSHPublicHostKeyFile = auto.SSHPublicHostKeyFile
			return true, nil
		case err != nil && !os.IsNotExist(err):
			return false, err
		}
	}
	return false, nil
}

// resolveAutoSSH turns the "auto" switch into a concrete mode. An explicit
// ssh_addr is the operator saying "do not choose for me", so it always wins.
// Otherwise the boot helper's overlay is used; if the helper never ran, the
// service still starts on the conventional fallback instead of refusing to boot.
func (c *Config) resolveAutoSSH() error {
	if c.SSHListen != SSHListenAuto {
		return nil
	}
	if c.SSHAddrSet {
		c.SSHListen = SSHListenTCP
		return nil
	}
	if ok, err := c.applyAutoOverlay(); err != nil || ok {
		return err
	}
	c.SSHListen = SSHListenTCP
	c.SSHAddr = "0.0.0.0:2222"
	c.SSHPublicHostKeyFile = ""
	return nil
}

// resolveDirectAutoSSH chooses Vole's own listener without a system sshd: port
// 22 when it is free, otherwise the conventional 2222 fallback. Windows has
// neither a boot helper nor an sshd front door, so serve calls it at startup;
// portFree is a parameter so the decision can be tested without the network.
func (c *Config) resolveDirectAutoSSH(portFree func(addr string) bool) error {
	if c.SSHListen != SSHListenAuto {
		return nil
	}
	if c.SSHAddrSet {
		c.SSHListen = SSHListenTCP
		return nil
	}
	if ok, err := c.applyAutoOverlay(); err != nil || ok {
		return err
	}
	c.SSHListen = SSHListenTCP
	c.SSHPublicHostKeyFile = ""
	if portFree("0.0.0.0:22") {
		c.SSHAddr = "0.0.0.0:22"
	} else {
		c.SSHAddr = "0.0.0.0:2222"
	}
	return nil
}

// DefaultPath returns the config file to use when the operator did not name
// one. VOLE_CONFIG wins, then a vole.toml in the current directory, then the
// per-user instance at ~/.vole/vole.toml. If none exists it returns "vole.toml",
// which Load treats as the built-in defaults.
func DefaultPath() string {
	if p := strings.TrimSpace(os.Getenv("VOLE_CONFIG")); p != "" {
		return p
	}
	if fileExists("vole.toml") {
		return "vole.toml"
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".vole", "vole.toml")
		if fileExists(p) {
			return p
		}
	}
	return "vole.toml"
}

// ResolvePath applies DefaultPath when path is empty, so a command that did not
// receive --config still finds the instance the operator initialised.
func ResolvePath(path string) string {
	if path != "" {
		return path
	}
	return DefaultPath()
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func (c *Config) ReposDir() string { return filepath.Join(c.DataDir, "repos") }

// InstanceDB is the one database of authoritative instance state: accounts and
// the names they have ever held, SSH keys, passkeys, browser sessions, access
// rules, LFS locks, release channels, the CI queue and run
// history, and the sealed secret store. None of it is derived from Git and none
// of it is rebuilt by an index rebuild, which is why it is one file: everything
// here has to survive a restore together.
func (c *Config) InstanceDB() string { return filepath.Join(c.DataDir, "instance.db") }

// LegacyInstanceDB is where the roster lived before release channels joined it.
// It is named only by the startup check that refuses a data directory which has
// not been moved to instance.db.
func (c *Config) LegacyInstanceDB() string { return filepath.Join(c.DataDir, "users.db") }

// LegacyChannelsDB is the file release channels lived in before they joined the
// instance database. No release shipped it; it exists only on an instance that
// tracked main, and the startup check names it so a stray file is not left
// behind.
func (c *Config) LegacyChannelsDB() string { return filepath.Join(c.DataDir, "channels.db") }

// AuditLog records privileged operations, including every roster change.
func (c *Config) AuditLog() string { return filepath.Join(c.DataDir, "audit.log") }
func (c *Config) IndexDB() string  { return filepath.Join(c.DataDir, "index.db") }

// SecretsKeyPath is the AES-256 key that seals those values. It is created on
// first use at 0600; losing it means losing every stored value, and restoring a
// copy of the database beside a newly generated key is a restore that cannot read
// what it restored.
func (c *Config) SecretsKeyPath() string {
	if path := strings.TrimSpace(c.SecretsKey); path != "" {
		return path
	}
	return filepath.Join(c.DataDir, "secrets.key")
}

// Database is one SQLite file the instance owns. The list it belongs to is what
// `vole admin db` reports and backs up, so it is also the one place a new file
// has to be declared.
type Database struct {
	Name string
	Path string
	// Rebuildable is true for a database Vole can recreate from the repositories
	// on disk. A backup may skip it, and losing it costs time, not history.
	Rebuildable bool
}

// Databases lists every SQLite file in the data directory, authoritative ones
// first. Backup, hardening, and the admin commands walk this list rather than
// naming files themselves: a missed -wal file is otherwise a silent, and only
// sometimes visible, gap.
func (c *Config) Databases() []Database {
	return []Database{
		{Name: "instance.db", Path: c.InstanceDB()},
		{Name: "index.db", Path: c.IndexDB(), Rebuildable: true},
	}
}

// SpoolDir receives accepted push events from post-receive hooks.
func (c *Config) SpoolDir() string { return filepath.Join(c.DataDir, "queue", "spool") }

// LFSDir is the instance-wide content-addressed store. Objects are shared by
// every repository: the same artifact pushed twice costs one copy.
func (c *Config) LFSDir() string { return filepath.Join(c.DataDir, "lfs") }

// LogsDir holds one file per CI attempt. Logs are not content-addressed and are
// not shared, so they live outside the LFS pool.
func (c *Config) LogsDir() string { return filepath.Join(c.DataDir, "logs") }

// Lease returns how long a runner may hold a job without a heartbeat.
func (c *Config) Lease() time.Duration {
	if c.LeaseSeconds <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.LeaseSeconds) * time.Second
}
func (c *Config) SSHHostKey() string { return filepath.Join(c.DataDir, "ssh_host_ed25519_key") }

// ACMECachePath is where automatic-HTTPS state lives. The ACME account key is a
// secret, so it belongs beside the SSH host key rather than in a world-readable
// system directory.
func (c *Config) ACMECachePath() string {
	if dir := strings.TrimSpace(c.ACMECacheDir); dir != "" {
		return dir
	}
	return filepath.Join(c.DataDir, "acme")
}

// BaseURL is PublicURL without a trailing slash, so a caller can append
// "/<repo>/issues/<id>" without thinking about it.
func (c *Config) BaseURL() string { return strings.TrimRight(c.PublicURL, "/") }

// Sample renders a starter config for `vole admin init`.
func Sample() string {
	return `# Vole configuration
data_dir = "./data"

# Read-only: the web UI and anonymous git clone. Leave HTTPS off and terminate
# TLS in a proxy in front of this address, keeping the Host header intact because
# site requests are routed by hostname.
http_addr = "127.0.0.1:8080"

# Or let Vole obtain and renew its own certificates with ACME. Setting https_addr
# enables it; http_addr then answers ACME challenges and redirects to HTTPS, so
# it must be reachable on port 80. public_url below (or acme_domains) must name
# a host that resolves to this server.
# https_addr = ":443"
# http_addr = ":80"
# acme_email = "admin@example.com"
# acme_domains = ["forge.example.com"]
# acme_cache_dir = "./data/acme"
# Use the staging directory while testing to avoid a production rate limit.
# acme_directory_url = "https://acme-staging-v02.api.letsencrypt.org/directory"

# The only write githttp. Identity is the SSH key presented at handshake.
ssh_addr = "127.0.0.1:2222"

# Let the system sshd be the front door: it authenticates the key and runs a
# forced command that reaches this process over ssh_socket. "tcp" (the default)
# keeps this process's own SSH listener; "none" serves no SSH at all. With the
# front door on, ssh_addr names the address clone URLs should carry (sshd on 22)
# and ssh_public_host_key_file is sshd's public key, which a CI job verifies.
# ssh_listen = "socket"
# ssh_user = "git"
# ssh_socket = "/run/vole/ssh.sock"
# ssh_public_host_key_file = "/etc/ssh/ssh_host_ed25519_key.pub"

# Where a browser reads this instance. Set it to the canonical https URL to
# enable passkey login; WebAuthn is bound to this origin. The CLI also uses it to
# print the page for something it just created. Trailing slash is ignored.
# public_url = "https://forge.example.com"

# What the home page calls this forge. Empty uses "Vole".
# instance_name = "Acme Forge"

# Development only: sign loopback browser requests in as this account. Refused
# unless http_addr is a loopback address. Never enable this on a shared instance.
# dev_only = true
# dev_login = "you"

# Let anyone create an account by registering a passkey. New accounts have no
# repository-specific access; each repository's default role still applies.
# Off unless you are running an instance that wants public contributions.
# open_registration = true

# The instance-wide role a self-registered account gets. It applies to public
# repositories only; an instance admin still has admin access to every
# repository. Use "contributor" for an open-source instance. "admin" is refused.
# open_registration_role = "contributor"

# Reject individual blobs above this size (pre-receive). Point people at
# git-lfs instead.
max_blob_bytes = 104857600

# LFS objects live in a content-addressed store shared by every repository.
# This caps one object; anything larger is refused rather than spooled.
lfs_object_max_bytes = 2147483648

# A push that commits a binary bigger than this, and is not already an LFS
# pointer, gets a warning naming the git lfs track command. Zero disables it.
lfs_warn_bytes = 5242880

# How many jobs one repository may have running at once. Zero disables the bound,
# which leaves fairness as ordering alone: the lease serves the least busy
# repository first, so a burst cannot take the whole fleet, but nothing limits how
# much of it one repository uses. Set it when one repository's build saturates the
# instance and the ordering is not enough.
# max_jobs_per_repo = 4

# Static sites: a repository's pages branch is served at
# <repo>.<pages_domain>. Leave empty to serve no sites at all.
# pages_domain = "pages.example.com"
# pages_ref = "pages"
# pages_procs = 4
# pages_cache_bytes = 33554432

# Cap a whole push. Enforced by git's receive.maxInputSize in each repo, because
# receive-pack indexes a pack in memory and a large push costs its own size in
# RSS.
receive_max_bytes = 1073741824
`
}

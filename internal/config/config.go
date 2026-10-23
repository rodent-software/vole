// Package config loads Vole's on-disk TOML configuration. One box, one file.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"
)

type Config struct {
	DataDir string `toml:"data_dir"`
	// HTTPAddr serves the read-only web UI and anonymous git clone.
	HTTPAddr string `toml:"http_addr"`
	// SSHAddr is the only write transport.
	SSHAddr string `toml:"ssh_addr"`
	// MaxBlobBytes rejects individual objects in pre-receive.
	MaxBlobBytes int64 `toml:"max_blob_bytes"`
	// ReceiveMaxBytes caps a whole push, enforced by git's own
	// receive.maxInputSize in each repo rather than by buffering in the proxy.
	ReceiveMaxBytes int64 `toml:"receive_max_bytes"`
	// LFSObjectMaxBytes caps a single LFS object.
	LFSObjectMaxBytes int64 `toml:"lfs_object_max_bytes"`
	// LFSWarnBytes makes a push that commits a binary larger than this carry a
	// suggestion to track it with git-lfs. Zero disables the warning.
	LFSWarnBytes int64 `toml:"lfs_warn_bytes"`
	// LeaseSeconds is how long a runner may hold a job without a heartbeat before
	// the job is handed to somebody else.
	LeaseSeconds int `toml:"lease_seconds"`

	Path string `toml:"-"`
}

func defaults() *Config {
	return &Config{
		DataDir:         "./data",
		HTTPAddr:        "127.0.0.1:8080",
		SSHAddr:         "127.0.0.1:2222",
		MaxBlobBytes:    100 << 20, // 100 MiB per blob
		ReceiveMaxBytes: 1 << 30,   // 1 GiB per push

		LFSObjectMaxBytes: 2 << 30, // 2 GiB per LFS object
		LFSWarnBytes:      5 << 20, // flag binaries over 5 MiB that are not in LFS
	}
}

// Load reads path, filling in defaults for anything absent. A missing file is
// not an error: `vole serve` works out of the box.
func Load(path string) (*Config, error) {
	c := defaults()
	c.Path = path
	if path != "" {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			if _, err := toml.DecodeFile(path, c); err != nil {
				return nil, fmt.Errorf("config %s: %w", path, err)
			}
		} else if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return c, nil
}

func (c *Config) ReposDir() string { return filepath.Join(c.DataDir, "repos") }

// SystemRepo is the instance repository: the user roster lives on its main
// branch, and later the instance's landing page will live there too.
func (c *Config) SystemRepo() string { return filepath.Join(c.DataDir, "system.git") }

// AuditLog records privileged operations. Roster history also lives in git.
func (c *Config) AuditLog() string { return filepath.Join(c.DataDir, "audit.log") }
func (c *Config) IndexDB() string  { return filepath.Join(c.DataDir, "index.db") }

// RunsDB holds the CI queue and finished runs. Unlike index.db it is not derived:
// a run happened or it did not.
func (c *Config) RunsDB() string { return filepath.Join(c.DataDir, "runs.db") }

// SpoolDir receives accepted push events from post-receive hooks.
func (c *Config) SpoolDir() string { return filepath.Join(c.DataDir, "queue", "spool") }

// LFSDir is the instance-wide content-addressed store. Objects are shared by
// every repository: the same artifact pushed twice costs one copy.
func (c *Config) LFSDir() string { return filepath.Join(c.DataDir, "lfs") }

// Lease returns how long a runner may hold a job without a heartbeat.
func (c *Config) Lease() time.Duration {
	if c.LeaseSeconds <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.LeaseSeconds) * time.Second
}
func (c *Config) InstanceKey() string { return filepath.Join(c.DataDir, "instance.key") }
func (c *Config) SSHHostKey() string  { return filepath.Join(c.DataDir, "ssh_host_ed25519_key") }

// Sample renders a starter config for `vole init`.
func Sample() string {
	return `# Vole configuration
data_dir = "./data"

# Read-only: the web UI and anonymous git clone.
http_addr = "127.0.0.1:8080"

# The only write transport. Identity is the SSH key presented at handshake.
ssh_addr = "127.0.0.1:2222"

# Reject individual blobs above this size (pre-receive). Point people at
# git-lfs instead.
max_blob_bytes = 104857600

# LFS objects live in a content-addressed store shared by every repository.
# This caps one object; anything larger is refused rather than spooled.
lfs_object_max_bytes = 2147483648

# A push that commits a binary bigger than this, and is not already an LFS
# pointer, gets a warning naming the git lfs track command. Zero disables it.
lfs_warn_bytes = 5242880

# Cap a whole push. Enforced by git's receive.maxInputSize in each repo, because
# receive-pack indexes a pack in memory and a large push costs its own size in
# RSS.
receive_max_bytes = 1073741824
`
}

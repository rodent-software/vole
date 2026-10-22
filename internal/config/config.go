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
	DataDir         string   `toml:"data_dir"`
	Addr            string   `toml:"addr"`
	AdminUsers      []string `toml:"admin_users"`
	MaxPushBytes    int64    `toml:"max_push_bytes"`
	PushConcurrency int      `toml:"push_concurrency"`
	QueueTimeout    string   `toml:"queue_timeout"`
	MaxBlobBytes    int64    `toml:"max_blob_bytes"`
	SessionTTL      string   `toml:"session_ttl"`

	// Derived, not serialised.
	QueueTimeoutDur time.Duration `toml:"-"`
	SessionTTLDur   time.Duration `toml:"-"`
	Path            string        `toml:"-"`
}

func defaults() *Config {
	return &Config{
		DataDir:         "./data",
		Addr:            "127.0.0.1:8080",
		MaxPushBytes:    1 << 30, // 1 GiB: a 1 GiB push peaks at ~1.13 GB of git RSS
		PushConcurrency: 1,
		QueueTimeout:    "5m",
		MaxBlobBytes:    100 << 20, // 100 MiB per blob
		SessionTTL:      "720h",
	}
}

// Load reads path, filling in defaults for anything absent. A missing file is
// not an error: a bare `vole serve` works out of the box.
func Load(path string) (*Config, error) {
	c := defaults()
	c.Path = path
	if path != "" {
		st, err := os.Stat(path)
		switch {
		case err == nil && st.Size() > 0:
			if _, err := toml.DecodeFile(path, c); err != nil {
				return nil, fmt.Errorf("config %s: %w", path, err)
			}
		case err != nil && !os.IsNotExist(err):
			return nil, err
		}
	}
	var err error
	if c.QueueTimeoutDur, err = time.ParseDuration(c.QueueTimeout); err != nil {
		return nil, fmt.Errorf("queue_timeout: %w", err)
	}
	if c.SessionTTLDur, err = time.ParseDuration(c.SessionTTL); err != nil {
		return nil, fmt.Errorf("session_ttl: %w", err)
	}
	return c, nil
}

func (c *Config) ReposDir() string    { return filepath.Join(c.DataDir, "repos") }
func (c *Config) AuthDB() string      { return filepath.Join(c.DataDir, "auth.db") }
func (c *Config) IndexDB() string     { return filepath.Join(c.DataDir, "index.db") }
func (c *Config) SpoolDir() string    { return filepath.Join(c.DataDir, "spool") }
func (c *Config) InstanceKey() string { return filepath.Join(c.DataDir, "instance.key") }

func (c *Config) IsAdmin(user string) bool {
	for _, a := range c.AdminUsers {
		if a == user {
			return true
		}
	}
	return false
}

// Sample renders a starter config for `vole init`.
func Sample() string {
	return `# Vole configuration
data_dir = "./data"
addr = "127.0.0.1:8080"

# Users listed here may create and delete repositories.
admin_users = []

# A 1 GiB push peaks at about 1.13 GB of git RSS, so the cap and the concurrency
# limit are memory guards, not politeness.
max_push_bytes = 1073741824
push_concurrency = 1
queue_timeout = "5m"

# Reject individual blobs above this size. Point people at git-lfs instead.
max_blob_bytes = 104857600

session_ttl = "720h"
`
}

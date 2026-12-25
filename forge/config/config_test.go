package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestDefaultPathFindsThePerUserInstance is the flow `vole admin init --dir
// ~/.vole` promises: later commands find that config without --config.
func TestDefaultPathFindsThePerUserInstance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	if got := DefaultPath(); got != "vole.toml" {
		t.Fatalf("default path with no instance = %q, want vole.toml", got)
	}

	homeConfig := filepath.Join(home, ".vole", "vole.toml")
	if err := os.MkdirAll(filepath.Dir(homeConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeConfig, []byte("data_dir = \"/tmp/vole-data\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultPath(); got != homeConfig {
		t.Fatalf("default path = %q, want %q", got, homeConfig)
	}

	// A config in the working directory belongs to the checkout or instance the
	// operator is standing in, so it wins over the home instance.
	if err := os.WriteFile("vole.toml", []byte("data_dir = \"./data\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultPath(); got != "vole.toml" {
		t.Fatalf("local config did not win: %q", got)
	}

	// An explicit environment choice wins over both.
	t.Setenv("VOLE_CONFIG", "/srv/vole/vole.toml")
	if got := DefaultPath(); got != "/srv/vole/vole.toml" {
		t.Fatalf("VOLE_CONFIG did not win: %q", got)
	}
}

// TestResolvePathKeepsExplicitChoice: an empty path means discover, but a named
// path must never be silently replaced.
func TestResolvePathKeepsExplicitChoice(t *testing.T) {
	t.Setenv("VOLE_CONFIG", "/from/env.toml")
	if got := ResolvePath("/explicit/vole.toml"); got != "/explicit/vole.toml" {
		t.Fatalf("ResolvePath explicit = %q", got)
	}
	if got := ResolvePath(""); got != "/from/env.toml" {
		t.Fatalf("ResolvePath empty = %q", got)
	}
}

// A mistyped TOML tag does not fail anything: the key is simply ignored and the
// default applies, which is invisible until somebody's cap does nothing. So the one
// setting whose absence is a *silent* policy change is pinned here.
func TestMaxJobsPerRepoLoads(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(path, []byte("max_jobs_per_repo = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxJobsPerRepo != 3 {
		t.Fatalf("MaxJobsPerRepo = %d, want 3", c.MaxJobsPerRepo)
	}

	// Absent means no bound, which is the behaviour before the key existed.
	unset, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if unset.MaxJobsPerRepo != 0 {
		t.Fatalf("default = %d, want 0 (no cap)", unset.MaxJobsPerRepo)
	}
}

// Automatic HTTPS is opted into by naming an address; the rest of the settings
// only matter once that switch is on, so pin their TOML names as a group.
func TestACMESettingsLoad(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "vole.toml")
	body := `https_addr = ":443"
acme_email = "admin@example.com"
acme_domains = ["forge.example.com", "git.example.com"]
acme_cache_dir = "/var/lib/vole/acme"
acme_directory_url = "https://acme-staging-v02.api.letsencrypt.org/directory"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPSAddr != ":443" {
		t.Fatalf("HTTPSAddr = %q", c.HTTPSAddr)
	}
	if c.ACMEEmail != "admin@example.com" {
		t.Fatalf("ACMEEmail = %q", c.ACMEEmail)
	}
	if got := len(c.ACMEDomains); got != 2 || c.ACMEDomains[0] != "forge.example.com" {
		t.Fatalf("ACMEDomains = %v", c.ACMEDomains)
	}
	if got := c.ACMECachePath(); got != "/var/lib/vole/acme" {
		t.Fatalf("ACMECachePath = %q", got)
	}
	if c.ACMEDirectoryURL != "https://acme-staging-v02.api.letsencrypt.org/directory" {
		t.Fatalf("ACMEDirectoryURL = %q", c.ACMEDirectoryURL)
	}
}

// Load records whether it actually read a file, so the status page can tell an
// operator whether the effective values came from disk or the built-in defaults.
func TestLoadRecordsTheSource(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(path, []byte("data_dir = \"/srv/vole\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Loaded || c.Path != path {
		t.Fatalf("loaded config = %+v, want Loaded with path %q", c, path)
	}

	missing, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if missing.Loaded {
		t.Fatal("a missing config file was reported as loaded")
	}
}

// The packaged config asks for ssh_listen = "auto". Without a boot helper
// overlay the service must still start, on the conventional fallback.
func TestAutoSSHFallsBackWhenTheHelperDidNotRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "vole.toml")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("ssh_socket = %q\nssh_listen = \"auto\"\n", filepath.Join(dir, "ssh.sock"))), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.SSHListen != SSHListenTCP || c.SSHAddr != "0.0.0.0:2222" {
		t.Fatalf("auto fallback = %q on %q, want tcp on 0.0.0.0:2222", c.SSHListen, c.SSHAddr)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("the fallback does not validate: %v", err)
	}
}

// The helper's runtime overlay chooses the mode without rewriting vole.toml.
func TestAutoSSHUsesTheHelperOverlay(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	socket := filepath.Join(dir, "ssh.sock")
	path := filepath.Join(dir, "vole.toml")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("data_dir = %q\nssh_socket = %q\nssh_listen = \"auto\"\n", filepath.Join(dir, "data"), socket)), 0o644); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.ToSlash(filepath.Join(dir, "ssh_host_ed25519_key.pub"))
	overlay := fmt.Sprintf("ssh_listen = \"socket\"\nssh_addr = \"0.0.0.0:22\"\nssh_public_host_key_file = %q\n", keyPath)
	if err := os.WriteFile(filepath.Join(dir, "ssh-auto.toml"), []byte(overlay), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.SSHListen != SSHListenSocket || c.SSHAddr != "0.0.0.0:22" ||
		c.SSHPublicHostKeyFile != keyPath {
		t.Fatalf("resolved config = listen %q addr %q key %q", c.SSHListen, c.SSHAddr, c.SSHPublicHostKeyFile)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("the overlay does not validate: %v", err)
	}
	raw, err := LoadRaw(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw.SSHListen != SSHListenAuto {
		t.Fatalf("LoadRaw resolved auto to %q; the helper needs the raw value", raw.SSHListen)
	}
}

// Windows has no boot helper or sshd front door, so serve resolves auto in
// memory: port 22 when free, else the conventional 2222 fallback.
func TestDirectAutoSSHChooses22Or2222(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	free := &Config{
		SSHListen:            SSHListenAuto,
		SSHSocket:            filepath.Join(dir, "ssh.sock"),
		SSHPublicHostKeyFile: "/stale/host_key.pub",
	}
	probed := ""
	if err := free.resolveDirectAutoSSH(func(addr string) bool {
		probed = addr
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if probed != "0.0.0.0:22" {
		t.Fatalf("probed %q, want port 22", probed)
	}
	if free.SSHListen != SSHListenTCP || free.SSHAddr != "0.0.0.0:22" || free.SSHPublicHostKeyFile != "" {
		t.Fatalf("free direct auto = listen %q addr %q key %q", free.SSHListen, free.SSHAddr, free.SSHPublicHostKeyFile)
	}

	busy := &Config{SSHListen: SSHListenAuto, SSHSocket: filepath.Join(dir, "ssh.sock")}
	if err := busy.resolveDirectAutoSSH(func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if busy.SSHListen != SSHListenTCP || busy.SSHAddr != "0.0.0.0:2222" {
		t.Fatalf("busy direct auto = listen %q addr %q", busy.SSHListen, busy.SSHAddr)
	}

	explicit := &Config{
		SSHListen:  SSHListenAuto,
		SSHAddr:    "127.0.0.1:2200",
		SSHAddrSet: true,
		SSHSocket:  filepath.Join(dir, "ssh.sock"),
	}
	if err := explicit.resolveDirectAutoSSH(func(string) bool {
		t.Fatal("an explicit ssh_addr must not probe port 22")
		return false
	}); err != nil {
		t.Fatal(err)
	}
	if explicit.SSHListen != SSHListenTCP || explicit.SSHAddr != "127.0.0.1:2200" {
		t.Fatalf("explicit direct auto = listen %q addr %q", explicit.SSHListen, explicit.SSHAddr)
	}

	overlay := filepath.Join(dir, "ssh-auto.toml")
	if err := os.WriteFile(overlay, []byte("ssh_listen = \"tcp\"\nssh_addr = \"0.0.0.0:2200\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	withOverlay := &Config{SSHListen: SSHListenAuto, SSHSocket: filepath.Join(dir, "ssh.sock")}
	if err := withOverlay.resolveDirectAutoSSH(func(string) bool {
		t.Fatal("an existing overlay must win over probing port 22")
		return false
	}); err != nil {
		t.Fatal(err)
	}
	if withOverlay.SSHListen != SSHListenTCP || withOverlay.SSHAddr != "0.0.0.0:2200" {
		t.Fatalf("overlay direct auto = listen %q addr %q", withOverlay.SSHListen, withOverlay.SSHAddr)
	}
}

// An explicit ssh_addr is the operator saying "do not choose for me", even when
// ssh_listen is auto and an old overlay is still on disk.
func TestAutoSSHLeavesAnExplicitAddressAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "vole.toml")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("ssh_socket = %q\nssh_listen = \"auto\"\nssh_addr = \"127.0.0.1:2200\"\n", filepath.Join(dir, "ssh.sock"))), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ssh-auto.toml"), []byte("ssh_listen = \"socket\"\nssh_addr = \"0.0.0.0:22\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.SSHListen != SSHListenTCP || c.SSHAddr != "127.0.0.1:2200" {
		t.Fatalf("explicit address was overridden: %q on %q", c.SSHListen, c.SSHAddr)
	}
}

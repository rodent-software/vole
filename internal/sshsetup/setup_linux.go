//go:build linux

package sshsetup

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/internal/sshdconfig"
)

var (
	sshdConfigPath = "/etc/ssh/sshd_config"
	managedDropIn  = "/etc/ssh/vole.conf"
	hostKeyFiles   = []string{
		"/etc/ssh/ssh_host_ed25519_key.pub",
		"/etc/ssh/ssh_host_ecdsa_key.pub",
		"/etc/ssh/ssh_host_rsa_key.pub",
	}
)

// Options are the inputs to the boot helper.
type Options struct {
	// ConfigPath is the vole.toml to resolve.
	ConfigPath string
}

// Run resolves ssh_listen = "auto" for one boot. It must run as root because the
// front door writes /etc/ssh and reloads sshd. An explicit ssh_listen or
// ssh_addr is left alone.
func Run(opts Options) (Result, error) {
	if os.Geteuid() != 0 {
		return Result{}, errors.New("ssh-setup must run as root")
	}
	cfgPath := strings.TrimSpace(opts.ConfigPath)
	if cfgPath == "" {
		cfgPath = config.ResolvePath("")
	}
	cfgPath, err := filepath.Abs(cfgPath)
	if err != nil {
		return Result{}, err
	}
	cfg, err := config.LoadRaw(cfgPath)
	if err != nil {
		return Result{}, err
	}
	if cfg.SSHListen != config.SSHListenAuto {
		return Result{Detail: fmt.Sprintf("ssh_listen = %q is explicit; leaving it alone", cfg.SSHListen)}, nil
	}
	if cfg.SSHAddrSet {
		// The operator named an address. `vole serve` already treats that as an
		// explicit direct mode; remove a stale auto overlay so nothing ambiguous
		// remains on disk.
		if path := cfg.AutoSSHFile(); path != "" {
			_ = os.Remove(path)
		}
		return Result{Detail: fmt.Sprintf("ssh_addr = %q is explicit; leaving it alone", cfg.SSHAddr)}, nil
	}

	if entry, ok := passwdEntry(cfg.SSHUser); ok {
		// Create the socket directory with the group both accounts share even
		// when the fallback is chosen now, so a later switch to the front door
		// does not inherit a root-owned 0755 directory.
		if err := ensureSocketDir(cfg, entry); err != nil {
			return Result{}, err
		}
	}

	resolved, frontDoorErr := tryFrontDoor(cfg, cfgPath)
	if frontDoorErr != nil {
		switch {
		case sshUnitEnabled():
			resolved = &Result{Listen: config.SSHListenTCP, Addr: "0.0.0.0:2222",
				Detail: "sshd is configured but unavailable; fallback on port 2222"}
		case portFree("0.0.0.0:22"):
			resolved = &Result{Listen: config.SSHListenTCP, Addr: "0.0.0.0:22",
				Detail: "direct listener on port 22"}
		default:
			resolved = &Result{Listen: config.SSHListenTCP, Addr: "0.0.0.0:2222",
				Detail: "port 22 unavailable; fallback on port 2222"}
		}
	}
	if err := writeOverlay(cfg.AutoSSHFile(), *resolved); err != nil {
		return Result{}, err
	}
	return *resolved, nil
}

func tryFrontDoor(cfg *config.Config, cfgPath string) (*Result, error) {
	sshd, err := findSSHD()
	if err != nil {
		return nil, err
	}
	unit := activeSSHUnit()
	if unit == "" {
		return nil, errors.New("sshd is not active")
	}
	shell := sshdconfig.LinuxDefaults().Shell
	entry, ok := passwdEntry(cfg.SSHUser)
	if !ok || entry.Shell != shell {
		return nil, fmt.Errorf("account %q is missing or does not have %s as its shell", cfg.SSHUser, shell)
	}
	hostKey := firstExisting(hostKeyFiles)
	if hostKey == "" {
		return nil, errors.New("sshd has no public host key")
	}
	if err := ensureSocketDir(cfg, entry); err != nil {
		return nil, err
	}

	originalConfig, err := os.ReadFile(sshdConfigPath)
	if err != nil {
		return nil, err
	}
	destination := managedDropIn
	if existing := findVoleInclude(originalConfig); existing != "" {
		destination = existing
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if exe, err = filepath.Abs(exe); err != nil {
		return nil, err
	}
	desired := []byte(sshdconfig.Render(sshdconfig.Options{
		Platform:    "linux",
		Destination: destination,
		User:        cfg.SSHUser,
		ServiceUser: "vole",
		Shell:       shell,
		Socket:      cfg.SSHSocket,
		Vole:        exe,
		Config:      cfgPath,
	}))

	dropInChanged := false
	var dropInRestore dropInSnapshot
	if destination == managedDropIn {
		dropInChanged, dropInRestore, err = writeIfChanged(destination, desired, 0o644)
		if err != nil {
			return nil, err
		}
	} else if st, statErr := os.Stat(destination); statErr != nil || st.IsDir() {
		if statErr != nil {
			return nil, statErr
		}
		return nil, fmt.Errorf("%s is not a file", destination)
	}
	newConfig, added := EnsureInclude(originalConfig, destination)
	configChanged := false
	configMode := os.FileMode(0o644)
	if st, err := os.Stat(sshdConfigPath); err == nil {
		configMode = st.Mode().Perm()
	}
	if added {
		if err := writeAtomic(sshdConfigPath, newConfig, configMode); err != nil {
			restoreDropIn(dropInRestore)
			return nil, err
		}
		configChanged = true
	}
	rollback := func() {
		if configChanged {
			_ = writeAtomic(sshdConfigPath, originalConfig, configMode)
		}
		if dropInChanged {
			restoreDropIn(dropInRestore)
		}
	}

	if out, err := exec.Command(sshd, "-t").CombinedOutput(); err != nil {
		rollback()
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("sshd -t rejected the front door: %s", msg)
	}
	if unit == "ssh.service" || unit == "sshd.service" {
		if out, err := exec.Command("systemctl", "reload", unit).CombinedOutput(); err != nil {
			rollback()
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return nil, fmt.Errorf("systemctl reload %s: %s", unit, msg)
		}
	}
	return &Result{
		Listen:  config.SSHListenSocket,
		Addr:    "0.0.0.0:22",
		HostKey: hostKey,
		Detail:  fmt.Sprintf("system sshd front door on port 22 (%s)", unit),
	}, nil
}

func findSSHD() (string, error) {
	for _, path := range []string{"/usr/sbin/sshd", "/usr/local/sbin/sshd"} {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path, nil
		}
	}
	if path, err := exec.LookPath("sshd"); err == nil {
		return path, nil
	}
	return "", errors.New("sshd is not installed")
}

func activeSSHUnit() string {
	for _, unit := range sshUnits {
		if systemctl("is-active", "--quiet", unit) {
			return unit
		}
	}
	return ""
}

func sshUnitEnabled() bool {
	for _, unit := range sshUnits {
		if systemctl("is-enabled", "--quiet", unit) {
			return true
		}
	}
	return false
}

var sshUnits = []string{"ssh.service", "sshd.service", "ssh.socket"}

func systemctl(args ...string) bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return exec.Command("systemctl", args...).Run() == nil
}

func portFree(addr string) bool {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func firstExisting(paths []string) string {
	for _, path := range paths {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path
		}
	}
	return ""
}

type passwdRecord struct {
	UID   int
	GID   int
	Shell string
}

func passwdEntry(name string) (passwdRecord, bool) {
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return passwdRecord{}, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 7 || fields[0] != name {
			continue
		}
		uid, err1 := strconv.Atoi(fields[2])
		gid, err2 := strconv.Atoi(fields[3])
		if err1 != nil || err2 != nil {
			return passwdRecord{}, false
		}
		return passwdRecord{UID: uid, GID: gid, Shell: fields[6]}, true
	}
	return passwdRecord{}, false
}

func ensureSocketDir(cfg *config.Config, sshAccount passwdRecord) error {
	dir := filepath.Dir(cfg.SSHSocket)
	if dir == "" || dir == "." || dir == string(filepath.Separator) {
		return nil
	}
	if st, err := os.Stat(dir); err == nil {
		if !st.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(dir, 0o770); err != nil {
		return err
	}
	if service, ok := passwdEntry("vole"); ok {
		_ = os.Chown(dir, service.UID, sshAccount.GID)
	}
	return os.Chmod(dir, os.ModeSetgid|0o770)
}

type dropInSnapshot struct {
	path    string
	existed bool
	data    []byte
	mode    os.FileMode
}

func writeIfChanged(path string, desired []byte, mode os.FileMode) (bool, dropInSnapshot, error) {
	snapshot := dropInSnapshot{path: path}
	if st, err := os.Stat(path); err == nil {
		old, err := os.ReadFile(path)
		if err != nil {
			return false, snapshot, err
		}
		snapshot.existed = true
		snapshot.data = old
		snapshot.mode = st.Mode().Perm()
		if string(old) == string(desired) {
			return false, snapshot, nil
		}
	} else if !os.IsNotExist(err) {
		return false, snapshot, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, snapshot, err
	}
	if err := writeAtomic(path, desired, mode); err != nil {
		return false, snapshot, err
	}
	return true, snapshot, nil
}

func restoreDropIn(s dropInSnapshot) {
	if s.existed {
		_ = writeAtomic(s.path, s.data, s.mode)
	} else {
		_ = os.Remove(s.path)
	}
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".vole-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func writeOverlay(path string, result Result) error {
	if path == "" {
		return errors.New("cannot resolve auto SSH mode: ssh_socket has no directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	desired := result.Overlay()
	if old, err := os.ReadFile(path); err == nil && string(old) == string(desired) {
		return nil
	}
	return writeAtomic(path, desired, 0o644)
}

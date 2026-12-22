//go:build windows

package main

// The Windows service manager is the platform's equivalent of the packaged
// systemd unit, and a scheduled task is not: the SCM knows whether the forge is
// running, starts it after a reboot, restarts it after a crash, and asks it to
// stop when the machine shuts down. A process started from an SSH session, which
// is how a person administers a Server Core machine, is killed with that
// session — so `serve` has to be the service, with no wrapper between them.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"

	"rodent.software/vole/forge"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/internal/secure"
)

// defaultServiceConfigPath is where a packaged instance keeps its configuration,
// and the file `vole service install` uses when it is given no --config.
func defaultServiceConfigPath() string {
	dir := os.Getenv("ProgramData")
	if dir == "" {
		dir = `C:\ProgramData`
	}
	return filepath.Join(dir, "Vole", "vole.toml")
}

// ensureServiceConfig writes a configuration at path when none exists, and
// reports whether it did. The installer and the MSI both rely on this: the file
// is not a package file, so uninstalling either leaves the configuration and the
// data it names alone.
func ensureServiceConfig(path string) (bool, error) {
	switch _, err := os.Stat(path); {
	case err == nil:
		return false, nil
	case !os.IsNotExist(err):
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return false, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	dataDir := filepath.Join(filepath.Dir(path), "data")
	content := fmt.Sprintf(`# Configuration for this instance. `+"`vole service install`"+` wrote this
# file because none existed; edit it and restart the service to change the
# settings. Paths must be absolute: a service starts in %%SystemRoot%%\System32.
data_dir = '%s'

# Read-only web and anonymous clone. Windows has no privileged ports, so HTTPS
# needs no capability; setting https_addr enables ACME and answers challenges on
# http_addr, which must then be reachable on port 80.
http_addr = "127.0.0.1:8080"
# https_addr = ":443"
# acme_email = "admin@example.com"
# public_url = "https://forge.example.com"

# The only write transport. Identity is the SSH key presented at handshake.
#
# "auto" binds Vole's own listener on port 22 when it is free, and falls back
# to 2222 when another service (such as Windows OpenSSH) already uses 22.
# Windows OpenSSH cannot front Vole, so auto never edits its configuration.
# Set ssh_listen = "tcp" and ssh_addr to pin a port, or "none" to disable SSH.
ssh_listen = "auto"
`, dataDir)
	if err := secure.WriteFile(path, []byte(content)); err != nil {
		return false, err
	}
	return true, nil
}

const (
	// serviceName is fixed because the dispatcher has to be told the name the
	// service manager started, and `serve` cannot read it back from the SCM. One
	// Vole per machine is the same rule the Linux package enforces with one unit.
	serviceName        = "Vole"
	serviceDisplayName = "Vole software forge"
	serviceDescription = "A software forge: Git over SSH and HTTP, issues, change requests, and CI."

	runnerServiceName        = "VoleRunner"
	runnerServiceDisplayName = "Vole CI runner"
	runnerServiceDescription = "Leases CI jobs from a Vole instance and runs them in Paca VMs."
)

// serviceTarget names the service one command operates on. The forge server and
// the runner are separate services so either can be installed, stopped, or
// upgraded without touching the other.
type serviceTarget struct {
	name, displayName, description string
}

var (
	serveServiceTarget  = serviceTarget{serviceName, serviceDisplayName, serviceDescription}
	runnerServiceTarget = serviceTarget{runnerServiceName, runnerServiceDisplayName, runnerServiceDescription}
)

func serviceTargetFor(f *flags) (serviceTarget, error) {
	role, err := serviceRole(f)
	if err != nil {
		return serviceTarget{}, err
	}
	if role == "runner" {
		return runnerServiceTarget, nil
	}
	return serveServiceTarget, nil
}

func serviceCommand(verb string, f *flags) error {
	target, err := serviceTargetFor(f)
	if err != nil {
		return err
	}
	switch verb {
	case "install":
		return serviceInstall(f, target)
	case "uninstall":
		return serviceUninstall(target)
	case "start":
		return serviceStart(target)
	case "stop":
		return serviceStop(target)
	case "status":
		return serviceStatus(target)
	}
	return usagef("unknown service command %q", verb)
}

func serviceInstall(f *flags, target serviceTarget) error {
	if err := requireElevated(); err != nil {
		return err
	}
	if target.name == runnerServiceName {
		return serviceInstallRunner(f, target)
	}
	cfgPath := strings.TrimSpace(f.one("config"))
	if cfgPath == "" {
		// The machine-wide default, so the MSI and `install.ps1` can run this with
		// no arguments: a deferred install action has no properties to pass.
		cfgPath = defaultServiceConfigPath()
		created, err := ensureServiceConfig(cfgPath)
		if err != nil {
			return err
		}
		if created {
			fmt.Printf("wrote a default configuration to %s\n", cfgPath)
		}
	}
	cfgPath, err := filepath.Abs(cfgPath)
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(cfg.DataDir) {
		return fmt.Errorf("data_dir %q must be an absolute path for a service: it starts in %%SystemRoot%%\\System32, not in the directory it was installed from", cfg.DataDir)
	}
	if cfg.SSHListen == config.SSHListenSocket {
		return fmt.Errorf("ssh_listen = %q is not supported on Windows: the sshd front door needs AuthorizedKeysCommand and a Unix login shell; use ssh_listen = \"auto\" (direct on 22 when free, else 2222) or \"tcp\" and see docs/deploy/windows.md", cfg.SSHListen)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.Abs(exe); err != nil {
		return err
	}
	logFile := strings.TrimSpace(f.one("log-file"))
	if logFile == "" {
		logFile = filepath.Join(cfg.DataDir, "logs", "serve.log")
	}
	if logFile, err = filepath.Abs(logFile); err != nil {
		return err
	}
	account := strings.TrimSpace(f.one("account"))
	if account == "" {
		account = `NT SERVICE\` + target.name
	}
	password, err := servicePassword(f)
	if err != nil {
		return err
	}

	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CREATE_SERVICE)
	if err != nil {
		return fmt.Errorf("open the service manager: %w", err)
	}
	defer windows.CloseServiceHandle(manager)

	namePtr, err := windows.UTF16PtrFromString(target.name)
	if err != nil {
		return err
	}
	displayPtr, err := windows.UTF16PtrFromString(target.displayName)
	if err != nil {
		return err
	}
	accountPtr, err := windows.UTF16PtrFromString(account)
	if err != nil {
		return err
	}
	// The quotes are Windows command-line quoting, not Go quoting: %q would
	// double every backslash and the service would be told a path that does not
	// exist.
	commandLine := fmt.Sprintf(`"%s" serve --config "%s" --log-file "%s"`, exe, cfgPath, logFile)
	commandPtr, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return err
	}

	handle, err := windows.CreateService(manager, namePtr, displayPtr,
		windows.SERVICE_ALL_ACCESS, windows.SERVICE_WIN32_OWN_PROCESS,
		windows.SERVICE_AUTO_START, windows.SERVICE_ERROR_NORMAL,
		commandPtr, nil, nil, nil, accountPtr, password)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_EXISTS) {
			return fmt.Errorf("%s is already installed; run `vole service uninstall --role %s` first", target.name, serviceRoleName(target))
		}
		return fmt.Errorf("create the %s service: %w", target.name, err)
	}
	// A half-written service is worse than none: if any of the steps below fails,
	// the registration is rolled back rather than left with defaults.
	installed := false
	defer func() {
		if !installed {
			_ = windows.DeleteService(handle)
		}
		_ = windows.CloseServiceHandle(handle)
	}()

	if err := setServiceDescription(handle, target.description); err != nil {
		return err
	}
	if err := setServiceDelayedStart(handle); err != nil {
		return err
	}
	if err := setServiceRecovery(handle); err != nil {
		return err
	}
	// A restricted SID is enough for a forge that listens and reads local files;
	// it is also what the access list can name, so the service account is a
	// principal with an identity rather than an anonymous process.
	if err := setServiceSIDType(handle, windows.SERVICE_SID_TYPE_RESTRICTED); err != nil {
		return err
	}

	// Create the database if it is not there, the same step the Linux package's
	// post-install runs: `serve` refuses to start
	// without them, and an installer that left a service which cannot start would
	// report success and then fail on the next boot. It is idempotent, so an
	// upgrade or a reinstall runs it again safely.
	if _, err := forge.InitAt(cfgPath); err != nil {
		return fmt.Errorf("initialize the instance: %w", err)
	}

	// Prepare what the service account needs before it first starts. The account
	// is not this process, so the lists are written for it explicitly; the runtime
	// check then sees the account it runs as and agrees.
	principals, err := servicePrincipals(account)
	if err != nil {
		return err
	}
	if err := prepareForService(cfg.DataDir, principals); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(logFile), 0o750); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(logFile), err)
	}
	if err := secure.HardenFor(filepath.Dir(logFile), true, principals); err != nil {
		return err
	}
	if _, err := os.Stat(logFile); err == nil {
		if err := secure.HardenFor(logFile, false, principals); err != nil {
			return err
		}
	}
	if err := secure.HardenFor(cfgPath, false, principals); err != nil {
		return err
	}

	// The event source is best effort: a service that cannot write here is still
	// a service, and the log file carries the detail either way.
	eventSource := true
	if err := eventlog.InstallAsEventCreate(target.name, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
		eventSource = false
	}
	installed = true

	fmt.Printf("installed the %s service\n", target.name)
	fmt.Printf("  runs:     %s\n", commandLine)
	fmt.Printf("  account:  %s\n", account)
	fmt.Printf("  data:     %s\n", cfg.DataDir)
	fmt.Printf("  log:      %s\n", logFile)
	if !eventSource {
		fmt.Println("  note: the event-log source could not be installed; lifecycle errors will appear only in the log file")
	}
	fmt.Println()
	fmt.Println("next:")
	fmt.Printf("  vole service start\n")
	fmt.Printf("  vole admin --config \"%s\" account invite <name>\n", cfgPath)
	fmt.Println("  open 22, 80, and 443 in the firewall as needed (2222 if port 22 is in use); see docs/deploy/windows.md")
	return nil
}

func serviceRoleName(target serviceTarget) string {
	if target.name == runnerServiceName {
		return "runner"
	}
	return "serve"
}

// servicePassword reads a user account's password from standard input when the
// operator asked for one. The value never appears in the command line or in the
// service's stored argument list; the SCM keeps it.
func servicePassword(f *flags) (*uint16, error) {
	if !f.has("password-stdin") {
		return nil, nil
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read the service password: %w", err)
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, errors.New("--password-stdin read an empty password")
	}
	return windows.UTF16PtrFromString(line)
}

func servicePrincipals(account string) ([]*windows.SID, error) {
	serviceSID, err := lookupSID(account)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", account, err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return nil, err
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, err
	}
	return []*windows.SID{serviceSID, system, administrators}, nil
}

func serviceInstallRunner(f *flags, target serviceTarget) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	plan, err := planRunnerService(f, cwd, filepath.Join(filepath.Dir(defaultServiceConfigPath()), "runner"))
	if err != nil {
		return err
	}
	account := strings.TrimSpace(f.one("account"))
	if account == "" {
		return usagef("service install --role runner requires --account <account>; use NT AUTHORITY\\SYSTEM or a dedicated user with --password-stdin")
	}
	password, err := servicePassword(f)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.Abs(exe); err != nil {
		return err
	}
	commandLine := windowsCommandLine(exe, plan.Args)

	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CREATE_SERVICE)
	if err != nil {
		return fmt.Errorf("open the service manager: %w", err)
	}
	defer windows.CloseServiceHandle(manager)

	namePtr, err := windows.UTF16PtrFromString(target.name)
	if err != nil {
		return err
	}
	displayPtr, err := windows.UTF16PtrFromString(target.displayName)
	if err != nil {
		return err
	}
	accountPtr, err := windows.UTF16PtrFromString(account)
	if err != nil {
		return err
	}
	commandPtr, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return err
	}
	handle, err := windows.CreateService(manager, namePtr, displayPtr,
		windows.SERVICE_ALL_ACCESS, windows.SERVICE_WIN32_OWN_PROCESS,
		windows.SERVICE_AUTO_START, windows.SERVICE_ERROR_NORMAL,
		commandPtr, nil, nil, nil, accountPtr, password)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_EXISTS) {
			return fmt.Errorf("%s is already installed; run `vole service uninstall --role runner` first", target.name)
		}
		return fmt.Errorf("create the %s service: %w", target.name, err)
	}
	installed := false
	defer func() {
		if !installed {
			_ = windows.DeleteService(handle)
		}
		_ = windows.CloseServiceHandle(handle)
	}()
	if err := setServiceDescription(handle, target.description); err != nil {
		return err
	}
	if err := setServiceDelayedStart(handle); err != nil {
		return err
	}
	if err := setServiceRecovery(handle); err != nil {
		return err
	}
	if err := setServiceSIDType(handle, windows.SERVICE_SID_TYPE_RESTRICTED); err != nil {
		return err
	}

	principals, err := servicePrincipals(account)
	if err != nil {
		return err
	}
	if err := prepareForService(plan.Dir, principals); err != nil {
		return err
	}
	logDir := filepath.Dir(plan.LogFile)
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", logDir, err)
	}
	if err := secure.HardenFor(logDir, true, principals); err != nil {
		return err
	}
	if _, err := os.Stat(plan.LogFile); err == nil {
		if err := secure.HardenFor(plan.LogFile, false, principals); err != nil {
			return err
		}
	}

	eventSource := true
	if err := eventlog.InstallAsEventCreate(target.name, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
		eventSource = false
	}
	installed = true

	fmt.Printf("installed the %s service\n", target.name)
	fmt.Printf("  runs:     %s\n", commandLine)
	fmt.Printf("  account:  %s\n", account)
	fmt.Printf("  dir:      %s\n", plan.Dir)
	fmt.Printf("  log:      %s\n", plan.LogFile)
	if !eventSource {
		fmt.Println("  note: the event-log source could not be installed; lifecycle errors will appear only in the log file")
	}
	fmt.Println("  note: the account must be able to manage Hyper-V VMs, read and write Paca's home directory, and read the runner's SSH key")
	fmt.Println()
	fmt.Println("next:")
	fmt.Println("  vole service start --role runner")
	return nil
}

// prepareForService rewrites the instance's access lists for the service
// account. An instance is initialized by a person or by the installer, and the
// account that runs as a service is neither of those: without this walk the
// database, the keys, and the audit log already on disk would be readable by the
// account that created them and unreadable by the one that has to serve them.
func prepareForService(dataDir string, principals []*windows.SID) error {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", dataDir, err)
	}
	return filepath.WalkDir(dataDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return secure.HardenFor(path, true, principals)
		case d.Type().IsRegular():
			return secure.HardenFor(path, false, principals)
		}
		// A symlink or a device inside the data directory is not the instance's
		// to follow; the server refuses to serve through one anyway.
		return nil
	})
}

func serviceUninstall(target serviceTarget) error {
	if err := requireElevated(); err != nil {
		return err
	}
	handle, err := openService(target, windows.SERVICE_STOP|windows.SERVICE_QUERY_STATUS|windows.DELETE)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(handle)

	status := windows.SERVICE_STATUS{}
	if err := windows.QueryServiceStatus(handle, &status); err != nil {
		return fmt.Errorf("query %s: %w", target.name, err)
	}
	if status.CurrentState != windows.SERVICE_STOPPED {
		if err := windows.ControlService(handle, windows.SERVICE_CONTROL_STOP, &status); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return fmt.Errorf("stop %s: %w", target.name, err)
		}
		if err := waitForState(handle, target, windows.SERVICE_STOPPED, 5*time.Minute); err != nil {
			return err
		}
	}
	if err := windows.DeleteService(handle); err != nil {
		return fmt.Errorf("delete %s: %w", target.name, err)
	}
	_ = eventlog.Remove(target.name)
	fmt.Printf("removed the %s service; its data directory and configuration were left in place\n", target.name)
	return nil
}

func serviceStart(target serviceTarget) error {
	handle, err := openService(target, windows.SERVICE_START|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(handle)

	if err := windows.StartService(handle, 0, nil); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("start %s: %w", target.name, err)
	}
	// Starting is quick, but the server opens its database and listeners before
	// it reports running; a large instance takes longer than the call does.
	if err := waitForState(handle, target, windows.SERVICE_RUNNING, 2*time.Minute); err != nil {
		return err
	}
	fmt.Printf("%s is running\n", target.name)
	return nil
}

func serviceStop(target serviceTarget) error {
	handle, err := openService(target, windows.SERVICE_STOP|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(handle)

	status := windows.SERVICE_STATUS{}
	if err := windows.QueryServiceStatus(handle, &status); err != nil {
		return fmt.Errorf("query %s: %w", target.name, err)
	}
	if status.CurrentState == windows.SERVICE_STOPPED {
		fmt.Printf("%s is already stopped\n", target.name)
		return nil
	}
	if err := windows.ControlService(handle, windows.SERVICE_CONTROL_STOP, &status); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return fmt.Errorf("stop %s: %w", target.name, err)
	}
	// The server drains in-flight CI jobs before it closes, which is what makes a
	// deploy cost a job rather than an attempt; the wait is longer than the drain
	// budget so a normal stop never looks like a failure.
	if err := waitForState(handle, target, windows.SERVICE_STOPPED, 5*time.Minute); err != nil {
		return err
	}
	fmt.Printf("%s is stopped\n", target.name)
	return nil
}

func serviceStatus(target serviceTarget) error {
	handle, err := openService(target, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(handle)

	status := windows.SERVICE_STATUS{}
	if err := windows.QueryServiceStatus(handle, &status); err != nil {
		return fmt.Errorf("query %s: %w", target.name, err)
	}
	fmt.Printf("%s is %s\n", target.name, stateName(status.CurrentState))

	// The command line is the part that is easy to get wrong on a machine with
	// more than one installation: it says which config and log the service uses.
	buf := make([]byte, 8*1024)
	var needed uint32
	config := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&buf[0]))
	if err := windows.QueryServiceConfig(handle, config, uint32(len(buf)), &needed); err == nil {
		if line := windows.UTF16PtrToString(config.BinaryPathName); line != "" {
			fmt.Printf("  runs: %s\n", line)
		}
	}
	return nil
}

// serveAsWindowsService takes over when the service manager started this process,
// and returns handled=false for every console run.
func serveAsWindowsService(f *flags) (bool, error) {
	running, err := svc.IsWindowsService()
	if err != nil {
		return true, fmt.Errorf("detect the service context: %w", err)
	}
	if !running {
		return false, nil
	}
	if err := svc.Run(serviceName, &serviceHandler{flags: f}); err != nil {
		return true, fmt.Errorf("run as a Windows service: %w", err)
	}
	return true, nil
}

// serviceHandler is the control loop the service manager talks to. It starts the
// same session a console `vole serve` starts; only the thing that cancels the
// context differs.
type serviceHandler struct {
	flags *flags
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	// Opening the configuration, the database, and the listeners happens inside
	// this window rather than before the dispatcher: a slow instance is a pending
	// state the manager can see, not a start that timed out.
	status <- svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 60_000}
	sess, err := openServe(h.flags)
	if err != nil {
		reportEvent(serviceName, eventlog.Error, "Vole could not start: %v", err)
		return true, 1
	}
	defer sess.close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- sess.srv.Run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}

	for {
		select {
		case err := <-done:
			if err != nil {
				sess.log.Error("stopped with an error", "err", err)
				reportEvent(serviceName, eventlog.Error, "Vole stopped with an error: %v", err)
				return true, 1
			}
			return false, 0
		case c := <-requests:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				sess.log.Info("stopping", "request", fmt.Sprint(c.Cmd))
				cancel()
				// The drain can outlast one report; a single StopPending would make a
				// long job look like a hung service, so the checkpoint keeps moving.
				checkPoint := uint32(1)
				pending := time.NewTicker(10 * time.Second)
				for {
					status <- svc.Status{State: svc.StopPending, CheckPoint: checkPoint, WaitHint: 60_000}
					checkPoint++
					select {
					case err := <-done:
						pending.Stop()
						if err != nil {
							sess.log.Error("stopped with an error", "err", err)
							reportEvent(serviceName, eventlog.Error, "Vole could not stop cleanly: %v", err)
							return true, 1
						}
						return false, 0
					case <-pending.C:
					}
				}
			}
		}
	}
}

// runnerAsWindowsService takes over when the SCM started `vole runner`, and
// returns handled=false for every console run. The runner itself is unchanged:
// the service handler only supplies the context that stops the drain loop.
func runnerAsWindowsService(run func(context.Context) error) (bool, error) {
	running, err := svc.IsWindowsService()
	if err != nil {
		return true, fmt.Errorf("detect the service context: %w", err)
	}
	if !running {
		return false, nil
	}
	if err := svc.Run(runnerServiceName, &runnerServiceHandler{run: run}); err != nil {
		return true, fmt.Errorf("run as a Windows service: %w", err)
	}
	return true, nil
}

// runnerServiceHandler is the runner's control loop. A stop cancels the runner
// context, which stops new leases and lets jobs in flight finish and report; the
// checkpoint keeps reporting while that drain is under way.
type runnerServiceHandler struct {
	run func(context.Context) error
}

func (h *runnerServiceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 60_000}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}

	for {
		select {
		case err := <-done:
			if err != nil {
				reportEvent(runnerServiceName, eventlog.Error, "Vole runner stopped with an error: %v", err)
				return true, 1
			}
			return false, 0
		case c := <-requests:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				reportEvent(runnerServiceName, eventlog.Info, "Vole runner stopping after the jobs in flight complete")
				cancel()
				checkPoint := uint32(1)
				pending := time.NewTicker(10 * time.Second)
				for {
					status <- svc.Status{State: svc.StopPending, CheckPoint: checkPoint, WaitHint: 60_000}
					checkPoint++
					select {
					case err := <-done:
						pending.Stop()
						if err != nil {
							reportEvent(runnerServiceName, eventlog.Error, "Vole runner could not stop cleanly: %v", err)
							return true, 1
						}
						return false, 0
					case <-pending.C:
					}
				}
			}
		}
	}
}

func setServiceDescription(handle windows.Handle, text string) error {
	desc, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	info := windows.SERVICE_DESCRIPTION{Description: desc}
	if err := windows.ChangeServiceConfig2(handle, windows.SERVICE_CONFIG_DESCRIPTION, (*byte)(unsafe.Pointer(&info))); err != nil {
		return fmt.Errorf("describe the service: %w", err)
	}
	return nil
}

func setServiceDelayedStart(handle windows.Handle) error {
	info := windows.SERVICE_DELAYED_AUTO_START_INFO{IsDelayedAutoStartUp: 1}
	if err := windows.ChangeServiceConfig2(handle, windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO, (*byte)(unsafe.Pointer(&info))); err != nil {
		return fmt.Errorf("make the start delayed: %w", err)
	}
	return nil
}

func setServiceRecovery(handle windows.Handle) error {
	// Three restarts a minute apart, then give up until the next boot or a manual
	// start; a service that fails on every start should not spin.
	actions := [3]windows.SC_ACTION{
		{Type: windows.SC_ACTION_RESTART, Delay: 60_000},
		{Type: windows.SC_ACTION_RESTART, Delay: 60_000},
		{Type: windows.SC_ACTION_RESTART, Delay: 120_000},
	}
	info := windows.SERVICE_FAILURE_ACTIONS{
		ResetPeriod:  24 * 60 * 60,
		ActionsCount: uint32(len(actions)),
		Actions:      &actions[0],
	}
	if err := windows.ChangeServiceConfig2(handle, windows.SERVICE_CONFIG_FAILURE_ACTIONS, (*byte)(unsafe.Pointer(&info))); err != nil {
		return fmt.Errorf("set the recovery actions: %w", err)
	}
	return nil
}

func setServiceSIDType(handle windows.Handle, kind uint32) error {
	// SERVICE_SID_INFO is one DWORD; x/sys names the constants but not the struct.
	info := struct{ ServiceSidType uint32 }{ServiceSidType: kind}
	if err := windows.ChangeServiceConfig2(handle, windows.SERVICE_CONFIG_SERVICE_SID_INFO, (*byte)(unsafe.Pointer(&info))); err != nil {
		return fmt.Errorf("set the service SID type: %w", err)
	}
	return nil
}

// lookupSID resolves an account name to its SID, which is the form an access
// list names. The virtual account `NT SERVICE\<name>` resolves once the service
// exists, which is why this runs after CreateService.
func lookupSID(account string) (*windows.SID, error) {
	accountPtr, err := windows.UTF16PtrFromString(account)
	if err != nil {
		return nil, err
	}
	sidBuf := make([]byte, 68) // a SID is at most 68 bytes
	domainBuf := make([]uint16, 256)
	sidLen := uint32(len(sidBuf))
	domainLen := uint32(len(domainBuf))
	var use uint32
	sid := (*windows.SID)(unsafe.Pointer(&sidBuf[0]))
	if err := windows.LookupAccountName(nil, accountPtr, sid, &sidLen, &domainBuf[0], &domainLen, &use); err != nil {
		return nil, fmt.Errorf("look up %q: %w", account, err)
	}
	return sid, nil
}

func requireElevated() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("this needs an elevated prompt: open PowerShell as administrator and run it again")
	}
	return nil
}

func openService(target serviceTarget, access uint32) (windows.Handle, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, fmt.Errorf("open the service manager: %w", err)
	}
	defer windows.CloseServiceHandle(manager)
	namePtr, err := windows.UTF16PtrFromString(target.name)
	if err != nil {
		return 0, err
	}
	handle, err := windows.OpenService(manager, namePtr, access)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			if target.name == runnerServiceName {
				return 0, fmt.Errorf("%s is not installed; run `vole service install --role runner ...` first", target.name)
			}
			return 0, fmt.Errorf("%s is not installed; run `vole service install --config <path>` first", target.name)
		}
		return 0, fmt.Errorf("open the %s service: %w", target.name, err)
	}
	return handle, nil
}

// waitForState polls until the service reaches want, which is how a start or a
// stop reports the outcome rather than only the control call.
func waitForState(handle windows.Handle, target serviceTarget, want uint32, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		status := windows.SERVICE_STATUS{}
		if err := windows.QueryServiceStatus(handle, &status); err != nil {
			return fmt.Errorf("query %s: %w", target.name, err)
		}
		if status.CurrentState == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s is %s after %s, expected %s", target.name, stateName(status.CurrentState), timeout, stateName(want))
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func stateName(state uint32) string {
	switch state {
	case windows.SERVICE_STOPPED:
		return "stopped"
	case windows.SERVICE_START_PENDING:
		return "starting"
	case windows.SERVICE_STOP_PENDING:
		return "stopping"
	case windows.SERVICE_RUNNING:
		return "running"
	case windows.SERVICE_CONTINUE_PENDING:
		return "continuing"
	case windows.SERVICE_PAUSE_PENDING:
		return "pausing"
	case windows.SERVICE_PAUSED:
		return "paused"
	}
	return fmt.Sprintf("in state %d", state)
}

// reportEvent writes to the Application log, which is where an operator looks
// when a service will not start and there is no console to read.
func reportEvent(source string, kind uint16, format string, args ...any) {
	log, err := eventlog.Open(source)
	if err != nil {
		return
	}
	defer log.Close()
	msg := fmt.Sprintf(format, args...)
	switch kind {
	case eventlog.Error:
		_ = log.Error(1, msg)
	case eventlog.Warning:
		_ = log.Warning(1, msg)
	default:
		_ = log.Info(1, msg)
	}
}

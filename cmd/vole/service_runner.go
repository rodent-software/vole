package main

import (
	"path/filepath"
	"strings"
)

// runnerServicePlan is the command line and directories a VoleRunner Windows
// service is installed with. It is built before the service exists so a missing
// required option fails the install instead of producing a service that cannot
// start.
type runnerServicePlan struct {
	Dir     string
	LogFile string
	// Args is the command line after vole.exe, beginning with "runner".
	Args []string
}

// planRunnerService validates the runner options shared by the console command
// and a Windows service, and resolves the paths a service needs to be absolute:
// a Windows service starts in System32, not in the directory it was installed
// from.
func planRunnerService(f *flags, cwd, defaultDir string) (runnerServicePlan, error) {
	if strings.TrimSpace(f.one("remote")) == "" {
		return runnerServicePlan{}, usagef("service install --role runner requires --remote <url>")
	}
	if f.given("config") {
		return runnerServicePlan{}, usagef("--config is not valid with --role runner")
	}
	if f.has("once") {
		return runnerServicePlan{}, usagef("--once cannot be a service: it exits after one job; use a Scheduled Task for a one-shot runner")
	}
	if strings.TrimSpace(f.one("known-hosts")) == "" && !f.has("insecure-host-key") {
		return runnerServicePlan{}, usagef("service install --role runner requires --known-hosts <path> (use --insecure-host-key only for throwaway instances)")
	}

	dir := strings.TrimSpace(f.one("dir"))
	if dir == "" {
		dir = defaultDir
	} else {
		dir = absServicePath(cwd, dir)
	}
	logFile := strings.TrimSpace(f.one("log-file"))
	if logFile == "" {
		logFile = filepath.Join(dir, "runner.log")
	} else {
		logFile = absServicePath(cwd, logFile)
	}

	args := []string{"runner"}
	for _, s := range runnerGroup.Flags {
		switch s.long {
		case "dir", "log-file":
			// Added below after resolving them to absolute paths.
			continue
		}
		if s.boolean {
			if f.has(s.long) {
				args = append(args, "--"+s.long)
			}
			continue
		}
		for _, v := range f.all(s.long) {
			if s.long == "known-hosts" {
				v = absServicePath(cwd, v)
			}
			args = append(args, "--"+s.long, v)
		}
	}
	args = append(args, "--dir", dir, "--log-file", logFile)
	return runnerServicePlan{Dir: dir, LogFile: logFile, Args: args}, nil
}

func absServicePath(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(cwd, p))
}

// windowsCommandLine renders an executable and its arguments as the single
// command line string the Windows service manager stores for a service. It
// follows the CommandLineToArgvW quoting rules for backslashes and quotes.
func windowsCommandLine(exe string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteWindowsArg(exe))
	for _, arg := range args {
		parts = append(parts, quoteWindowsArg(arg))
	}
	return strings.Join(parts, " ")
}

func quoteWindowsArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\"") {
		return arg
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, backslashes*2+1))
			b.WriteByte('"')
			backslashes = 0
		default:
			if backslashes > 0 {
				b.WriteString(strings.Repeat(`\`, backslashes))
				backslashes = 0
			}
			b.WriteByte(arg[i])
		}
	}
	if backslashes > 0 {
		b.WriteString(strings.Repeat(`\`, backslashes*2))
	}
	b.WriteByte('"')
	return b.String()
}

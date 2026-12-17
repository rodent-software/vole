package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPlanRunnerServiceResolvesServicePaths(t *testing.T) {
	t.Parallel()
	f, err := parseFlags([]string{
		"--role", "runner",
		"--remote", "ssh://git@forge.example.com:2222",
		"--dir", filepath.Join("relative", "runner dir"),
		"--log-file", filepath.Join("relative", "runner.log"),
		"--known-hosts", filepath.Join("relative", "known_hosts"),
		"--repos", "paca",
		"--repos", "docs",
		"--label", "hyperv",
		"--guest", "linux/amd64",
		"--network", "bridge",
	}, serviceGroup.Flags...)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	plan, err := planRunnerService(f, cwd, filepath.Join(cwd, "default"))
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(cwd, "relative", "runner dir")
	wantLog := filepath.Join(cwd, "relative", "runner.log")
	wantKnownHosts := filepath.Join(cwd, "relative", "known_hosts")
	if plan.Dir != wantDir {
		t.Errorf("Dir = %q, want %q", plan.Dir, wantDir)
	}
	if plan.LogFile != wantLog {
		t.Errorf("LogFile = %q, want %q", plan.LogFile, wantLog)
	}
	wantArgs := []string{
		"runner",
		"--remote", "ssh://git@forge.example.com:2222",
		"--repos", "paca",
		"--repos", "docs",
		"--label", "hyperv",
		"--guest", "linux/amd64",
		"--network", "bridge",
		"--known-hosts", wantKnownHosts,
		"--dir", wantDir,
		"--log-file", wantLog,
	}
	if !slices.Equal(plan.Args, wantArgs) {
		t.Fatalf("Args = %v\nwant %v", plan.Args, wantArgs)
	}
}

func TestPlanRunnerServiceDefaultsDirAndLog(t *testing.T) {
	t.Parallel()
	f, err := parseFlags([]string{
		"--role", "runner",
		"--remote", "ssh://git@forge.example.com:2222",
		"--known-hosts", "known_hosts",
		"--insecure-host-key",
	}, serviceGroup.Flags...)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	defaultDir := filepath.Join(cwd, "ProgramData", "runner")
	plan, err := planRunnerService(f, cwd, defaultDir)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Dir != defaultDir {
		t.Errorf("Dir = %q, want %q", plan.Dir, defaultDir)
	}
	if want := filepath.Join(defaultDir, "runner.log"); plan.LogFile != want {
		t.Errorf("LogFile = %q, want %q", plan.LogFile, want)
	}
	if !slices.Contains(plan.Args, "--insecure-host-key") {
		t.Errorf("boolean runner flag was lost: %v", plan.Args)
	}
}

func TestPlanRunnerServiceRefusesInvalidOptions(t *testing.T) {
	t.Parallel()
	base := []string{"--role", "runner", "--remote", "ssh://git@forge.example.com:2222"}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing remote", []string{"--role", "runner", "--known-hosts", "k"}, "requires --remote"},
		{"missing host key policy", base, "requires --known-hosts"},
		{"once", append(append([]string{}, base...), "--known-hosts", "k", "--once"), "--once cannot be a service"},
		{"config", append(append([]string{}, base...), "--known-hosts", "k", "--config", "vole.toml"), "--config is not valid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parseFlags(tc.args, serviceGroup.Flags...)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := planRunnerService(f, t.TempDir(), "C:/default"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("planRunnerService error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestServiceRoleSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "serve"},
		{[]string{"--role", "serve"}, "serve"},
		{[]string{"--role", "runner"}, "runner"},
	} {
		f, err := parseFlags(tc.args, serviceGroup.Flags...)
		if err != nil {
			t.Fatal(err)
		}
		got, err := serviceRole(f)
		if err != nil || got != tc.want {
			t.Fatalf("serviceRole(%v) = %q, %v; want %q", tc.args, got, err, tc.want)
		}
	}
	f, err := parseFlags([]string{"--role", "worker"}, serviceGroup.Flags...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := serviceRole(f); err == nil || !strings.Contains(err.Error(), "serve or runner") {
		t.Fatalf("bad role error = %v", err)
	}
}

func TestWindowsCommandLineQuoting(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		arg, want string
	}{
		{"simple", "simple"},
		{"", `""`},
		{`C:\Program Files\Vole\vole.exe`, `"C:\Program Files\Vole\vole.exe"`},
		{`C:\dir with space\`, `"C:\dir with space\\"`},
		{`say "hi"`, `"say \"hi\""`},
		{`a\\"b`, `"a\\\\\"b"`},
	} {
		if got := quoteWindowsArg(tc.arg); got != tc.want {
			t.Errorf("quoteWindowsArg(%q) = %q, want %q", tc.arg, got, tc.want)
		}
	}
	got := windowsCommandLine(`C:\Program Files\Vole\vole.exe`, []string{"runner", "--dir", `C:\ProgramData\Vole\runner`})
	want := `"C:\Program Files\Vole\vole.exe" runner --dir C:\ProgramData\Vole\runner`
	if got != want {
		t.Fatalf("windowsCommandLine = %q, want %q", got, want)
	}
}

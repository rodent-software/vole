package paca

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci/execute"
)

func TestStartHardensLinuxGuestPaths(t *testing.T) {
	executor, log := fakePaca(t)
	source := filepath.Join(t.TempDir(), "secrets.env")
	const value = "LINUX-HARDENING-SECRET"
	if err := os.WriteFile(source, []byte("export TOKEN='"+value+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sandbox, err := executor.Start(context.Background(), execute.Spec{
		Name:  "vole-linux-harden",
		Image: "linux-base",
		Work:  execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Shares: []execute.Share{
			{Host: "/tmp/run", Path: "/run/vole"},
		},
		SecretsSource: source,
		SecretsFile:   "/tmp/vole-secrets.env",
		Network:       "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.Stop()
	calls := readCalls(t, log)
	for _, want := range []string{
		"exec vole-linux-harden --cwd / --timeout 0 --user root -- /bin/sh -c " + hardeningMarker,
		`chmod 0700 "$run_dir"`,
		`chmod 0600 "$run_dir/id_bot"`,
		`chmod 0644 "$run_dir/known_hosts"`,
		`chmod 0600 "$secrets_tmp"`,
		`secrets_tmp="$run_dir/.vole-secrets.tmp"`,
		"unmount \"$secrets_file\"",
		"/paca/secrets",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	for _, unwanted := range []string{
		"/tmp/.vole-secrets",
		value,
	} {
		if strings.Contains(calls, unwanted) {
			t.Fatalf("calls:\n%s\nunexpected %q", calls, unwanted)
		}
	}
}

func TestStartLinuxHardeningUsesSpecifiedSecretsPath(t *testing.T) {
	executor, log := fakePaca(t)
	source := filepath.Join(t.TempDir(), "secrets.env")
	if err := os.WriteFile(source, []byte("export TOKEN='value'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const target = "/var/lib/vole/secrets.env"
	sandbox, err := executor.Start(context.Background(), execute.Spec{
		Name:          "vole-linux-harden-target",
		Image:         "linux-base",
		Work:          execute.Share{Host: "/tmp/work", Path: "/workspace"},
		SecretsSource: source,
		SecretsFile:   target,
		Network:       "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.Stop()
	calls := readCalls(t, log)
	for _, want := range []string{
		"secrets_file='" + target + "'",
		"--secret vole-secrets=file:" + source + ",target=" + target,
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
}

func TestStartDoesNotRunLinuxHardeningOnOtherGuests(t *testing.T) {
	t.Run("macos", func(t *testing.T) {
		executor, log := fakePaca(t)
		sb, err := executor.Start(context.Background(), execute.Spec{
			Name:    "vole-mac-no-harden",
			Image:   "tahoe",
			Work:    execute.Share{Host: "/tmp/work", Path: "/workspace"},
			Network: "none",
		})
		if err != nil {
			t.Fatal(err)
		}
		sb.Stop()
		if calls := readCalls(t, log); strings.Contains(calls, hardeningMarker) {
			t.Fatalf("macOS guest ran Linux hardening:\n%s", calls)
		}
	})
	t.Run("windows", func(t *testing.T) {
		executor, log := fakePaca(t)
		windowsImage(t, executor, "win")
		sb, err := executor.Start(context.Background(), execute.Spec{
			Name:    "vole-win-no-harden",
			Image:   "win",
			Work:    execute.Share{Host: "/tmp/work", Path: `C:\workspace`},
			Network: "none",
		})
		if err != nil {
			t.Fatal(err)
		}
		sb.Stop()
		if calls := readCalls(t, log); strings.Contains(calls, hardeningMarker) {
			t.Fatalf("Windows guest ran Linux hardening:\n%s", calls)
		}
	})
}

func TestStartLinuxHardeningFailureRemovesGuest(t *testing.T) {
	executor, log := fakePaca(t)
	t.Setenv("PACA_TEST_EXEC_EXIT", "1")
	t.Setenv("PACA_TEST_EXEC_STDERR", "chown: operation not permitted")
	_, err := executor.Start(context.Background(), execute.Spec{
		Name:    "vole-linux-harden-fail",
		Image:   "linux-base",
		Work:    execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Network: "none",
	})
	if err == nil || !strings.Contains(err.Error(), "harden Linux guest") || !strings.Contains(err.Error(), "chown: operation not permitted") {
		t.Fatalf("error = %v", err)
	}
	calls := readCalls(t, log)
	if !strings.Contains(calls, "rm --force vole-linux-harden-fail") {
		t.Fatalf("a failed Linux hardening left the guest behind:\n%s", calls)
	}
}

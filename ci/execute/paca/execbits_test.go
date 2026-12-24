package paca

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestShouldRestoreExecutableBits(t *testing.T) {
	cases := []struct {
		host, guest string
		want        bool
	}{
		{"windows", "linux", true},
		{"windows", "macos", true},
		{"windows", "windows", false},
		{"linux", "linux", false},
		{"darwin", "linux", false},
	}
	for _, tc := range cases {
		if got := shouldRestoreExecutableBits(tc.host, tc.guest); got != tc.want {
			t.Errorf("shouldRestoreExecutableBits(%q, %q) = %v, want %v", tc.host, tc.guest, got, tc.want)
		}
	}
}

func TestParseExecutableFiles(t *testing.T) {
	out := []byte(
		"100755 " + strings.Repeat("a", 40) + " 0\tscripts/build-release.sh\x00" +
			"100644 " + strings.Repeat("b", 40) + " 0\tscripts/check-links.py\x00" +
			"120000 " + strings.Repeat("c", 40) + " 0\tlink.sh\x00" +
			"100755 " + strings.Repeat("d", 40) + " 1\tconflict.sh\x00" +
			"100755 " + strings.Repeat("e", 40) + " 0\tdir/two words.sh\x00" +
			"100755 " + strings.Repeat("f", 40) + " 0\tquote'file.sh\x00",
	)
	got := parseExecutableFiles(out)
	want := []string{
		"scripts/build-release.sh",
		"dir/two words.sh",
		"quote'file.sh",
	}
	if len(got) != len(want) {
		t.Fatalf("parseExecutableFiles = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseExecutableFiles = %q, want %q", got, want)
		}
	}
}

func TestChmodScriptsQuotesAndBatches(t *testing.T) {
	scripts := chmodScripts([]string{
		"scripts/build-release.sh",
		"dir/two words.sh",
		"quote'file.sh",
		"-leading-dash.sh",
	})
	if len(scripts) != 1 {
		t.Fatalf("chmodScripts returned %d scripts, want 1: %q", len(scripts), scripts)
	}
	want := "chmod 0755 './scripts/build-release.sh' './dir/two words.sh' './quote'\\''file.sh' './-leading-dash.sh'"
	if scripts[0] != want {
		t.Fatalf("script = %q, want %q", scripts[0], want)
	}

	many := make([]string, 1000)
	for i := range many {
		many[i] = "dir/file-with-a-long-name-" + strings.Repeat("x", 20) + "-" + string(rune('a'+i%26)) + ".sh"
	}
	batched := chmodScripts(many)
	if len(batched) < 2 {
		t.Fatalf("expected batching for 1000 paths, got %d script(s)", len(batched))
	}
	for _, script := range batched {
		if len(script) > 6000 {
			t.Fatalf("script length %d exceeds Windows command-line budget", len(script))
		}
		if !strings.HasPrefix(script, "chmod 0755 ") {
			t.Fatalf("script has unexpected prefix: %q", script)
		}
	}
}

func TestRestoreExecutableBitsFromGitIndex(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fakePaca is a POSIX shell script")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	work := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", work}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	executable := filepath.Join(work, "scripts", "build-release.sh")
	if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-qm", "test")

	e, log := fakePaca(t)
	sb := &sandbox{
		executor: e,
		name:     "vole-job-1",
		workPath: "/workspace",
		guestOS:  "linux",
		execUser: "root",
	}
	if err := e.restoreExecutableBits(context.Background(), sb, work); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	text := string(calls)
	want := `chmod 0755 './scripts/build-release.sh'`
	if !strings.Contains(text, want) {
		t.Fatalf("paca calls:\n%s\nmissing %q", text, want)
	}
	if strings.Contains(text, "README.md") {
		t.Fatalf("non-executable file was chmodded:\n%s", text)
	}
}

package client

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHostKeyPolicyAndCommands(t *testing.T) {
	old := hostKeys
	t.Cleanup(func() { SetHostKeys(old) })
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("VOLE_SSH_COMMAND", "")

	SetHostKeys(HostKeys{KnownHosts: "/tmp/known hosts"})
	if got := HostKeyArgs(); !reflect.DeepEqual(got, []string{"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=/tmp/known hosts"}) {
		t.Fatalf("HostKeyArgs = %v", got)
	}
	if got := GitSSHCommand(); got != "ssh -o StrictHostKeyChecking=yes -o 'UserKnownHostsFile=/tmp/known hosts'" {
		t.Fatalf("GitSSHCommand = %q", got)
	}
	t.Setenv("GIT_SSH_COMMAND", "ssh -i /tmp/key")
	cmd := SSHCommand("example.test", "2222", "vole-roster")
	wantArgs := []string{
		"ssh", "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=/tmp/known hosts",
		"-i", "/tmp/key", "-T", "-o", "BatchMode=yes", "-p", "2222", "example.test", "vole-roster",
	}
	if !reflect.DeepEqual(cmd.Args, wantArgs) {
		t.Fatalf("SSHCommand args = %v", cmd.Args)
	}
	if got := GitSSHCommand(); got != "ssh -o StrictHostKeyChecking=yes -o 'UserKnownHostsFile=/tmp/known hosts' -i /tmp/key" {
		t.Fatalf("GitSSHCommand with base = %q", got)
	}

	SetHostKeys(HostKeys{Insecure: true})
	if got := HostKeyArgs(); !reflect.DeepEqual(got, []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null"}) {
		t.Fatalf("insecure HostKeyArgs = %v", got)
	}
	if got := GitSSHCommand(); got != "ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -i /tmp/key" {
		t.Fatalf("insecure GitSSHCommand = %q", got)
	}

	SetHostKeys(HostKeys{})
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("VOLE_SSH_COMMAND", "ssh -o ConnectTimeout=5")
	cmd = SSHCommand("example.test", "", "vole-whoami")
	wantArgs = []string{"ssh", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5", "-T", "-o", "BatchMode=yes", "example.test", "vole-whoami"}
	if !reflect.DeepEqual(cmd.Args, wantArgs) {
		t.Fatalf("SSHCommand with VOLE_SSH_COMMAND = %v", cmd.Args)
	}
}

func TestHostKeysFromEnvValues(t *testing.T) {
	t.Setenv("VOLE_KNOWN_HOSTS", "  /tmp/known  ")
	t.Setenv("VOLE_INSECURE_HOST_KEY", "YES")
	got := HostKeysFromEnv()
	if got.KnownHosts != "/tmp/known" || !got.Insecure {
		t.Fatalf("HostKeysFromEnv = %+v", got)
	}
	for _, value := range []string{"", "0", "no", "false", "maybe"} {
		t.Setenv("VOLE_INSECURE_HOST_KEY", value)
		if HostKeysFromEnv().Insecure {
			t.Errorf("VOLE_INSECURE_HOST_KEY=%q enabled insecure mode", value)
		}
	}
}

func TestShellQuoting(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":            "''",
		"plain":       "plain",
		"with space":  "'with space'",
		"it's":        `'it'\''s'`,
		"back\\slash": `'back\slash'`,
		"a=b:c,d/e":   "a=b:c,d/e",
	}
	for in, want := range cases {
		if got := quoteShellArg(in); got != want {
			t.Errorf("quoteShellArg(%q) = %q, want %q", in, got, want)
		}
	}
	if got := quoteShellArgs([]string{"plain", "two words"}); !reflect.DeepEqual(got, []string{"plain", "'two words'"}) {
		t.Fatalf("quoteShellArgs = %v", got)
	}
	for in, want := range map[string]string{
		"":           `""`,
		"plain":      "plain",
		"with space": `"with space"`,
		`say "hi"`:   `"say \"hi\""`,
		`back\slash`: `"back\\slash"`,
	} {
		if got := quoteSSHArg(in); got != want {
			t.Errorf("quoteSSHArg(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseSSHRemoteAndServer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		remote string
		user   string
		host   string
		port   string
		path   string
	}{
		{"git@example.test:demo.git", "git@example.test", "git@example.test", "", "/demo.git"},
		{"ssh://alice@example.test:2222/team/demo.git", "alice@example.test", "alice@example.test", "2222", "/team/demo.git"},
		{"ssh://example.test/demo.git", "git@example.test", "git@example.test", "", "/demo.git"},
	} {
		host, port, path, err := ParseSSHRemote(tc.remote)
		if err != nil || host != tc.user || port != tc.port || path != tc.path || host != tc.host {
			t.Errorf("ParseSSHRemote(%q) = %q %q %q %v; want %q %q %q", tc.remote, host, port, path, err, tc.host, tc.port, tc.path)
		}
	}
	for _, bad := range []string{"no-colon", "https://example.test/demo", "ssh:///demo", "ssh://example.test", "ssh://[bad", "C:/repos/demo.git", `C:\repos\demo.git`} {
		if got, port, path, err := ParseSSHRemote(bad); err == nil {
			t.Errorf("ParseSSHRemote(%q) accepted: %q %q %q", bad, got, port, path)
		}
	}

	for _, tc := range []struct{ remote, host, port string }{
		{"alice@example.test:repo", "alice@example.test", ""},
		{"ssh://example.test:2222", "git@example.test", "2222"},
		{"ssh://bob@example.test/repo", "bob@example.test", ""},
	} {
		host, port, err := ParseSSHServer(tc.remote)
		if err != nil || host != tc.host || port != tc.port {
			t.Errorf("ParseSSHServer(%q) = %q %q %v; want %q %q", tc.remote, host, port, err, tc.host, tc.port)
		}
	}
	for _, bad := range []string{"no-colon", ":repo", "https://example.test", "ssh:///", "ssh://[bad"} {
		if host, port, err := ParseSSHServer(bad); err == nil {
			t.Errorf("ParseSSHServer(%q) accepted: %q %q", bad, host, port)
		}
	}
}

func TestRepoAndAuthorHelpers(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"/demo.git":      "demo",
		"demo.git":       "demo",
		"/team/demo.git": "demo",
		"/team/demo":     "demo",
		"":               "",
		"/":              "",
	} {
		if got := RepoNameFromPath(in); got != want {
			t.Errorf("RepoNameFromPath(%q) = %q, want %q", in, got, want)
		}
	}
	for _, tests := range []struct {
		remote string
		repo   string
		want   string
	}{
		{"ssh://git@example.test:2222", "demo", "ssh://git@example.test:2222/demo.git"},
		{"ssh://example.test/", "team/demo", "ssh://example.test/team/demo.git"},
		{"ssh://alice:secret@example.test", "demo", "ssh://alice@example.test/demo.git"},
	} {
		got, err := RepoURL(tests.remote, tests.repo)
		if err != nil || got != tests.want {
			t.Errorf("RepoURL(%q, %q) = %q, %v; want %q", tests.remote, tests.repo, got, err, tests.want)
		}
	}
	for _, bad := range []string{"https://example.test", "example.test", "ssh:///repo"} {
		if got, err := RepoURL(bad, "demo"); err == nil {
			t.Errorf("RepoURL(%q) accepted: %q", bad, got)
		}
	}
	for in, want := range map[string]string{
		"  Jane Doe ":      "jane-doe",
		"keenan":           "keenan",
		"A.B_C-D":          "a-b_c-d",
		"---Hello---World": "hello---world",
		"a/b@c":            "abc",
		"":                 "",
	} {
		if got := SanitizeAuthor(in); got != want {
			t.Errorf("SanitizeAuthor(%q) = %q, want %q", in, got, want)
		}
	}
	if !IsRemoteURL("ssh://host/repo") || !IsRemoteURL("git@host:repo") || !IsRemoteURL("C:/repos/demo.git") || IsRemoteURL("origin") {
		t.Fatal("IsRemoteURL misclassified a remote")
	}
	if !validRepoArgument("demo") || validRepoArgument("") || validRepoArgument("a/b") ||
		validRepoArgument("..") || validRepoArgument("a b") || validRepoArgument("a\x00b") {
		t.Fatal("validRepoArgument accepted an invalid repository argument")
	}
}

func TestParseRunSummaries(t *testing.T) {
	t.Parallel()
	line := strings.Join([]string{
		"01M5JR2JK29KKMAA1T9MDNTPBZ", "failed", ".vole/workflows/ci.yaml", "test", "main",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "push", "pushed to main", "2", "3", "yes", "2026-12-25T01:02:03Z",
	}, "\t")
	got, err := parseRunSummaries("\n" + line + "\n\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("parseRunSummaries returned %d rows", len(got))
	}
	row := got[0]
	if row.ID != "01M5JR2JK29KKMAA1T9MDNTPBZ" || row.Status != "failed" || row.Workflow != ".vole/workflows/ci.yaml" ||
		row.Job != "test" || row.Branch != "main" || row.SHA != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
		row.Trigger != "push" || row.TriggerTitle != "pushed to main" || row.ExitCode != 2 ||
		row.Attempts != 3 || !row.HasLog || !row.Created.Equal(time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC)) {
		t.Fatalf("row = %+v", row)
	}
	if none, err := parseRunSummaries("  \n"); err != nil || len(none) != 0 {
		t.Fatalf("empty listing = %+v, %v", none, err)
	}
	if _, err := parseRunSummaries("too\tfew\tfields"); err == nil || !strings.Contains(err.Error(), "fields") {
		t.Fatalf("wrong field count error = %v", err)
	}
	badExit := strings.Replace(line, "\t2\t3\t", "\tnope\t3\t", 1)
	if _, err := parseRunSummaries(badExit); err == nil || !strings.Contains(err.Error(), "exit") {
		t.Fatalf("bad exit error = %v", err)
	}
	badAttempts := strings.Replace(line, "\t2\t3\t", "\t2\tnope\t", 1)
	if _, err := parseRunSummaries(badAttempts); err == nil || !strings.Contains(err.Error(), "attempts") {
		t.Fatalf("bad attempts error = %v", err)
	}
	badTime := strings.Replace(line, "2026-12-25T01:02:03Z", "not-a-time", 1)
	if _, err := parseRunSummaries(badTime); err == nil || !strings.Contains(err.Error(), "time") {
		t.Fatalf("bad time error = %v", err)
	}
	if valueOrDash("  ") != "-" || valueOrDash("main") != "main" {
		t.Fatal("valueOrDash returned the wrong value")
	}
}

func TestPasskeyEnrollmentParsing(t *testing.T) {
	t.Parallel()
	enrollment, err := parsePasskeyEnrollment("enrollment: https://example.test/enroll/token\nexpires: 2026-12-25T01:02:03Z\nnote: ignored\n")
	if err != nil {
		t.Fatal(err)
	}
	if enrollment.Link != "https://example.test/enroll/token" || !enrollment.Expires.Equal(time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC)) {
		t.Fatalf("enrollment = %+v", enrollment)
	}
	for _, bad := range []string{"", "enrollment: only", "expires: 2026-12-25T01:02:03Z", "enrollment: https://x\nexpires: nope"} {
		if got, err := parsePasskeyEnrollment(bad); err == nil {
			t.Errorf("parsePasskeyEnrollment(%q) accepted: %+v", bad, got)
		}
	}
}

func TestSiteDiffAndDirectoryReading(t *testing.T) {
	t.Parallel()
	oldFiles := map[string][]byte{"same": []byte("x"), "changed": []byte("old"), "removed": []byte("gone")}
	nextFiles := map[string][]byte{"same": []byte("x"), "changed": []byte("new"), "added": []byte("new")}
	diff := CompareSite(oldFiles, nextFiles)
	if diff.Added != 1 || diff.Changed != 1 || diff.Removed != 1 || diff.Empty() {
		t.Fatalf("CompareSite = %+v", diff)
	}
	if got := diff.String(); got != "1 added, 1 changed, 1 removed" {
		t.Fatalf("SiteDiff.String = %q", got)
	}
	if !(SiteDiff{}).Empty() || (SiteDiff{}).String() != "no changes" {
		t.Fatal("empty SiteDiff formatting is wrong")
	}

	root := t.TempDir()
	writeFile := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(filepath.Join(root, "index.html"), "<h1>hi</h1>")
	writeFile(filepath.Join(root, ".nojekyll"), "")
	writeFile(filepath.Join(root, ".git", "config"), "ignored")
	writeFile(filepath.Join(root, "sub", "file.txt"), "data")
	symlinkPath := filepath.Join(root, "link")
	symlinkSupported := false
	if err := os.Symlink(filepath.Join(root, "index.html"), symlinkPath); err == nil {
		symlinkSupported = true
	} else {
		t.Logf("symlinks unavailable: %v", err)
	}
	files, err := ReadSiteDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 || string(files["index.html"]) != "<h1>hi</h1>" ||
		string(files["sub/file.txt"]) != "data" || string(files[".nojekyll"]) != "" {
		t.Fatalf("ReadSiteDir = %v", files)
	}
	if _, ok := files[".git/config"]; ok {
		t.Fatal("ReadSiteDir included .git contents")
	}
	if symlinkSupported {
		if _, ok := files["link"]; ok {
			t.Fatal("ReadSiteDir followed a symlink")
		}
	}
	if _, err := ReadSiteDir(filepath.Join(root, "missing")); err == nil {
		t.Fatal("ReadSiteDir accepted a missing directory")
	}
	if _, err := ReadSiteDir(filepath.Join(root, "index.html")); err == nil {
		t.Fatal("ReadSiteDir accepted a file")
	}
}

func TestLostRaceClassification(t *testing.T) {
	t.Parallel()
	for _, msg := range []string{
		"non-fast-forward", "fetch first", "incorrect old value provided",
		"reference already exists", "cannot lock ref", "stale info", "Updates were rejected",
	} {
		if !isLostRace(errors.New("push failed: " + msg)) {
			t.Errorf("isLostRace(%q) = false", msg)
		}
	}
	if isLostRace(errors.New("permission denied")) {
		t.Fatal("policy failure was treated as a lost race")
	}
}

func TestCommandBuilders(t *testing.T) {
	t.Parallel()
	host, port, command, err := channelCommand("", "ssh://git@example.test:2222/demo.git", "set", "stable", "v1.0.0")
	if err != nil || host != "git@example.test" || port != "2222" || command != "vole-channel set /demo.git stable v1.0.0" {
		t.Fatalf("channelCommand = %q %q %q %v", host, port, command, err)
	}
	if _, _, _, err := channelCommand("", "ssh://git@example.test/repo", "set", "a b", "v1"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := channelCommand("", "https://example.test/repo", "set", "stable", "v1"); err == nil {
		t.Fatal("channelCommand accepted a non-ssh remote")
	}

	host, port, verb, err := secretTarget("", "ssh://git@example.test/demo.git", "get", "demo", "TOKEN")
	if err != nil || host != "git@example.test" || port != "" || verb != "vole-secret get /demo.git TOKEN" {
		t.Fatalf("secretTarget = %q %q %q %v", host, port, verb, err)
	}
	if _, _, _, err := secretTarget("", "ssh://git@example.test/demo.git", "get", "bad/name", "TOKEN"); err == nil {
		t.Fatal("secretTarget accepted an invalid repository name")
	}

	id := "01M5JR2JK29KKMAA1T9MDNTPBZ"
	host, port, command, err = runCommand("", "ssh://git@example.test:2222/demo.git", strings.ToLower(id), "vole-run-show", "extra")
	if err != nil || host != "git@example.test" || port != "2222" || command != "vole-run-show /demo.git "+id+" extra" {
		t.Fatalf("runCommand = %q %q %q %v", host, port, command, err)
	}
	if _, _, _, err := runCommand("", "ssh://git@example.test/demo.git", "short", "vole-run-show"); err == nil {
		t.Fatal("runCommand accepted an invalid run id")
	}
}

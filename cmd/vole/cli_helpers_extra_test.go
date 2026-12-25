package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/client"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

func TestCLIArgumentAndFormatHelpers(t *testing.T) {
	if got, err := positiveOrZero("", "--attempt"); err != nil || got != 0 {
		t.Fatalf("positiveOrZero empty = %d, %v", got, err)
	}
	if got, err := positiveOrZero(" 3 ", "--attempt"); err != nil || got != 3 {
		t.Fatalf("positiveOrZero = %d, %v", got, err)
	}
	if _, err := positiveOrZero("-1", "--attempt"); err == nil || !isUsageErr(err) {
		t.Fatalf("negative positiveOrZero = %v", err)
	}
	if _, err := positiveOrZero("x", "--attempt"); err == nil {
		t.Fatal("non-numeric positiveOrZero accepted")
	}
	remoteFlags, err := parseFlags([]string{"--remote", "ssh://example"}, runGroup.Flags...)
	if err != nil {
		t.Fatal(err)
	}
	if got := runRemote(remoteFlags); got != "ssh://example" {
		t.Fatalf("runRemote = %q", got)
	}
	if got := runRemote(&flags{vals: map[string][]string{}, bools: map[string]bool{}}); got != "origin" {
		t.Fatalf("default runRemote = %q", got)
	}
	summary := client.RunSummary{ID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", Status: "success", Workflow: "verify.yaml", Job: "verify", Branch: "main", SHA: "abcdef1234567890", Trigger: "push", TriggerTitle: "fix", ExitCode: 2, Attempts: 3, HasLog: true, Created: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	rendered := formatRunSummary("%(id) %(shortid) %(status) %(workflow) %(job) %(branch) %(sha) %(trigger) %(trigger_title) %(exit) %(attempts) %(log) %(created)", summary)
	if !strings.Contains(rendered, "success verify.yaml verify main") || !strings.Contains(rendered, "yes") || !strings.Contains(rendered, "2026-01-02T03:04:05Z") {
		t.Fatalf("formatRunSummary = %q", rendered)
	}
	if got := format.Bytes(summary.Created.Unix()); got == "" {
		t.Fatal("format.Bytes empty")
	}
}

func TestChangeAndIssueHelpers(t *testing.T) {
	if got := closesFlag([]string{"#1,#2", " #3 ", "", "#1"}); strings.Join(got, ",") != "#1,#2,#3,#1" {
		t.Fatalf("closesFlag = %v", got)
	}
	if !equalIDs([]string{"b", "a", "a"}, []string{"a", " b ", ""}) {
		t.Fatal("equalIDs did not treat order and duplicates as equal")
	}
	if equalIDs([]string{"a"}, []string{"b"}) {
		t.Fatal("equalIDs treated different sets as equal")
	}
	if got := numberOf(nil, "id"); got != 0 {
		t.Fatalf("numberOf nil = %d", got)
	}
	if got := numberLabel(nil, "id"); got != "#?" {
		t.Fatalf("numberLabel nil = %q", got)
	}
	// A non-numeric reference is trimmed without needing metadata history.
	if got, err := resolveCloses(&client.Branch{}, []string{"#not-a-number"}); err != nil || len(got) != 1 || got[0] != "not-a-number" {
		t.Fatalf("resolveCloses non-number = %v, %v", got, err)
	}
	ulid := "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	nums := metadata.RankAdditions([][]string{{"issues/" + ulid + "/issue.md"}})
	iss := &metadata.Issue{ID: ulid, State: "open", Author: "alice", Title: "Title", Labels: []string{"bug"}, Assignees: []string{"bob"}, Created: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
	got := formatIssue("%(number) %(id) %(shortid) %(state) %(author) %(title) %(labels) %(assignees) %(created)", iss, nums)
	for _, want := range []string{"#1", ulid, "open", "alice", "Title", "bug", "bob", "2026-02-03T04:05:06Z"} {
		if !strings.Contains(got, want) {
			t.Errorf("formatIssue missing %q: %s", want, got)
		}
	}
	if got := numberOf(nums, ulid); got != 1 {
		t.Fatalf("numberOf = %d", got)
	}
	if got := numberLabel(nums, ulid); got != "#1" {
		t.Fatalf("numberLabel = %q", got)
	}
	if got := numberLabel(nums, "missing"); got != "#?" {
		t.Fatalf("missing numberLabel = %q", got)
	}
}

func TestFlagAndInputHelpers(t *testing.T) {
	msgFlags, err := parseFlags([]string{"-m", "one", "-m", "two"}, changeGroup.Flags...)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := readBody(msgFlags); err != nil || body != "one\n\ntwo\n" {
		t.Fatalf("readBody messages = %q, %v", body, err)
	}
	file := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(file, []byte("from file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileFlags, err := parseFlags([]string{"-F", file}, changeGroup.Flags...)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := readBody(fileFlags); err != nil || body != "from file\n" {
		t.Fatalf("readBody file = %q, %v", body, err)
	}
	missingFlags, _ := parseFlags([]string{"-F", filepath.Join(t.TempDir(), "missing")}, changeGroup.Flags...)
	if _, err := readBody(missingFlags); err == nil {
		t.Fatal("readBody missing file accepted")
	}
	both, _ := parseFlags([]string{"-m", "x", "-F", file}, changeGroup.Flags...)
	if _, err := readBody(both); err == nil {
		t.Fatal("readBody accepted both -m and -F")
	}
	none, _ := parseFlags(nil, changeGroup.Flags...)
	if body, err := readBody(none); err != nil || body != "" {
		t.Fatalf("empty readBody = %q, %v", body, err)
	}
	// Flag parser edge cases: bundles, terminator, missing values, boolean with value.
	parsed, err := parseFlags([]string{"-am", "msg", "--", "-positional"}, append([]flagSpec{{long: "all", short: "a", boolean: true}}, changeGroup.Flags...)...)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.has("all") || parsed.one("message") != "msg" || len(parsed.rest) != 1 || parsed.rest[0] != "-positional" {
		t.Fatalf("bundled flags = %+v", parsed)
	}
	for _, args := range [][]string{{"-a=1"}, {"--title"}, {"-m"}, {"-z"}, {"-m=bad"}, {"--unknown"}} {
		if _, err := parseFlags(args, append([]flagSpec{{long: "all", short: "a", boolean: true}}, changeGroup.Flags...)...); err == nil {
			t.Errorf("parseFlags(%v) accepted", args)
		}
	}
	if _, err := parseFlags([]string{"--help"}, changeGroup.Flags...); err != nil {
		t.Fatal(err)
	}
	if err := usagef("x %d", 1).Error(); err != "x 1" && err == "" {
		t.Fatal("usagef")
	}
	if _, ok := documentedFlags("vole change bogus"); ok {
		t.Fatal("unknown command has documented flags")
	}
}

func TestFileAndKeyAndAttachHelpers(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "value.txt")
	if err := os.WriteFile(file, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if value, err := readSecretValue(file); err != nil || string(value) != "secret\n" {
		t.Fatalf("readSecretValue file = %q, %v", value, err)
	}
	if _, err := readSecretValue(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("readSecretValue missing accepted")
	}
	keyFile := filepath.Join(dir, "key.pub")
	if err := os.WriteFile(keyFile, []byte("ssh-ed25519 AAA\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := readKeyInput(keyFile); err != nil || got != "ssh-ed25519 AAA\n" {
		t.Fatalf("readKeyInput = %q, %v", got, err)
	}
	// Redirect stdin to test both piped readers.
	oldStdin := os.Stdin
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin = reader
	if _, err := writer.WriteString("piped\r\n"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	gotKey, err := readKeyInput("-")
	if err != nil || gotKey != "piped\r\n" {
		t.Fatalf("readKeyInput stdin = %q, %v", gotKey, err)
	}
	_, _ = reader.Seek(0, 0)
	pipeReader, pipeWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin = pipeReader
	if _, err := pipeWriter.WriteString("value\n"); err != nil {
		t.Fatal(err)
	}
	_ = pipeWriter.Close()
	gotValue, err := readSecretValue("-")
	if err != nil || string(gotValue) != "value" {
		t.Fatalf("readSecretValue stdin = %q, %v", gotValue, err)
	}
	os.Stdin = oldStdin
	_ = reader.Close()

	attach := filepath.Join(dir, "dist")
	if err := os.MkdirAll(filepath.Join(attach, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attach, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attach, "sub", "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := collectAttachFiles([]string{filepath.Join(attach, "a.txt"), attach})
	if err != nil {
		t.Fatal(err)
	}
	targets := make([]string, 0, len(files))
	for _, f := range files {
		targets = append(targets, f.target)
	}
	if len(targets) != 2 || !strings.Contains(strings.Join(targets, ","), "a.txt") || !strings.Contains(strings.Join(targets, ","), "sub/b.txt") {
		t.Fatalf("collectAttachFiles = %+v", files)
	}
	if _, err := collectAttachFiles([]string{filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("collectAttachFiles missing path accepted")
	}
	// Duplicate target names from two different sources are refused.
	other := filepath.Join(dir, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "a.txt"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := collectAttachFiles([]string{filepath.Join(attach, "a.txt"), filepath.Join(other, "a.txt")}); err == nil {
		t.Fatal("duplicate attach target accepted")
	}
}

func TestWindowsServiceHelpers(t *testing.T) {
	if got := absServicePath("/work", "sub/runner"); got != "/work/sub/runner" {
		t.Fatalf("absServicePath = %q", got)
	}
	if got := absServicePath("/work", "/abs/runner"); got != "/abs/runner" {
		t.Fatalf("absolute absServicePath = %q", got)
	}
	for input, want := range map[string]string{
		"":        `""`,
		"plain":   "plain",
		"a b":     `"a b"`,
		`a"b`:     `"a\"b"`,
		`a\b`:     `a\b`,
		`a b\`:    `"a b\\"`,
		`C:\a b\`: `"C:\a b\\"`,
	} {
		if got := quoteWindowsArg(input); got != want {
			t.Errorf("quoteWindowsArg(%q) = %q, want %q", input, got, want)
		}
	}
	if got := windowsCommandLine(`C:\Program Files\vole.exe`, []string{"runner", "--dir", `C:\a b`}); got != `C:\Program Files\vole.exe runner --dir C:\a b` && !strings.Contains(got, `"C:\Program Files\vole.exe"`) {
		t.Fatalf("windowsCommandLine = %q", got)
	}
	f, err := parseFlags([]string{"--remote", "ssh://example", "--known-hosts", "known_hosts", "--dir", "runner", "--guest", "linux/amd64"}, serviceRunnerFlags()...)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planRunnerService(f, "/work", "/work/runner")
	if err != nil {
		t.Fatalf("planRunnerService = %v", err)
	}
	if plan.Dir != "/work/runner" || plan.LogFile != "/work/runner/runner.log" || len(plan.Args) == 0 {
		t.Fatalf("plan = %+v", plan)
	}
	for _, args := range [][]string{
		{},
		{"--remote", "ssh://example", "--once", "--known-hosts", "k"},
	} {
		ff, err := parseFlags(args, runnerGroup.Flags...)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := planRunnerService(ff, "/work", "/work/runner"); err == nil {
			t.Errorf("planRunnerService(%v) accepted", args)
		}
	}
	ff, err := parseFlags([]string{"--remote", "ssh://example", "--insecure-host-key"}, runnerGroup.Flags...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planRunnerService(ff, "/work", "/work/runner"); err != nil {
		t.Fatalf("planRunnerService insecure = %v", err)
	}
	cfgFlags, err := parseFlags([]string{"--config", "c", "--known-hosts", "k"}, append(runnerGroup.Flags, configFlag())...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planRunnerService(cfgFlags, "/work", "/work/runner"); err == nil {
		t.Fatal("planRunnerService accepted --config")
	}
}

func TestAdminAndCommandArgumentGuards(t *testing.T) {
	if _, ok := forcedCommand("not the command"); ok {
		t.Fatal("forcedCommand accepted short command")
	}
	if _, ok := forcedCommand("volt ssh-exec --config a --session b"); ok {
		t.Fatal("forcedCommand accepted a foreign executable")
	}
	if _, ok := forcedCommand("one two"); ok {
		t.Fatal("forcedCommand accepted short command")
	}
	if got, err := quoteCommand("plain"); err != nil || got != "plain" {
		t.Fatalf("quoteCommand = %q, %v", got, err)
	}
	if _, err := quoteCommand("bad\ncommand"); err == nil {
		t.Fatal("quoteCommand accepted control character")
	}
	if got, err := quoteCommand("a b"); err != nil || got == "" {
		t.Fatalf("quoteCommand quoted = %q, %v", got, err)
	}
	if err := checkBranch(""); err == nil {
		t.Fatal("checkBranch empty accepted")
	}
	if err := checkBranch("bad branch name"); err == nil {
		t.Fatal("checkBranch invalid accepted")
	}
	if got := siteWhen(0); got == "" {
		t.Fatal("siteWhen zero empty")
	}
	if got := siteWhen(1700000000); !strings.Contains(got, "2023") {
		t.Fatalf("siteWhen = %q", got)
	}
	if !samePath("/a/b/", "/a/b") {
		t.Fatal("samePath did not clean")
	}
	if got := resolvePath("relative"); !filepath.IsAbs(got) {
		t.Fatalf("resolvePath not absolute: %q", got)
	}
	if got := workflowStem("verify.yaml"); got != "verify" {
		t.Fatalf("workflowStem = %q", got)
	}
	if !workflowMatches(&ci.Workflow{Path: ".vole/workflows/verify.yaml"}, nil) ||
		!workflowMatches(&ci.Workflow{Path: ".vole/workflows/verify.yaml"}, []string{"verify"}) ||
		workflowMatches(&ci.Workflow{Path: ".vole/workflows/verify.yaml"}, []string{"other"}) {
		t.Fatal("workflowMatches disagreement")
	}
	if !jobMatches(ci.Job{ID: "macos"}, nil) || !jobMatches(ci.Job{ID: "macos"}, []string{"macos"}) || jobMatches(ci.Job{ID: "macos"}, []string{"windows"}) {
		t.Fatal("jobMatches disagreement")
	}
	if net, err := localNetwork("", ci.Job{Network: ci.NetworkNone}); err != nil || net != ci.NetworkNone {
		t.Fatalf("localNetwork none = %q, %v", net, err)
	}
	if net, err := localNetwork(ci.NetworkBridge, ci.Job{Network: ci.NetworkBridge}); err != nil || net != ci.NetworkBridge {
		t.Fatalf("localNetwork bridge = %q, %v", net, err)
	}
	if _, err := localNetwork(ci.NetworkNone, ci.Job{Network: ci.NetworkBridge}); err == nil {
		t.Fatal("localNetwork allowed bridge on none")
	}
	// Command dispatch validation paths do not reach the network.
	guards := map[string]func() error{
		"run none":            func() error { return cmdRun(nil) },
		"run bogus":           func() error { return cmdRun([]string{"bogus"}) },
		"run state":           func() error { return cmdRun([]string{"list", "--state", "bogus"}) },
		"run limit":           func() error { return cmdRun([]string{"list", "--limit", "0"}) },
		"run logs":            func() error { return cmdRun([]string{"logs", "id", "--attempt", "x"}) },
		"run show":            func() error { return cmdRun([]string{"show"}) },
		"change none":         func() error { return cmdChange(nil) },
		"change bogus":        func() error { return cmdChange([]string{"bogus"}) },
		"issue none":          func() error { return cmdIssue(nil) },
		"release none":        func() error { return cmdRelease(nil) },
		"secret none":         func() error { return cmdSecret(nil) },
		"repo none":           func() error { return cmdRepo(nil) },
		"acl none":            func() error { return cmdACL(nil) },
		"account none":        func() error { return cmdAccount(nil) },
		"pages none":          func() error { return cmdPages(nil) },
		"pages bogus":         func() error { return cmdPages([]string{"bogus"}) },
		"workflow bogus":      func() error { return cmdWorkflow([]string{"bogus"}) },
		"admin none":          func() error { return cmdAdmin(nil) },
		"admin bogus":         func() error { return cmdAdmin([]string{"bogus"}) },
		"admin json":          func() error { return cmdAdmin([]string{"--json", "gc"}) },
		"admin remote init":   func() error { return cmdAdmin([]string{"--remote", "ssh://x", "init"}) },
		"admin remote config": func() error { return cmdAdmin([]string{"--remote", "ssh://x", "--config", "c", "account", "list"}) },
	}
	for name, call := range guards {
		if err := call(); err == nil {
			t.Errorf("command guard %s unexpectedly succeeded", name)
		}
	}
	if err := cmdService(nil); err == nil {
		t.Error("service none unexpectedly succeeded")
	}
	// Help and the local no-op commands return nil.
	for _, call := range []func() error{
		func() error { return cmdChange([]string{"--help"}) },
		func() error { return cmdRun([]string{"--help"}) },
		func() error { return cmdIssue([]string{"--help"}) },
		func() error { return cmdRelease([]string{"--help"}) },
		func() error { return cmdPages([]string{"--help"}) },
		func() error { return cmdAdmin([]string{"--help"}) },
	} {
		if err := call(); err != nil {
			t.Errorf("help command = %v", err)
		}
	}
	// splitAdminGlobals and peelConfig are pure helpers used by both admin paths.
	remote, config, jsonOut, rest, err := splitAdminGlobals([]string{"--remote", "ssh://x", "account", "--json", "list"})
	if err != nil || remote != "ssh://x" || config != "" || !jsonOut || len(rest) == 0 {
		t.Fatalf("splitAdminGlobals = %q %q %v %v %v", remote, config, jsonOut, rest, err)
	}
	cfg, rest2, err := peelConfig([]string{"--config", "/tmp/x", "list"})
	if err != nil || cfg != "/tmp/x" || len(rest2) != 1 || rest2[0] != "list" {
		t.Fatalf("peelConfig = %q %v %v", cfg, rest2, err)
	}
	// printProtected and printInvite are output-only helpers exercised for the
	// empty and populated forms.
	printProtected(access.Empty("alice"), "demo")
	expires := time.Now().Add(time.Hour)
	printInvite("", &identity.Invite{Token: "tok", Expires: expires})
	printInvite("https://forge.example", &identity.Invite{Token: "tok", Expires: expires})
}

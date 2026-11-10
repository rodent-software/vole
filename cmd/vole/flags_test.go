package main

import (
	"testing"
	"time"

	"rodent.software/vole/metadata"
)

func issueForTest() *metadata.Issue {
	return &metadata.Issue{
		ID:      "01M5JR2JK29KKMAA1T9MDNTPBP",
		State:   "open",
		Author:  "keenan",
		Title:   "A title",
		Labels:  []string{"bug", "ui"},
		Created: time.Unix(1700000000, 0).UTC(),
	}
}

// issueSpecs is the subset of the issue table these parser tests exercise. The
// table itself is issueGroup.Flags, so a flag that is renamed or re-spelled is
// renamed here too.
func issueSpecs() []flagSpec {
	want := map[string]bool{"title": true, "message": true, "file": true, "label": true, "no-push": true}
	var out []flagSpec
	for _, s := range issueGroup.Flags {
		if want[s.long] {
			out = append(out, s)
		}
	}
	return out
}

func TestFlagForms(t *testing.T) {
	for name, args := range map[string][]string{
		"separate long":  {"--title", "hello"},
		"stuck long":     {"--title=hello"},
		"separate short": {"-t", "hello"},
		"stuck short":    {"-thello"},
	} {
		f, err := parseFlags(args, issueSpecs()...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := f.one("title"); got != "hello" {
			t.Fatalf("%s: title = %q", name, got)
		}
	}
}

func TestRepeatableFlag(t *testing.T) {
	f, err := parseFlags([]string{"-l", "bug", "--label", "ui", "-lperf"}, issueSpecs()...)
	if err != nil {
		t.Fatal(err)
	}
	got := f.all("label")
	if len(got) != 3 || got[0] != "bug" || got[1] != "ui" || got[2] != "perf" {
		t.Fatalf("labels = %v", got)
	}
}

func TestBooleanFlag(t *testing.T) {
	f, err := parseFlags([]string{"--no-push"}, issueSpecs()...)
	if err != nil {
		t.Fatal(err)
	}
	if !f.has("no-push") {
		t.Fatal("--no-push not set")
	}
	if _, err := parseFlags([]string{"--no-push=yes"}, issueSpecs()...); err == nil {
		t.Fatal("a boolean flag accepted a value")
	}
}

// TestOptionsAnywhere: git accepts options after arguments, so Vole does too.
// Anything else is a local dialect, and `git commit -m msg path` is the shape
// people already type.
func TestOptionsAnywhere(t *testing.T) {
	f, err := parseFlags([]string{"01M5", "-m", "text"}, issueSpecs()...)
	if err != nil {
		t.Fatalf("option after argument was refused: %v", err)
	}
	if f.one("message") != "text" || len(f.rest) != 1 || f.rest[0] != "01M5" {
		t.Fatalf("rest = %v, message = %q", f.rest, f.one("message"))
	}

	f, err = parseFlags([]string{"-m", "text", "01M5"}, issueSpecs()...)
	if err != nil {
		t.Fatalf("options first failed: %v", err)
	}
	if len(f.rest) != 1 || f.rest[0] != "01M5" {
		t.Fatalf("rest = %v", f.rest)
	}
}

func TestEndOfOptions(t *testing.T) {
	for _, term := range []string{"--", "--end-of-options"} {
		f, err := parseFlags([]string{term, "--title", "-m"}, issueSpecs()...)
		if err != nil {
			t.Fatalf("%s: %v", term, err)
		}
		if len(f.rest) != 2 || f.rest[0] != "--title" || f.rest[1] != "-m" {
			t.Fatalf("%s: rest = %v", term, f.rest)
		}
		if f.one("title") != "" {
			t.Fatal("option after the terminator was parsed")
		}
	}
}

func TestUsageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"unknown long":          {"--nope"},
		"unknown short":         {"-Z"},
		"missing value":         {"--title"},
		"equals on a short opt": {"-l=perf"},
	} {
		_, err := parseFlags(args, issueSpecs()...)
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if !isUsageErr(err) {
			t.Fatalf("%s: error is %T, want usageErr", name, err)
		}
	}
}

// TestShortOptionsBundle: `-am msg` is `-a -m msg`, as it is in git. The
// option that takes a value consumes the rest of the cluster, so `-mm` still
// means `-m m`.
func TestShortOptionsBundle(t *testing.T) {
	specs := []flagSpec{
		{long: "message", short: "m"},
		{long: "quiet", short: "q", boolean: true},
		{long: "all", short: "a", boolean: true},
	}
	f, err := parseFlags([]string{"-qamhello"}, specs...)
	if err != nil {
		t.Fatalf("-qamhello: %v", err)
	}
	if !f.has("quiet") || !f.has("all") {
		t.Fatalf("bundle did not set booleans: %+v", f.bools)
	}
	if f.one("message") != "hello" {
		t.Fatalf("message = %q, want \"hello\"", f.one("message"))
	}

	f, err = parseFlags([]string{"-mm"}, specs...)
	if err != nil {
		t.Fatalf("-mm should be the stuck form: %v", err)
	}
	if f.one("message") != "m" {
		t.Fatalf("message = %q, want \"m\"", f.one("message"))
	}

	if _, err := parseFlags([]string{"-qZ"}, specs...); err == nil || !isUsageErr(err) {
		t.Fatalf("unknown option inside a cluster = %v, want a usage error", err)
	}
}

// TestConfigFlagSetsPath: the parser stores flags generically, so --config has to
// be copied to cfgPath explicitly. Missing that silently discards an operator's
// chosen instance and falls back to discovery.
func TestConfigFlagSetsPath(t *testing.T) {
	for _, args := range [][]string{
		{"--config", "/tmp/x.toml"},
		{"-c", "/tmp/x.toml"},
		{"--config=/tmp/x.toml"},
	} {
		f, err := parseFlags(args, configFlag())
		if err != nil {
			t.Fatal(err)
		}
		if f.cfgPath != "/tmp/x.toml" {
			t.Fatalf("%v: cfgPath = %q", args, f.cfgPath)
		}
	}
	f, err := parseFlags(nil, configFlag())
	if err != nil {
		t.Fatal(err)
	}
	if f.cfgPath != "" {
		t.Fatalf("default cfgPath = %q, want empty (resolved later)", f.cfgPath)
	}
}

func TestHelpFlag(t *testing.T) {
	for _, a := range []string{"-h", "--help"} {
		f, err := parseFlags([]string{a}, issueSpecs()...)
		if err != nil {
			t.Fatal(err)
		}
		if !f.help {
			t.Fatalf("%s did not set help", a)
		}
	}
}

func TestMessageAndFileAreExclusive(t *testing.T) {
	f, err := parseFlags([]string{"-m", "text", "-F", "file"}, issueSpecs()...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readBody(f); err == nil {
		t.Fatal("-m with -F was accepted")
	} else if !isUsageErr(err) {
		t.Fatalf("not a usage error: %v", err)
	}
}

// TestRepeatedMessagesBecomeParagraphs: git concatenates repeated -m values
// with a blank line, and silently dropping every one but the last is data loss.
func TestRepeatedMessagesBecomeParagraphs(t *testing.T) {
	f, err := parseFlags([]string{"-m", "one", "--message", "two"}, issueSpecs()...)
	if err != nil {
		t.Fatal(err)
	}
	body, err := readBody(f)
	if err != nil {
		t.Fatal(err)
	}
	if body != "one\n\ntwo\n" {
		t.Fatalf("body = %q, want %q", body, "one\n\ntwo\n")
	}
}

func TestFormatIssue(t *testing.T) {
	iss := issueForTest()
	// The numbering is derived from history, so the formatting test supplies it the
	// same way the command does.
	nums := metadata.RankAdditions([][]string{{"issues/" + iss.ID + "/issue.md"}})
	out := formatIssue("%(number) %(shortid) %(state) %(labels) %(title)", iss, nums)
	want := "#1 01M5JR2J open bug,ui A title"
	if out != want {
		t.Fatalf("format = %q, want %q", out, want)
	}
	// A branch with no numbering must say so rather than print a number nobody
	// assigned.
	if out := formatIssue("%(number)", iss, nil); out != "#?" {
		t.Fatalf("unnumbered format = %q, want %q", out, "#?")
	}
}

// TestFlagsBelongToTheSubcommand: options are parsed per group, but a flag that
// belongs to a sibling subcommand must still be refused. Silent acceptance
// reads as success, which is worse than a usage error.
func TestFlagsBelongToTheSubcommand(t *testing.T) {
	f, err := parseFlags([]string{"--title", "x", "--no-push"}, issueSpecs()...)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.checkAllowed("vole issue close"); err == nil || !isUsageErr(err) {
		t.Fatalf("close with --title = %v, want a usage error", err)
	}
	if err := f.checkAllowed("vole issue new"); err != nil {
		t.Fatalf("new with its own flags: %v", err)
	}
}

// TestAdminGlobalsFollowGitOptionForms: the admin namespace has its own small
// parser because it must find --remote before it knows the resource. It should
// accept the same short forms as the main parser, and `--` before the resource
// must not become the resource name.
func TestAdminGlobalsFollowGitOptionForms(t *testing.T) {
	for _, args := range [][]string{
		{"--remote", "origin", "account", "list"},
		{"--remote=origin", "account", "list"},
		{"-r", "origin", "account", "list"},
		{"-rorigin", "account", "list"},
		{"--", "account", "list"},
	} {
		remote, _, _, rest, err := splitAdminGlobals(args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if args[0] == "--" {
			if remote != "" || len(rest) != 2 || rest[0] != "account" {
				t.Fatalf("%v: remote = %q, rest = %v", args, remote, rest)
			}
			continue
		}
		if remote != "origin" || len(rest) != 2 || rest[0] != "account" {
			t.Fatalf("%v: remote = %q, rest = %v", args, remote, rest)
		}
	}
	if _, _, _, _, err := splitAdminGlobals([]string{"-r=origin", "account", "list"}); err == nil || !isUsageErr(err) {
		t.Fatalf("-r=origin = %v, want a usage error", err)
	}
}

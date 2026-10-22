package main

import (
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/issues"
)

func issueForTest() *issues.Issue {
	return &issues.Issue{
		ID:      "01M5JR2JK29KKMAA1T9MDNTPBP",
		State:   "open",
		Author:  "keenan",
		Title:   "A title",
		Labels:  []string{"bug", "ui"},
		Created: time.Unix(1700000000, 0).UTC(),
	}
}

func issueSpecs() []flagSpec {
	return []flagSpec{
		{long: "title", short: "t"},
		{long: "message", short: "m"},
		{long: "file", short: "F"},
		{long: "label", short: "l"},
		{long: "no-push", boolean: true},
	}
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

// TestShortOptionsAreNotBundled: -ab is not -a -b. For an option that takes a
// value, "-mm" is the stuck form and means the value "m"; for a boolean it is a
// mistake, because bundling is not supported.
func TestShortOptionsAreNotBundled(t *testing.T) {
	f, err := parseFlags([]string{"-mm"}, issueSpecs()...)
	if err != nil {
		t.Fatalf("-mm should be the stuck form: %v", err)
	}
	if f.one("message") != "m" {
		t.Fatalf("message = %q, want \"m\"", f.one("message"))
	}

	boolSpecs := []flagSpec{{long: "quiet", short: "q", boolean: true}}
	if _, err := parseFlags([]string{"-qq"}, boolSpecs...); err == nil {
		t.Fatal("bundled boolean short options were accepted")
	}
}

// TestConfigFlagSetsPath: the parser stores flags generically, so --config has to
// be copied to cfgPath explicitly. Missing that silently falls back to vole.toml
// in the current directory, which is how a test caught it.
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
	if f.cfgPath != "vole.toml" {
		t.Fatalf("default cfgPath = %q", f.cfgPath)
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

func TestNormalizeLabels(t *testing.T) {
	got := normalizeLabels([]string{"bug,ui", " perf ", ""})
	want := []string{"bug", "perf", "ui"}
	if len(got) != len(want) {
		t.Fatalf("labels = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("labels = %v, want %v", got, want)
		}
	}
}

func TestFormatIssue(t *testing.T) {
	iss := issueForTest()
	out := formatIssue("%(shortid) %(state) %(labels) %(title)", iss)
	want := "01M5JR2J open bug,ui A title"
	if out != want {
		t.Fatalf("format = %q, want %q", out, want)
	}
}

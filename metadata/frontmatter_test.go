package metadata

import (
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, raw, head, body string
		wantErr               bool
	}{
		{
			name: "fields and body",
			raw:  "---\ntitle: \"x\"\n---\nbody\n",
			head: "title: \"x\"", body: "body\n",
		},
		{
			name: "body may contain a rule",
			raw:  "---\ntitle: \"x\"\n---\nintro\n\n---\n\nmore\n",
			head: "title: \"x\"", body: "intro\n\n---\n\nmore\n",
		},
		{
			name: "record with no body",
			raw:  "---\nbase: main\n---\n",
			head: "base: main", body: "",
		},
		{
			name: "closing fence without a trailing newline",
			raw:  "---\nbase: main\n---",
			head: "base: main", body: "",
		},
		{name: "no opening fence", raw: "title: x\n", wantErr: true},
		{name: "no closing fence", raw: "---\ntitle: x\n", wantErr: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			head, body, err := Split([]byte(c.raw))
			if c.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if head != c.head || body != c.body {
				t.Fatalf("head = %q, body = %q; want %q, %q", head, body, c.head, c.body)
			}
		})
	}
}

func TestDecodeRefusesUnknownFields(t *testing.T) {
	t.Parallel()
	var v struct {
		Title string `yaml:"title"`
	}
	if err := Decode("title: \"x\"", &v); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if v.Title != "x" {
		t.Fatalf("title = %q", v.Title)
	}
	if err := Decode("title: \"x\"\nsneaky: 1", &v); err == nil {
		t.Fatal("an undeclared field was accepted")
	}
	// An empty head is not an error: an approval with no fields is still a file.
	if err := Decode("", &v); err != nil {
		t.Fatalf("empty head: %v", err)
	}
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, head, got string
		wantErr         bool
	}{
		{"quoted", `title: "fix #12 crash"`, "fix #12 crash", false},
		{"bare and unchanged", "title: crash on startup", "crash on startup", false},
		{"bare and truncated", "title: fix #12 crash", "fix", true},
		{"bare but read as nothing", "title: null", "", true},
		{"absent", "state: open", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := RoundTrip(c.head, "title", c.got)
			if c.wantErr && err == nil {
				t.Fatal("expected an error")
			}
			if !c.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestText(t *testing.T) {
	t.Parallel()
	// A free-text field arrives intact.
	if err := Text(`title: "fix #12 crash"`, "title", "fix #12 crash"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Unquoted and unchanged is fine too.
	if err := Text("author: keenan", "author", "keenan"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Truncated by a comment.
	if err := Text("title: fix #12 crash", "title", "fix"); err == nil {
		t.Fatal("a truncated title was accepted")
	}
	// Two lines after unescaping.
	if err := Text(`title: "two\nlines"`, "title", "two\nlines"); err == nil {
		t.Fatal("a two-line title was accepted")
	}
}

func TestDoc(t *testing.T) {
	t.Parallel()
	d := NewDoc()
	d.Text("title", `fix "quoted" #12`)
	d.Word("state", "open")
	d.Word("base", "null")
	d.List("labels", []string{"bug", "null"})
	raw, err := d.Bytes("It broke.\n")
	if err != nil {
		t.Fatalf("bytes: %v", err)
	}
	want := "---\n" +
		"title: \"fix \\\"quoted\\\" #12\"\n" +
		"state: open\n" +
		"base: \"null\"\n" +
		"labels:\n" +
		"  - bug\n" +
		"  - \"null\"\n" +
		"---\n" +
		"It broke.\n"
	if string(raw) != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", raw, want)
	}

	// One label per line is the point: adding one is an added line.
	grown := NewDoc()
	grown.List("labels", []string{"bug", "needs-repro"})
	grownRaw, err := grown.Bytes("")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(grownRaw), "  - "); got != 2 {
		t.Fatalf("labels rendered on %d lines, want 2:\n%s", got, grownRaw)
	}
}

func TestDocRefusesControlCharacters(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"two\nlines", "tab\there", "del\x7f"} {
		d := NewDoc()
		d.Text("title", value)
		if _, err := d.Bytes(""); err == nil {
			t.Fatalf("%q was accepted", value)
		}
	}
}

func TestValidText(t *testing.T) {
	t.Parallel()
	if err := ValidText("crash on a<b> & c"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, value := range []string{"a\nb", "a\tb", "a\x00b", "a\u2028b"} {
		if err := ValidText(value); err == nil {
			t.Fatalf("%q was accepted", value)
		}
	}
}

func TestPlain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"bug", true},
		{"needs-repro", true},
		{"123", true},
		{"yes", true},
		{"null", false},
		{"~", false},
		{"", false},
		{" leading", false},
		{"two words", true},
		{"a: b", false},
		{"why # not", false},
	} {
		if got := plain(c.in); got != c.want {
			t.Fatalf("plain(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

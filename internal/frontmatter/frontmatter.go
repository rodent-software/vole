// Package frontmatter reads and writes the fenced block that every metadata file
// on refs/heads/vole begins with: `key: value` lines between two `---` fences,
// then the markdown body.
//
//	---
//	title: "crash on startup"
//	state: open
//	labels:
//	  - bug
//	---
//	It broke.
//
// The writer decides the shape of the file so the reader can stay boring. Free
// text is always double-quoted, which means no YAML indicator, reserved word or
// `#` can change what it means. Constrained values (a state, a timestamp, an
// account name) are written bare and quoted only when the parser would not read
// them back unchanged. A list is one item per line, so adding an entry is an
// added line and never a rewritten one — which is the whole reason this format
// replaced JSON.
//
// The one thing quoting cannot fix is a hand-edit that drops the quotes on a
// title containing ` # `: YAML would read a comment and silently store a
// shorter title. RoundTrip closes that hole by comparing what the parser saw
// with what the line said.
package frontmatter

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

const fence = "---\n"

// Split separates a file into its head (the text between the fences, without
// them) and its body. Only the first closing fence ends the head, so a body may
// contain `---` rules of its own.
func Split(raw []byte) (head, body string, err error) {
	s := string(raw)
	if !strings.HasPrefix(s, fence) {
		return "", "", errors.New("a metadata file must open with --- and its frontmatter")
	}
	rest := s[len(fence):]
	if i := strings.Index(rest, "\n"+fence); i >= 0 {
		return rest[:i], rest[i+1+len(fence):], nil
	}
	// A hand-written file may end at the closing fence without a trailing newline.
	if strings.HasSuffix(rest, "\n---") {
		return rest[:len(rest)-len("\n---")], "", nil
	}
	return "", "", errors.New("unterminated frontmatter: the closing --- is missing")
}

// Decode reads the head into v, refusing fields v does not declare. An empty head
// decodes to v unchanged.
func Decode(head string, v any) error {
	dec := yaml.NewDecoder(strings.NewReader(head))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}

// Value reads one top-level scalar out of a head without decoding the whole
// document, and without refusing fields it does not know. Decode is strict on
// purpose — a metadata tree should not carry stray keys — but a reader that only
// wants "who wrote this" must not fail on a file whose other fields belong to a
// different entity type.
func Value(head, key string) (string, bool) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(head), &doc); err != nil {
		return "", false
	}
	v, ok := doc[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	return s, true
}

// RoundTrip rejects an unquoted field that the parser read as something other
// than what the line says. A quoted value is taken at face value: the writer
// chose the quotes, and YAML reads them back exactly.
//
// Without this, `title: fix #12 crash` is stored as "fix" and nobody finds out
// until the bug is quoted in a search that misses it.
func RoundTrip(head, key, got string) error {
	raw, ok := bareValue(head, key)
	if !ok {
		return nil
	}
	if raw == got {
		return nil
	}
	return fmt.Errorf("%s must be double-quoted: the line reads %q but the value parsed as %q", key, raw, got)
}

// Text is the reader-side check for a free-text field: it must have survived the
// parse unchanged, and it must fit on one line. Both halves matter — a truncated
// title and a two-line title are the same bug seen from different ends.
func Text(head, key, value string) error {
	if err := RoundTrip(head, key, value); err != nil {
		return err
	}
	return ValidText(value)
}

// bareValue returns the text of a top-level unquoted `key: value` line, and
// reports whether the line was bare (rather than quoted or absent).
func bareValue(head, key string) (string, bool) {
	for _, line := range strings.Split(head, "\n") {
		if !strings.HasPrefix(line, key+":") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line, key+":"))
		if strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'") {
			return "", false
		}
		return value, true
	}
	return "", false
}

// Doc accumulates fields in the order they are written and renders the file. It
// records the first problem instead of returning an error from every setter, so
// a constructor can read as a list of fields.
type Doc struct {
	lines []string
	err   error
}

// New starts an empty document.
func New() *Doc { return &Doc{} }

// Text writes a free-text field, always double-quoted.
func (d *Doc) Text(key, value string) {
	q, err := quote(value)
	if err != nil {
		d.fail(err)
		return
	}
	d.lines = append(d.lines, key+": "+q)
}

// Word writes a constrained value bare, quoting it only if the parser would not
// read it back unchanged.
func (d *Doc) Word(key, value string) {
	if plain(value) {
		d.lines = append(d.lines, key+": "+value)
		return
	}
	q, err := quote(value)
	if err != nil {
		d.fail(err)
		return
	}
	d.lines = append(d.lines, key+": "+q)
}

// List writes a sequence with one item per line. Labels are quoted only when a
// bare item would not survive the parse (`null` is the one a forge actually
// hits).
func (d *Doc) List(key string, values []string) {
	if len(values) == 0 {
		return
	}
	d.lines = append(d.lines, key+":")
	for _, v := range values {
		if plain(v) {
			d.lines = append(d.lines, "  - "+v)
			continue
		}
		q, err := quote(v)
		if err != nil {
			d.fail(err)
			return
		}
		d.lines = append(d.lines, "  - "+q)
	}
}

// Bytes renders the document and the body that follows it. An empty body leaves
// the file ending at the closing fence, which is what a record with no prose
// (an approval) looks like.
func (d *Doc) Bytes(body string) ([]byte, error) {
	if d.err != nil {
		return nil, d.err
	}
	var b strings.Builder
	b.WriteString(fence)
	for _, line := range d.lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(fence)
	if body == "" {
		return []byte(b.String()), nil
	}
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteByte('\n')
	}
	return []byte(b.String()), nil
}

func (d *Doc) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

// ValidText reports whether s can be written as a quoted scalar: one line, no
// control characters. The writer refuses exactly these, so a value the validator
// accepts is a value the writer can reproduce — a tree the reader takes but the
// writer cannot render is a tree nobody can close an issue in.
func ValidText(s string) error {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029' {
			return fmt.Errorf("control character %q is not allowed here; keep the value on one line", r)
		}
	}
	return nil
}

// quote renders a double-quoted scalar.
func quote(s string) (string, error) {
	if err := ValidText(s); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// plain reports whether s can be written bare and read back unchanged. It asks
// the parser rather than carrying a list of YAML's reserved words, so the answer
// cannot drift from the reader.
func plain(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return false
	}
	var probe struct {
		K string `yaml:"k"`
	}
	if err := yaml.Unmarshal([]byte("k: "+s+"\n"), &probe); err != nil {
		return false
	}
	return probe.K == s
}

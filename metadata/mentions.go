package metadata

// Mentions are how a person addresses an account in an issue, a comment or a change
// request. The trigger server evaluates mention filters against the same parser the
// rest of the metadata format uses, so a body that reads as a mention on the page is
// a mention for a workflow.
//
// The syntax is deliberately plain: @name, with the roster's account-name rule. A
// name inside a code sample is not an address — a README that documents "@agent"
// must not wake an agent — and neither is the @ in an email address or a URL.

import (
	"sort"
	"strings"
)

// MaxMentions bounds the distinct accounts one body contributes to an event. A body
// may be megabytes; the event payload is not the place to carry a roster. Mentions
// past this many are ignored, which is the same bounded set an agent reads from the
// payload.
const MaxMentions = 32

// Mentions returns the unique account names a body addresses, sorted. Names are
// lowercased because account names are lowercase; a typed @Wilbur addresses wilbur.
func Mentions(body string) []string {
	var out []string
	seen := map[string]bool{}
	inFence := false
	fence := ""
	for _, line := range strings.SplitAfter(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if inFence {
			if strings.HasPrefix(trimmed, fence) {
				inFence = false
				fence = ""
			}
			continue
		}
		if marker := fenceMarker(trimmed); marker != "" {
			inFence = true
			fence = marker
			continue
		}
		collectMentions(line, seen, &out)
	}
	sort.Strings(out)
	return out
}

// fenceMarker names the fence a line opens, or "" for a line that is not one.
func fenceMarker(line string) string {
	for _, marker := range []string{"```", "~~~"} {
		if strings.HasPrefix(line, marker) {
			return marker
		}
	}
	return ""
}

// EachMention calls fn once for every mention on one line of prose: start is the
// byte offset of the '@', end the offset just past the account name, and name the
// lowercased account the text addresses. fn returns false to stop the scan.
//
// It is the one scanner: Mentions collects names for an event payload with it, and
// the web renderer links the same spans, so a name a workflow responds to is the
// name the page turns into a link. Scanning a line rather than a rendered
// document is deliberate — the offline form of escape and inline code is still
// visible there.
func EachMention(line string, fn func(start, end int, name string) bool) {
	for i := 0; i < len(line); {
		switch line[i] {
		case '`':
			run := backtickRun(line[i:])
			rest := line[i+run:]
			close := matchingBacktickRun(rest, run)
			if close < 0 {
				i += run
				continue
			}
			i += run + close + run
			continue
		case '@':
		default:
			i++
			continue
		}
		if escaped(line, i) || (i > 0 && !mentionBoundary(line[i-1])) {
			i++
			continue
		}
		start := i + 1
		end := start
		for end < len(line) && end-start < 33 && nameByte(line[end]) {
			end++
		}
		if end-start < 2 || end-start > 32 || (end < len(line) && nameByte(line[end])) {
			i = end
			continue
		}
		name := strings.ToLower(line[start:end])
		if !assigneeRE.MatchString(name) {
			i = end
			continue
		}
		if !fn(i, end, name) {
			return
		}
		i = end
	}
}

// collectMentions scans one line that is not inside a fenced block, keeping the
// first MaxMentions distinct names.
func collectMentions(line string, seen map[string]bool, out *[]string) {
	EachMention(line, func(_, _ int, name string) bool {
		if seen[name] {
			return true
		}
		if len(*out) >= MaxMentions {
			return false
		}
		seen[name] = true
		*out = append(*out, name)
		return true
	})
}

func backtickRun(s string) int {
	n := 0
	for n < len(s) && s[n] == '`' {
		n++
	}
	return n
}

func matchingBacktickRun(s string, run int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		next := backtickRun(s[i:])
		if next == run {
			return i
		}
		i += next
	}
	return -1
}

// escaped reports whether s[i] is preceded by an odd number of backslashes.
func escaped(s string, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

// mentionBoundary rejects a preceding character that makes @ part of something
// larger: a name (an email local part), a path (a URL), a dotted name or another @.
func mentionBoundary(c byte) bool {
	if nameByte(c) {
		return false
	}
	switch c {
	case '/', '.', '@':
		return false
	}
	return true
}

func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// Package format renders values the way Vole's human-facing surfaces show them.
//
// It is deliberately internal: these are presentation choices for the CLI, the
// web UI and hook messages, not part of the API a developer embeds.
package format

import (
	"fmt"
	"strings"
	"time"
)

// Bytes renders a byte count in binary units ("1.4 MiB").
func Bytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// SHA is the short form of a commit id used in links and log lines.
func SHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// OID is the short form of an object id shown beside an upload.
func OID(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// ID is the short form of an entity id (issue, request, comment, run).
func ID(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// Duration renders a non-negative duration in the compact form the web UI uses:
// seconds for short work, minutes and hours once it matters. Sub-second work is
// milliseconds, because a step that finished instantly should not read as "0s".
func Duration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	d = d.Round(time.Second)
	h := d / time.Hour
	d -= h * time.Hour
	m := d / time.Minute
	d -= m * time.Minute
	s := d / time.Second
	switch {
	case h > 0 && m == 0 && s == 0:
		return fmt.Sprintf("%dh", h)
	case h > 0 && s == 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0 && s == 0:
		return fmt.Sprintf("%dm", m)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// Names joins names the way a sentence does: "a", "a and b", "a, b and c". It is
// here because a refusal must name what it is about, and two surfaces explaining
// the same rule should not disagree about the comma.
func Names(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
}

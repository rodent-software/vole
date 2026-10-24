// Package format renders values the way Vole's human-facing surfaces show them.
//
// It is deliberately internal: these are presentation choices for the CLI, the
// web UI and hook messages, not part of the API a developer embeds.
package format

import "fmt"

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

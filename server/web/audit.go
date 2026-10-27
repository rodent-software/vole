package web

// The audit log. Vole records every privileged action in the same tab-separated
// shape the SSH hook and the identity store use, so one file answers "who did
// this" whether the change arrived over SSH, from the CLI, or from a form.
//
// A failure to write it is not reported to the browser: the action has already
// happened, and refusing the response would not undo it. The log is an audit
// trail, not a gate.

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// audit writes the same tab-separated shape the SSH hook and identity store use.
func (w *Web) audit(action, accountID, detail string) {
	if w.Cfg == nil || w.Cfg.AuditLog() == "" {
		return
	}
	f, err := os.OpenFile(w.Cfg.AuditLog(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	detail = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(detail)
	fmt.Fprintf(f, "%s\t%s\t%s\t%s\n", time.Now().UTC().Format(time.RFC3339), action, accountID, detail)
}

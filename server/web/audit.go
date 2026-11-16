package web

// The audit log. Vole records every privileged action in one tab-separated
// shape, so one file answers "who did this" whether the change arrived over SSH,
// from the CLI, or from a form. internal/audit owns the shape and the escaping;
// this file is only the web's way in.
//
// A write failure is reported to the server log at error level and nothing else:
// the action has already happened, and refusing the response would not undo it.
// The acts that must fail closed — account, key and ACL changes, a repository
// deletion, and a channel move — are recorded before they happen, by the store
// they go through (forge/identity, forge/access, forge/repo) or by auditBefore,
// so a request that could not be recorded never reaches this file's callers.

import (
	"rodent.software/vole/internal/audit"
)

// auditBefore appends the record for a privileged action that is not durable in
// Git, and returns the error so the caller can refuse the action. A channel move
// takes this path for the same reason the SSH handler writes its audit line before
// the row: a move without a record is not allowed.
func (w *Web) auditBefore(action, actor, subject, detail string) error {
	path := ""
	if w.Cfg != nil {
		path = w.Cfg.AuditLog()
	}
	return audit.Append(path, audit.Record{
		Action:  action,
		Actor:   actor,
		Subject: subject,
		Detail:  detail,
	})
}

// audit appends one record for an action that has already been taken. A failure
// is loud, never silent, and never changes the answer the browser already earned.
func (w *Web) audit(action, actor, subject, detail string) {
	path := ""
	if w.Cfg != nil {
		path = w.Cfg.AuditLog()
	}
	if err := audit.Append(path, audit.Record{
		Action:  action,
		Actor:   actor,
		Subject: subject,
		Detail:  detail,
	}); err != nil {
		if w.Logger != nil {
			w.Logger("audit log write failed: action=%s account=%s subject=%s: %v",
				action, actor, subject, err)
		}
	}
	// A browser write commits to the metadata branch directly, without a push for the
	// post-receive hook to observe. Nudging the event loop after every audited write
	// is cheap: it compares a cursor and does nothing when no metadata changed.
	if w.MetadataChanged != nil {
		w.MetadataChanged(subject)
	}
}

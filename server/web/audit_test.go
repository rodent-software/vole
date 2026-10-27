package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/config"
)

// auditWeb returns a Web whose only wired parts are the ones the audit log
// needs: a data directory and a collector for the server log.
func auditWeb(t *testing.T) (*Web, *[]string) {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	var lines []string
	w := &Web{Cfg: cfg}
	w.Logger = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	return w, &lines
}

func TestAuditWritesOneRecordInFiveColumns(t *testing.T) {
	w, lines := auditWeb(t)
	w.audit("web.repo.delete", "keenan", "demo", "")
	if len(*lines) != 0 {
		t.Fatalf("a successful write logged an error: %v", *lines)
	}
	raw, err := os.ReadFile(w.Cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	cols := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\t")
	if len(cols) != 5 {
		t.Fatalf("got %d columns, want 5: %q", len(cols), raw)
	}
	if cols[1] != "web.repo.delete" || cols[2] != "keenan" || cols[3] != "demo" || cols[4] != "" {
		t.Fatalf("record = %q", raw)
	}
}

// A repository name, a branch name and a commit message reach this code straight
// from a form. None of them may forge a column or a second record.
func TestAuditEscapesInjectedFields(t *testing.T) {
	w, _ := auditWeb(t)
	evil := "demo\tadmin\troot\n2026-01-01T00:00:00Z\tweb.admin.acl\troot"
	w.audit("web.issue.create", evil, evil, evil)
	raw, err := os.ReadFile(w.Cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "\n"); n != 1 {
		t.Fatalf("injected field wrote %d lines: %q", n, raw)
	}
	if n := len(strings.Split(strings.TrimSuffix(string(raw), "\n"), "\t")); n != 5 {
		t.Fatalf("injected field wrote %d columns: %q", n, raw)
	}
}

// The web cannot undo an action it has already taken, so a log that cannot be
// written has to be loud. It must never look like success to an operator.
func TestAuditReportsWriteFailure(t *testing.T) {
	w, lines := auditWeb(t)
	blocker := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(w.Cfg.AuditLog()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(blocker, "audit.log"), w.Cfg.AuditLog()); err != nil {
		t.Fatalf("symlink in place of the log: %v", err)
	}
	w.audit("web.repo.delete", "keenan", "demo", "")
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "audit log write failed") {
		t.Fatalf("the failure was not reported: %v", *lines)
	}
	if !strings.Contains((*lines)[0], "web.repo.delete") {
		t.Fatalf("the failure does not name the action: %v", *lines)
	}
}

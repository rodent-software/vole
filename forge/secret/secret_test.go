package secret

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openStore(t *testing.T, dir string, audit string) *Store {
	t.Helper()
	s, err := Open(filepath.Join(dir, "secrets.db"), filepath.Join(dir, "secrets.key"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	s.AuditPath = audit
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSetReadListDelete(t *testing.T) {
	dir := t.TempDir()
	auditPath := filepath.Join(t.TempDir(), "audit.log")
	s := openStore(t, dir, auditPath)

	version, err := s.Set("repo-1", "DEPLOY_KEY", "s3cret", "alice")
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	if version != 1 {
		t.Fatalf("first version = %d, want 1", version)
	}
	if version, err = s.Set("repo-1", "DEPLOY_KEY", "rotated", "bob"); err != nil || version != 2 {
		t.Fatalf("second set = %d, %v, want version 2", version, err)
	}

	infos, err := s.List("repo-1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("list = %+v", infos)
	}
	info := infos[0]
	switch {
	case info.Name != "DEPLOY_KEY":
		t.Fatalf("name = %q", info.Name)
	case info.Version != 2:
		t.Fatalf("version = %d", info.Version)
	case info.CreatedBy != "alice" || info.UpdatedBy != "bob":
		t.Fatalf("authors = %q / %q", info.CreatedBy, info.UpdatedBy)
	case !info.LastRead.IsZero():
		t.Fatalf("last read = %s before any read", info.LastRead)
	}

	value, version, err := s.Read("repo-1", "DEPLOY_KEY", "carol", "cli")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if value != "rotated" || version != 2 {
		t.Fatalf("read = %q v%d", value, version)
	}
	infos, _ = s.List("repo-1")
	if infos[0].LastRead.IsZero() {
		t.Fatal("reading a value did not stamp last_read")
	}

	if err := s.Delete("repo-1", "DEPLOY_KEY", "bob"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, err := s.Read("repo-1", "DEPLOY_KEY", "carol", "cli"); err == nil {
		t.Fatal("a deleted secret still reads")
	}
	if err := s.Delete("repo-1", "DEPLOY_KEY", "bob"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}

	audit, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"secret.write\talice", "secret.write\tbob", "secret.read\tcarol", "secret.delete\tbob",
	} {
		if !strings.Contains(string(audit), want) {
			t.Fatalf("audit log has no %q:\n%s", want, audit)
		}
	}
	// The value is the one thing that must never reach the log.
	if strings.Contains(string(audit), "rotated") || strings.Contains(string(audit), "s3cret") {
		t.Fatalf("audit log holds a value:\n%s", audit)
	}
}

func TestRepositoriesAreIsolated(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, filepath.Join(t.TempDir(), "audit.log"))

	if _, err := s.Set("repo-1", "TOKEN", "one", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set("repo-2", "TOKEN", "two", "alice"); err != nil {
		t.Fatal(err)
	}
	one, _, err := s.Read("repo-1", "TOKEN", "alice", "cli")
	if err != nil || one != "one" {
		t.Fatalf("repo-1 = %q, %v", one, err)
	}
	two, _, err := s.Read("repo-2", "TOKEN", "alice", "cli")
	if err != nil || two != "two" {
		t.Fatalf("repo-2 = %q, %v", two, err)
	}
	// Deleting a repository's values is by id, so the other repository keeps its.
	if err := s.RecordRepoDelete("repo-1", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRepo("repo-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read("repo-1", "TOKEN", "alice", "cli"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted repository still reads: %v", err)
	}
	if _, _, err := s.Read("repo-2", "TOKEN", "alice", "cli"); err != nil {
		t.Fatalf("the other repository's value went with it: %v", err)
	}
}

func TestValuesAreBoundToTheirRow(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, filepath.Join(t.TempDir(), "audit.log"))

	if _, err := s.Set("repo-1", "FIRST", "value", "alice"); err != nil {
		t.Fatal(err)
	}
	// Move the sealed bytes to another name, which is what editing the database by
	// hand would do. The additional data binds them to the name they were written
	// for, so the copy must not open.
	if _, err := s.db.Exec(`UPDATE secrets SET name = 'SECOND' WHERE name = 'FIRST'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read("repo-1", "SECOND", "alice", "cli"); err == nil {
		t.Fatal("a value moved to another name decrypted")
	} else if !strings.Contains(err.Error(), "cannot be decrypted") {
		t.Fatalf("error = %v", err)
	}
}

func TestAnotherKeyCannotRead(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, filepath.Join(t.TempDir(), "audit.log"))
	if _, err := s.Set("repo-1", "TOKEN", "value", "alice"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// A restore that pairs the database with a newly generated key is the mistake
	// this message exists for.
	otherKey := filepath.Join(t.TempDir(), "secrets.key")
	restored, err := Open(filepath.Join(dir, "secrets.db"), otherKey)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	restored.AuditPath = filepath.Join(t.TempDir(), "audit.log")
	_, _, err = restored.Read("repo-1", "TOKEN", "alice", "cli")
	if err == nil {
		t.Fatal("a value sealed with another key decrypted")
	}
	if !strings.Contains(err.Error(), otherKey) {
		t.Fatalf("error does not name the key file: %v", err)
	}
}

func TestKeyFileIsPrivateAndReused(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "secrets.key")
	if _, err := Open(filepath.Join(dir, "secrets.db"), keyPath); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("key mode = %04o, want 0600", perm)
	}
	first, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != KeyBytes {
		t.Fatalf("key is %d bytes", len(first))
	}

	second, err := loadKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(second) != string(first) {
		t.Fatal("opening the store again generated a new key")
	}

	if err := os.WriteFile(keyPath, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadKey(keyPath); err == nil {
		t.Fatal("a short key file was accepted")
	}
}

func TestValuesThatCannotReachAStepAreRefused(t *testing.T) {
	s := openStore(t, t.TempDir(), filepath.Join(t.TempDir(), "audit.log"))

	cases := []struct {
		name, value string
		want        string
	}{
		{"lower", "x", "is not a secret name"},
		{"1LEADING", "x", "is not a secret name"},
		{"NAME-WITH-DASH", "x", "is not a secret name"},
		{strings.Repeat("A", 65), "x", "at most 64"},
		{"HOME", "x", "set by the runner"},
		{"NUL", "a\x00b", "NUL"},
		{"BAD", string([]byte{0xff, 0xfe}), "UTF-8"},
		{"HUGE", strings.Repeat("x", MaxEntryBytes), "at most"},
	}
	for _, c := range cases {
		if _, err := s.Set("repo-1", c.name, c.value, "alice"); err == nil {
			t.Fatalf("%q was accepted", c.name)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%q error = %v, want %q", c.name, err, c.want)
		}
	}

	// Exactly the limit is fine: the check is on NAME=value, so the name's bytes
	// and the separator come out of the budget.
	name := "K"
	value := strings.Repeat("x", MaxEntryBytes-len(name)-1)
	if _, err := s.Set("repo-1", name, value, "alice"); err != nil {
		t.Fatalf("a value at the limit was refused: %v", err)
	}
}

func TestMultiLineValuesRoundTrip(t *testing.T) {
	s := openStore(t, t.TempDir(), filepath.Join(t.TempDir(), "audit.log"))
	value := "-----BEGIN KEY-----\nline two\n\nline four\n-----END KEY-----\n"
	if _, err := s.Set("repo-1", "PRIVATE_KEY", value, "alice"); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Read("repo-1", "PRIVATE_KEY", "alice", "cli")
	if err != nil {
		t.Fatal(err)
	}
	if got != value {
		t.Fatalf("value changed:\n%q\n%q", got, value)
	}
}

func TestReadRequiresAnAuditSink(t *testing.T) {
	s := openStore(t, t.TempDir(), "")
	if _, err := s.Set("repo-1", "TOKEN", "value", "alice"); err == nil {
		t.Fatal("a write with no audit log succeeded")
	}
	if _, _, err := s.Read("repo-1", "TOKEN", "alice", "cli"); err == nil {
		t.Fatal("a read with no audit log succeeded")
	}
}

func TestInfoTimesComeBackAsUTC(t *testing.T) {
	s := openStore(t, t.TempDir(), filepath.Join(t.TempDir(), "audit.log"))
	if _, err := s.Set("repo-1", "TOKEN", "value", "alice"); err != nil {
		t.Fatal(err)
	}
	infos, err := s.List("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := infos[0].Updated.Location(); got != time.UTC {
		t.Fatalf("updated in %v, want UTC", got)
	}
}

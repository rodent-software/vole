package channel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newDB is the instance database a store is opened on. The channel table lives in
// the file the roster owns, so this package does not create it: a test creates the
// file the way an initialised instance already has it.
func newDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "instance.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(newDB(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenRequiresTheInstanceDatabase(t *testing.T) {
	t.Parallel()
	if _, err := Open(filepath.Join(t.TempDir(), "absent.db")); err == nil {
		t.Fatal("Open created a database; the instance database is not this package's to create")
	}
}

func TestValidName(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"stable", "latest", "beta", "lts-2026", "a"} {
		if err := ValidName(ok); err != nil {
			t.Errorf("ValidName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Stable", "-stable", "stable/", "stable.md", "a b", strings.Repeat("a", MaxNameLen+1), ".", ".."} {
		if err := ValidName(bad); err == nil {
			t.Errorf("ValidName(%q) = nil", bad)
		}
	}
}

func testChannel(name, tag string) Channel {
	return Channel{
		Name:          name,
		Release:       tag,
		ReleaseObject: strings.Repeat("a", 40),
		UpdatedBy:     "keenan",
		UpdatedAt:     time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC),
		Description:   "Recommended.",
	}
}

func TestSetGetListClear(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ch := testChannel("stable", "v1.0.0")
	if err := s.Set("repo1", ch); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get("repo1", "stable")
	if err != nil || !ok {
		t.Fatalf("Get = %+v, %v, %v", got, ok, err)
	}
	if got.Release != ch.Release || got.ReleaseObject != ch.ReleaseObject ||
		got.UpdatedBy != ch.UpdatedBy || !got.UpdatedAt.Equal(ch.UpdatedAt) ||
		got.Description != ch.Description {
		t.Fatalf("Get = %+v, want %+v", got, ch)
	}
	list, err := s.List("repo1")
	if err != nil || len(list) != 1 || list[0].Name != "stable" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if names, err := s.ForTag("repo1", "v1.0.0"); err != nil || len(names) != 1 {
		t.Fatalf("ForTag = %v, %v", names, err)
	}

	// A move replaces the target and removes the old tag association.
	ch.Release = "v2.0.0"
	ch.ReleaseObject = strings.Repeat("b", 40)
	ch.Description = "New stable."
	if err := s.Set("repo1", ch); err != nil {
		t.Fatal(err)
	}
	if names, _ := s.ForTag("repo1", "v1.0.0"); len(names) != 0 {
		t.Fatalf("old tag still names channels: %v", names)
	}
	if list, _ := s.List("repo1"); len(list) != 1 || list[0].Description != "New stable." {
		t.Fatalf("moved channel = %+v", list)
	}

	// Another repository cannot see it.
	if _, ok, _ := s.Get("repo2", "stable"); ok {
		t.Fatal("channel leaked across repositories")
	}
	if ok, err := s.Clear("repo1", "stable"); err != nil || !ok {
		t.Fatalf("Clear = %v, %v", ok, err)
	}
	if ok, _ := s.Clear("repo1", "stable"); ok {
		t.Fatal("clearing a missing channel reported a row")
	}
	if list, _ := s.List("repo1"); len(list) != 0 {
		t.Fatalf("after clear = %+v", list)
	}
}

func TestSetValidates(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	valid := testChannel("stable", "v1.0.0")
	for name, mutate := range map[string]func(*Channel){
		"name":        func(c *Channel) { c.Name = "Stable" },
		"tag":         func(c *Channel) { c.Release = "" },
		"long tag":    func(c *Channel) { c.Release = strings.Repeat("v", MaxTagLen+1) },
		"object":      func(c *Channel) { c.ReleaseObject = "nope" },
		"updated by":  func(c *Channel) { c.UpdatedBy = "" },
		"updated at":  func(c *Channel) { c.UpdatedAt = time.Time{} },
		"description": func(c *Channel) { c.Description = strings.Repeat("x", MaxDescription+1) },
	} {
		ch := valid
		mutate(&ch)
		if err := s.Set("repo1", ch); err == nil {
			t.Errorf("%s: Set accepted the channel", name)
		}
	}
}

func TestOpenPersists(t *testing.T) {
	t.Parallel()
	path := newDB(t)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("repo1", testChannel("stable", "v1.0.0")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok, err := s.Get("repo1", "stable"); err != nil || !ok {
		t.Fatalf("after reopen = %v, %v", ok, err)
	}
}

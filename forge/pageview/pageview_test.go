package pageview

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPageViewsAggregateDailyAndUniqueUsers(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")
	if err := touch(path); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	for _, account := range []string{"alice", "alice", "bob", ""} {
		if err := s.Record(account, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Record("alice", now.AddDate(0, 0, -3)); err != nil {
		t.Fatal(err)
	}
	if err := s.Record("bob", now.AddDate(0, 0, -40)); err != nil {
		t.Fatal(err)
	}

	got, err := s.Stats(now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Today.Views != 4 || got.Today.Users != 2 {
		t.Fatalf("today = %+v, want 4 views and 2 users", got.Today)
	}
	if got.Week.Views != 5 || got.Week.Users != 2 {
		t.Fatalf("week = %+v, want 5 views and 2 users", got.Week)
	}
	if got.Month.Views != 5 || got.Month.Users != 2 {
		t.Fatalf("month = %+v, want 5 views and 2 users; the 40-day-old row should be excluded", got.Month)
	}
}

func touch(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	return f.Close()
}

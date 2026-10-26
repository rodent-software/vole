// Package pageview keeps daily page-view totals in the instance database.
//
// The table stores one row per UTC day and account, plus one row for anonymous
// viewers. It does not record paths, referrers, addresses, or user agents: the
// status page only needs to answer “how much is this instance being read?” and
// “how many accounts are reading it?”. Daily aggregation keeps the database
// small and makes retention a simple delete if that ever becomes necessary.
package pageview

import (
	"database/sql"
	"fmt"
	"os"
	"time"

	_ "modernc.org/sqlite"
)

// Count is one period's totals. Users is distinct signed-in accounts; anonymous
// views have no account and therefore contribute to Views but not Users.
type Count struct {
	Views int64
	Users int
}

// Stats is what the status page shows. Periods are inclusive of today.
type Stats struct {
	Today  Count
	Week   Count
	Month  Count
	UTCNow time.Time
}

type Store struct {
	db *sql.DB
}

// Open creates the table in an existing users.db. The roster database is the
// authoritative instance file, so page-view counters travel with a backup and do
// not introduce another file an operator has to remember.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("pageview: %s is missing; run vole admin init", path)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("pageview: %w", err)
	}
	db.SetMaxOpenConns(2)
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS page_views (
  day     TEXT NOT NULL,
  account TEXT NOT NULL DEFAULT '',
  views   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, account)
);
CREATE INDEX IF NOT EXISTS page_views_day ON page_views(day);`); err != nil {
		db.Close()
		return nil, fmt.Errorf("pageview: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	return s.db.Close()
}

// Record adds one view. account is empty for an anonymous viewer. The UPSERT
// makes this safe when two requests for the same account arrive together.
func (s *Store) Record(account string, now time.Time) error {
	day := dayKey(now)
	_, err := s.db.Exec(`INSERT INTO page_views(day, account, views) VALUES (?, ?, 1)
		ON CONFLICT(day, account) DO UPDATE SET views = views + 1`, day, account)
	if err != nil {
		return fmt.Errorf("pageview: record: %w", err)
	}
	return nil
}

// Stats reads today, the last seven days and the last thirty days. A user who
// reads on three days is one unique user in the wider period, which is why the
// query counts distinct accounts rather than summing daily user counts.
func (s *Store) Stats(now time.Time) (Stats, error) {
	now = now.UTC()
	today := dayKey(now)
	stats := Stats{UTCNow: now}
	var err error
	if stats.Today, err = s.count(today); err != nil {
		return Stats{}, err
	}
	if stats.Week, err = s.since(dayKey(now.AddDate(0, 0, -6))); err != nil {
		return Stats{}, err
	}
	if stats.Month, err = s.since(dayKey(now.AddDate(0, 0, -29))); err != nil {
		return Stats{}, err
	}
	return stats, nil
}

func (s *Store) count(day string) (Count, error) {
	return s.scan(`SELECT COALESCE(SUM(views), 0),
		COUNT(DISTINCT CASE WHEN account <> '' THEN account END)
		FROM page_views WHERE day = ?`, day)
}

func (s *Store) since(day string) (Count, error) {
	return s.scan(`SELECT COALESCE(SUM(views), 0),
		COUNT(DISTINCT CASE WHEN account <> '' THEN account END)
		FROM page_views WHERE day >= ?`, day)
}

func (s *Store) scan(query string, arg any) (Count, error) {
	var c Count
	if err := s.db.QueryRow(query, arg).Scan(&c.Views, &c.Users); err != nil {
		return Count{}, fmt.Errorf("pageview: stats: %w", err)
	}
	return c, nil
}

func dayKey(t time.Time) string { return t.UTC().Format("2006-01-02") }

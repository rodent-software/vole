package runs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Event is one accepted ref update, written by the post-receive hook and read by
// the server. It is a file on disk rather than a database write because the hook
// runs inside a push: it should never hold a lock on anything.
type Event struct {
	Repo string `json:"repo"`
	Ref  string `json:"ref"`
	Old  string `json:"old"`
	New  string `json:"new"`
	At   string `json:"at"`
	// Actor is the account whose push produced this event, when known. It is the
	// identity cross-repository image references are read with at queue time.
	Actor string `json:"actor,omitempty"`
}

// Entry pairs a spooled event with the file it came from, so a caller can remove
// exactly what it consumed.
type Entry struct {
	Path  string
	Event Event
	// Err is set when the file could not be parsed; the caller should discard it.
	Err error
}

// WriteSpool drops one event into dir. The write is atomic, so a server reading
// the directory at the same moment never sees a partial file.
func WriteSpool(dir string, ev Event) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".spool-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	name := fmt.Sprintf("%d-%s.json", time.Now().UnixNano(), ev.Repo)
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// Next reads the spool in write order. Names sort by the nanosecond prefix, so a
// burst of pushes is ingested in the order it landed.
func Next(dir string) ([]Entry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)

	out := make([]Entry, 0, len(names))
	for _, name := range names {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue // another reader took it; not an error
		}
		ev := Event{}
		parseErr := json.Unmarshal(data, &ev)
		out = append(out, Entry{Path: path, Event: ev, Err: parseErr})
	}
	return out, nil
}

// Done removes a consumed spool file.
func Done(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

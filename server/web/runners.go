package web

// Runner presence and queue depth for the Admin page's Runners tab.
//
// A runner is not an entity the forge stores: it is an SSH channel that leases jobs,
// authenticated by a key. So this is built from two derived facts in the queue — the
// presence rows a session writes while it is connected, and the work it is holding —
// plus the queue depth per repository. Nothing here is authoritative; it answers "is
// my build waiting because nobody is listening", which is otherwise a question about
// a process on somebody else's machine.

import (
	"sort"
	"strings"
	"time"
)

// presenceWindow is how long a silent runner is still shown. A resident runner
// refreshes presence at least once per lease wait (25s) or heartbeat (a third of its
// lease), so two minutes is a runner that died rather than one that is thinking.
const presenceWindow = 2 * time.Minute

type runnerView struct {
	Account string
	Repo    string
	RunID   string
	Job     string
	Seen    time.Time
	Idle    bool
	// Labels are what the runner says it is, joined for display. They matter here
	// because a job waiting for a machine that is not connected is invisible from the
	// queue side: the depth says seven waiting, and only this says that nobody
	// carrying the label the job asks for has ever connected.
	Labels string
	// Guests are the platform/architecture pairs it offers, joined for display. They
	// answer the same question for a job that waits for a guest no connected runner
	// can boot.
	Guests string
	// Network is the networking this runner offers a job: bridge or none. A job
	// that declares network: bridge is only leased to a bridge runner, so a runner
	// with none sitting idle beside a waiting bridge job is a misconfiguration the
	// page should make obvious.
	Network string
	// Repos is the --repos filter this runner was started with, or "all allowed"
	// when it has none. A runner restricted to paca cannot take a vole job however
	// idle it looks, so the page shows the narrowing next to the guest and network.
	Repos string
	// Host is the runner machine and its OS/architecture, so several rows sharing
	// an account can be told apart. Version is the runner binary it reported.
	Host    string
	Version string
	// Up is how long this session has been connected, so a runner that keeps
	// reconnecting is visible even when its last seen still says just now.
	Up time.Duration
}

type queueView struct {
	Name    string
	Queued  int
	Running int
	// Cap is the per-repository bound on running jobs, 0 when there is none. It is
	// shown beside the depth because a queue that is full and not draining is the
	// question this page exists to answer, and "running 4 of 4" answers it in one
	// line where "4 running, 7 waiting" leaves the reader guessing.
	Cap int
}

// runnerStatus reads the queue for the status page. The status page is an
// instance-admin surface, so every repository is visible, including private ones.
// Problems are returned alongside whatever could still be read.
func (w *Web) runnerStatus() (sessions []runnerView, queue []queueView, problems []string) {
	if w.Runs == nil {
		return nil, nil, nil
	}
	now := time.Now().UTC()

	rows, err := w.Runs.Sessions(now.Add(-presenceWindow))
	if err != nil {
		problems = append(problems, "sessions: "+err.Error())
	} else {
		for _, s := range rows {
			network := s.Network
			if network == "" || network == "none" {
				network = "none"
			}
			repos := "all allowed"
			if len(s.RepoFilter) > 0 {
				repos = strings.Join(s.RepoFilter, ", ")
			}
			host := s.Host
			if s.HostPlatform != "" {
				if host != "" {
					host += " (" + s.HostPlatform + ")"
				} else {
					host = s.HostPlatform
				}
			}
			if host == "" {
				host = "unknown"
			}
			version := s.Version
			if version == "" {
				version = "unknown"
			}
			var up time.Duration
			if !s.Connected.IsZero() {
				up = now.Sub(s.Connected)
				if up < 0 {
					up = 0
				}
			}
			v := runnerView{
				Account: s.Name, Repo: s.Repo, RunID: s.RunID, Seen: s.LastSeen,
				Idle:    s.RunID == "",
				Labels:  strings.Join(s.Labels, ", "),
				Guests:  strings.Join(s.Guests, ", "),
				Network: network,
				Repos:   repos,
				Host:    host,
				Version: version,
				Up:      up,
			}
			if s.Repo != "" {
				if w.Repos == nil {
					continue
				}
				if _, err := w.Repos.Open(s.Repo); err != nil {
					continue // a stale row for a deleted repository
				}
				if run, err := w.Runs.Get(s.RunID); err == nil && run != nil {
					v.Job = run.Job
				}
			}
			sessions = append(sessions, v)
		}
	}

	depths, err := w.Runs.QueueByRepo()
	if err != nil {
		problems = append(problems, "queue: "+err.Error())
		return sessions, nil, problems
	}
	perRepoCap := 0
	if w.Cfg != nil {
		perRepoCap = w.Cfg.MaxJobsPerRepo
	}
	for name, d := range depths {
		if w.Repos == nil {
			continue
		}
		if _, err := w.Repos.Open(name); err != nil {
			continue // a queue row whose repository is gone
		}
		queue = append(queue, queueView{Name: name, Queued: d.Queued, Running: d.Running, Cap: perRepoCap})
	}
	sort.Slice(queue, func(i, j int) bool { return queue[i].Name < queue[j].Name })
	return sessions, queue, problems
}

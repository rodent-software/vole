package web

// The runners page.
//
// A runner is not an entity the forge stores: it is an SSH channel that leases jobs,
// authenticated by a key. So this page is built from two derived facts in the queue —
// the presence rows a session writes while it is connected, and the work it is
// holding — plus the queue depth per repository. Nothing here is authoritative; it
// answers "is my build waiting because nobody is listening", which is otherwise a
// question about a process on somebody else's machine.
//
// Visibility follows the clone rule, as every page does: a session building a private
// repository is not shown at all, because naming it would confirm that the repository
// exists, and a private repository's queue depth is not counted.

import (
	"net/http"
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

// RunnersPage serves GET /runners: who is connected, what they are building, and how
// much work is waiting per repository.
func (w *Web) RunnersPage(rw http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	var sessions []runnerView
	var queue []queueView

	if w.Runs != nil {
		rows, err := w.Runs.Sessions(now.Add(-presenceWindow))
		if err != nil {
			w.Logger("runners page: sessions: %v", err)
			http.Error(rw, "vole: cannot read the queue", http.StatusInternalServerError)
			return
		}
		for _, s := range rows {
			v := runnerView{
				Account: s.Account, Repo: s.Repo, RunID: s.RunID, Seen: s.LastSeen,
				Idle: s.RunID == "", Labels: strings.Join(s.Labels, ", "),
			}
			if w.Ident != nil {
				if name := w.Ident.Label(s.Account); name != "" {
					v.Account = name
				}
			}
			if s.Repo != "" {
				m, err := w.Repos.Open(s.Repo)
				if err != nil || !w.canRead(r, m) {
					continue // a private repository's build is not an anonymous reader's business
				}
				if run, err := w.Runs.Get(s.RunID); err == nil && run != nil {
					v.Job = run.Job
				}
			}
			sessions = append(sessions, v)
		}

		depths, err := w.Runs.QueueByRepo()
		if err != nil {
			w.Logger("runners page: queue depth: %v", err)
		}
		perRepoCap := 0
		if w.Cfg != nil {
			perRepoCap = w.Cfg.MaxJobsPerRepo
		}
		for name, d := range depths {
			m, err := w.Repos.Open(name)
			if err != nil || !w.canRead(r, m) {
				continue
			}
			queue = append(queue, queueView{Name: name, Queued: d.Queued, Running: d.Running, Cap: perRepoCap})
		}
		sort.Slice(queue, func(i, j int) bool { return queue[i].Name < queue[j].Name })
	}

	w.render(rw, "runners", struct {
		Page
		Sessions []runnerView
		Queue    []queueView
		Window   string
	}{
		Page:     w.page(r, "Runners"),
		Sessions: sessions,
		Queue:    queue,
		Window:   presenceWindow.String(),
	}, 0)
}

package web

// The status page is the human view of what /healthz answers for a probe: the
// stores are open, the queue is readable, and a runner has been seen recently.
// It exposes counts, never repository contents.

import (
	"fmt"
	"net/http"
	"time"
)

type statusCheck struct {
	Name   string
	State  string // ok, warn, fail
	Detail string
}

func (w *Web) StatusPage(rw http.ResponseWriter, r *http.Request) {
	view := struct {
		Page
		Checks  []statusCheck
		Healthy bool
		Users   int
		Repos   int
		Queued  int
		Running int
		Runners int
		Started time.Time
	}{Page: w.page(r, "Status"), Started: w.Started}
	healthy := true
	add := func(name, state, detail string) {
		if state == "fail" {
			healthy = false
		}
		view.Checks = append(view.Checks, statusCheck{Name: name, State: state, Detail: detail})
	}

	if w.Ident != nil {
		view.Users = w.Ident.Snapshot().Count
		add("identity", "ok", fmt.Sprintf("%d active account(s)", view.Users))
	} else {
		add("identity", "fail", "identity store is not wired")
	}
	if w.Repos != nil {
		if repos, err := w.Repos.List(); err == nil {
			view.Repos = len(repos)
			add("repositories", "ok", fmt.Sprintf("%d repository(s)", view.Repos))
		} else {
			add("repositories", "fail", err.Error())
		}
	} else {
		add("repositories", "fail", "repository store is not wired")
	}
	if w.Index != nil {
		if repos, err := w.Index.List(); err == nil {
			add("index", "ok", fmt.Sprintf("%d indexed repository(s)", len(repos)))
		} else {
			add("index", "fail", err.Error())
		}
	} else {
		add("index", "fail", "index store is not wired")
	}
	if w.Runs != nil {
		if queue, err := w.Runs.QueueByRepo(); err == nil {
			for _, depth := range queue {
				view.Queued += depth.Queued
				view.Running += depth.Running
			}
			add("queue", "ok", fmt.Sprintf("%d queued · %d running", view.Queued, view.Running))
		} else {
			add("queue", "fail", err.Error())
		}
		if sessions, err := w.Runs.Sessions(time.Now().UTC().Add(-presenceWindow)); err == nil {
			view.Runners = len(sessions)
			state := "ok"
			if view.Runners == 0 {
				state = "warn"
			}
			add("runners", state, fmt.Sprintf("%d seen in the last %s", view.Runners, presenceWindow))
		} else {
			add("runners", "fail", err.Error())
		}
	} else {
		add("queue", "fail", "run queue is not wired")
		add("runners", "fail", "run queue is not wired")
	}
	if w.LFS != nil {
		add("objects", "ok", "LFS object store is available")
	} else {
		add("objects", "warn", "LFS object store is disabled")
	}
	view.Healthy = healthy
	w.render(rw, "status", view, 0)
}

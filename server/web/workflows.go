package web

// Workflows are read from the default branch's tree, with the same validator the
// push boundary uses. The page is a view of what is configured, not a second
// scheduler: a run still happens when a matching push arrives.

import (
	"net/http"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/ci/runs"
)

type workflowJobView struct {
	ID          string
	Name        string
	Description string
	Labels      []string
	Image       string
	Network     string
	Steps       int
	Artifacts   int
	Pages       bool
	Last        *runs.Run
}

type workflowView struct {
	Path          string
	Name          string
	Description   string
	Branches      []string
	Tags          []string
	ChangeRequest []string
	Issues        []string
	Comments      []string
	Schedules     []string
	Dispatch      bool
	Jobs          []workflowJobView
}

func (w *Web) WorkflowsPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	commit, _ := m.Git().RevParse(m.DefaultBranch)
	workflows, problems := ci.At(m.Git(), commit)

	var recent []*runs.Run
	if w.Runs != nil {
		recent, _ = w.Runs.Recent(m.Name, 100)
	}
	latest := map[string]*runs.Run{}
	for _, run := range recent {
		key := run.Workflow + "\x00" + run.Job
		if latest[key] == nil {
			latest[key] = run
		}
	}

	views := make([]workflowView, 0, len(workflows))
	for _, wf := range workflows {
		view := workflowView{
			Path: wf.Path, Name: wf.Name, Description: wf.Description,
			Branches: wf.Branches, Tags: wf.Tags, Dispatch: wf.Dispatch != nil,
		}
		if wf.ChangeRequest != nil {
			view.ChangeRequest = wf.ChangeRequest.Types
		}
		if wf.Issues != nil {
			view.Issues = wf.Issues.Types
		}
		if wf.Comments != nil {
			view.Comments = wf.Comments.Types
		}
		for _, schedule := range wf.Schedules {
			view.Schedules = append(view.Schedules, schedule.Cron)
		}
		for _, job := range wf.Jobs {
			image := job.Image
			if job.ImageFile != "" {
				image = "file:" + job.ImageFile
			}
			view.Jobs = append(view.Jobs, workflowJobView{
				ID: job.ID, Name: job.Name, Description: job.Description,
				Labels: job.Labels, Image: image, Network: job.Network,
				Steps: len(job.Steps), Artifacts: len(job.Artifacts),
				Pages: job.Pages != nil,
				Last:  latest[wf.Path+"\x00"+job.ID],
			})
		}
		views = append(views, view)
	}

	w.render(rw, "workflows", struct {
		Page
		Name      string
		Ref       string
		Workflows []workflowView
		Problems  []string
		HasCommit bool
	}{
		Page:      w.page(r, m.Name+" · workflows"),
		Name:      m.Name,
		Ref:       m.DefaultBranch,
		Workflows: views,
		Problems:  problems,
		HasCommit: commit != "",
	}, 0)
}

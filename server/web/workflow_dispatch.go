package web

import (
	"net/http"
	"sort"
	"strings"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/images"
)

type dispatchInputView struct {
	Name        string
	Description string
	Type        string
	Required    bool
	Default     string
	Options     []string
}

type dispatchView struct {
	Page
	Name     string
	Workflow *ci.Workflow
	Ref      string
	Branches []string
	Inputs   []dispatchInputView
	Error    string
}

// WorkflowDispatchPage shows the form for one workflow that declared
// workflow-dispatch. It is a maintainer surface: the run executes repository code.
func (w *Web) WorkflowDispatchPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if !w.canDispatch(rw, r, m.Name) {
		return
	}
	w.renderDispatch(rw, r, m.Name, r.URL.Query().Get("workflow"), r.URL.Query().Get("ref"), "")
}

// DispatchWorkflow queues a manual run from the browser form.
func (w *Web) WorkflowDispatch(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxFormBody)
	if !ok {
		return
	}
	m := ctx.Repo
	if !w.canDispatch(rw, r, m.Name) {
		return
	}
	workflow := strings.TrimSpace(r.PostFormValue("workflow"))
	ref := strings.TrimSpace(r.PostFormValue("ref"))
	if images.IsBranch(strings.TrimPrefix(ref, "refs/heads/")) {
		http.Error(rw, "the Paca artifacts branch is a store, not a branch a workflow runs on", http.StatusBadRequest)
		return
	}
	inputs := map[string]string{}
	for name, values := range r.PostForm {
		switch name {
		case "csrf", "workflow", "ref":
			continue
		}
		if len(values) > 0 {
			inputs[name] = values[0]
		}
	}
	if w.DispatchWorkflow == nil {
		w.serverError(rw, r, "manual runs are not configured on this server")
		return
	}
	if _, err := w.DispatchWorkflow(m.Name, workflow, ref, inputs, ctx.Name); err != nil {
		w.renderDispatch(rw, r, m.Name, workflow, ref, err.Error())
		return
	}
	w.audit("web.workflow.dispatch", ctx.Name, m.Name, workflow+" "+ref)
	http.Redirect(rw, r, "/"+m.Name+"/runs", http.StatusSeeOther)
}

func (w *Web) canDispatch(rw http.ResponseWriter, r *http.Request, repoName string) bool {
	m, err := w.Repos.Open(repoName)
	if err != nil {
		w.notFound(rw, r)
		return false
	}
	pr := w.principal(r)
	if pr == nil {
		w.notFound(rw, r)
		return false
	}
	acl, err := m.ACL()
	if err != nil || acl == nil {
		w.notFound(rw, r)
		return false
	}
	if !canMaintain(acl, pr.account.Name) &&
		!(w.Ident != nil && w.Ident.IsAdmin(pr.account.Name)) {
		w.notFound(rw, r)
		return false
	}
	return true
}

func (w *Web) renderDispatch(rw http.ResponseWriter, r *http.Request, repoName, workflowPath, ref, message string) {
	m, err := w.Repos.Open(repoName)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	commit, _ := m.Git().RevParse(m.DefaultBranch)
	wfs, problems := ci.At(m.Git(), commit)
	if len(problems) > 0 {
		w.render(rw, "workflow_dispatch", dispatchView{
			Page: w.page(r, m.Name+" · run workflow"), Name: m.Name, Error: strings.Join(problems, "; "),
		}, 0)
		return
	}
	var wf *ci.Workflow
	for _, candidate := range wfs {
		if candidate.Path == workflowPath {
			wf = candidate
			break
		}
	}
	if wf == nil {
		w.notFound(rw, r)
		return
	}
	if wf.Dispatch == nil {
		http.Error(rw, "this workflow does not declare workflow-dispatch", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(ref) == "" {
		ref = m.DefaultBranch
	}
	refs, _ := m.Git().ListRefs("refs/heads/")
	branches := make([]string, 0, len(refs))
	for name := range refs {
		branch := strings.TrimPrefix(name, "refs/heads/")
		if images.IsBranch(branch) {
			continue
		}
		branches = append(branches, branch)
	}
	sort.Strings(branches)
	names := make([]string, 0, len(wf.Dispatch.Inputs))
	for name := range wf.Dispatch.Inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	inputs := make([]dispatchInputView, 0, len(names))
	for _, name := range names {
		in := wf.Dispatch.Inputs[name]
		inputs = append(inputs, dispatchInputView{
			Name: name, Description: in.Description, Type: in.Type,
			Required: in.Required, Default: in.Default, Options: in.Options,
		})
	}
	w.render(rw, "workflow_dispatch", dispatchView{
		Page: w.page(r, m.Name+" · run workflow"), Name: m.Name, Workflow: wf,
		Ref: ref, Branches: branches, Inputs: inputs, Error: message,
	}, 0)
}

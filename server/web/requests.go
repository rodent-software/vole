package web

// Change requests: the list, the filters, and the form that opens one. The
// conversation page is request_view.go and the Files tab is request_files.go;
// this file is the surface a reader arrives at.
//
// A change request is read straight from git rather than through the index. The
// volume is small and the branch is authoritative, so there is no second copy to
// go stale.

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// requestRow is a request plus the number of approvals that still name its
// current head and base. The count is per row because an approval of an older
// head is history, not a vote for what is being proposed now.
// requestFormData is shared by the list page's New change button and the
// dedicated form page: the same branch rules must decide what the picker offers.
type requestFormData struct {
	Base         string
	BaseBranches []string
	HeadBranches []string
	CanOpen      bool
}

func (w *Web) requestForm(r *http.Request, m *repo.Meta) requestFormData {
	branches := branchNames(m)
	accountID := w.accountName(r)
	acl, _ := m.ACL()
	canOpen := acl != nil && accountID != "" && acl.CanOpenRequest(accountID)
	return requestFormData{
		Base: m.DefaultBranch, BaseBranches: branches,
		HeadBranches: headBranches(branches, acl, accountID), CanOpen: canOpen,
	}
}

// branchNames lists the repository's normal branches, without the metadata branch.
// The new-request form and the control that moves a request's head draw their
// choices from the same list, so a branch is offered in both or in neither.
func branchNames(m *repo.Meta) []string {
	metadataBranch := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	var out []string
	if refs, err := m.Git().ListRefs("refs/heads/"); err == nil {
		for ref := range refs {
			name := strings.TrimPrefix(ref, "refs/heads/")
			if name == "" || name == metadataBranch {
				continue
			}
			out = append(out, name)
		}
		sort.Strings(out)
	}
	return out
}

// headBranches narrows the choices to the branches an account may propose as a
// change request's head: any normal branch for a maintainer, only its own
// contrib/ namespace for a contributor. That is the same rule the pre-receive hook
// applies to the account's pushes, so a control cannot offer a branch the hook
// would refuse.
func headBranches(all []string, acl *access.ACL, account string) []string {
	if acl == nil || account == "" || acl.RoleFor(account) != access.Contribute {
		return all
	}
	out := make([]string, 0, len(all))
	for _, branch := range all {
		if access.IsContributorRef(account, "refs/heads/"+branch) {
			out = append(out, branch)
		}
	}
	return out
}

type requestRow struct {
	*metadata.Request
	Current int
	// Number is the `#42` alias from the numbers map the page was built with.
	Number int
}

// Requests lists a repo's change requests. They are read straight from git: the
// volume is small and the branch is authoritative, so there is no index to go
// stale here.
func (w *Web) Requests(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil {
		w.serverError(rw, r, "cannot read change requests: "+err.Error())
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "merged" && state != "closed" && state != "all" {
		state = "open"
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	needle := strings.ToLower(query)
	nums := w.entityNumbers(m)
	acl, _ := m.ACL()
	rows := make([]requestRow, 0, len(list))
	open, merged := 0, 0
	for _, req := range list {
		switch req.State {
		case "open":
			open++
		case "merged":
			merged++
		}
		if state != "all" && req.State != state {
			continue
		}
		if needle != "" {
			haystack := strings.ToLower(req.Title + "\n" + req.Description + "\n" + req.Author)
			if !strings.Contains(haystack, needle) {
				continue
			}
		}
		current := currentApprovals(acl, req)
		rows = append(rows, requestRow{Request: req, Current: current, Number: nums[req.ID]})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].State == "open") != (rows[j].State == "open") {
			return rows[i].State == "open"
		}
		return rows[i].ID > rows[j].ID
	})
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(len(rows), listPageSize, page, func(n int) string {
		return requestListURL(m.Name, state, query, n)
	}).forSwap("Change request pages", "#change-list")
	from, to := pg.rows()
	rows = rows[from:to]
	form := w.requestForm(r, m)

	required := 0
	if acl != nil {
		required = acl.RequiredApprovals()
	}
	view := struct {
		Page
		Name         string
		Rows         []requestRow
		Numbers      map[string]int
		State        string
		Query        string
		Open         int
		Merged       int
		Total        int
		Closed       int
		Required     int
		Filtered     bool
		CanOpen      bool
		Base         string
		BaseBranches []string
		HeadBranches []string
		Pager        pager
	}{
		Page: w.page(r, m.Name+" · change requests"), Name: m.Name, Rows: rows, State: state,
		Numbers: nums,
		Query:   query, Open: open, Merged: merged, Total: len(list), Closed: len(list) - open - merged,
		Required: required, Filtered: query != "" || (state != "open" && len(list) > 0),
		CanOpen: form.CanOpen, Base: form.Base,
		BaseBranches: form.BaseBranches, HeadBranches: form.HeadBranches,
		Pager: pg,
	}
	if htmxRequest(r) {
		w.render(rw, "change_list", view, 0)
		return
	}
	w.render(rw, "requests", view, 0)
}

func requestListURL(name, state, query string, page int) string {
	v := url.Values{}
	if state != "" {
		v.Set("state", state)
	}
	if query != "" {
		v.Set("q", query)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	return "/r/" + name + "/requests?" + v.Encode()
}

// NewChangePage serves the dedicated new-change form. The list page only links
// here when the viewer can open a request, and the handler checks again because
// a link is not an authorization.
func (w *Web) NewChangePage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanOpenRequest(pr.account.Name) {
		http.Error(rw, "you do not have permission to open change requests here", http.StatusForbidden)
		return
	}
	form := w.requestForm(r, m)
	w.render(rw, "request_new", struct {
		Page
		Name         string
		Base         string
		BaseBranches []string
		HeadBranches []string
	}{
		Page: w.page(r, m.Name+" · new change request"), Name: m.Name,
		Base: form.Base, BaseBranches: form.BaseBranches, HeadBranches: form.HeadBranches,
	}, 0)
}

// requestComments renders the change's discussion, marking each anchored comment
// with whether the line it names is still what the reviewer saw.
func (w *Web) requestComments(m *repo.Meta, req *metadata.Request) []commentView {
	head := req.Head
	baseTip := ""
	if req.Base != "" {
		if tip, err := m.Git().RevParse("refs/heads/" + req.Base); err == nil {
			baseTip = tip
		}
	}
	mergeBase := ""
	if baseTip != "" && head != "" {
		if mb, err := m.Git().MergeBase(baseTip, head); err == nil {
			mergeBase = mb
		}
	}
	blobs := map[string]string{}
	currentBlob := func(side, path string) string {
		key := side + "|" + path
		if blob, ok := blobs[key]; ok {
			return blob
		}
		commit := head
		if side == "old" {
			commit = mergeBase
		}
		blob := ""
		if commit != "" {
			blob, _ = m.Git().RevParseAny(commit + ":" + path)
		}
		blobs[key] = blob
		return blob
	}
	snippetBlobs := map[string][]string{}
	comments := w.commentViews(m, req.Comments)
	for i := range comments {
		c := &comments[i]
		if c.Anchor == nil || c.Deleted {
			continue
		}
		c.Current = currentBlob(c.Anchor.Side, c.Anchor.Path) == c.Anchor.Blob
		c.Snippet = buildCommentSnippet(m.Git(), c.Anchor, snippetBlobs)
		if c.Snippet != nil {
			c.Snippet.FilesURL = "/r/" + m.Name + "/requests/" + req.ID +
				"/files/" + pathURL(c.Snippet.Path) + "#inline-c-" + c.ID
		}
	}
	return threadComments(comments)
}

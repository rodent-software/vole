package web

const templates = `
{{define "header"}}<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="csrf" content="{{.CSRF}}">
<title>{{.Title}} · Vole</title>
<style>
:root{
  --bg:#0f1115; --fg:#e6e6e6; --muted:#8b93a1; --line:#242a35;
  --accent:#6ea8fe; --card:#161a21; --bad:#f85149;
}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.55 ui-sans-serif,system-ui,-apple-system,Segoe UI,Roboto,sans-serif}
a{color:var(--accent);text-decoration:none}
a:hover{text-decoration:underline}
header{display:flex;align-items:center;gap:1rem;padding:.9rem 1.25rem;border-bottom:1px solid var(--line);background:var(--card)}
.brand{font-weight:700;letter-spacing:.02em;color:var(--fg)}
header nav{margin-left:auto;color:var(--muted);font-size:.85rem}
main{max-width:62rem;margin:0 auto;padding:1.5rem 1.25rem 4rem}
h1{font-size:1.45rem;margin:.2rem 0 1rem}
h2{font-size:1.05rem;margin:1.75rem 0 .6rem;color:var(--muted);text-transform:uppercase;letter-spacing:.06em}
.muted{color:var(--muted)}
table{width:100%;border-collapse:collapse;font-size:.93rem}
th,td{text-align:left;padding:.45rem .5rem;border-bottom:1px solid var(--line);vertical-align:top}
th{color:var(--muted);font-weight:500;font-size:.82rem;text-transform:uppercase;letter-spacing:.04em}
code,pre{font-family:ui-monospace,SFMono-Regular,Menlo,monospace}
code{background:var(--card);border:1px solid var(--line);border-radius:4px;padding:.1rem .35rem;font-size:.88em}
pre{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:1rem;overflow:auto;font-size:.86rem;line-height:1.5}
select,input[type=text],input[type=password],textarea{background:var(--card);color:var(--fg);border:1px solid var(--line);border-radius:6px;padding:.45rem .55rem;font:inherit;font-size:.9rem}
input[type=text],input[type=password],textarea{width:100%;max-width:32rem}
textarea{min-height:8rem;resize:vertical}
label{display:block;margin:.6rem 0;color:var(--muted);font-size:.9rem}
button{background:var(--accent);color:#08101d;border:0;border-radius:6px;padding:.45rem .8rem;font:inherit;font-weight:600;cursor:pointer}
button:disabled{opacity:.5;cursor:default}
button.link{border:0;background:none;color:var(--accent);padding:0;font:inherit;font-weight:400;cursor:pointer}
button.link:hover{text-decoration:underline}
form.inline{display:inline}
.auth{max-width:36rem}
.error{color:var(--bad)}
.bad{color:var(--bad)}
.card{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:1rem;margin:1rem 0}
.row{display:flex;gap:1.5rem;flex-wrap:wrap}
.row>div{flex:1 1 18rem}
.crumbs{color:var(--muted);font-size:.9rem;margin-bottom:.75rem}
.dir{color:var(--accent)}
.sha{font-family:ui-monospace,monospace;font-size:.85rem;color:var(--muted)}
.label{display:inline-block;margin-left:.4rem;padding:.05rem .4rem;border:1px solid var(--line);border-radius:10px;font-size:.75rem;color:var(--muted)}
.md{line-height:1.6}
.md h1,.md h2,.md h3{text-transform:none;letter-spacing:0;color:var(--fg);margin:1.1rem 0 .5rem}
.md h1{font-size:1.25rem}.md h2{font-size:1.1rem}.md h3{font-size:1rem}
.md p{margin:.6rem 0}
.md code{background:var(--card)}
.md pre{background:var(--card);border:1px solid var(--line)}
.md blockquote{margin:.6rem 0;padding-left:.8rem;border-left:3px solid var(--line);color:var(--muted)}
.md ul,.md ol{padding-left:1.4rem}
.md table{width:auto}
.diff{border:1px solid var(--line);border-radius:8px;margin:1rem 0;overflow:hidden}
.diff h3{margin:0;padding:.55rem .8rem;background:var(--card);border-bottom:1px solid var(--line);font-size:.9rem;font-weight:600}
.diff table{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:.82rem;border-collapse:collapse}
.diff td{border:0;padding:0 .5rem;white-space:pre-wrap;word-break:break-word;vertical-align:top}
.diff td.ln{width:3.5rem;text-align:right;color:var(--muted);user-select:none;border-right:1px solid var(--line)}
.diff td.code{padding-left:.75rem}
.diff tr.add{background:rgba(46,160,67,.12)}
.diff tr.add td.ln{color:#3fb950}
.diff tr.del{background:rgba(248,81,73,.10)}
.diff tr.del td.ln{color:var(--bad)}
.conflict{color:var(--bad)}
.diff tr.hunk td{color:var(--muted);background:var(--card);padding:.25rem .5rem;font-size:.78rem}
.diff tr.note td{background:rgba(110,168,254,.07);padding:.15rem .5rem .3rem;font-size:.78rem}
.diff tr.note a.label{color:var(--accent);border-color:var(--accent)}
.diff .binary{padding:.7rem .8rem;color:var(--muted);font-size:.85rem}
</style>
</head>
<body>
<header>
  <a class="brand" href="/">vole</a>
  <nav>
    {{if .LoggedIn}}<span class="muted">{{.User}}</span> · <a href="/account">account</a> ·
    <form class="inline" method="post" action="/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="link" type="submit">log out</button></form>
    {{else}}<a href="/login">log in</a>{{end}}
    · <a href="/runners">runners</a> · push over ssh
  </nav>
</header>
<main>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
<script src="/auth.js" defer></script>
{{end}}

{{define "footer"}}
</main>
</body>
</html>
{{end}}

{{define "index"}}
{{template "header" .}}
<h1>Repositories</h1>
{{if .Repos}}
<table>
  <tr><th>Name</th><th>Description</th><th>Created</th></tr>
  {{range .Repos}}
  <tr>
    <td><a href="/r/{{.Name}}">{{.Name}}</a></td>
    <td class="muted">{{.Description}}</td>
    <td class="muted">{{since .Created.Unix}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No public repositories.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "repo-ci"}}
{{if .Runs}}
<h2>CI</h2>
<table>
  <tr><th>Job</th><th>Commit</th><th>Status</th><th>Attempts</th><th>Age</th></tr>
  {{range .Runs}}
  <tr>
    <td><a href="/r/{{$.Name}}/runs/{{.ID}}">{{.Job}}</a> <span class="muted">{{.Workflow}}</span></td>
    <td class="sha">{{short .SHA}}</td>
    <td class="muted">{{.Status}}{{if eq .Status "failed"}} (exit {{.ExitCode}}){{end}}</td>
    <td class="muted">{{.Attempts}}</td>
    <td class="muted">{{since .Created.Unix}}</td>
    {{if or .LogOID .Log}}<td><a href="/r/{{$.Name}}/runs/{{.ID}}/log">log</a></td>{{else}}<td></td>{{end}}
  </tr>
  {{end}}
</table>
{{end}}
{{end}}

{{define "repo"}}
{{template "header" .}}
<h1>{{.Name}}</h1>
{{if .Description}}<p class="muted">{{.Description}}</p>{{end}}
{{if .Site}}<p class="muted">Site: <a href="{{.Site}}">{{.Site}}</a></p>{{end}}
{{if .Readme}}<div class="md readme">{{.Readme}}</div>{{end}}

<div class="row">
  <div>
    <h2>Clone</h2>
    <p><code>{{.CloneURL}}</code></p>
    <p class="muted">Writing needs SSH and a registered key:</p>
    <p><code>git clone {{.SSHURL}}</code></p>
  </div>
  <div>
    <h2>Branch</h2>
    <form method="get" action="/r/{{.Name}}">
      <select name="ref" onchange="this.form.submit()">
        {{range .Branches}}<option value="{{.}}"{{if eq . $.Ref}} selected{{end}}>{{.}}</option>{{end}}
      </select>
    </form>
    <p class="muted">{{.Count}} commit(s) · head <span class="sha">{{short .Commit}}</span></p>
  </div>
</div>

<p><a href="/r/{{.Name}}/issues">Issues</a> <span class="muted">({{.IssueCount}})</span></p>
<p><a href="/r/{{.Name}}/requests">Change requests</a></p>
<p><a href="/r/{{.Name}}/releases">Releases</a> <span class="muted">({{.ReleaseCount}})</span></p>
{{if .LockCount}}<p><a href="/r/{{.Name}}/locks">Locks</a> <span class="muted">({{.LockCount}} held)</span></p>{{end}}

<h2>Files</h2>
{{if .Entries}}
<table>
  {{range .Entries}}
  <tr>
    {{if eq .Type "tree"}}
    <td><a class="dir" href="/r/{{$.Name}}/tree/{{esc $.Ref}}/{{.Name}}">{{.Name}}/</a></td>
    {{else}}
    <td><a href="/r/{{$.Name}}/blob/{{esc $.Ref}}/{{.Name}}">{{.Name}}</a></td>
    {{end}}
    <td class="muted">{{.Mode}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">This repository is empty.</p>
{{end}}

<h2>Recent commits</h2>
{{template "commitlist" .}}

{{if .ContributorBranches}}
<h2>Contributor branches</h2>
<p class="muted">CI does not run for these branches until a maintainer allows the current commit.</p>
<table>
  <tr><th>Branch</th><th>CI</th></tr>
  {{range .ContributorBranches}}
  <tr>
    <td><code>{{.}}</code></td>
    <td>
      {{if $.CanAllowCI}}
      <form method="post" action="/r/{{$.Name}}/ci/allow">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <input type="hidden" name="ref" value="refs/heads/{{.}}">
        <button type="submit">Allow CI for this tip</button>
      </form>
      {{else}}<span class="muted">waiting for a maintainer to allow it</span>{{end}}
    </td>
  </tr>
  {{end}}
</table>
{{end}}

{{template "repo-ci" .}}
{{template "footer" .}}
{{end}}

{{define "commitlist"}}
{{if .Commits}}
<table>
  {{range .Commits}}
  <tr>
    <td><a class="sha" href="/r/{{$.Name}}/commit/{{.SHA}}">{{short .SHA}}</a></td>
    <td><a href="/r/{{$.Name}}/commit/{{.SHA}}">{{.Subject}}</a></td>
    <td class="muted">{{.Author}}</td>
    <td class="muted">{{since .When}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No commits yet.</p>
{{end}}
{{end}}

{{define "tree"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a></h1>
<p class="crumbs">
  <a href="/r/{{.Name}}/tree/{{esc .Ref}}">{{.Ref}}</a>
  {{range .Crumbs}} / <span>{{.Name}}</span>{{end}}
</p>
<table>
  {{range .Entries}}
  <tr>
    {{if eq .Type "tree"}}
    <td><a class="dir" href="/r/{{$.Name}}/tree/{{esc $.Ref}}/{{.Name}}">{{.Name}}/</a></td>
    {{else}}
    <td><a href="/r/{{$.Name}}/blob/{{esc $.Ref}}/{{.Name}}">{{.Name}}</a></td>
    {{end}}
    <td class="muted">{{.Mode}}</td>
  </tr>
  {{end}}
</table>
{{template "footer" .}}
{{end}}

{{define "diff"}}
<p class="muted">{{len .Files}} file(s) changed{{if .Added}} · <span class="adds">+{{.Added}}</span>{{end}}{{if .Removed}} · <span class="dels">−{{.Removed}}</span>{{end}}{{if .Truncated}} · showing the first 512 KiB{{end}}</p>
{{range .Files}}
<div class="diff">
  <h3>{{if and .OldPath (ne .OldPath .NewPath)}}{{.OldPath}} → {{end}}{{.Label}}{{if .Binary}} <span class="muted">binary</span>{{end}}</h3>
  {{if .Binary}}
  <p class="binary">Binary file: no line diff to show. Use <code>git show</code> to inspect it.</p>
  {{end}}
  {{if .Hunks}}
  <table>
    {{range .Hunks}}
    <tr class="hunk"><td colspan="3">{{.Header}}</td></tr>
    {{range .Lines}}
    <tr class="{{.Kind}}">
      <td class="ln">{{if .OldNo}}{{.OldNo}}{{end}}</td>
      <td class="ln">{{if .NewNo}}{{.NewNo}}{{end}}</td>
      <td class="code">{{.Text}}</td>
    </tr>
    {{if .Comments}}<tr class="note"><td colspan="3">{{range .Comments}}<a class="label" href="#c-{{.ID}}">{{who .Author}} commented</a>{{end}}</td></tr>{{end}}
    {{end}}
    {{end}}
  </table>
  {{end}}
</div>
{{end}}
{{end}}

{{define "commit"}}
{{template "header" .}}
<h1>{{.Commit.Subject}}</h1>
<p class="muted"><span class="sha">{{.Commit.SHA}}</span> · {{.Commit.Author}} · {{since .Commit.When}}</p>
{{if .Body}}<pre>{{.Body}}</pre>{{end}}
{{template "diff" .}}
{{template "footer" .}}
{{end}}

{{define "blob"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a></h1>
<p class="crumbs">
  <a href="/r/{{.Name}}/blob/{{esc .Ref}}">{{.Path}}</a> ·
  <a href="/r/{{.Name}}/raw/{{esc .Ref}}/{{.Path}}">raw</a> ·
  <span class="muted">{{.Size}} bytes</span>
</p>
{{if .Binary}}
<p class="muted">Binary file, {{.Size}} bytes. <a href="/r/{{.Name}}/raw/{{esc .Ref}}/{{.Path}}">Download it</a>.</p>
{{else}}
{{if .Truncated}}<p class="muted">Showing the first 1 MiB.</p>{{end}}
{{if .Markdown}}<div class="md">{{.Markdown}}</div>
{{else}}<pre>{{.Content}}</pre>{{end}}
{{end}}
{{template "footer" .}}
{{end}}

{{define "issues"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · issues</h1>
<form method="get" action="/r/{{.Name}}/issues" class="filters">
  <input name="q" type="text" placeholder="search title and body" value="{{.Filter.Query}}">
  <select name="state">
    <option value="">all states</option>
    <option value="open"{{if eq .Filter.State "open"}} selected{{end}}>open</option>
    <option value="closed"{{if eq .Filter.State "closed"}} selected{{end}}>closed</option>
  </select>
  <input type="hidden" name="label" value="{{.Filter.Label}}">
  <input type="hidden" name="assignee" value="{{.Filter.Assignee}}">
  <button type="submit">Filter</button>
  {{if .Filtered}}<a href="/r/{{.Name}}/issues">clear</a>{{end}}
</form>
<p class="muted">{{.Open}} open · {{.Total}} total</p>
{{if .CanDiscuss}}
<form method="post" action="/r/{{.Name}}/issues" class="card">
  <input type="hidden" name="csrf" value="{{.CSRF}}">
  <label>Title <input type="text" name="title" required maxlength="200"></label>
  <label>Description <textarea name="body" placeholder="Markdown is welcome."></textarea></label>
  <button type="submit">Open issue</button>
</form>
{{end}}
{{if .Labels}}
<p class="muted">Labels:
  {{range .Labels}}<a class="label" href="/r/{{$.Name}}/issues?label={{.}}">{{.}}</a>{{end}}
</p>
{{end}}
{{if .Assignees}}
<p class="muted">Assignees:
  {{range .Assignees}}<a class="label" href="/r/{{$.Name}}/issues?assignee={{.}}">@{{.}}</a>{{end}}
</p>
{{end}}
{{if .Issues}}
<table>
  <tr><th>ID</th><th>Title</th><th>State</th><th>Author</th><th>Replies</th><th>Age</th></tr>
  {{range .Issues}}
  <tr>
    <td class="sha">{{short .ID}}</td>
    <td><a href="/r/{{$.Name}}/issues/{{.ID}}">{{.Title}}</a>{{range .Labels}}<span class="label">{{.}}</span>{{end}}{{range .Assignees}} <a class="label" href="/r/{{$.Name}}/issues?assignee={{.}}">@{{.}}</a>{{end}}</td>
    <td class="muted">{{.State}}</td>
    <td class="muted">{{who .Author}}</td>
    <td class="muted">{{.Comments}}</td>
    <td class="muted">{{since .Created.Unix}}</td>
  </tr>
  {{end}}
</table>
{{else if .Filtered}}
<p class="muted">No issues match that filter.</p>
{{else}}
<p class="muted">No issues yet. From a clone of this repository:
<code>vole issue new --title "..." -m "..."</code></p>
<p class="muted">An issue is also just a file on the <code>vole</code> branch:
<code>issues/&lt;ulid&gt;/issue.md</code> — a frontmatter block with the title, state and
labels, then the body as markdown, which you can write with any editor.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "issue"}}
{{template "header" .}}
<h1>{{.Issue.Title}}</h1>
<p class="crumbs">
  <span class="sha">{{.Issue.ID}}</span> · {{.Issue.State}} · opened by {{who .Issue.Author}} {{since .Issue.Created.Unix}}
  {{if .Labels}}<span class="label">{{.Labels}}</span>{{end}}
  {{range .Issue.Assignees}}<a class="label" href="/r/{{$.Name}}/issues?assignee={{.}}">@{{.}}</a>{{end}}
</p>
<article class="md">{{.Description}}</article>
<h2>{{len .Comments}} comment(s)</h2>
{{range .Comments}}
<div class="card" id="c-{{.ID}}">
  <p class="muted"><span class="sha">{{short .ID}}</span> · {{who .Author}} · {{since .Created.Unix}}
  {{if .Anchor}}· on <code>{{.Anchor.Path}}:{{.Anchor.Line}}</code> ({{.Anchor.Side}} side)
  {{if not .Current}}· <span class="conflict">the file has changed since this comment</span>{{end}}{{end}}
  </p>
  <article class="md">{{.Body}}</article>
</div>
{{else}}
<p class="muted">No comments yet. From a clone of this repository:
<code>vole issue comment {{.Issue.ID}} -m "..."</code></p>
{{end}}
{{if .CanDiscuss}}
<form method="post" action="/r/{{.Name}}/issues/{{.Issue.ID}}/comments" class="card">
  <input type="hidden" name="csrf" value="{{.CSRF}}">
  <label>Comment <textarea name="body" required></textarea></label>
  <button type="submit">Comment</button>
</form>
{{end}}
{{if .Backlinks}}
<h2>Referenced in commits</h2>
<table>
  {{range .Backlinks}}
  <tr>
    <td><a class="sha" href="/r/{{$.Name}}/commit/{{.SHA}}">{{short .SHA}}</a></td>
    <td><a href="/r/{{$.Name}}/commit/{{.SHA}}">{{.Subject}}</a></td>
    <td class="muted">{{.Author}}</td>
    <td class="muted">{{since .When}}</td>
  </tr>
  {{end}}
</table>
{{end}}
{{template "footer" .}}
{{end}}

{{define "commits"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · history</h1>
<p class="crumbs"><span class="muted">{{.Ref}}</span></p>
{{template "commitlist" .}}
{{template "footer" .}}
{{end}}


{{define "requests"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · change requests</h1>
<p class="muted">{{.Open}} open · {{.Total}} total</p>
{{if .CanOpen}}
<form method="post" action="/r/{{.Name}}/requests" class="card">
  <input type="hidden" name="csrf" value="{{.CSRF}}">
  <label>Title <input type="text" name="title" required maxlength="200"></label>
  <div class="row">
    <div><label>Base <select name="base">{{range .BaseBranches}}<option value="{{.}}"{{if eq . $.Base}} selected{{end}}>{{.}}</option>{{end}}</select></label></div>
    <div><label>Head <select name="head">{{range .HeadBranches}}<option value="{{.}}">{{.}}</option>{{end}}</select></label></div>
  </div>
  <label>Description <textarea name="body" placeholder="Why should this land?"></textarea></label>
  <button type="submit">Open change request</button>
  {{if not .HeadBranches}}<p class="muted">Push a branch first. Contributors can push only under <code>refs/heads/contrib/&lt;account-name&gt;/</code>.</p>{{end}}
</form>
{{end}}
{{if .Rows}}
<table>
  <tr><th>ID</th><th>Title</th><th>Base</th><th>Head</th><th>Approvals</th><th>State</th><th>Age</th></tr>
  {{range .Rows}}
  <tr>
    <td class="sha">{{short .ID}}</td>
    <td><a href="/r/{{$.Name}}/requests/{{.ID}}">{{.Title}}</a></td>
    <td class="muted">{{.Base}}</td>
    <td class="sha">{{short .Head}}</td>
    <td class="muted">{{len .Approvals}}</td>
    <td class="muted">{{.State}}</td>
    <td class="muted">{{since .Created.Unix}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No change requests. From a clone of this repository:
<code>vole change new --title "..." --base main</code></p>
<p class="muted">A request is also just a directory on the <code>vole</code> branch:
<code>requests/&lt;ulid&gt;/request.md</code> naming the <code>base</code> branch and the <code>head</code>
commit to land, plus <code>approvals/&lt;account-id&gt;.md</code> from each approver.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "request"}}
{{template "header" .}}
<h1>{{.Request.Title}}</h1>
<p class="muted">
  {{.Request.State}} · <span class="sha">{{short .Request.ID}}</span> ·
  by {{who .Request.Author}} · {{since .Request.Created.Unix}}
</p>
<p>
  <strong>{{.Request.Base}}</strong> ← <span class="sha">{{short .Request.Head}}</span>
  {{if .Request.Head}}<a href="/r/{{.Name}}/commits/{{.Request.Base}}">history</a>{{end}}
</p>
{{if .Description}}<div class="markdown">{{.Description}}</div>{{end}}

<h2>Discussion</h2>
{{range .Comments}}
<div class="card" id="c-{{.ID}}">
  <p class="muted"><span class="sha">{{short .ID}}</span> · {{who .Author}} · {{since .Created.Unix}}
  {{if .Anchor}}· on <code>{{.Anchor.Path}}:{{.Anchor.Line}}</code> ({{.Anchor.Side}} side)
  {{if not .Current}}· <span class="conflict">the file has changed since this comment</span>{{end}}{{end}}
  </p>
  <article class="md">{{.Body}}</article>
</div>
{{else}}
<p class="muted">No discussion yet. From a clone of this repository:
<code>vole change comment {{.Request.ID}} -m "..."</code></p>
{{end}}

<h2>Approvals</h2>
{{if .CanApprove}}
<form method="post" action="/r/{{.Name}}/requests/{{.Request.ID}}/approve" class="card">
  <input type="hidden" name="csrf" value="{{.CSRF}}">
  <p class="muted">Approving names the current head <span class="sha">{{short .Request.Head}}</span>; a new head starts over.</p>
  <button type="submit">Approve this head</button>
</form>
{{end}}
{{if .Required}}<p class="muted">{{.Current}} of {{.Required}} required approval(s).</p>
{{else}}<p class="muted">This repository requires no approvals: only an admin may push.</p>
{{end}}
{{if .Approvals}}
<table>
  <tr><th>Approver</th><th>Head approved</th><th>Base</th><th>Status</th><th>When</th></tr>
  {{range .Approvals}}
  <tr>
    <td>{{.Name}}</td>
    <td class="sha">{{short .Head}}</td>
    <td class="muted">{{.Base}}</td>
    <td class="muted">{{if .Current}}current{{else}}stale (head or base has changed){{end}}</td>
    <td class="muted">{{since .Created.Unix}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No approvals yet. An approval names one commit, so pushing a new head starts over.</p>
{{end}}

<h2>Checks</h2>
{{if .Checks}}
<table>
  <tr><th>Job</th><th>Status</th></tr>
  {{range .Checks}}
  <tr>
    <td><a href="/r/{{$.Name}}/runs/{{.ID}}">{{.Job}}</a> <span class="muted">{{.Workflow}}</span></td>
    <td class="muted">{{.Status}}{{if eq .Status "failed"}} (exit {{.Exit}}){{end}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No CI run for this commit yet.</p>
{{end}}

<h2>What would land</h2>
{{if .MergeChecked}}{{if .Conflicts}}
<p class="conflict">This branch no longer merges into {{.Request.Base}} cleanly:
{{range .Conflicts}}<code>{{.}}</code> {{end}}— rebase or merge {{.Request.Base}} before landing it.</p>
{{else}}
<p class="muted">Merges into {{.Request.Base}} cleanly.</p>
{{end}}{{end}}
{{if .AlreadyMerged}}
<p class="muted">Already merged into {{.Request.Base}}.</p>
{{else if .Files}}
{{template "diff" .}}
{{else}}
<p class="muted">No changes, or the head is not reachable from this repository yet.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "locks"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · locks</h1>
<p class="muted">A lock is a claim on one path, held until its holder releases it. It
exists for files git cannot merge: while it is held, a push that changes that path is
refused, so two people cannot overwrite each other's work on the same binary.</p>
<p class="muted">Take and release them with <code>git lfs lock &lt;path&gt;</code> and
<code>git lfs unlock &lt;path&gt;</code>, or by id with <code>git lfs unlock --id</code>.</p>
{{if .Problem}}<p class="muted">{{.Problem}}</p>{{end}}
{{if .Locks}}
<table>
  <tr><th>Path</th><th>Held by</th><th>Since</th></tr>
  {{range .Locks}}
  <tr>
    <td><code>{{.Path}}</code></td>
    <td>{{.Owner}}{{if .Ref}} <span class="muted">on {{.Ref}}</span>{{end}}</td>
    <td class="muted">{{since .Since.Unix}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No path is locked. Nothing is reserving a file, so anybody with write
access can push a change to anything.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "releases"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · releases</h1>
{{if .Tags}}
<table>
  <tr><th>Tag</th><th>Notes</th><th>Tagger</th><th>Age</th><th>Source</th></tr>
  {{range .Tags}}
  <tr>
    <td><a href="/r/{{$.Name}}/releases/{{.Name}}">{{.Name}}</a>{{if not .Annotated}} <span class="label">lightweight</span>{{end}}</td>
    <td class="muted">{{.Subject}}</td>
    <td class="muted">{{if .Tagger}}{{.Tagger}}{{else}}—{{end}}</td>
    <td class="muted">{{since .When}}</td>
    <td><a href="/r/{{$.Name}}/releases/{{.Name}}/archive.tar">tar</a> · <a href="/r/{{$.Name}}/releases/{{.Name}}/archive.tar.gz">tar.gz</a></td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No releases yet. A release is an annotated tag, so this is the whole flow:</p>
<pre>git tag -a v1.0.0 -F notes.md
git push --follow-tags</pre>
{{end}}
{{if .Lightweight}}
<p class="muted">{{.Lightweight}} lightweight tag(s) are listed but carry no notes: <code>git tag -a</code>
records a tagger and a message, which is what makes a tag a release.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "release"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · {{.Tag.Name}}</h1>
<p class="muted">
  {{if .Tag.Annotated}}annotated tag{{else}}lightweight tag{{end}}
  {{if .Tag.Tagger}}by {{.Tag.Tagger}}{{end}}
  · {{since .Tag.When}}
  · commit <a class="sha" href="/r/{{.Name}}/commit/{{.Tag.Commit}}">{{short .Tag.Commit}}</a>
</p>

{{if .Notes}}
<div class="md">{{.Notes}}</div>
{{else if not .Tag.Annotated}}
<p class="muted">A lightweight tag has no notes. Annotate it (<code>git tag -a</code>) to give this
release a description; the tarball below works either way.</p>
{{end}}

<div class="card">
  <h2>Artifacts</h2>
  {{if .Artifacts}}
  <table>
    <tr><th>File</th><th>Size</th><th>SHA-256</th><th></th></tr>
    {{range .Artifacts}}
    <tr>
      <td><a href="/r/{{$.Name}}/releases/{{$.Tag.Name}}/artifacts/{{.Name}}">{{.Name}}</a></td>
      <td class="muted">{{.Size}}</td>
      <td class="muted"><code>{{short .OID}}</code></td>
      <td><a href="/r/{{$.Name}}/releases/{{$.Tag.Name}}/artifacts/{{.Name}}">download</a></td>
    </tr>
    {{end}}
  </table>
  <p class="muted">Bytes live once in the instance's content-addressed store, so the same
  file on two releases costs one copy.</p>
  {{else}}
  <p class="muted">No artifacts attached. Push the tag first, then:</p>
  <pre>vole release attach {{.Tag.Name}} dist/*</pre>
  {{end}}
</div>

<div class="card">
  <h2>Source</h2>
  <p><a href="/r/{{.Name}}/releases/{{.Tag.Name}}/archive.tar">Download .tar</a>
     · <a href="/r/{{.Name}}/releases/{{.Tag.Name}}/archive.tar.gz">Download .tar.gz</a></p>
  <p class="muted">Generated from the tag when you ask for it, not stored — the same bytes on
  every request, so a cached copy cannot go stale.</p>
  {{if .LFSPointers}}<p class="muted">This repository tracks files with Git LFS: those files appear
  in the tarball as pointer files, not their contents. Clone with <code>git lfs</code> for the
  real bytes.</p>{{end}}
</div>

<h2>{{if .Prev}}{{.Count}} commit(s) since {{.Prev}}{{else}}{{.Count}} commit(s){{end}}</h2>
{{template "commitlist" .}}
{{if .Capped}}<p class="muted">Showing the first {{.CappedAt}}; the rest are in the history.</p>{{end}}
{{template "footer" .}}
{{end}}


{{define "login"}}
{{template "header" .}}
<div class="auth card">
<h1>Log in</h1>
{{if not .Enabled}}
<p class="muted">{{.Reason}}</p>
{{else}}
<form data-auth="login" data-next="{{.Next}}">
  <label>Account name
    <input type="text" name="username" autocomplete="username webauthn" required autofocus>
  </label>
  <button type="submit">Use a passkey</button>
  <p class="error" data-auth-error></p>
</form>
{{if .Registration}}
<p class="muted">No account yet? <a href="/register">Create one</a>.</p>
{{else}}
<p class="muted">No account yet? Ask an administrator for a one-time enrollment link.</p>
{{end}}
{{end}}
</div>
{{template "footer" .}}
{{end}}

{{define "register"}}
{{template "header" .}}
<div class="auth card">
<h1>Create an account</h1>
<p class="muted">Pick a name and register a passkey. You can add an SSH key after signing in.</p>
<form data-auth="register">
  <label>Account name
    <input type="text" name="username" pattern="[a-z0-9][a-z0-9_-]{1,31}" maxlength="32" autocomplete="username webauthn" required autofocus>
  </label>
  <label>Display name <span class="muted">(optional, shown to other people)</span>
    <input type="text" name="display" maxlength="64" autocomplete="name">
  </label>
  <button type="submit">Create account and passkey</button>
  <p class="error" data-auth-error></p>
</form>
<p class="muted">Names are 2–32 characters: lowercase letters, digits, <code>-</code> and <code>_</code>.
The account name is permanent — it is the folder your branches live under and cannot be
changed later. The display name is a label and can be changed any time.</p>
</div>
{{template "footer" .}}
{{end}}

{{define "invite"}}
{{template "header" .}}
<div class="auth card">
{{if .Account}}
<h1>Join {{.Account.Name}}</h1>
{{if not .Enabled}}
<p class="muted">{{.Reason}}</p>
{{else if .Token}}
<p class="muted">Register this device as a passkey for <strong>{{.Account.Name}}</strong>. The link works once.</p>
<form data-auth="invite" data-token="{{.Token}}">
  <button type="submit">Create a passkey</button>
  <p class="error" data-auth-error></p>
</form>
{{else}}
<p class="error">This enrollment link is no longer valid.</p>
{{end}}
{{else}}
<h1>Enrollment link</h1>
<p class="error">This enrollment link is invalid or has expired. Ask an administrator for a new one.</p>
{{end}}
</div>
{{template "footer" .}}
{{end}}

{{define "account"}}
{{template "header" .}}
<h1>Account</h1>
<p><strong>{{.Account.Label}}</strong> <span class="muted">{{.Account.Name}} · {{.Account.ID}}</span></p>

<h2>Display name</h2>
<p class="muted">Shown next to your account on requests, issues and approvals. Your account
name <strong>{{.Account.Name}}</strong> is permanent: your branches live under
<code>refs/heads/contrib/{{.Account.Name}}/</code>.</p>
<form method="post" action="/account/display" class="card">
  <input type="hidden" name="csrf" value="{{.CSRF}}">
  <label>Display name
    <input type="text" name="display" maxlength="64" value="{{.Account.Display}}" placeholder="{{.Account.Name}}">
  </label>
  <button type="submit">Save display name</button>
</form>

<h2>SSH keys</h2>
{{if .Account.Keys}}
<table>
  <tr><th>Fingerprint</th><th>Type</th><th>Comment</th><th></th></tr>
  {{range .Account.Keys}}
  <tr>
    <td class="sha">{{.Fingerprint}}</td>
    <td class="muted">{{.Type}}</td>
    <td class="muted">{{.Comment}}</td>
    <td>
      <form method="post" action="/account/keys/remove">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <input type="hidden" name="fingerprint" value="{{.Fingerprint}}">
        <button class="link" type="submit">remove</button>
      </form>
    </td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No SSH keys yet.</p>
{{end}}
<form method="post" action="/account/keys" class="card">
  <input type="hidden" name="csrf" value="{{.CSRF}}">
  <label>Public key <textarea name="key" rows="3" placeholder="ssh-ed25519 AAAA... you@example.com" required></textarea></label>
  <button type="submit">Add SSH key</button>
</form>

<h2>Passkeys</h2>
{{if .Credentials}}
<table>
  <tr><th>Credential</th><th>Label</th><th>Created</th><th>Last used</th></tr>
  {{range .Credentials}}
  <tr>
    <td class="sha">{{credid .ID}}</td>
    <td>{{if .Label}}{{.Label}}{{else}}passkey{{end}}</td>
    <td class="muted">{{since .Created.Unix}}</td>
    <td class="muted">{{if .LastUsed.IsZero}}never{{else}}{{since .LastUsed.Unix}}{{end}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No passkeys yet.</p>
{{end}}

{{if .Enabled}}
<h2>Add a passkey</h2>
<form data-auth="passkey">
  <label>Label <input type="text" name="label" placeholder="laptop, phone, security key"></label>
  <button type="submit">Register this device</button>
  <p class="error" data-auth-error></p>
</form>
{{else}}
<p class="muted">{{.Reason}}</p>
{{end}}

<h2>Sessions</h2>
{{if .Sessions}}
<table>
  <tr><th>Created</th><th>Last seen</th><th>Expires</th><th>Client</th></tr>
  {{range .Sessions}}
  <tr>
    <td class="muted">{{since .Created.Unix}}</td>
    <td class="muted">{{since .LastSeen.Unix}}</td>
    <td class="muted">{{.Expires.Format "2006-01-02 15:04"}}</td>
    <td class="muted">{{.UserAgent}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No sessions.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "runners"}}
{{template "header" .}}
<h1>Runners</h1>
<p class="muted">A runner is an SSH connection that leases jobs. Nothing is registered: a
channel that is open and being refreshed is a runner, and it disappears when it closes.</p>
{{if .Sessions}}
<table>
  <tr><th>Runner</th><th>Takes</th><th>State</th><th>Last seen</th></tr>
  {{range .Sessions}}
  <tr>
    <td>{{.Account}}</td>
    <td class="muted">{{if .Labels}}{{.Labels}}{{else}}<span class="muted">any job</span>{{end}}</td>
    <td>{{if .Idle}}<span class="muted">waiting for work</span>{{else if .RunID}}<a href="/r/{{.Repo}}/runs/{{.RunID}}">{{.Job}}</a> on <a href="/r/{{.Repo}}">{{.Repo}}</a>{{else}}<span class="muted">busy</span>{{end}}</td>
    <td class="muted">{{since .Seen.Unix}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No runner is connected: none has been seen in the last {{.Window}}. Start one
with <code>vole runner --remote ssh://git@&lt;host&gt;</code>. If a job asks for a machine with
<code>runs-on</code>, the runner has to carry that label with <code>--label</code>.</p>
{{end}}

<h2>Queue</h2>
{{if .Queue}}
<table>
  <tr><th>Repository</th><th>Waiting</th><th>Running</th></tr>
  {{range .Queue}}
  <tr>
    <td><a href="/r/{{.Name}}">{{.Name}}</a></td>
    <td class="muted">{{.Queued}}</td>
    <td class="muted">{{.Running}}{{if .Cap}}{{if ge .Running .Cap}} of {{.Cap}} <span class="muted">(at the cap)</span>{{else}} of {{.Cap}}{{end}}{{end}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">Nothing is waiting and nothing is running.</p>
{{end}}
{{template "footer" .}}
{{end}}

{{define "run"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · run {{.Run.Job}}</h1>
<p class="muted">
  {{.Run.Workflow}} · {{if .Run.Tag}}tag {{.Run.Tag}}{{else}}{{.Run.Branch}}{{end}} at <a class="sha" href="/r/{{.Name}}/commit/{{.Run.SHA}}">{{short .Run.SHA}}</a>
  · {{.Run.Status}}{{if eq .Run.Status "failed"}} (exit {{.Run.ExitCode}}){{end}}
  · attempt {{.Run.Attempts}}
  · {{since .Run.Created.Unix}}
</p>
{{if .Run.OS}}<p class="muted">ran on {{.Run.OS}}/{{.Run.Arch}}{{if .Run.Image}} · in {{if .Run.ImageFile}}image-file <code>{{.Run.ImageFile}}</code> ({{short .Run.ImageSHA}}){{else}}<code>{{.Run.Image}}</code>{{end}} via {{.Run.Runtime}}{{end}}</p>{{end}}
{{if .Attestation}}<p class="muted">reported by <strong>{{.Signer}}</strong>{{if .Attestation.CommitID}} · <a href="/r/{{.Name}}/commit/{{.Attestation.CommitID}}">the commit that records it</a>{{end}} · the instance accepted this from that account's key at the push boundary, and logged it</p>{{end}}
{{if .Counts}}<p class="muted">counts as a check for this repository</p>{{else if .CountsWhy}}<p class="muted">does not count as a check: {{.CountsWhy}}</p>{{end}}
{{if .HasLog}}<p><a href="/r/{{.Name}}/runs/{{.Run.ID}}/log">log</a>{{if gt (len .Logs) 1}} · by attempt:
{{range .Logs}}<a href="/r/{{$.Name}}/runs/{{$.Run.ID}}/log?attempt={{.Attempt}}">{{.Attempt}}</a> {{end}}{{end}}</p>{{end}}

<h2>Artifacts</h2>
{{if .Artifacts}}
<table>
  <tr><th>File</th><th>Size</th><th>SHA-256</th><th></th></tr>
  {{range .Artifacts}}
  <tr>
    <td><a href="/r/{{$.Name}}/runs/{{$.Run.ID}}/artifacts/{{.Name}}">{{.Name}}</a></td>
    <td class="muted">{{bytes .Size}}</td>
    <td class="muted"><code>{{short .OID}}</code></td>
    <td><a href="/r/{{$.Name}}/runs/{{$.Run.ID}}/artifacts/{{.Name}}">download</a></td>
  </tr>
  {{end}}
</table>
<p class="muted">Built from {{short .Run.SHA}} by this run. The bytes live once in the
instance's content-addressed store, and are swept only when nothing names them.</p>
{{else}}
<p class="muted">No artifacts published by this run.</p>
{{end}}
{{template "footer" .}}
{{end}}
`

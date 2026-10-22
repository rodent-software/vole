package web

const templates = `
{{define "header"}}<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · Vole</title>
<style>
:root{
  --bg:#0f1115; --fg:#e6e6e6; --muted:#8b93a1; --line:#242a35;
  --accent:#6ea8fe; --card:#161a21; --ok:#3fb950; --bad:#f85149;
}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.55 ui-sans-serif,system-ui,-apple-system,Segoe UI,Roboto,sans-serif}
a{color:var(--accent);text-decoration:none}
a:hover{text-decoration:underline}
header{display:flex;align-items:center;gap:1rem;padding:.9rem 1.25rem;border-bottom:1px solid var(--line);background:var(--card)}
.brand{font-weight:700;letter-spacing:.02em;color:var(--fg)}
header nav{margin-left:auto;display:flex;gap:.85rem;align-items:center;color:var(--muted)}
main{max-width:62rem;margin:0 auto;padding:1.5rem 1.25rem 4rem}
h1{font-size:1.45rem;margin:.2rem 0 1rem}
h2{font-size:1.05rem;margin:1.75rem 0 .6rem;color:var(--muted);text-transform:uppercase;letter-spacing:.06em}
.muted{color:var(--muted)}
.flash,.error{border-radius:6px;padding:.6rem .8rem;margin:0 0 1rem;font-size:.92rem}
.flash{background:rgba(63,185,80,.12);border:1px solid rgba(63,185,80,.35)}
.error{background:rgba(248,81,73,.12);border:1px solid rgba(248,81,73,.35)}
table{width:100%;border-collapse:collapse;font-size:.93rem}
th,td{text-align:left;padding:.45rem .5rem;border-bottom:1px solid var(--line);vertical-align:top}
th{color:var(--muted);font-weight:500;font-size:.82rem;text-transform:uppercase;letter-spacing:.04em}
code,pre{font-family:ui-monospace,SFMono-Regular,Menlo,monospace}
code{background:var(--card);border:1px solid var(--line);border-radius:4px;padding:.1rem .35rem;font-size:.88em}
pre{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:1rem;overflow:auto;font-size:.86rem;line-height:1.5}
form.inline{display:inline}
button{background:var(--card);color:var(--fg);border:1px solid var(--line);border-radius:6px;padding:.35rem .75rem;font:inherit;font-size:.88rem;cursor:pointer}
button:hover{border-color:var(--accent)}
button.danger{border-color:rgba(248,81,73,.5);color:var(--bad)}
input,select,textarea{background:var(--card);color:var(--fg);border:1px solid var(--line);border-radius:6px;padding:.4rem .55rem;font:inherit;font-size:.9rem}
input[type=password],input[type=text]{min-width:16rem}
textarea{width:100%;min-height:5rem;font-family:ui-monospace,monospace}
label{display:block;margin:.55rem 0 .2rem;color:var(--muted);font-size:.85rem}
.card{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:1rem;margin:1rem 0}
.row{display:flex;gap:1.5rem;flex-wrap:wrap}
.row>div{flex:1 1 18rem}
.crumbs{color:var(--muted);font-size:.9rem;margin-bottom:.75rem}
.dir{color:var(--accent)}
.sha{font-family:ui-monospace,monospace;font-size:.85rem;color:var(--muted)}
</style>
</head>
<body>
<header>
  <a class="brand" href="/">vole</a>
  <nav>
  {{with .User}}
    <span class="muted">{{.Username}}</span>
    <form method="post" action="/logout" class="inline"><button>sign out</button></form>
  {{end}}
  </nav>
</header>
<main>
{{if .Flash}}<p class="flash">{{.Flash}}</p>{{end}}
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
{{end}}

{{define "footer"}}
</main>
</body>
</html>
{{end}}

{{define "login"}}
{{template "header" .}}
<h1>Sign in</h1>
<form method="post" action="/login" class="card">
  <input type="hidden" name="next" value="{{.Next}}">
  <label for="u">Username</label>
  <input id="u" name="username" type="text" autocomplete="username" autofocus>
  <label for="p">Password</label>
  <input id="p" name="password" type="password" autocomplete="current-password">
  <p><button type="submit">Sign in</button></p>
</form>
{{template "footer" .}}
{{end}}

{{define "index"}}
{{template "header" .}}
<h1>Repositories</h1>
{{if .Repos}}
<table>
  <tr><th>Name</th><th>Description</th><th>Access</th><th>Created</th></tr>
  {{range .Repos}}
  <tr>
    <td><a href="/r/{{.Name}}">{{.Name}}</a></td>
    <td class="muted">{{.Description}}</td>
    <td class="muted">{{.ACLDefault}} default · {{.ACLPrincipals}} principal(s)</td>
    <td class="muted">{{since .Created.Unix}}</td>
  </tr>
  {{end}}
</table>
{{else}}
<p class="muted">No repositories yet.</p>
{{end}}

{{if .Admin}}
<h2>Create a repository</h2>
<form method="post" action="/r/new" class="card">
  <label for="n">Name</label>
  <input id="n" name="name" type="text" placeholder="lowercase-with-dashes" required>
  <label for="d">Description</label>
  <input id="d" name="description" type="text">
  <p><button type="submit">Create</button></p>
</form>
{{end}}
{{template "footer" .}}
{{end}}

{{define "repo"}}
{{template "header" .}}
<h1>{{.Name}}</h1>
{{if .Description}}<p class="muted">{{.Description}}</p>{{end}}

<div class="row">
  <div>
    <h2>Clone</h2>
    <p><code>{{.CloneURL}}</code></p>
    <p class="muted">Your password is your personal access token.</p>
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

{{if .RepoAdmin}}<p><a href="/r/{{.Name}}/settings">Repository settings</a></p>{{end}}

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
<p class="muted">This repository is empty. Push something.</p>
{{end}}

<h2>Recent commits</h2>
{{template "commitlist" .}}
{{template "footer" .}}
{{end}}

{{define "commitlist"}}
{{if .Commits}}
<table>
  {{range .Commits}}
  <tr>
    <td><span class="sha">{{short .SHA}}</span></td>
    <td>{{.Subject}}</td>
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
<pre>{{.Content}}</pre>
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

{{define "settings"}}
{{template "header" .}}
<h1><a href="/r/{{.Name}}">{{.Name}}</a> · settings</h1>

<h2>Access</h2>
<form method="post" action="/r/{{.Name}}/acl" class="card">
  <table>
    <tr><th>Principal</th><th>Role</th></tr>
    <tr>
      <td><em>default</em></td>
      <td>
        <select name="default">
          {{range $r := list "none" "read" "write" "admin"}}
          <option value="{{$r}}"{{if eq $r $.ACL.Default}} selected{{end}}>{{$r}}</option>
          {{end}}
        </select>
      </td>
    </tr>
    {{range .Users}}
    <tr>
      <td>{{.}}</td>
      <td>
        <select name="role_{{.}}">
          {{range $r := list "none" "read" "write" "admin"}}
          <option value="{{$r}}"{{if eq $r (index $.ACL.Entries .)}} selected{{end}}>{{$r}}</option>
          {{end}}
        </select>
      </td>
    </tr>
    {{end}}
  </table>
  <label for="prot">Protected refs (one per line, trailing * allowed)</label>
  <textarea id="prot" name="protected" placeholder="refs/heads/main">{{join .ACL.Protected}}</textarea>
  <p><button type="submit">Save access rules</button></p>
</form>

<h2>Rename</h2>
<form method="post" action="/r/{{.Name}}/rename" class="card">
  <label for="rn">New name</label>
  <input id="rn" name="name" type="text" value="{{.Name}}">
  <p><button type="submit">Rename</button></p>
</form>

<h2>Delete</h2>
<form method="post" action="/r/{{.Name}}/delete" class="card">
  <label for="cf">Type <code>{{.Name}}</code> to confirm</label>
  <input id="cf" name="confirm" type="text" autocomplete="off">
  <p><button class="danger" type="submit">Delete repository</button></p>
</form>
{{template "footer" .}}
{{end}}
`

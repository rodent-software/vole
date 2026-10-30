package web

import (
	"html/template"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci/runs"
)

// TestRunsListRendersEveryRow guards the list against a template that names a field
// the run no longer has. html/template stops at the first execution error and keeps
// what it already wrote, so a bad column used to leave a page that looked complete
// up to the first run and silently hid every run after it.
func TestRunsListRendersEveryRow(t *testing.T) {
	src, err := fs.ReadFile(templateFS, "templates/runs.html")
	if err != nil {
		t.Fatal(err)
	}
	tmpl := template.New("runs").Funcs(template.FuncMap{
		"nav":      func(...any) any { return nil },
		"icon":     func(string) template.HTML { return "" },
		"short":    func(s string) string { return s },
		"duration": func(time.Duration) string { return "1s" },
		"since":    func(int64) string { return "just now" },
	})
	if _, err := tmpl.Parse(`{{define "header"}}{{end}}{{define "footer"}}{{end}}{{define "repohead"}}{{end}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := tmpl.Parse(string(src)); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	data := struct {
		Name     string
		State    string
		Total    int
		Queued   int
		Running  int
		Success  int
		Failed   int
		CanAdmin bool
		CloneURL string
		SSHURL   string
		Site     string
		Runs     []*runs.Run
	}{
		Name: "demo", Total: 2, Success: 2,
		Runs: []*runs.Run{
			{ID: "first", Job: "build", Workflow: "ci.yaml", Branch: "main", SHA: "1111111111", Status: runs.StatusSuccess, Attempts: 1, Created: now, Started: now, Finished: now.Add(time.Second), HasLog: true},
			{ID: "second", Job: "lint", Workflow: "ci.yaml", Branch: "main", SHA: "2222222222", Status: runs.StatusSuccess, Attempts: 1, Created: now, Started: now, Finished: now.Add(time.Second)},
		},
	}

	var out strings.Builder
	if err := tmpl.ExecuteTemplate(&out, "runs", data); err != nil {
		t.Fatalf("runs template: %v", err)
	}
	body := out.String()
	for _, id := range []string{"first", "second"} {
		if !strings.Contains(body, "/runs/"+id) {
			t.Fatalf("the runs list dropped %s:\n%s", id, body)
		}
	}
	if !strings.Contains(body, `/runs/first/log`) {
		t.Fatal("a run with a log should link to it")
	}
	if strings.Contains(body, `/runs/second/log`) {
		t.Fatal("a run without a log should not link to one")
	}
}

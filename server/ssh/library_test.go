package ssh

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/forge/access"
)

// The library resolver verb was renamed with shared job definitions. Both the
// current spelling and the pre-rename one must stay accepted so an old client
// can still check workflows against a new server and a new client can still ask
// an old server.
func TestJobDefinitionLibraryVerbAcceptsBothSpellings(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	m, err := h.repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Default = access.Read.String()
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	work := workRepo(t)
	definition := "version: 1\nname: reviewer\njob:\n  guest: linux-amd64\n  image-file: verify\n  steps:\n    - run: true\n"
	image := "version: v1alpha3\nname: verify\nplatform: linux/amd64\nbootstrap: ubuntu-24.04.5-amd64\nbuild:\n  shell: /bin/sh -c\n  steps:\n    - run: true\n"
	for rel, body := range map[string]string{
		".vole/jobs/reviewer.yaml": definition,
		".vole/images/verify.yaml": image,
	} {
		path := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "job definition"}} {
		if _, errs, err := h.git(work, h.keyPath, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, errs)
		}
	}
	if _, errs, err := h.git(work, h.keyPath, "push", h.url(), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s", err, errs)
	}
	commit := h.serverRef()
	if commit == "" {
		t.Fatal("push landed no commit")
	}

	var outputs []string
	for _, verb := range []string{"vole-job-definition-library", "vole-workflow-library"} {
		local := &memorySession{}
		h.srv.exec(local, verb+" demo.git "+commit, "writer", "", "127.0.0.1:1")
		if !local.exited || local.code != 0 {
			t.Fatalf("%s: exited=%v code=%d stdout=%q stderr=%q",
				verb, local.exited, local.code, local.stdout.String(), local.stderr.String())
		}
		var files []ci.LibraryFile
		if err := json.Unmarshal(local.stdout.Bytes(), &files); err != nil {
			t.Fatalf("%s: decode library: %v (%q)", verb, err, local.stdout.String())
		}
		found := false
		for _, f := range files {
			if f.Path == ".vole/jobs/reviewer.yaml" && string(f.Content) == definition {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: library lacks the job definition: %+v", verb, files)
		}
		outputs = append(outputs, local.stdout.String())
	}
	if outputs[0] != outputs[1] {
		t.Fatalf("verb spellings returned different bytes:\nnew: %s\nold: %s", outputs[0], outputs[1])
	}
	if !strings.Contains(outputs[0], ".vole/jobs/reviewer.yaml") {
		t.Fatalf("library response = %q", outputs[0])
	}
}

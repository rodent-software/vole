package ci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageDefinitionRendersDockerfile(t *testing.T) {
	t.Parallel()
	content := `version: 1
from: golang:1.27-bookworm@sha256:abc
env:
  CGO_ENABLED: "0"
  MESSAGE: "hello world"
run:
  - apt-get update && apt-get install -y --no-install-recommends jq
  - go install example.com/tool@v1.2.3
`
	def, problems := ParseImage(".vole/images/go.yaml", content)
	if len(problems) > 0 {
		t.Fatalf("valid image rejected: %v", problems)
	}
	if def.From != "golang:1.27-bookworm@sha256:abc" || len(def.Run) != 2 {
		t.Fatalf("definition = %+v", def)
	}
	dockerfile := def.Dockerfile()
	for _, want := range []string{
		"FROM golang:1.27-bookworm@sha256:abc",
		`ENV CGO_ENABLED="0"`,
		`ENV MESSAGE="hello world"`,
		`RUN ["/bin/sh", "-c", "apt-get update && apt-get install -y --no-install-recommends jq"]`,
		`RUN ["/bin/sh", "-c", "go install example.com/tool@v1.2.3"]`,
	} {
		if !strings.Contains(dockerfile, want) {
			t.Fatalf("Dockerfile does not contain %q:\n%s", want, dockerfile)
		}
	}
	if ImageDigest(content) == "" || ImageDigest(content) != ImageDigest(content) {
		t.Fatal("definition digest is not stable")
	}
}

func TestImageDefinitionProblems(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, body, want string
	}{
		{"no version", "from: alpine:3.22\n", "version is required"},
		{"bad version", "version: 2\nfrom: alpine:3.22\n", "not supported"},
		{"no from", "version: 1\n", "image reference is required"},
		{"bad from", "version: 1\nfrom: \"./local\"\n", "not an image reference"},
		{"reserved from", "version: 1\nfrom: file:go\n", "starts with"},
		{"bad env", "version: 1\nfrom: alpine:3.22\nenv:\n  bad-name: x\n", "environment variable name"},
		{"multiline env", "version: 1\nfrom: alpine:3.22\nenv:\n  A: \"x\\ny\"\n", "one line"},
		{"empty run", "version: 1\nfrom: alpine:3.22\nrun:\n  - \"\"\n", "command is empty"},
		{"multiline run", "version: 1\nfrom: alpine:3.22\nrun:\n  - \"echo one\\necho two\"\n", "one line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, problems := ParseImage(".vole/images/x.yaml", tc.body); !strings.Contains(strings.Join(problems, " "), tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

func TestWorkflowRequiresExactlyOneImage(t *testing.T) {
	t.Parallel()
	base := "version: 1\njobs:\n  build:\n    %s\n    steps:\n      - run: true\n"
	cases := []struct {
		name, field, want string
	}{
		{"missing", "", "image or image-file is required"},
		{"both", "image: alpine:3.22\n    image-file: go", "mutually exclusive"},
		{"bad ref", "image: \"has space\"", "not an image reference"},
		{"reserved ref", "image: file:go", "starts with"},
		{"bad file name", "image-file: Go", "not an image name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, problems := Parse("ci.yaml", strings.Replace(base, "%s", tc.field, 1)); !strings.Contains(strings.Join(problems, " "), tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}

	wf, problems := Parse("ci.yaml", strings.Replace(base, "%s", "image: golang:1.27", 1))
	if len(problems) > 0 {
		t.Fatalf("direct image rejected: %v", problems)
	}
	if wf.Jobs[0].Image != "golang:1.27" || wf.Jobs[0].ImageFile != "" {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}
}

func TestPacaImageReferences(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + strings.Repeat("a", 64)
	valid := []string{
		"paca://forge.example.com/paca/acme/images/macos:latest",
		"paca://forge.example.com/paca/acme/images/macos@" + digest,
		"paca://forge.example.com/paca/acme/images/macos:v1@" + digest,
		"paca://images/macos",
		"paca://forge.example.com:2222/paca/acme/images/macos",
	}
	for _, ref := range valid {
		if err := ValidImageRef(ref); err != nil {
			t.Errorf("ValidImageRef(%q) = %v", ref, err)
		}
	}

	invalid := []struct{ ref, want string }{
		{"paca://", "no name"},
		{"paca://host//images/macos", "empty, '.', or '..'"},
		{"paca://host/repo/images/", "must not start or end"},
		{"paca://host/repo/images/macos:", "empty tag"},
		{"paca://host/repo/images/macos@sha256:abc", "invalid digest"},
		{"paca://host/repo/images/macos@" + strings.Repeat("a", 63), "invalid digest"},
		{"paca://host/repo/images/macos://other", "second scheme"},
		{"https://host/repo/image", "URL"},
		{"paca://host/../macos", "contains '..'"},
	}
	for _, tc := range invalid {
		err := ValidImageRef(tc.ref)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ValidImageRef(%q) = %v, want %q", tc.ref, err, tc.want)
		}
	}

	ref, ok, err := ParsePacaImageRef("paca://forge.example.com/paca/acme/images/macos:v1@" + digest)
	if !ok || err != nil {
		t.Fatalf("ParsePacaImageRef: ok=%v err=%v", ok, err)
	}
	if ref.Name != "forge.example.com/paca/acme/images/macos" || ref.Tag != "v1" || ref.Digest != digest {
		t.Fatalf("ref = %+v", ref)
	}
	if ref.String() != "paca://forge.example.com/paca/acme/images/macos:v1@"+digest {
		t.Fatalf("canonical ref = %q", ref.String())
	}
	if _, ok, err := ParsePacaImageRef("golang:1.27"); ok || err != nil {
		t.Fatalf("a non-paca reference was parsed: ok=%v err=%v", ok, err)
	}

	wf, problems := Parse("ci.yaml", "version: 1\njobs:\n  build:\n    image: paca://forge.example.com/paca/acme/images/macos:latest\n    steps:\n      - run: true\n")
	if len(problems) > 0 {
		t.Fatalf("paca image rejected: %v", problems)
	}
	if wf.Jobs[0].Image != "paca://forge.example.com/paca/acme/images/macos:latest" {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}
}

func TestCheckResolvesImageFile(t *testing.T) {
	t.Parallel()
	content := "version: 1\nfrom: golang:1.27-bookworm\nrun:\n  - go version\n"
	files := map[string]string{
		".vole/workflows/ci.yaml": "version: 1\njobs:\n  build:\n    image-file: go\n    steps:\n      - run: go test ./...\n",
	}
	images := map[string]string{".vole/images/go.yaml": content}
	wfs, problems := CheckWithImages(files, images)
	if len(problems) > 0 {
		t.Fatalf("valid image-file rejected: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.Image != "file:go" || job.ImageFile != "go" || job.ImageDefinition != content {
		t.Fatalf("job = %+v", job)
	}
	if job.ImageSHA != ImageDigest(content) {
		t.Fatalf("ImageSHA = %q, want %q", job.ImageSHA, ImageDigest(content))
	}

	// A reference with no definition is a push-time error, not a mystery build.
	_, problems = CheckWithImages(files, map[string]string{})
	if !strings.Contains(strings.Join(problems, " "), ImagePath("go")) {
		t.Fatalf("missing definition problems = %v", problems)
	}

	// Unreferenced definitions are still validated.
	_, problems = CheckWithImages(nil, map[string]string{".vole/images/bad.yaml": "version: 1\n"})
	if !strings.Contains(strings.Join(problems, " "), "image reference is required") {
		t.Fatalf("unreferenced bad definition problems = %v", problems)
	}

	// Two extensions for one name are ambiguous.
	_, problems = CheckWithImages(files, map[string]string{
		".vole/images/go.yaml": content,
		".vole/images/go.yml":  content,
	})
	if !strings.Contains(strings.Join(problems, " "), "already defined") {
		t.Fatalf("duplicate definition problems = %v", problems)
	}
}

func TestCheckDirReadsImages(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".vole/workflows/ci.yaml", "version: 1\njobs:\n  build:\n    image-file: go\n    steps:\n      - run: true\n")
	write(".vole/images/go.yaml", "version: 1\nfrom: golang:1.27\n")
	wfs, problems, err := CheckDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) > 0 {
		t.Fatalf("CheckDir: %v", problems)
	}
	if wfs[0].Jobs[0].ImageDefinition == "" || wfs[0].Jobs[0].ImageSHA == "" {
		t.Fatalf("image definition was not read: %+v", wfs[0].Jobs[0])
	}
}

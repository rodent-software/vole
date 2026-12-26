package ci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validScratchImage = `version: v1alpha3
name: go
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends jq
      env:
        DEBIAN_FRONTEND: noninteractive
image:
  env:
    CGO_ENABLED: "0"
`

func TestImageDefinitionParses(t *testing.T) {
	def, problems := ParseImage(".vole/images/go.yaml", validScratchImage)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if def.Name != "go" || def.Platform.OS != "linux" || def.Platform.Arch != "amd64" {
		t.Fatalf("def = %+v", def)
	}
	if len(def.Steps) != 1 || !strings.Contains(def.Steps[0].Run, "apt-get") || def.Steps[0].Env["DEBIAN_FRONTEND"] != "noninteractive" {
		t.Fatalf("steps = %+v", def.Steps)
	}
	if def.Env["CGO_ENABLED"] != "0" {
		t.Fatalf("env = %+v", def.Env)
	}
}

func TestImageBuildDigest(t *testing.T) {
	parse := func(where, raw string) *ImageDef {
		t.Helper()
		def, problems := ParseImage(where, raw)
		if len(problems) > 0 {
			t.Fatalf("%s: %s", where, strings.Join(problems, "; "))
		}
		return def
	}
	first := ImageBuildDigest(parse(".vole/images/go.yaml", validScratchImage))
	formatted := `# comment only
version: v1alpha3
name: go   # another comment
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - env: {DEBIAN_FRONTEND: noninteractive}
      run: "  apt-get update && apt-get install -y --no-install-recommends jq  "
image:
  env: {CGO_ENABLED: "0"}
`
	if got := ImageBuildDigest(parse(".vole/images/go.yaml", formatted)); got != first {
		t.Fatalf("comment/formatting changed build digest: %q != %q", got, first)
	}
	renamed := strings.Replace(validScratchImage, "name: go", "name: other", 1)
	if got := ImageBuildDigest(parse(".vole/images/other.yaml", renamed)); got != first {
		t.Fatalf("definition name changed build digest: %q != %q", got, first)
	}
	changed := strings.Replace(validScratchImage, "apt-get update", "apt-get upgrade", 1)
	if ImageBuildDigest(parse(".vole/images/go.yaml", changed)) == first {
		t.Fatal("changed step did not change build digest")
	}
	changed = strings.Replace(validScratchImage, `CGO_ENABLED: "0"`, `CGO_ENABLED: "1"`, 1)
	if ImageBuildDigest(parse(".vole/images/go.yaml", changed)) == first {
		t.Fatal("changed image env did not change build digest")
	}
	changed = strings.Replace(validScratchImage, "ubuntu-24.04.5-amd64", "ubuntu-24.04.5-arm64", 1)
	if ImageBuildDigest(parse(".vole/images/go.yaml", changed)) == first {
		t.Fatal("changed bootstrap did not change build digest")
	}
	changed = strings.Replace(validScratchImage, "build:\n", "resources:\n  disk: 16GiB\nbuild:\n", 1)
	if ImageBuildDigest(parse(".vole/images/go.yaml", changed)) == first {
		t.Fatal("changed disk resource did not change build digest")
	}
	if ImageBuildDigest(nil) != "" {
		t.Fatal("nil definition had a build digest")
	}
}

func TestImageDefinitionProblems(t *testing.T) {
	replace := func(old, new string) string { return strings.Replace(validScratchImage, old, new, 1) }
	tests := []struct {
		name string
		body string
		want string
	}{
		{"empty", "", "file is empty"},
		{"missing name match", replace("name: go", "name: other"), "must match the definition name"},
		{"from field removed", replace("bootstrap: ubuntu-24.04.5-amd64", "from: base\nbootstrap: ubuntu-24.04.5-amd64"), "from field was removed"},
		{"no bootstrap", replace("bootstrap: ubuntu-24.04.5-amd64\n", ""), "bootstrap is required"},
		{"wrong bootstrap", replace("bootstrap: ubuntu-24.04.5-amd64", "platform: linux/amd64\nbootstrap: macos-27.3.1-arm64"), "not linux/amd64"},
		{"unknown catalog", replace("ubuntu-24.04.5-amd64", "no-such-source"), "unknown catalog source"},
		{"copy step", replace("    - run: apt-get update && apt-get install -y --no-install-recommends jq\n      env:\n        DEBIAN_FRONTEND: noninteractive", "    - copy: {from: a, to: /a}"), "copy is not supported"},
		{"cache step", replace("    - run: apt-get update && apt-get install -y --no-install-recommends jq", "    - run: true\n      cache: true"), "cache is not supported"},
		{"network none", replace("  network: nat\n", "  network: none\n"), "network: none is not supported"},
		{"resources cpu", replace("build:\n", "resources:\n  cpu: 2\nbuild:\n"), "resources.cpu and resources.memory are not supported"},
		{"context", replace("build:\n", "context: .\nbuild:\n"), "context is not supported"},
		{"build timeout", replace("  shell: /bin/sh -c\n", "  shell: /bin/sh -c\n  timeout: 10m\n"), "build.timeout is not supported"},
		{"bad env", replace("    CGO_ENABLED: \"0\"", "    BAD KEY: x"), "environment variable name"},
		{"vTPM", replace("build:\n", "build:\n  vtpm: true\n"), "vtpm is not supported"},
		{"catalog platform mismatch", replace("name: go\nbootstrap: ubuntu-24.04.5-amd64", "name: go\nplatform: {os: linux, arch: arm64}\nbootstrap: ubuntu-24.04.5-amd64"), "not linux/arm64"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, problems := ParseImage(".vole/images/go.yaml", tc.body); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

func TestImageDefinitionAllowsDiskResource(t *testing.T) {
	body := strings.Replace(validScratchImage, "build:\n", "resources:\n  disk: 16GiB\nbuild:\n", 1)
	def, problems := ParseImage(".vole/images/go.yaml", body)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if def.File.Resources.Disk != "16GiB" {
		t.Fatalf("disk = %q", def.File.Resources.Disk)
	}
	memory := strings.Replace(validScratchImage, "build:\n", "resources:\n  memory: 8GiB\nbuild:\n", 1)
	if _, problems := ParseImage(".vole/images/go.yaml", memory); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "resources.cpu and resources.memory are not supported") {
		t.Fatalf("memory problems = %v", problems)
	}
}

func TestBootstrapOnlyImageDefinition(t *testing.T) {
	body := "version: v1alpha3\nname: base\nbootstrap: alpine-3.22.8-amd64\n"
	def, problems := ParseImage(".vole/images/base.yaml", body)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if def.Platform.OS != "linux" || def.Platform.Arch != "amd64" || len(def.Steps) != 0 {
		t.Fatalf("def = %+v", def)
	}
}

func TestImageDefinitionRefusesTheOldShape(t *testing.T) {
	content := "version: 1\nfrom: base\nenv:\n  CGO_ENABLED: \"0\"\nrun:\n  - go version\n"
	_, problems := ParseImage(".vole/images/go.yaml", content)
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "a .vole/images file is a Pacafile") {
		t.Fatalf("problems = %v", problems)
	}
}

func TestWindowsImageDefinition(t *testing.T) {
	body := `version: v1alpha3
name: win
platform: windows/amd64
bootstrap:
  catalog: windows-11-enterprise-eval-amd64
  imageIndex: 1
resources:
  disk: 64GiB
build:
  shell: powershell.exe -NoProfile -Command
  steps:
    - run: Write-Output built
image:
  env:
    WINDOWS_TEST: "1"
`
	def, problems := ParseImage(".vole/images/win.yaml", body)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if def.Platform.OS != "windows" || def.Shell != "powershell.exe -NoProfile -Command" {
		t.Fatalf("def = %+v", def)
	}
	user := strings.Replace(body, "  steps:\n", "  user: ci\n  steps:\n", 1)
	if _, problems := ParseImage(".vole/images/win.yaml", user); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "guest user selection is not supported") {
		t.Fatalf("user problems = %v", problems)
	}
	vtpm := strings.Replace(body, "  shell: powershell.exe", "  vtpm: true\n  shell: powershell.exe", 1)
	if _, problems := ParseImage(".vole/images/win.yaml", vtpm); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "vtpm is not supported") {
		t.Fatalf("vtpm problems = %v", problems)
	}
}

func TestWorkflowImageFieldWasRemoved(t *testing.T) {
	src := "version: 1\njobs:\n  build:\n    image: paca://forge.example.com/paca/images/alpine:3.22\n    guest: linux-amd64\n    steps:\n      - run: true\n"
	_, problems := Parse("ci.yaml", src)
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "image was removed") {
		t.Fatalf("problems = %v", problems)
	}
	noImage := "version: 1\njobs:\n  build:\n    guest: linux-amd64\n    steps:\n      - run: true\n"
	if _, problems := Parse("ci.yaml", noImage); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "image-file is required") {
		t.Fatalf("no image-file problems = %v", problems)
	}
	wf, problems := Parse("ci.yaml", "version: 1\njobs:\n  build:\n    image-file: go\n    guest: linux-amd64\n    steps:\n      - run: true\n")
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	if wf.Jobs[0].ImageFile != "go" || wf.Jobs[0].Image != "file:go" {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}
}

func TestCheckResolvesImageFile(t *testing.T) {
	files := map[string]string{
		".vole/workflows/ci.yaml": "version: 1\njobs:\n  build:\n    image-file: go\n    guest: linux-amd64\n    steps:\n      - run: go test ./...\n",
	}
	images := map[string]string{".vole/images/go.yaml": validScratchImage}
	wfs, problems := CheckWithImages(files, images)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.ImageDefinition != validScratchImage || job.ImageSHA != ImageDigest(validScratchImage) {
		t.Fatalf("job was not pinned: %+v", job)
	}
	// The guest must match the platform the definition builds.
	wrongGuest := map[string]string{
		".vole/workflows/ci.yaml": "version: 1\njobs:\n  build:\n    image-file: go\n    guest: linux-arm64\n    steps:\n      - run: true\n",
	}
	if _, problems := CheckWithImages(wrongGuest, images); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "does not match") {
		t.Fatalf("platform problems = %v", problems)
	}
	// Missing definition, duplicate extension, unknown fields, and invalid names.
	for name, tc := range map[string]struct {
		files, images map[string]string
		want          string
	}{
		"missing":   {files, map[string]string{}, "has no .vole/images/go.yaml"},
		"duplicate": {files, map[string]string{".vole/images/go.yaml": validScratchImage, ".vole/images/go.yml": validScratchImage}, "already defined"},
		"bad name":  {files, map[string]string{".vole/images/Go.yaml": validScratchImage}, "not an image name"},
		"bad yaml":  {files, map[string]string{".vole/images/go.yaml": "version: v1alpha3\n"}, "name is required"},
	} {
		if _, problems := CheckWithImages(tc.files, tc.images); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), tc.want) {
			t.Fatalf("%s problems = %v, want %q", name, problems, tc.want)
		}
	}
}

func TestCheckDirReadsImages(t *testing.T) {
	dir := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".vole/workflows/ci.yaml", "version: 1\njobs:\n  build:\n    image-file: go\n    guest: linux-amd64\n    steps:\n      - run: true\n")
	write(".vole/images/go.yaml", validScratchImage)
	if _, problems, err := CheckDir(dir); err != nil || len(problems) > 0 {
		t.Fatalf("CheckDir = %v, %v", problems, err)
	}
}

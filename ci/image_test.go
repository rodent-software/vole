package ci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const validImageFile = `version: v1alpha2
name: go
platform:
  os: linux
  arch: amd64
from: paca://forge.example.com/paca/images/golang:1.27-bookworm@` + digest + `
build:
  shell: /bin/sh -c
  env:
    BUILD_ONLY: "1"
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends jq
    - run: go install example.com/tool@v1.2.3
      env:
        STEP_ONLY: "1"
image:
  env:
    CGO_ENABLED: "0"
    MESSAGE: "hello world"
`

func TestImageDefinitionParses(t *testing.T) {
	t.Parallel()
	def, problems := ParseImage(".vole/images/go.yaml", validImageFile)
	if len(problems) > 0 {
		t.Fatalf("valid image rejected: %v", problems)
	}
	if def.Name != "go" || def.File.Version != "v1alpha2" {
		t.Fatalf("definition = %+v", def)
	}
	wantFrom := "paca://forge.example.com/paca/images/golang:1.27-bookworm@" + digest
	if def.From != wantFrom || len(def.Steps) != 2 {
		t.Fatalf("definition = %+v", def)
	}
	if def.Platform.OS != "linux" || def.Platform.Arch != "amd64" || def.Shell != "/bin/sh -c" {
		t.Fatalf("platform/shell = %+v %q", def.Platform, def.Shell)
	}
	// The build environment and the image environment are separate fields in a
	// Pacafile: one shapes the build, the other is recorded in the image.
	if def.BuildEnv["BUILD_ONLY"] != "1" || def.BuildEnv["CGO_ENABLED"] != "" {
		t.Fatalf("build env = %v", def.BuildEnv)
	}
	if def.Env["CGO_ENABLED"] != "0" || def.Env["MESSAGE"] != "hello world" || def.Env["BUILD_ONLY"] != "" {
		t.Fatalf("image env = %v", def.Env)
	}
	if def.Steps[1].Env["STEP_ONLY"] != "1" {
		t.Fatalf("step env = %v", def.Steps[1].Env)
	}
	if ImageDigest(validImageFile) == "" || ImageDigest(validImageFile) != ImageDigest(validImageFile) {
		t.Fatal("definition digest is not stable")
	}
}

func TestImageDefinitionProblems(t *testing.T) {
	t.Parallel()
	replace := func(old, new string) string {
		t.Helper()
		if !strings.Contains(validImageFile, old) {
			t.Fatalf("fixture has no %q", old)
		}
		return strings.Replace(validImageFile, old, new, 1)
	}
	cases := []struct {
		name, body, want string
	}{
		{"wrong version", replace("version: v1alpha2", "version: v9"), "unsupported version"},
		{"name mismatch", replace("name: go", "name: other"), "must match"},
		{"oci base", replace("paca://forge.example.com/paca/images/golang:1.27-bookworm@"+digest, "golang:1.27-bookworm"), "paca://"},
		{"floating base", replace("@"+digest, ""), "not pinned"},
		{"missing platform", replace("platform:\n  os: linux\n  arch: amd64\n", ""), "platform.os and platform.arch are required"},
		{"resources", replace("from:", "resources:\n  cpu: 4\nfrom:"), "resources"},
		{"context", replace("from:", "context: .\nfrom:"), "context"},
		{"build secrets", replace("  shell: /bin/sh -c\n", "  shell: /bin/sh -c\n  secrets:\n    token: /run/secret\n"), "secrets"},
		{"network none", replace("  shell: /bin/sh -c\n", "  shell: /bin/sh -c\n  network: none\n"), "network"},
		{"step timeout", replace("    - run: go install example.com/tool@v1.2.3\n", "    - run: go install example.com/tool@v1.2.3\n      timeout: 5m\n"), "timeout"},
		{"step cache", replace("    - run: go install example.com/tool@v1.2.3\n", "    - run: go install example.com/tool@v1.2.3\n      cache: true\n"), "cache"},
		{"bad env", replace("image:\n  env:\n", "image:\n  env:\n    bad-name: x\n"), "environment variable name"},
		{"multiline env", replace("    MESSAGE: \"hello world\"\n", "    MESSAGE: \"one\\ntwo\"\n"), "one line"},
		{"oversized run", replace("go install example.com/tool@v1.2.3", strings.Repeat("x", MaxStepBytes+1)), "limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, problems := ParseImage(".vole/images/go.yaml", tc.body); !strings.Contains(strings.Join(problems, " "), tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}

	// A copy step is refused where it appears: a Vole runner builds the image
	// before the job tree is mounted.
	copyStep := replace("    - run: go install example.com/tool@v1.2.3\n      env:\n        STEP_ONLY: \"1\"\n",
		"    - copy:\n        from: scripts\n        to: /tmp/scripts\n")
	if _, problems := ParseImage(".vole/images/go.yaml", copyStep); !strings.Contains(strings.Join(problems, " "), "copy is not supported") {
		t.Fatalf("copy step problems = %v", problems)
	}
}

func TestImageDefinitionRefusesTheOldShape(t *testing.T) {
	t.Parallel()
	// The format Vole read before Pacafiles. It is refused by name so someone
	// following an old example knows what changed, not by a YAML field error.
	content := "version: 1\nfrom: paca://forge.example.com/paca/images/golang:1.27-bookworm\nenv:\n  CGO_ENABLED: \"0\"\nrun:\n  - go version\n"
	_, problems := ParseImage(".vole/images/go.yaml", content)
	if joined := strings.Join(problems, " "); !strings.Contains(joined, "is a Pacafile") {
		t.Fatalf("problems = %v, want the Pacafile migration message", problems)
	}
}

func TestWorkflowRequiresExactlyOneImage(t *testing.T) {
	t.Parallel()
	base := "version: 1\njobs:\n  build:\n    %s\n    guest: linux-amd64\n    steps:\n      - run: true\n"
	cases := []struct {
		name, field, want string
	}{
		{"missing", "", "image or image-file is required"},
		{"both", "image: alpine\n    image-file: go", "mutually exclusive"},
		{"bad ref", "image: \"has space\"", "OCI image reference"},
		{"oci ref", "image: golang:1.27", "OCI image reference"},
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

	wf, problems := Parse("ci.yaml", strings.Replace(base, "%s", "image: tahoe-base", 1))
	if len(problems) > 0 {
		t.Fatalf("direct image rejected: %v", problems)
	}
	if wf.Jobs[0].Image != "tahoe-base" || wf.Jobs[0].ImageFile != "" {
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
		"ssh://git@forge.example.com/paca.git/images/macos:latest",
		"ssh://git@forge.example.com:2222/paca/acme.git/images/macos@" + digest,
		"https://forge.example.com:8443/group/repo.git/images/macos:v1@" + digest,
		"git@forge.example.com:paca.git/images/macos:latest",
		"tahoe-base",
		"alpine",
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
		{"https://host/repo/image", ".git/"},
		{"ssh://git@host/repo.git/images/macos@sha256:abc", "invalid digest"},
		{"ssh://git@host/repo.git/images/", "image key"},
		{"ssh://git@host/repo.git/images/macos:", "empty tag"},
		{"ftp://host/repo.git/images/macos", "URL"},
		{"paca://host/../macos", "contains '..'"},
		{"golang:1.27-bookworm", "OCI image reference"},
		{"ghcr.io/example/image@sha256:" + strings.Repeat("a", 64), "OCI image reference"},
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
	direct, ok, err := ParsePacaImageRef("ssh://git@forge.example.com:2222/paca/acme.git/images/macos:v1@" + digest)
	if !ok || err != nil {
		t.Fatalf("direct ParsePacaImageRef: ok=%v err=%v", ok, err)
	}
	if direct.Name != "forge.example.com/paca/acme/images/macos" || direct.Locator != "ssh://git@forge.example.com:2222/paca/acme.git/images/macos" || direct.Tag != "v1" || direct.Digest != digest {
		t.Fatalf("direct ref = %+v", direct)
	}
	if direct.String() != "ssh://git@forge.example.com:2222/paca/acme.git/images/macos:v1@"+digest {
		t.Fatalf("canonical direct ref = %q", direct.String())
	}
	if _, ok, err := ParsePacaImageRef("golang:1.27"); ok || err != nil {
		t.Fatalf("a non-paca reference was parsed: ok=%v err=%v", ok, err)
	}

	wf, problems := Parse("ci.yaml", "version: 1\njobs:\n  build:\n    image: paca://forge.example.com/paca/acme/images/macos:latest\n    guest: linux-amd64\n    steps:\n      - run: true\n")
	if len(problems) > 0 {
		t.Fatalf("paca image rejected: %v", problems)
	}
	if wf.Jobs[0].Image != "paca://forge.example.com/paca/acme/images/macos:latest" {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}

	directJob := "ssh://git@forge.example.com/paca.git/images/macos:latest"
	wf, problems = Parse("ci.yaml", "version: 1\njobs:\n  build:\n    image: "+directJob+"\n    guest: linux-amd64\n    steps:\n      - run: true\n")
	if len(problems) > 0 {
		t.Fatalf("direct image rejected: %v", problems)
	}
	if wf.Jobs[0].Image != directJob {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}
}

func TestImageDefinitionAcceptsDirectBase(t *testing.T) {
	t.Parallel()
	base := "ssh://git@forge.example.com/paca.git/images/golang:1.27-bookworm@" + digest
	content := strings.Replace(validImageFile, "paca://forge.example.com/paca/images/golang:1.27-bookworm@"+digest, base, 1)
	def, problems := ParseImage(".vole/images/go.yaml", content)
	if len(problems) > 0 {
		t.Fatalf("direct base rejected: %v", problems)
	}
	if def.From != base {
		t.Fatalf("from = %q, want %q", def.From, base)
	}
}

// testPacafile is a minimal definition for a given name and guest.
func testPacafile(name, osName, arch string) string {
	return "version: v1alpha2\n" +
		"name: " + name + "\n" +
		"platform:\n  os: " + osName + "\n  arch: " + arch + "\n" +
		"from: paca://forge.example.com/paca/images/golang:1.27-bookworm@" + digest + "\n" +
		"build:\n  shell: /bin/sh -c\n  steps:\n    - run: go version\n"
}

func TestCheckResolvesImageFile(t *testing.T) {
	t.Parallel()
	content := testPacafile("go", "linux", "amd64")
	files := map[string]string{
		".vole/workflows/ci.yaml": "version: 1\njobs:\n  build:\n    image-file: go\n    guest: linux-amd64\n    steps:\n      - run: go test ./...\n",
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
	_, problems = CheckWithImages(nil, map[string]string{".vole/images/bad.yaml": "version: v1alpha2\n"})
	if !strings.Contains(strings.Join(problems, " "), "name is required") {
		t.Fatalf("unreferenced bad definition problems = %v", problems)
	}

	// A definition that does not parse is one problem, not also a missing file.
	_, problems = CheckWithImages(files, map[string]string{".vole/images/go.yaml": "version: 1\n"})
	joined := strings.Join(problems, " ")
	if !strings.Contains(joined, "is a Pacafile") || strings.Contains(joined, "has no") {
		t.Fatalf("invalid definition problems = %v", problems)
	}

	// A definition builds one guest, so a job for another platform is refused
	// where the definition is.
	_, problems = CheckWithImages(files, map[string]string{".vole/images/go.yaml": testPacafile("go", "linux", "arm64")})
	if !strings.Contains(strings.Join(problems, " "), "does not match") {
		t.Fatalf("platform mismatch problems = %v", problems)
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
	write(".vole/workflows/ci.yaml", "version: 1\njobs:\n  build:\n    image-file: go\n    guest: linux-amd64\n    steps:\n      - run: true\n")
	write(".vole/images/go.yaml", testPacafile("go", "linux", "amd64"))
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

func TestWindowsImageDefinition(t *testing.T) {
	t.Parallel()
	content := "version: v1alpha2\n" +
		"name: win\n" +
		"platform:\n  os: windows\n  arch: amd64\n" +
		"from: paca://forge.example.com/paca/images/win-base@" + digest + "\n" +
		"build:\n" +
		"  steps:\n" +
		"    - run: echo built\n"
	def, problems := ParseImage(".vole/images/win.yaml", content)
	if len(problems) > 0 {
		t.Fatalf("valid Windows definition refused: %v", problems)
	}
	if def.Shell != "cmd /c" || def.Platform.OS != "windows" {
		t.Fatalf("definition = %+v", def)
	}
	vtpm := strings.Replace(content, "build:\n", "build:\n  vtpm: true\n", 1)
	if _, problems := ParseImage(".vole/images/win.yaml", vtpm); !strings.Contains(strings.Join(problems, " "), "build.vtpm is not supported") {
		t.Fatalf("build.vtpm problems = %v", problems)
	}

	for _, tc := range []struct {
		name, extra, want string
	}{
		{"build user", "  user: admin\n", "guest user selection is not supported on Windows"},
		{"step user", "", "guest user selection is not supported on Windows"},
	} {
		body := content
		if tc.name == "build user" {
			body = strings.Replace(body, "build:\n", "build:\n"+tc.extra, 1)
		} else {
			body = strings.Replace(body, "    - run: echo built\n", "    - run: echo built\n      user: admin\n", 1)
		}
		if _, problems := ParseImage(".vole/images/win.yaml", body); !strings.Contains(strings.Join(problems, " "), tc.want) {
			t.Fatalf("%s problems = %v, want %q", tc.name, problems, tc.want)
		}
	}
}

const scratchImageFile = `version: v1alpha2
name: macos
platform:
  os: macos
  arch: arm64
from: scratch
bootstrap:
  macos:
    restoreImage:
      url: https://example.test/macos.ipsw
      sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
    diskSize: 64GiB
build:
  steps:
    - run: sw_vers
`

func TestScratchImageDefinitionParses(t *testing.T) {
	t.Parallel()
	def, problems := ParseImage(".vole/images/macos.yaml", scratchImageFile)
	if len(problems) > 0 {
		t.Fatalf("scratch image rejected: %v", problems)
	}
	if !def.File.IsScratch() || def.From != "scratch" {
		t.Fatalf("scratch definition = %+v", def)
	}
	if def.File.Bootstrap == nil || def.File.Bootstrap.MacOS == nil {
		t.Fatalf("bootstrap = %+v", def.File.Bootstrap)
	}
}

func TestScratchImageDefinitionCatalogAlias(t *testing.T) {
	t.Parallel()
	alias := strings.Replace(scratchImageFile, `restoreImage:
      url: https://example.test/macos.ipsw
      sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef`, "restoreImage: macos-27.3.1-arm64", 1)
	def, problems := ParseImage(".vole/images/macos.yaml", alias)
	if len(problems) > 0 {
		t.Fatalf("catalog scratch image rejected: %v", problems)
	}
	if def.File.Bootstrap == nil || def.File.Bootstrap.MacOS == nil || def.File.Bootstrap.MacOS.RestoreImage.Catalog != "macos-27.3.1-arm64" {
		t.Fatalf("bootstrap = %+v", def.File.Bootstrap)
	}
}

func TestScratchImageDefinitionPlatformMustMatch(t *testing.T) {
	t.Parallel()
	bad := strings.Replace(scratchImageFile, "os: macos\n  arch: arm64", "os: linux\n  arch: amd64", 1)
	_, problems := ParseImage(".vole/images/macos.yaml", bad)
	if joined := strings.Join(problems, " "); !strings.Contains(joined, "bootstrap.linux is required") {
		t.Fatalf("problems = %v", problems)
	}
	bad = strings.Replace(scratchImageFile, "from: scratch", "from: paca://example.test/base:latest", 1)
	if _, problems := ParseImage(".vole/images/macos.yaml", bad); len(problems) == 0 {
		t.Fatalf("bootstrap with a normal base was accepted")
	}
}

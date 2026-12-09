package ci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const validImageFile = `apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: go
spec:
  platform:
    os: linux
    arch: amd64
    boot: rootfs
  from:
    image: paca://forge.example.com/paca/images/golang:1.27-bookworm@` + digest + `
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
  output:
    type: paca
    ref: paca://local/go:latest
`

func TestImageDefinitionParses(t *testing.T) {
	t.Parallel()
	def, problems := ParseImage(".vole/images/go.yaml", validImageFile)
	if len(problems) > 0 {
		t.Fatalf("valid image rejected: %v", problems)
	}
	if def.Name != "go" || def.File.APIVersion != "paca.dev/v1alpha1" {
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
		{"no apiVersion", strings.Replace(validImageFile, "apiVersion: paca.dev/v1alpha1\n", "", 1), "apiVersion"},
		{"wrong kind", replace("kind: Image", "kind: Pod"), "unsupported kind"},
		{"name mismatch", replace("name: go", "name: other"), "must match"},
		{"oci base", replace("paca://forge.example.com/paca/images/golang:1.27-bookworm@"+digest, "golang:1.27-bookworm"), "paca://"},
		{"floating base", replace("@"+digest, ""), "not pinned"},
		{"remote output", replace("paca://local/go:latest", "paca://forge.example.com/paca/images/go:latest"), "must be local"},
		{"resources", replace("  from:\n", "  resources:\n    cpu: 4\n  from:\n"), "resources"},
		{"context", replace("  from:\n", "  context:\n    dir: .\n  from:\n"), "context"},
		{"build secrets", replace("    shell: /bin/sh -c\n", "    shell: /bin/sh -c\n    secrets:\n      - id: token\n        target: /run/secret\n"), "secrets"},
		{"network none", replace("    shell: /bin/sh -c\n", "    shell: /bin/sh -c\n    network: none\n"), "network"},
		{"step timeout", replace("      - run: go install example.com/tool@v1.2.3\n", "      - run: go install example.com/tool@v1.2.3\n        timeout: 5m\n"), "timeout"},
		{"step cache", replace("      - run: go install example.com/tool@v1.2.3\n", "      - run: go install example.com/tool@v1.2.3\n        cache: true\n"), "cache"},
		{"bad env", replace("  image:\n    env:\n", "  image:\n    env:\n      bad-name: x\n"), "environment variable name"},
		{"multiline env", replace("      MESSAGE: \"hello world\"\n", "      MESSAGE: \"one\\ntwo\"\n"), "one line"},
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
	copyStep := replace("      - run: go install example.com/tool@v1.2.3\n        env:\n          STEP_ONLY: \"1\"\n",
		"      - copy:\n          from: scripts\n          to: /tmp/scripts\n")
	if _, problems := ParseImage(".vole/images/go.yaml", copyStep); !strings.Contains(strings.Join(problems, " "), "copy is not supported") {
		t.Fatalf("copy step problems = %v", problems)
	}
}

func TestLegacyImageDefinitionParses(t *testing.T) {
	t.Parallel()
	content := "version: 1\nfrom: paca://forge.example.com/paca/images/golang:1.27-bookworm\nenv:\n  CGO_ENABLED: \"0\"\nrun:\n  - go version\n  - go install example.com/tool@v1.2.3\n"
	def, problems := ParseImage(".vole/images/go.yaml", content)
	if len(problems) > 0 {
		t.Fatalf("legacy definition rejected: %v", problems)
	}
	if def.From != "paca://forge.example.com/paca/images/golang:1.27-bookworm" || len(def.Steps) != 2 {
		t.Fatalf("definition = %+v", def)
	}
	// The old shape had one env: for both the build and the image, and no
	// platform; keeping that is what makes the transition transparent.
	if def.BuildEnv["CGO_ENABLED"] != "0" || def.Env["CGO_ENABLED"] != "0" {
		t.Fatalf("env = %v / %v", def.BuildEnv, def.Env)
	}
	if def.Platform.OS != "" || def.File.APIVersion != "" {
		t.Fatalf("legacy definition gained a platform or a Pacafile: %+v", def)
	}
	if def.Shell != "/bin/sh -c" || def.Steps[1].Run != "go install example.com/tool@v1.2.3" {
		t.Fatalf("definition = %+v", def)
	}
}

func TestLegacyImageDefinitionProblems(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, body, want string }{
		{"no version", "from: alpine\n", "version is required"},
		{"bad version", "version: 2\nfrom: alpine\n", "not supported"},
		{"no from", "version: 1\n", "image reference is required"},
		{"oci from", "version: 1\nfrom: golang:1.27-bookworm\n", "OCI image reference"},
		{"bad env", "version: 1\nfrom: alpine\nenv:\n  bad-name: x\n", "environment variable name"},
		{"multiline run", "version: 1\nfrom: alpine\nrun:\n  - \"echo one\\necho two\"\n", "one line"},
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
	base := "version: 1\njobs:\n  build:\n    %s\n    platform: linux\n    architecture: amd64\n    steps:\n      - run: true\n"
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
		{"https://host/repo/image", "URL"},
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
	if _, ok, err := ParsePacaImageRef("golang:1.27"); ok || err != nil {
		t.Fatalf("a non-paca reference was parsed: ok=%v err=%v", ok, err)
	}

	wf, problems := Parse("ci.yaml", "version: 1\njobs:\n  build:\n    image: paca://forge.example.com/paca/acme/images/macos:latest\n    platform: linux\n    architecture: amd64\n    steps:\n      - run: true\n")
	if len(problems) > 0 {
		t.Fatalf("paca image rejected: %v", problems)
	}
	if wf.Jobs[0].Image != "paca://forge.example.com/paca/acme/images/macos:latest" {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}
}

// testPacafile is a minimal definition for a given name and guest.
func testPacafile(name, osName, arch string) string {
	return "apiVersion: paca.dev/v1alpha1\n" +
		"kind: Image\n" +
		"metadata:\n  name: " + name + "\n" +
		"spec:\n" +
		"  platform:\n    os: " + osName + "\n    arch: " + arch + "\n" +
		"  from:\n    image: paca://forge.example.com/paca/images/golang:1.27-bookworm@" + digest + "\n" +
		"  build:\n    shell: /bin/sh -c\n    steps:\n      - run: go version\n" +
		"  output:\n    type: paca\n    ref: paca://local/" + name + ":latest\n"
}

func TestCheckResolvesImageFile(t *testing.T) {
	t.Parallel()
	content := testPacafile("go", "linux", "amd64")
	files := map[string]string{
		".vole/workflows/ci.yaml": "version: 1\njobs:\n  build:\n    image-file: go\n    platform: linux\n    architecture: amd64\n    steps:\n      - run: go test ./...\n",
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
	_, problems = CheckWithImages(nil, map[string]string{".vole/images/bad.yaml": "apiVersion: paca.dev/v1alpha1\n"})
	if !strings.Contains(strings.Join(problems, " "), "kind") {
		t.Fatalf("unreferenced bad definition problems = %v", problems)
	}

	// A definition that does not parse is one problem, not also a missing file.
	_, problems = CheckWithImages(files, map[string]string{".vole/images/go.yaml": "version: 1\n"})
	joined := strings.Join(problems, " ")
	if !strings.Contains(joined, "image reference is required") || strings.Contains(joined, "has no") {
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
	write(".vole/workflows/ci.yaml", "version: 1\njobs:\n  build:\n    image-file: go\n    platform: linux\n    architecture: amd64\n    steps:\n      - run: true\n")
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

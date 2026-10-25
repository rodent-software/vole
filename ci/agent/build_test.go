package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci"
)

// A definition is built once, tagged by its digest, and reused by a later job.
// The fake runtime records the Dockerfile the agent generated and the build count.
func TestResolveImageBuildsAndCachesDefinition(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
cmd="$1"; shift
state="${FAKE_STATE:?}"
case "$cmd" in
  image)
    tag="$2"
    m=$(printf '%s' "$tag" | tr '/:' '__')
    [ -f "$state/$m" ] && exit 0
    exit 1
    ;;
  build)
    tag=; df=
    while [ $# -gt 0 ]; do
      case "$1" in
        -t) tag=$2; shift 2 ;;
        -f) df=$2; shift 2 ;;
        *) shift ;;
      esac
    done
    cp "$df" "$state/Dockerfile.captured"
    m=$(printf '%s' "$tag" | tr '/:' '__')
    printf 'build\n' >> "$state/builds"
    : > "$state/$m"
    echo "fake build"
    exit 0
    ;;
  *) exit 0 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_STATE", state)

	cfg, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	content := "version: 1\nfrom: alpine:3.22\nenv:\n  X: \"1\"\nrun:\n  - echo hello\n"
	job := &runnerJob{
		ID: "run1", Attempt: 1,
		Image: "file:go", ImageFile: "go", ImageDefinition: content, ImageSHA: ci.ImageDigest(content),
	}
	log := &strings.Builder{}
	s := &runnerSession{}
	tag, err := s.resolveImage(job, cfg, log, time.Hour)
	if err != nil {
		t.Fatalf("resolveImage: %v", err)
	}
	if !strings.HasPrefix(tag, "vole/image-file:go-") {
		t.Fatalf("tag = %q", tag)
	}
	captured, err := os.ReadFile(filepath.Join(state, "Dockerfile.captured"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"FROM alpine:3.22", `ENV X="1"`, `RUN ["/bin/sh", "-c", "echo hello"]`} {
		if !strings.Contains(string(captured), want) {
			t.Fatalf("Dockerfile does not contain %q:\n%s", want, captured)
		}
	}

	// The second call sees the digest tag and does not build again.
	log.Reset()
	again, err := s.resolveImage(job, cfg, log, time.Hour)
	if err != nil || again != tag {
		t.Fatalf("cached resolve = %q, %v; want %q", again, err, tag)
	}
	if !strings.Contains(log.String(), "using cached") {
		t.Fatalf("second build was not cached:\n%s", log)
	}
	builds, err := os.ReadFile(filepath.Join(state, "builds"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(builds), "build") != 1 {
		t.Fatalf("build count = %d, want 1:\n%s", strings.Count(string(builds), "build"), builds)
	}
}

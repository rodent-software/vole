package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci"
)

// fakeImageRuntime puts a `docker` on PATH that answers the two verbs image-file
// building uses: whether a tag exists, and a build that records the Dockerfile and
// the fact that it ran. A build can be made slow (so two callers overlap) or made
// to fail. It returns the directory holding what the fake was asked to do.
func fakeImageRuntime(t *testing.T, sleep string, fail bool) string {
	t.Helper()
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
    echo "fake build"
    sleep "${FAKE_BUILD_SLEEP:-0}"
    [ "${FAKE_BUILD_FAIL:-0}" = 0 ] || exit 1
    : > "$state/$m"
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
	t.Setenv("FAKE_BUILD_SLEEP", sleep)
	if fail {
		t.Setenv("FAKE_BUILD_FAIL", "1")
	}
	return state
}

func buildCount(t *testing.T, state string) int {
	t.Helper()
	builds, err := os.ReadFile(filepath.Join(state, "builds"))
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatal(err)
	}
	return strings.Count(string(builds), "build")
}

func imageJob() *runnerJob {
	content := "version: 1\nfrom: alpine:3.22\nenv:\n  X: \"1\"\nrun:\n  - echo hello\n"
	return &runnerJob{
		ID: "run1", Attempt: 1,
		Image: "file:go", ImageFile: "go", ImageDefinition: content, ImageSHA: ci.ImageDigest(content),
	}
}

// A definition is built once, tagged by its digest, and reused by a later job.
// The fake runtime records the Dockerfile the agent generated and the build count.
func TestResolveImageBuildsAndCachesDefinition(t *testing.T) {
	state := fakeImageRuntime(t, "0", false)

	cfg, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job := imageJob()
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
	if n := buildCount(t, state); n != 1 {
		t.Fatalf("build count = %d, want 1", n)
	}
}

// Two slots, one digest: the first builds it, the second joins that build instead
// of spending the time and the disk again. Both end up with the same tag.
func TestTwoJobsBuildOneImage(t *testing.T) {
	state := fakeImageRuntime(t, "0.3", false)
	cfg, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job := imageJob()

	var (
		wg   sync.WaitGroup
		tags [2]string
		errs [2]error
		logs [2]strings.Builder
	)
	start := make(chan struct{})
	for i := range tags {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			// Two sessions, as two slots have: the lease is long enough that neither
			// has to heartbeat during a build this short.
			tags[i], errs[i] = (&runnerSession{}).resolveImage(job, cfg, &logs[i], time.Hour)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := range tags {
		if errs[i] != nil {
			t.Fatalf("job %d: %v", i, errs[i])
		}
		if tags[i] != tags[0] {
			t.Fatalf("two jobs got two tags: %q and %q", tags[0], tags[i])
		}
	}
	if n := buildCount(t, state); n != 1 {
		t.Fatalf("%d builds for one digest, want 1", n)
	}
	// One of them waited, and said so in its own log: a reader of that job's log has
	// to be able to tell why the steps had not started.
	waited := strings.Contains(logs[0].String(), "being built by another job") ||
		strings.Contains(logs[1].String(), "being built by another job")
	if !waited {
		t.Fatalf("neither job said it was waiting:\n%s\n%s", logs[0].String(), logs[1].String())
	}
}

// A build that fails fails every job waiting on it: the same definition would fail
// the same way, and a second attempt only spends the time again.
func TestAFailedBuildFailsTheJobsWaitingOnIt(t *testing.T) {
	fakeImageRuntime(t, "0.2", true)
	cfg, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job := imageJob()

	var (
		wg   sync.WaitGroup
		errs [2]error
	)
	start := make(chan struct{})
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = (&runnerSession{}).resolveImage(job, cfg, &strings.Builder{}, time.Hour)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := range errs {
		if errs[i] == nil {
			t.Fatalf("job %d saw a successful build", i)
		}
		if !strings.Contains(errs[i].Error(), "go") {
			t.Fatalf("job %d: %v does not name the image-file", i, errs[i])
		}
	}
}

// The map is the whole mechanism, so its edges are worth pinning: one builder at a
// time, and a finished build is forgotten rather than answered forever.
func TestImageBuildsJoinAndLeave(t *testing.T) {
	t.Parallel()
	builds := &imageBuilds{}
	first, mine := builds.join("tag")
	if !mine {
		t.Fatal("the first join is not the builder")
	}
	second, mine := builds.join("tag")
	if mine || second != first {
		t.Fatal("the second join started its own build of the same digest")
	}
	other, mine := builds.join("another")
	if !mine || other == first {
		t.Fatal("a different digest joined the wrong build")
	}
	builds.leave("tag")
	again, mine := builds.join("tag")
	if !mine || again == first {
		t.Fatal("a forgotten digest was not rebuilt")
	}
}

// waitForBuild is what keeps a waiting job's lease alive. It has to end for each of
// the three reasons a wait can end: the build finished, the lease went away, or a
// maintainer stopped the run.
func TestWaitForBuildEnds(t *testing.T) {
	t.Parallel()
	lease := 3 * time.Second // a one-second heartbeat interval

	done := &imageBuild{done: make(chan struct{})}
	close(done.done)
	if err := (&runnerSession{}).waitForBuild(done, lease, "run", &strings.Builder{}); err != nil {
		t.Fatalf("a finished build returned %v", err)
	}

	lost := pipeSession(t, runnerReply{Op: "heartbeat", OK: false})
	if err := lost.waitForBuild(&imageBuild{done: make(chan struct{})}, lease, "run", &strings.Builder{}); !errors.Is(err, errLeaseLost) {
		t.Fatalf("a lost lease returned %v, want errLeaseLost", err)
	}

	canceled := pipeSession(t, runnerReply{Op: "heartbeat", OK: true, Cancel: "maintainer"})
	log := &strings.Builder{}
	if err := canceled.waitForBuild(&imageBuild{done: make(chan struct{})}, lease, "run", log); !errors.Is(err, errCanceled) {
		t.Fatalf("a canceled run returned %v, want errCanceled", err)
	}
	if !strings.Contains(log.String(), "maintainer") {
		t.Fatalf("the log does not say who stopped the run:\n%s", log)
	}
}

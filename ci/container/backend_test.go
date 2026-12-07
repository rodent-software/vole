package container

// The backend is what the runner and `vole workflow run` talk to, so these tests
// drive it the way a caller does: through execute.Executor, with a fake runtime on
// PATH standing in for a container engine. Nothing here starts a real container.

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

// fakeRuntime puts a script on PATH under the runtime's name and returns a
// directory the script writes what it was asked to do into.
// newFakeRuntime is the backend tests' fixture; container_test.go has its own, which
// installs a script under a named runtime instead.
func newFakeRuntime(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_STATE", state)
	return state
}

func calls(t *testing.T, state string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(state, "calls"))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// testBackend is a Backend with docker on PATH and a fresh cache identity.
func testBackend(t *testing.T, pull string) *Backend {
	t.Helper()
	cfg, err := Validate(Config{Runtime: "docker", Pull: pull})
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, "runner1")
}

// A runtime that answers `image inspect` for a tag it has built, and `build` for one
// it has not. A build can be made slow so two callers overlap, or made to fail.
func fakeImageRuntime(t *testing.T, sleep string, fail bool) string {
	t.Helper()
	state := newFakeRuntime(t, `#!/bin/sh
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
    printf 'build\n' >> "$state/builds"
    cp "$df" "$state/Dockerfile.captured"
    sleep "${FAKE_BUILD_SLEEP:-0}"
    [ "${FAKE_BUILD_FAIL:-0}" = 0 ] || exit 1
    m=$(printf '%s' "$tag" | tr '/:' '__')
    : > "$state/$m"
    ;;
esac
`)
	t.Setenv("FAKE_BUILD_SLEEP", sleep)
	if fail {
		t.Setenv("FAKE_BUILD_FAIL", "1")
	}
	return state
}

func buildCount(t *testing.T, state string) int {
	t.Helper()
	builds, err := os.ReadFile(filepath.Join(state, "builds"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(builds), "build")
}

func imageJob() execute.Image {
	content := "version: 1\nfrom: alpine:3.22\nenv:\n  X: \"1\"\nrun:\n  - echo hello\n"
	return execute.Image{File: "go", Definition: content, Digest: ci.ImageDigest(content)}
}

func TestCapabilitiesNameTheRuntimeAndItsOffering(t *testing.T) {
	newFakeRuntime(t, "#!/bin/sh\nexit 0\n")
	closed := testBackend(t, "missing")
	if got := closed.Capabilities(); got.Backend != "docker" || got.Network || !got.Services || !got.Limits {
		t.Fatalf("closed capabilities = %+v", got)
	}
	open, err := Validate(Config{Runtime: "docker", Network: "bridge"})
	if err != nil {
		t.Fatal(err)
	}
	if got := New(open, "r").Capabilities(); !got.Network {
		t.Fatalf("a bridge runner does not report a network: %+v", got)
	}
}

// A definition is built once, tagged by its digest, and reused by a later job. The
// fake runtime records the Dockerfile the backend generated and the build count.
func TestPrepareBuildsAndCachesDefinition(t *testing.T) {
	state := fakeImageRuntime(t, "0", false)
	b := testBackend(t, "missing")
	in := imageJob()

	var out strings.Builder
	tag, release, err := b.Prepare(context.Background(), in, &out, execute.Direct{})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if release == nil {
		t.Fatal("Prepare returned no release")
	}
	release()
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
	out.Reset()
	again, release2, err := b.Prepare(context.Background(), in, &out, execute.Direct{})
	if err != nil || again != tag {
		t.Fatalf("cached prepare = %q, %v; want %q", again, err, tag)
	}
	release2()
	if !strings.Contains(out.String(), "using cached") {
		t.Fatalf("second build was not cached:\n%s", out.String())
	}
	if n := buildCount(t, state); n != 1 {
		t.Fatalf("build count = %d, want 1", n)
	}
}

// A registry reference is used as written and costs no build.
func TestPrepareUsesARegistryReferenceAsWritten(t *testing.T) {
	fakeImageRuntime(t, "0", false)
	b := testBackend(t, "missing")
	ref, release, err := b.Prepare(context.Background(), execute.Image{Ref: "alpine:3.22"}, &strings.Builder{}, execute.Direct{})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	release()
	if ref != "alpine:3.22" {
		t.Fatalf("ref = %q", ref)
	}
}

// A paca:// reference is valid in a workflow but only a Paca executor can run
// it, so a container runner refuses it instead of handing it to the runtime.
func TestPrepareRefusesAPacaReference(t *testing.T) {
	fakeImageRuntime(t, "0", false)
	b := testBackend(t, "missing")
	ref := "paca://forge.example.com/paca/acme/images/macos:latest"
	if _, release, err := b.Prepare(context.Background(), execute.Image{Ref: ref}, &strings.Builder{}, execute.Direct{}); err == nil {
		t.Fatal("a paca:// reference was accepted by the container backend")
	} else if !strings.Contains(err.Error(), "--executor paca") {
		t.Fatalf("error = %v", err)
	} else if release != nil {
		t.Fatal("a refused reference returned a release")
	}
}

// A failed Prepare must not leave the image in flight, or a prune pass would give
// way to a job that is not running.
func TestPrepareReleasesTheImageWhenItFails(t *testing.T) {
	fakeImageRuntime(t, "0", true)
	b := testBackend(t, "missing")
	if _, release, err := b.Prepare(context.Background(), imageJob(), &strings.Builder{}, execute.Direct{}); err == nil {
		t.Fatal("a failing build was reported as success")
	} else if release != nil {
		t.Fatal("a failed Prepare returned a release")
	}
	release, ok := b.images.exclusive()
	if !ok {
		t.Fatal("a failed Prepare left the image in flight")
	}
	release()
}

// Two slots, one digest: the first builds it, the second joins that build instead of
// spending the time and the disk again. Both end up with the same tag.
func TestTwoJobsPrepareOneImage(t *testing.T) {
	state := fakeImageRuntime(t, "0.3", false)
	b := testBackend(t, "missing")
	in := imageJob()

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
			var release func()
			tags[i], release, errs[i] = b.Prepare(context.Background(), in, &logs[i], execute.Direct{})
			if release != nil {
				release()
			}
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
	b := testBackend(t, "missing")
	in := imageJob()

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
			_, release, err := b.Prepare(context.Background(), in, &strings.Builder{}, execute.Direct{})
			if release != nil {
				release()
			}
			errs[i] = err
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

// sandboxRuntime answers the verbs a job with one service needs, recording the order
// of the calls. FAKE_SERVICE_RUNNING says whether the service looks up.
func sandboxRuntime(t *testing.T, running bool) string {
	t.Helper()
	state := newFakeRuntime(t, `#!/bin/sh
cmd="$1"; shift
state="${FAKE_STATE:?}"
case "$cmd" in
run)
	name=
	while [ $# -gt 0 ]; do
		case "$1" in
		--name) name="$2"; shift 2 ;;
		--network) printf '%s\n' "$2" >> "$state/net.$2"; shift 2 ;;
		--label)
			case "$2" in
			vole.runner.pid=*) printf '%s\n' "$2" >> "$state/labels" ;;
			esac
			shift 2
			;;
		*) shift ;;
		esac
	done
	printf 'run %s\n' "$name" >> "$state/calls"
	;;
inspect)
	for last in "$@"; do :; done
	printf '%s' "${FAKE_RUNNING:-true}"
	printf 'inspect %s\n' "$last" >> "$state/calls"
	;;
logs)
	printf 'db says hi\n'
	printf 'logs %s\n' "$1" >> "$state/calls"
	;;
rm)
	for last in "$@"; do :; done
	printf 'rm %s\n' "$last" >> "$state/calls"
	;;
network)
	sub="$1"; shift
	case "$sub" in
	create)
		name=
		while [ $# -gt 0 ]; do
			case "$1" in
			--label) shift 2 ;;
			*) name="$1"; shift ;;
			esac
		done
		printf 'network create %s\n' "$name" >> "$state/calls"
		;;
	rm)
		printf 'network rm %s\n' "$1" >> "$state/calls"
		;;
	esac
	;;
exec)
	printf 'exec\n' >> "$state/calls"
	;;
esac
`)
	t.Setenv("FAKE_RUNNING", map[bool]string{true: "true", false: "false"}[running])
	return state
}

func jobSpec(dir string) execute.Spec {
	return execute.Spec{
		Name:    "vole-run1-build-1",
		Image:   "alpine:3.22",
		Work:    execute.Share{Host: dir, Path: "/workspace"},
		Shares:  []execute.Share{{Host: dir, Path: "/cache"}},
		Network: ci.NetworkBridge,
		Services: []execute.Service{
			{ID: "db", Image: "postgres:17", Env: map[string]string{"A": "1"}},
		},
		Labels: map[string]string{"vole.run": "run1"},
	}
}

// Start is the whole attempt: the network first, then each service by name, then the
// job. A step reaches the service by its declared name, which is why the names are
// derived from the attempt and not from anything the workflow wrote.
func TestStartCreatesNetworkServicesThenJob(t *testing.T) {
	state := sandboxRuntime(t, true)
	b := testBackend(t, "missing")
	sb, err := b.Start(context.Background(), jobSpec(t.TempDir()))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sb.Stop()
	order := calls(t, state)
	want := []string{
		"network create vole-run1-build-1-net",
		"run vole-run1-build-1-svc-db",
		"run vole-run1-build-1",
	}
	last := -1
	for _, w := range want {
		at := strings.Index(order, w)
		if at < 0 {
			t.Fatalf("missing %q:\n%s", w, order)
		}
		if at < last {
			t.Fatalf("%q is out of order:\n%s", w, order)
		}
		last = at
	}
}

// The caller resolves the job's network request; the backend applies it, and asks
// for nothing else. This is what keeps a local run and a pushed run from disagreeing
// about a job that asked for none.
func TestStartAppliesTheJobsNetworkMode(t *testing.T) {
	state := sandboxRuntime(t, true)
	b := testBackend(t, "missing")
	spec := jobSpec(t.TempDir())
	spec.Services = nil
	spec.Network = ci.NetworkNone
	sb, err := b.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sb.Stop()
	if _, err := os.Stat(filepath.Join(state, "net.none")); err != nil {
		t.Fatalf("the job container was not started with --network none: %v", err)
	}
}

// The attempt's labels carry this process, which is what Reconcile matches on: a
// caller cannot know the pid, and without it a live sibling's containers look
// abandoned after a restart.
func TestStartLabelsCarryThisProcess(t *testing.T) {
	state := sandboxRuntime(t, true)
	b := testBackend(t, "missing")
	spec := jobSpec(t.TempDir())
	spec.Services = nil
	sb, err := b.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sb.Stop()
	labels, err := os.ReadFile(filepath.Join(state, "labels"))
	if err != nil {
		t.Fatalf("no runner label on the job container: %v", err)
	}
	if want := "vole.runner.pid=" + strconv.Itoa(os.Getpid()) + "\n"; string(labels) != want {
		t.Fatalf("labels = %q, want %q", labels, want)
	}
}

// A step runs in the job tree, in the environment's own shell, with the secrets file
// sourced first: the values are never an argument.
func TestExecRunsInTheJobTreeWithTheSecretsSourced(t *testing.T) {
	sandboxRuntime(t, true)
	b := testBackend(t, "missing")
	spec := jobSpec(t.TempDir())
	spec.SecretsFile = "/run/vole/secrets.env"
	sb, err := b.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sb.Stop()
	cmd := sb.Exec(context.Background(), "echo hi")
	joined := strings.Join(cmd.Args, "\x00")
	if !strings.Contains(joined, "/bin/sh\x00-c") {
		t.Fatalf("step is not a shell: %q", cmd.Args)
	}
	script := cmd.Args[len(cmd.Args)-1]
	if !strings.HasPrefix(script, ". /run/vole/secrets.env\necho hi") {
		t.Fatalf("the step does not source the secrets first: %q", script)
	}
	if !strings.Contains(joined, "\x00-w\x00/workspace\x00") {
		t.Fatalf("the step does not run in the job tree: %q", cmd.Args)
	}
	if cmd.Dir != spec.Work.Host {
		t.Fatalf("client directory = %q, want the job tree", cmd.Dir)
	}
}

// The stop order is load-bearing: logs are gone once the service is removed, and a
// network with a member cannot be removed.
func TestServiceLogsBeforeStopThenNetwork(t *testing.T) {
	state := sandboxRuntime(t, true)
	b := testBackend(t, "missing")
	sb, err := b.Start(context.Background(), jobSpec(t.TempDir()))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	logs := sb.ServiceLogs(context.Background(), execute.MaxServiceLogBytes)
	if len(logs) != 1 || logs[0].ID != "db" || !strings.Contains(string(logs[0].Data), "db says hi") {
		t.Fatalf("service logs = %+v", logs)
	}
	sb.Stop()
	order := calls(t, state)
	logsAt := strings.Index(order, "logs vole-run1-build-1-svc-db")
	rmAt := strings.Index(order, "rm vole-run1-build-1-svc-db")
	netAt := strings.Index(order, "network rm vole-run1-build-1-net")
	if logsAt < 0 || rmAt < 0 || netAt < 0 || !(logsAt < rmAt && rmAt < netAt) {
		t.Fatalf("wrong cleanup order:\n%s", order)
	}
	// A second stop must not re-read or re-remove anything.
	before := calls(t, state)
	sb.Stop()
	if after := calls(t, state); after != before {
		t.Fatalf("a second stop did more work:\n%s", after[len(before):])
	}
}

// A service that exited before the steps begin is a failed job, not a connection
// error in the first step that talks to it. Start still returns the sandbox so the
// caller can put the service's output in the attempt.
func TestStartRefusesAServiceThatExited(t *testing.T) {
	sandboxRuntime(t, false)
	b := testBackend(t, "missing")
	sb, err := b.Start(context.Background(), jobSpec(t.TempDir()))
	if err == nil || !strings.Contains(err.Error(), "exited before the steps started") {
		t.Fatalf("Start = %v", err)
	}
	if sb == nil {
		t.Fatal("Start returned no sandbox to stop")
	}
	sb.Stop()
}

// A killed runner's leftovers are removed, a live sibling's are not: the pid in the
// label is what tells them apart.
func TestReconcileSkipsALiveRunnersNetwork(t *testing.T) {
	state := newFakeRuntime(t, `#!/bin/sh
cmd="$1"; shift
case "$cmd" in
network)
	sub="$1"; shift
	case "$sub" in
	ls) printf 'dead-net\nlive-net\n' ;;
	inspect)
		for last in "$@"; do :; done
		case "$last" in
		dead-net) printf '{"vole.runner.pid":"999999"}\n' ;;
		live-net) printf '{"vole.runner.pid":"%s"}\n' "$FAKE_LIVE_PID" ;;
		esac
		;;
	rm) printf 'network rm %s\n' "$1" >> "$FAKE_STATE/calls" ;;
	esac
	;;
ps) printf 'ps\n' >> "$FAKE_STATE/calls" ;;
esac
`)
	t.Setenv("FAKE_LIVE_PID", strconv.Itoa(os.Getpid()))
	b := testBackend(t, "missing")
	if err := b.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	got := calls(t, state)
	if !strings.Contains(got, "network rm dead-net") {
		t.Fatalf("a dead runner's network was not removed:\n%s", got)
	}
	if strings.Contains(got, "network rm live-net") {
		t.Fatalf("a live runner's network was removed:\n%s", got)
	}
	if !strings.Contains(got, "ps") {
		t.Fatalf("containers were not reconciled:\n%s", got)
	}
}

// fakePruneRuntime records how the backend asked the runtime to prune.
func fakePruneRuntime(t *testing.T) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "prune.log")
	newFakeRuntime(t, `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_PRUNE_LOG"
[ "${FAKE_PRUNE_FAIL:-0}" = 0 ] || {
  echo 'Error: the image store is not available' >&2
  exit 1
}
echo 'Total reclaimed space: 1.5GB'
`)
	t.Setenv("FAKE_PRUNE_LOG", log)
	return log
}

func pruneCalls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// The policy is the runtime's own age filter, and the scope depends on whether the
// runner could fetch an image again: a never-pull runner keeps every tag.
func TestPruneUsesTheRuntimesOwnAgeFilter(t *testing.T) {
	log := fakePruneRuntime(t)
	b := testBackend(t, "missing")
	if _, err := b.Prune(context.Background(), 24*time.Hour); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	got := pruneCalls(t, log)
	if len(got) != 1 || !strings.Contains(got[0], "until=24h0m0s") || !strings.Contains(got[0], "--all") {
		t.Fatalf("prune calls = %q, want one aged, all-images prune", got)
	}

	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	never := testBackend(t, "never")
	if _, err := never.Prune(context.Background(), 24*time.Hour); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	got = pruneCalls(t, log)
	if len(got) != 1 || strings.Contains(got[0], "--all") {
		t.Fatalf("never-pull prune calls = %q, want dangling layers only", got)
	}
}

// A pass that races a job preparing or starting an image gives way. The lease is the
// thing that must not lose; the next beat tries again.
func TestPruneGivesWayToAnImageInFlight(t *testing.T) {
	log := fakePruneRuntime(t)
	b := testBackend(t, "missing")
	release := b.images.hold()
	if _, err := b.Prune(context.Background(), time.Hour); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got := pruneCalls(t, log); len(got) != 0 {
		t.Fatalf("prune ran while a job held the image guard: %q", got)
	}
	release()
	if _, err := b.Prune(context.Background(), time.Hour); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got := pruneCalls(t, log); len(got) != 1 {
		t.Fatalf("prune did not run after the job released the guard: %q", got)
	}
}

// Zero is a policy ("keep every image"), not a very short age.
func TestPruneAtAgeZeroKeepsEverything(t *testing.T) {
	log := fakePruneRuntime(t)
	b := testBackend(t, "missing")
	if _, err := b.Prune(context.Background(), 0); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got := pruneCalls(t, log); len(got) != 0 {
		t.Fatalf("age 0 pruned images: %q", got)
	}
}

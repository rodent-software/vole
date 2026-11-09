package container

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The container arguments are the boundary in one list. What has to stay closed:
// only the job tree is mounted, capabilities are dropped, and no host environment,
// socket, or SSH agent is passed through. The container's own filesystem is not
// read-only — images make toolchain directories world-writable on purpose, and the
// layer dies with the container.
func TestRunArgsAreClosed(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Runtime: "podman",
		Network: "none",
		Pull:    "missing",
		User:    "1000:1000",
		Userns:  "keep-id",
		Memory:  "2g",
		CPUs:    "2",
		PIDs:    512,
	}
	args := strings.Join(RunArgs(cfg, Spec{
		Image:  "golang:1.27@sha256:abc",
		Name:   "vole-runner1-run1-1",
		Work:   "/work/job",
		Labels: map[string]string{"vole.runner": "1", "vole.runner.id": "runner1"},
		Mounts: []Mount{{Host: "/var/cache/demo", Path: "/cache"}},
		Env:    map[string]string{"GOCACHE": "/cache/go-build"},
	}), " ")

	for _, want := range []string{
		"run -d --rm",
		"--name vole-runner1-run1-1",
		"--label vole.runner=1",
		"--label vole.runner.id=runner1",
		"--workdir /workspace",
		"--user 1000:1000",
		"--userns keep-id",
		"--volume /work/job:/workspace:rw",
		"--volume /var/cache/demo:/cache:rw",
		"--env GOCACHE=/cache/go-build",
		"--cap-drop ALL",
		"--security-opt no-new-privileges",
		"--network none",
		"--pull missing",
		"--pids-limit 512",
		"--memory 2g",
		"--cpus 2",
		"--tmpfs /tmp:rw,nosuid,nodev,exec,mode=1777,size=1g",
		"--entrypoint /bin/sh",
		"golang:1.27@sha256:abc",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("container arguments do not contain %q:\n%s", want, args)
		}
	}
	for _, unwanted := range []string{
		"--privileged",
		"--cap-add",
		"--device",
		"--pid host",
		"--ipc host",
		"--network host",
		"/var/run/docker.sock",
		"/run/podman/podman.sock",
		"SSH_AUTH_SOCK",
		"/home/runner",
		"/etc/",
	} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("container arguments contain %q:\n%s", unwanted, args)
		}
	}
	// One workspace plus the declared cache; anything else would be a host path the
	// job can reach without the caller knowing.
	if strings.Count(args, "--volume") != 2 {
		t.Fatalf("expected the workspace and the cache mount, got:\n%s", args)
	}
}

// TestRunsAsRoot: the warning a caller prints depends on this, so it has to read
// the uid and not the whole "uid:gid" string.
func TestRunsAsRoot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		user string
		want bool
	}{
		{"0:0", true},
		{"0", true},
		{"root", true},
		{"1000:1000", false},
		{"0:1000", true},
		{"10:0", false},
		{"rootless:1000", false},
	} {
		if got := RunsAsRoot(Config{User: tc.user}); got != tc.want {
			t.Errorf("RunsAsRoot(%q) = %v, want %v", tc.user, got, tc.want)
		}
	}
}

func TestRunArgsOmitEmptyLimits(t *testing.T) {
	t.Parallel()
	cfg := Config{Runtime: "docker", Network: "none", Pull: "never", User: "1000:1000"}
	args := strings.Join(RunArgs(cfg, Spec{Image: "alpine:3", Name: "name", Work: "/work"}), " ")
	for _, unwanted := range []string{"--memory", "--cpus", "--pids-limit"} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("an unset limit was passed as %q:\n%s", unwanted, args)
		}
	}
}

// A definition's digest is what its image means, so the tag follows the content
// rather than the name alone.
func TestImageTagFollowsTheDigest(t *testing.T) {
	t.Parallel()
	a := ImageTag("go", "0123456789abcdef0123")
	b := ImageTag("go", "fedcba9876543210fedc")
	if a == b {
		t.Fatalf("two definitions produced the same tag %q", a)
	}
	if !strings.HasPrefix(a, "vole/image-file:go-") {
		t.Fatalf("tag = %q", a)
	}
	if strings.Contains(a, "0123456789abcdef0123") {
		t.Fatalf("tag kept the whole digest: %q", a)
	}
}

// A host path becomes a `--volume` field, and a colon, NUL or newline in one would
// be read as an extra field or split the argument. The runner builds these paths,
// so the check is a guarantee rather than a discovery.
func TestInvalidVolumePathsAreRefused(t *testing.T) {
	t.Parallel()
	for _, spec := range []Spec{
		{Work: "/work/job:ro"},
		{Work: "/work/job\x00"},
		{Work: "/work/job\n"},
		{Work: "/work/job", Mounts: []Mount{{Host: "/cache:x", Path: "/cache"}}},
		{Work: "/work/job", Mounts: []Mount{{Host: "/cache", Path: "/cache\r"}}},
		{Work: ""},
	} {
		if err := ValidatePaths(spec); err == nil {
			t.Fatalf("ValidatePaths(%+v) = nil", spec)
		}
	}
	if err := ValidatePaths(Spec{
		Work:   "/work/job",
		Mounts: []Mount{{Host: "/var/cache/vole/demo", Path: "/cache"}},
	}); err != nil {
		t.Fatalf("a valid spec was refused: %v", err)
	}
}

// A secret's value must reach the step's shell exactly, and must never be an
// argument to the runtime. These two tests are the two halves of that: the file the
// step sources, and the command line that sources it.
func TestSecretsEnvIsQuotedForTheShell(t *testing.T) {
	t.Parallel()
	values := map[string]string{
		"PLAIN":  "s3cret",
		"MULTI":  "line one\nline two",
		"QUOTES": "it's a 'value'",
		"MONEY":  "$HOME `id` $(id)",
	}
	script, err := SecretsEnv(values)
	if err != nil {
		t.Fatal(err)
	}
	// Read them back through the same shell the steps use: a value that survives
	// the round trip is one the step sees unchanged.
	cmd := exec.Command("/bin/sh", "-c", string(script)+`
printf '%s|%s|%s|%s' "$PLAIN" "$MULTI" "$QUOTES" "$MONEY"`)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the generated file did not run: %v\n%s", err, script)
	}
	want := "s3cret|line one\nline two|it's a 'value'|$HOME `id` $(id)"
	if string(out) != want {
		t.Fatalf("read back %q, want %q\n%s", out, want, script)
	}

	if _, err := SecretsEnv(map[string]string{"KEY": "a\x00b"}); err == nil {
		t.Fatal("a value with a NUL byte was rendered")
	}
}

func TestAStepSourcesTheSecretsFileFirst(t *testing.T) {
	t.Parallel()
	box := &Container{cfg: Config{Runtime: "docker"}, name: "job", work: t.TempDir(), secrets: "/run/vole/secrets.env"}
	args := box.Exec(context.Background(), "echo hi").Args
	script := args[len(args)-1]
	if !strings.HasPrefix(script, ". /run/vole/secrets.env\necho hi") {
		t.Fatalf("the step does not source the file first: %q", script)
	}
	// A value never becomes an argument, so no part of the command line carries one.
	for _, arg := range args {
		if strings.Contains(arg, "s3cret") {
			t.Fatalf("a value reached the command line: %q", arg)
		}
	}

	plain := (&Container{cfg: Config{Runtime: "docker"}, name: "job", work: t.TempDir()}).Exec(context.Background(), "echo hi")
	if got := plain.Args[len(plain.Args)-1]; got != "echo hi" {
		t.Fatalf("a job with no secrets had its script changed: %q", got)
	}
}

func TestASecretsFileMustBeAContainerPath(t *testing.T) {
	t.Parallel()
	err := ValidatePaths(Spec{Work: "/work/job", SecretsFile: "secrets.env"})
	if err == nil {
		t.Fatal("a relative secrets path was accepted")
	}
	if err := ValidatePaths(Spec{Work: "/work/job", SecretsFile: "/run/vole/secrets.env"}); err != nil {
		t.Fatalf("a container path was refused: %v", err)
	}
}

// A service gets the job's isolation and nothing of the job's data: no workspace,
// no cache, no secrets file, and no entrypoint override, so the image's own command
// is what runs.
func TestServiceRunArgsAreClosed(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Runtime: "podman",
		Network: "vole-runner1-run1-1-net",
		Pull:    "missing",
		User:    "1000:1000",
		Userns:  "keep-id",
		Memory:  "2g",
		CPUs:    "2",
		PIDs:    512,
	}
	args := strings.Join(ServiceRunArgs(cfg, ServiceSpec{
		Name:   "vole-runner1-run1-1-svc-db",
		Alias:  "db",
		Image:  "postgres:17@sha256:abc",
		Env:    map[string]string{"POSTGRES_PASSWORD": "test"},
		Labels: map[string]string{"vole.runner.id": "runner1"},
	}), " ")

	for _, want := range []string{
		"run -d",
		"--name vole-runner1-run1-1-svc-db",
		"--label vole.runner.id=runner1",
		"--user 1000:1000",
		"--userns keep-id",
		"--network-alias db",
		"--env POSTGRES_PASSWORD=test",
		"--tmpfs /tmp:rw,nosuid,nodev,exec,mode=1777,size=1g",
		"--cap-drop ALL",
		"--security-opt no-new-privileges",
		"--network vole-runner1-run1-1-net",
		"--pull missing",
		"--pids-limit 512",
		"--memory 2g",
		"--cpus 2",
		"postgres:17@sha256:abc",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("service arguments do not contain %q:\n%s", want, args)
		}
	}
	for _, unwanted := range []string{
		"--rm",
		"--workdir",
		"--volume",
		"--entrypoint",
		"--cap-add",
		"--privileged",
		"/workspace",
	} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("service arguments contain %q:\n%s", unwanted, args)
		}
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	t.Parallel()
	b := &tailBuffer{max: 5}
	_, _ = b.Write([]byte("1234"))
	_, _ = b.Write([]byte("5678"))
	if got := string(b.Bytes()); got != "45678" {
		t.Fatalf("tail = %q, want 45678", got)
	}
	_, _ = b.Write([]byte("abcdefgh"))
	if got := string(b.Bytes()); got != "defgh" {
		t.Fatalf("tail after a long write = %q, want defgh", got)
	}
}

// fakeRuntime puts a script on PATH under the runtime's name, so Validate's
// LookPath and Probe's own invocation see a runtime without one being installed.
func fakeRuntime(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A runtime on PATH is not a runtime that can make a container. The probe has to
// run it, and the error has to carry the runtime's own reason: "exited 125" is what
// made a broken runner look like a repository whose build failed.
func TestProbeReportsWhatTheRuntimeSaid(t *testing.T) {
	fakeRuntime(t, "podman", `#!/bin/sh
[ "$1" = info ] || exit 99
echo 'level=warning msg="RunRoot is pointing to a path (/run/vole-runner/containers) which is not writable"' >&2
echo 'Error: default OCI runtime "crun" not found: invalid argument' >&2
exit 125
`)
	cfg, err := Validate(Config{Runtime: "podman"})
	if err != nil {
		t.Fatal(err)
	}
	err = Probe(context.Background(), cfg)
	want := `cannot run a container with podman: Error: default OCI runtime "crun" not found: invalid argument`
	if err == nil || err.Error() != want {
		t.Fatalf("Probe = %v, want %q", err, want)
	}
}

func TestProbeAcceptsARuntimeThatAnswers(t *testing.T) {
	fakeRuntime(t, "docker", `#!/bin/sh
[ "$1" = info ] || exit 99
echo "Server Version: 29.8.1"
`)
	cfg, err := Validate(Config{Runtime: "docker"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Probe(context.Background(), cfg); err != nil {
		t.Fatalf("Probe on a working runtime = %v", err)
	}
}

// The warning podman prints above the fatal line is not the cause. A runtime that
// says nothing leaves the exec error, so the message is never empty.
func TestLastLineSkipsWarningsAndBlankLines(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"one line\n":                            "one line",
		"warning\n\nError: the real reason\n\n": "Error: the real reason",
		"":                                      "",
		"\n \n":                                 "",
	}
	for in, want := range cases {
		if got := lastLine(in); got != want {
			t.Fatalf("lastLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// The resource limits belong to the operator, and the defaults are limits too: a job
// cannot arrive with no pids bound, and its /tmp is a tmpfs in RAM, so an unsized one
// is a build that fills the machine without writing to the workspace.
func TestContainerLimitsAreFiniteWithoutBeingSet(t *testing.T) {
	fakeRuntime(t, "docker", "#!/bin/sh\nexit 0\n")
	cfg, err := Validate(Config{Runtime: "docker"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PIDs != DefaultPIDs {
		t.Fatalf("pids = %d, want the default %d", cfg.PIDs, DefaultPIDs)
	}
	if cfg.Tmpfs != DefaultTmpfs {
		t.Fatalf("tmpfs = %q, want the default %q", cfg.Tmpfs, DefaultTmpfs)
	}
	args := strings.Join(RunArgs(cfg, Spec{Image: "alpine:3.22", Name: "job"}), " ")
	for _, want := range []string{
		"--pids-limit 2048",
		"--tmpfs /tmp:rw,nosuid,nodev,exec,mode=1777,size=1g",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("container arguments do not contain %q:\n%s", want, args)
		}
	}

	// What the operator sets is what both a job and its services get.
	cfg, err = Validate(Config{Runtime: "docker", PIDs: 256, Tmpfs: "2g", Memory: "4g"})
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []string{
		strings.Join(RunArgs(cfg, Spec{Image: "alpine:3.22", Name: "job"}), " "),
		strings.Join(ServiceRunArgs(cfg, ServiceSpec{Name: "db", Image: "postgres:17"}), " "),
	} {
		for _, want := range []string{"--pids-limit 256", "size=2g", "--memory 4g"} {
			if !strings.Contains(got, want) {
				t.Fatalf("arguments do not contain %q:\n%s", want, got)
			}
		}
	}
}

// A size with a space or a newline in it would split into two container arguments.
func TestValidateRefusesATmpfsThatIsNotASize(t *testing.T) {
	fakeRuntime(t, "docker", "#!/bin/sh\nexit 0\n")
	for _, raw := range []string{"1g 2g", "1g\nextra", "1g\textra"} {
		if _, err := Validate(Config{Runtime: "docker", Tmpfs: raw}); err == nil {
			t.Fatalf("--container-tmpfs %q was accepted", raw)
		}
	}
}

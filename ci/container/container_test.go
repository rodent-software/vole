package container

import (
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
		"--tmpfs /tmp:rw,nosuid,nodev,exec,mode=1777",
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

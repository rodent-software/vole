package agent

import (
	"strings"
	"testing"
)

// The container arguments are the security boundary in one list. The defaults have
// to stay closed: only the job tree is mounted, the root filesystem is read-only,
// capabilities are dropped, and no host environment or SSH agent is passed through.
func TestContainerRunArgsAreClosed(t *testing.T) {
	t.Parallel()
	cfg := containerConfig{
		runtime: "podman",
		image:   "golang:1.27@sha256:abc",
		network: "none",
		pull:    "missing",
		user:    "1000:1000",
		userns:  "keep-id",
		memory:  "2g",
		cpus:    "2",
		pids:    512,
		id:      "runner1",
	}
	args := strings.Join(containerRunArgs(cfg, "vole-runner1-run1-1", "/work/job", "run1"), " ")

	for _, want := range []string{
		"run -d --rm",
		"--name vole-runner1-run1-1",
		"--workdir /workspace",
		"--user 1000:1000",
		"--userns keep-id",
		"--volume /work/job:/workspace:rw",
		"--read-only",
		"--cap-drop ALL",
		"--security-opt no-new-privileges",
		"--network none",
		"--pull missing",
		"--pids-limit 512",
		"--memory 2g",
		"--cpus 2",
		"--entrypoint /bin/sh",
		"golang:1.27@sha256:abc",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("container arguments do not contain %q:\n%s", want, args)
		}
	}
	for _, unwanted := range []string{
		"--privileged",
		"--network host",
		"/var/run/docker.sock",
		"SSH_AUTH_SOCK",
		"/home/runner",
	} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("container arguments contain %q:\n%s", unwanted, args)
		}
	}
	if strings.Count(args, "--volume") != 1 {
		t.Fatalf("expected exactly one bind mount, got:\n%s", args)
	}
}

func TestContainerRunArgsOmitEmptyLimits(t *testing.T) {
	t.Parallel()
	cfg := containerConfig{
		runtime: "docker", image: "alpine:3", network: "none", pull: "never",
		user: "1000:1000", id: "runner1",
	}
	args := strings.Join(containerRunArgs(cfg, "name", "/work", "run"), " ")
	for _, unwanted := range []string{"--memory", "--cpus", "--pids-limit"} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("an unset limit was passed as %q:\n%s", unwanted, args)
		}
	}
}

func TestContainerOptionsNeedImage(t *testing.T) {
	if _, err := containerOptions(Options{ContainerNetwork: "bridge"}, "/tmp/cache"); err == nil {
		t.Fatal("container options without --image were accepted")
	}
	if cfg, err := containerOptions(Options{}, "/tmp/cache"); err != nil || cfg.enabled() {
		t.Fatalf("host mode = %+v, %v", cfg, err)
	}
}

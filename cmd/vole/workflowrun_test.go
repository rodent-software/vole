package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// cacheRoot redirects os.UserCacheDir to a fresh directory and returns the path
// the job cache lands under. macOS ignores XDG_CACHE_HOME (that redirection is a
// Linux convention), but it does honour HOME, so the test overrides HOME and then
// asks os.UserCacheDir for the path it really uses on this machine.
func cacheRoot(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return base
}

func writeWorkflowFile(t *testing.T, root, name, body string) {
	t.Helper()
	writeImageFile(t, root, "verify.yaml", `name: verify
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`)
	path := filepath.Join(root, ".vole", "workflows", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeRuntime puts a `paca` on PATH and a PACA_HOME with the images the local
// run tests name. It behaves like Paca for a local job: exec runs the step in the
// shared work directory, a share is a real host directory, and an image-file
// build's commands run in a scratch rootfs. That keeps the tests hermetic while
// still exercising the path a real Paca runner takes.
func fakeRuntime(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	// The fixture is linux/amd64 on every host: the guest check is about the
	// declared pair, not about what this test machine can boot.
	arch := "amd64"
	for _, image := range []string{"alpine:3.22", "golang:1.27-bookworm"} {
		imageDir := filepath.Join(home, "vms", image)
		if err := os.MkdirAll(filepath.Join(imageDir, "rootfs"), 0o755); err != nil {
			t.Fatal(err)
		}
		config := fmt.Sprintf(`{"os":"linux","arch":%q,"boot":"rootfs","diskFormat":"rootfs"}`, arch)
		if err := os.WriteFile(filepath.Join(imageDir, "config.json"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
		marker := `{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}`
		if err := os.WriteFile(filepath.Join(imageDir, "agent.json"), []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A Linux job refuses to start without the guest assets; the fake only needs
	// them to exist.
	for _, path := range []string{
		filepath.Join(home, "assets", "linux", "vmlinuz"),
		filepath.Join(home, "assets", "linux", "initramfs.cpio.gz"),
		filepath.Join(home, "bin", "cloud-hypervisor"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	script := `#!/bin/sh
set -eu
state="${FAKE_PACA_STATE:?}"
home="${PACA_HOME:?}"
record() { printf '%s\n' "$*" >> "$state/calls"; }
host_for() {
	name="$1"; guest="$2"
	case "$guest" in
	/workspace) cat "$state/share.$name.workspace" 2>/dev/null || printf '%s\n' "$state/runs/$name/workspace" ;;
	/cache) cat "$state/share.$name.cache" 2>/dev/null || printf '%s\n' "$state/runs/$name/cache" ;;
	/run/vole) cat "$state/share.$name.run" 2>/dev/null || printf '%s\n' "$state/runs/$name/run" ;;
	/*) printf '%s\n' "$state/runs/$name/rootfs$guest" ;;
	*) printf '%s\n' "$state/runs/$name/rootfs" ;;
	esac
}
cmd="$1"; shift
case "$cmd" in
version)
	printf 'paca 0.1.0\n'
	;;
build)
	file=; target=
	while [ $# -gt 0 ]; do
		case "$1" in
		-f) file="$2"; shift 2 ;;
		-t) target="$2"; shift 2 ;;
		*) shift ;;
		esac
	done
	test -n "$target"
	mkdir -p "$home/vms/$target/rootfs"
	printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$target/config.json"
	printf '{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}\n' > "$home/vms/$target/agent.json"
	record "build $target"
	;;
create)
	image="$1"; shift
	name=; network=none; secret_spec=
	while [ $# -gt 0 ]; do
		case "$1" in
		--name) name="$2"; shift 2 ;;
		--network) network="$2"; shift 2 ;;
		--policy)
			policy="$2"; shift 2
			record "policy $policy"
			if [ -f "$policy" ]; then cp "$policy" "$state/policy.content"; fi
			;;
		--secret) secret_spec="$2"; shift 2 ;;
		--share)
			share="$2"; shift 2
			share="${share%:ro}"
			host="${share%%:*}"; rest="${share#*:}"
			tag="${rest%%:*}"; guest="${rest#*:}"
			printf '%s\n' "$host" > "$state/share.$name.$tag"
			printf '%s\n' "$guest" > "$state/guest.$name.$tag"
			printf '%s=%s\n' "$guest" "$host" >> "$state/map.$name"
			mkdir -p "$host"
			record "share $host:$tag:$guest"
			;;
		--rootfs|--memory|--cpu|--boot-timeout) shift 2 ;;
		*) shift ;;
		esac
	done
	test -n "$name"
	mkdir -p "$state/runs/$name/rootfs"
	if [ -n "$secret_spec" ]; then
		rest="${secret_spec#*=}"
		target="${rest##*,target=}"
		source="${rest%,target=*}"
		source="${source#file:}"
		mkdir -p "$state/runs/$name/secrets"
		cp "$source" "$state/runs/$name/secrets/secrets.env"
		chmod 0400 "$state/runs/$name/secrets/secrets.env" 2>/dev/null || true
		printf '%s=%s\n' "$target" "$state/runs/$name/secrets/secrets.env" >> "$state/map.$name"
		record "secret $secret_spec"
		printf '%s\n' "$source" >> "$state/secret-sources"
	fi
	printf '%s\n' "$image" > "$state/image.$name"
	printf '%s\n' "$network" > "$state/network.$name"
	record "create $image $name"
	;;
exec)
	name="$1"; shift
	cwd=/
	while [ $# -gt 0 ]; do
		case "$1" in
		--cwd) cwd="$2"; shift 2 ;;
		--user) shift 2 ;;
		--timeout) shift 2 ;;
		--env) printf '%s\n' "$2" >> "$state/env.$name"; shift 2 ;;
		--) shift; break ;;
		*) break ;;
		esac
	done
	script="$*"
	if [ "${1:-}" = "/bin/sh" ] && [ "${2:-}" = "-c" ]; then
		script="$3"
	fi
	case "$script" in
	*"# vole-linux-guest-hardening"*)
		# The real guest hardens its own root-owned paths. This host-side fake
		# has no guest to protect, and applying the script to mapped host
		# files would move the job's credential away from the fake runtime.
		exit 0
		;;
	esac
	host="$(host_for "$name" "$cwd")"
	mkdir -p "$host"
	if [ -f "$state/map.$name" ]; then
		while IFS='=' read -r guest host_path; do
			[ -n "$guest" ] || continue
			script=$(printf '%s' "$script" | sed "s|$guest|$host_path|g")
		done < "$state/map.$name"
	fi
	export_host="$(cat "$state/share.$name.export" 2>/dev/null || true)"
	if [ -n "$export_host" ]; then
		script=$(printf '%s' "$script" | sed "s|/paca-export|$export_host|g")
	fi
	if [ "$cwd" = / ]; then
		script=$(printf '%s' "$script" | sed "s|-C / \\.|-C $host .|")
		script=$(printf '%s' "$script" | sed "s|/paca-rootfs.tar|$host/paca-rootfs.tar|g")
	fi
	record "exec $name $cwd"
	out="$state/out.$name"
	run_env="$state/env.$name"
	if [ -f "$run_env" ] && [ -f "$state/map.$name" ]; then
		while IFS='=' read -r guest host_path; do
			[ "$guest" = "/run/vole" ] || continue
			mapped="$state/mapped-env.$name"
			: > "$mapped"
			while IFS= read -r line || [ -n "$line" ]; do
				case "$line" in
				VOLE_EVENT_PATH="/run/vole"/*)
					rest="${line#VOLE_EVENT_PATH=/run/vole/}"
					line="VOLE_EVENT_PATH=$host_path/$rest"
					;;
				esac
				printf '%s\n' "$line" >> "$mapped"
			done < "$run_env"
			run_env="$mapped"
		done < "$state/map.$name"
	fi
	if ( cd "$host" && set -a && { [ ! -f "$run_env" ] || . "$run_env"; } && set +a && sh -c "$script" ) >"$out" 2>&1; then
		:
	else
		code=$?
		cat "$out" >&2 || true
		exit $code
	fi
	;;
cp)
	src="$1"; dst="$2"
	record "cp $src $dst"
	case "$src" in
	*:*)
		name="${src%%:*}"; guest="${src#*:}"
		host="$(host_for "$name" "$guest")"
		if [ -n "$host" ] && [ "$host" != "$dst" ]; then
			if [ -d "$host" ]; then
				mkdir -p "$dst"
				cp -a "$host"/. "$dst"/ 2>/dev/null || true
			else
				mkdir -p "$(dirname "$dst")"
				cp -a "$host" "$dst" 2>/dev/null || true
			fi
		fi
		;;
	*)
		name="${dst%%:*}"; guest="${dst#*:}"
		host="$(host_for "$name" "$guest")"
		[ -n "$host" ] || exit 0
		mkdir -p "$host"
		cp -a "$src"/. "$host"/ 2>/dev/null || cp -a "$src" "$host" 2>/dev/null || true
		;;
	esac
	;;
image)
	sub="$1"; shift
	case "$sub" in
	import)
		name="$1"
		shift
		mkdir -p "$home/vms/$name/rootfs"
		rootfs=""
		while [ "$#" -gt 0 ]; do
			if [ "$1" = "--rootfs" ]; then rootfs="$2"; shift 2; else shift; fi
		done
		[ -z "$rootfs" ] || cp -a "$rootfs"/. "$home/vms/$name/rootfs"/
		printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$name/config.json"
		record "import $name"
		;;
	prepare)
		name="$1"
		mkdir -p "$home/vms/$name"
		[ -f "$home/vms/$name/config.json" ] || printf '{"os":"linux","arch":"%s","boot":"rootfs","diskFormat":"rootfs"}\n' "amd64" > "$home/vms/$name/config.json"
		printf '{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}\n' > "$home/vms/$name/agent.json"
		record "prepare $name"
		;;
	list)
		for d in "$home"/vms/*; do
			[ -d "$d" ] || continue
			printf '%s\t\n' "$(basename "$d")"
		done
		;;
	commit)
		run="$1"; name="$2"
		mkdir -p "$home/vms/$name"
		base="$(cat "$state/image.$run" 2>/dev/null || true)"
		if [ -n "$base" ] && [ -f "$home/vms/$base/config.json" ]; then
			cp "$home/vms/$base/config.json" "$home/vms/$name/config.json"
			cp "$home/vms/$base/agent.json" "$home/vms/$name/agent.json" 2>/dev/null || true
		fi
		[ -f "$home/vms/$name/config.json" ] || printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$name/config.json"
		[ -f "$home/vms/$name/agent.json" ] || printf '{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}\n' > "$home/vms/$name/agent.json"
		record "commit $run $name"
		;;
	prune) : ;;
	pull)
		name=
		while [ $# -gt 0 ]; do
			case "$1" in
			--name) name="$2"; shift 2 ;;
			*) shift ;;
			esac
		done
		[ -n "$name" ] || name=pulled
		mkdir -p "$home/vms/$name"
		printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$name/config.json"
		printf '{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}\n' > "$home/vms/$name/agent.json"
		record "pull $name"
		;;
	*) : ;;
	esac
	;;
rm) record "rm $*" ;;
stop) record "stop $*" ;;
ps) : ;;
inspect) printf '{}\n' ;;
*) : ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "paca"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PACA_HOME", home)
	t.Setenv("FAKE_PACA_STATE", state)
	return state
}

// runtimeCalls returns what the fake runtime was asked to do, in order.
func runtimeCalls(t *testing.T, state string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(state, "calls"))
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(b)
}

func writeImageFile(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, ".vole", "images", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// captureStderrErr runs fn with stderr redirected and returns both what it said
// and the error it returned, because a failed run has to be asserted on too.
func captureStderrErr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := fn()
	_ = w.Close()
	os.Stderr = old
	return <-done, runErr
}

func selectionFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  one:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: printf one > one.txt
  two:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: printf two > two.txt
`)
	writeWorkflowFile(t, root, "release.yaml", `version: 1
on:
  push:
    tags: ['v*']
jobs:
  ship:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: printf ship > ship.txt
`)
	return root
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestWorkflowRunExecutesInWorkingTree is the contract: a local run executes in the
// job's container against this checkout, ignores what a push would use to decide
// where and whether to run, and says plainly what it did not publish.
func TestWorkflowHelp(t *testing.T) {
	stdout := captureStdout(t, func() error {
		return cmdWorkflow([]string{"--help"})
	})
	if !strings.Contains(stdout, "run") || !strings.Contains(stdout, "without a server") {
		t.Fatalf("help does not describe a local run:\n%s", stdout)
	}
}

func TestWorkflowRunExecutesInWorkingTree(t *testing.T) {
	fakeRuntime(t)
	t.Setenv("CI", "false")
	t.Setenv("VOLE_CI", "false")

	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
on:
  push:
    branches: [never-runs]
jobs:
  test:
    runs-on: [some-other-machine]
    artifacts:
      - path: built.txt
    pages:
      path: site/
    image-file: verify
    guest: linux-amd64
    steps:
      - name: first
        run: |
          printf '%s|%s' "$CI" "$VOLE_CI" > env.txt
          printf 'built\n' > built.txt
      - name: second
        run: printf 'second\n' > second.txt
`)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}

	if got := readTestFile(t, filepath.Join(root, "env.txt")); got != "true|1" {
		t.Fatalf("step environment = %q, want true|1", got)
	}
	if got := readTestFile(t, filepath.Join(root, "built.txt")); got != "built\n" {
		t.Fatalf("built.txt = %q", got)
	}
	if got := readTestFile(t, filepath.Join(root, "second.txt")); got != "second\n" {
		t.Fatalf("second.txt = %q", got)
	}
	for _, want := range []string{
		"=== .vole/workflows/ci.yaml · test",
		"--- first",
		"--- second",
		"note: a local run does not publish artifacts",
		"note: a local run does not deploy the site",
		"ok: 1 job(s)",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("output does not mention %q:\n%s", want, stderr)
		}
	}
}

func TestWorkflowRunSelectsJobsAndWorkflows(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		files map[string]bool
	}{
		{
			name:  "all jobs",
			args:  []string{"run"},
			files: map[string]bool{"one.txt": true, "two.txt": true, "ship.txt": true},
		},
		{
			name:  "named workflow",
			args:  []string{"run", "ci"},
			files: map[string]bool{"one.txt": true, "two.txt": true, "ship.txt": false},
		},
		{
			name:  "named workflow with extension",
			args:  []string{"run", "ci.yaml"},
			files: map[string]bool{"one.txt": true, "two.txt": true, "ship.txt": false},
		},
		{
			name:  "job in every workflow",
			args:  []string{"run", "--job", "one"},
			files: map[string]bool{"one.txt": true, "two.txt": false, "ship.txt": false},
		},
		{
			name:  "job in one workflow",
			args:  []string{"run", "release.yaml", "-j", "ship"},
			files: map[string]bool{"one.txt": false, "two.txt": false, "ship.txt": true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeRuntime(t)
			root := selectionFixture(t)
			args := append(append([]string{}, tc.args...), "--dir", root, "--guest", "linux-amd64")
			stderr, err := captureStderrErr(t, func() error {
				return cmdWorkflow(args)
			})
			if err != nil {
				t.Fatalf("run: %v\n%s", err, stderr)
			}
			for name, want := range tc.files {
				if got := fileExists(filepath.Join(root, name)); got != want {
					t.Fatalf("%s exists = %v, want %v\n%s", name, got, want, stderr)
				}
			}
		})
	}
}

// TestWorkflowRunDoesNotRunAWorkflowTwice: naming a workflow twice is still one
// selection, not two runs of the same jobs.
func TestWorkflowRunDoesNotRunAWorkflowTwice(t *testing.T) {
	fakeRuntime(t)
	root := selectionFixture(t)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "ci", "ci"})
	})
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}
	if n := strings.Count(stderr, "=== .vole/workflows/ci.yaml · one\n"); n != 1 {
		t.Fatalf("job one ran %d times:\n%s", n, stderr)
	}
}

func TestWorkflowRunStopsWithStepStatus(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  fail:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: first
        run: printf 'before\n' > before.txt
      - name: stop
        run: exit 7
      - name: never
        run: printf 'after\n' > after.txt
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatalf("a failing step did not fail the command:\n%s", stderr)
	}
	var ec interface{ ExitCode() int }
	if !errors.As(err, &ec) || ec.ExitCode() != 7 {
		t.Fatalf("error = %v, want exit status 7", err)
	}
	if !strings.Contains(stderr, `step "stop" exited 7`) {
		t.Fatalf("output does not name the failing step:\n%s", stderr)
	}
	if fileExists(filepath.Join(root, "after.txt")) {
		t.Fatal("a step after the failure ran")
	}
}

func TestWorkflowRunTimesOutAStep(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  slow:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: wait
        run: sleep 10
        timeout: 100ms
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatalf("a timed-out step did not fail the command:\n%s", stderr)
	}
	var ec interface{ ExitCode() int }
	if !errors.As(err, &ec) || ec.ExitCode() != 1 {
		t.Fatalf("error = %v, want exit status 1", err)
	}
	if !strings.Contains(stderr, `step "wait" timed out after 100ms`) {
		t.Fatalf("output does not mention the timeout:\n%s", stderr)
	}
}

// TestWorkflowRunSharesAJobBudget: a job's `timeout:` is the clock its steps share,
// so a step that declares no timeout of its own inherits it. Without the budget this
// step would fall back to the ten-minute default and the run would pass.
func TestWorkflowRunSharesAJobBudget(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  slow:
    image-file: verify
    guest: linux-amd64
    timeout: 300ms
    steps:
      - name: wait
        run: sleep 5
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatalf("a job that spent its budget did not fail the command:\n%s", stderr)
	}
	var ec interface{ ExitCode() int }
	if !errors.As(err, &ec) || ec.ExitCode() != 1 {
		t.Fatalf("error = %v, want exit status 1", err)
	}
	// The step gets what is left of the job budget, not exactly the budget: CI
	// load can consume a few milliseconds before the limit is computed. Checking
	// the bound rather than the exact string keeps the assertion about the budget.
	m := regexp.MustCompile(`step "wait" timed out after ([0-9.]+(?:ns|us|µs|ms|s|m|h))`).
		FindStringSubmatch(stderr)
	if m == nil {
		t.Fatalf("output does not report the step timeout:\n%s", stderr)
	}
	limit, parseErr := time.ParseDuration(m[1])
	if parseErr != nil || limit <= 0 || limit > 300*time.Millisecond {
		t.Fatalf("step timeout = %q, want the job's remaining 300ms budget:\n%s", m[1], stderr)
	}
}

// A job budget is shared, not per step: the second step gets what the first left,
// and a job whose budget is spent before a step stops instead of running on the
// step's own default.
func TestWorkflowRunStopsWhenTheJobBudgetIsSpent(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  slow:
    image-file: verify
    guest: linux-amd64
    timeout: 300ms
    steps:
      - name: wait
        run: sleep 5
      - name: unreachable
        run: printf 'ran\n' > ran.txt
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatalf("a job that spent its budget did not fail the command:\n%s", stderr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "ran.txt")); statErr == nil {
		t.Fatal("a step ran after the job's budget was spent")
	}
}

func TestWorkflowRunUnknownSelection(t *testing.T) {
	root := selectionFixture(t)

	// A job name belongs after --job, not in the workflow position.
	_, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "one"})
	})
	if !isUsageErr(err) {
		t.Fatalf("error = %v, want a usage error", err)
	}
	for _, want := range []string{"no workflow matches", "ci.yaml", "release.yaml", "--job"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error does not mention %q: %v", want, err)
		}
	}
	if fileExists(filepath.Join(root, "one.txt")) {
		t.Fatal("a job name used as a workflow ran something")
	}

	_, err = captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "ci", "--job", "nope"})
	})
	if !isUsageErr(err) {
		t.Fatalf("error = %v, want a usage error", err)
	}
	for _, want := range []string{"no job matches", "one", "two"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error does not mention %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "ship") {
		t.Fatalf("the job error lists a job from an unselected workflow: %v", err)
	}
}

func TestWorkflowRunWithNoWorkflows(t *testing.T) {
	root := t.TempDir()
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err != nil {
		t.Fatalf("run in a tree with no workflows: %v", err)
	}
	if !strings.Contains(stderr, "no workflows in") {
		t.Fatalf("output does not say there was nothing to run:\n%s", stderr)
	}
}

func TestWorkflowRunRejectsAnInvalidWorkflow(t *testing.T) {
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", "version: 1\njobs: {}\n")
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil || !strings.Contains(err.Error(), "problem(s)") {
		t.Fatalf("error = %v, want a validation failure", err)
	}
	if !strings.Contains(stderr, "at least one job") {
		t.Fatalf("the validator's message was not shown:\n%s", stderr)
	}
}

// TestWorkflowRunUsesTheJobImage: the steps run in the local image the workflow
// names, and the working tree is what they write to. The image comes from a
// self-contained PacaFile built on this host by Paca; no OCI registry, Docker,
// or Podman is in the path.
func TestWorkflowRunUsesTheJobImage(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  image:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: prove the image
        run: printf 'from-image\n' > inside.txt
`)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}
	if got := readTestFile(t, filepath.Join(root, "inside.txt")); got != "from-image\n" {
		t.Fatalf("inside.txt = %q; the step did not write through the working tree", got)
	}
}

// TestWorkflowRunRefusesAnOCIImage: a workflow image is a Paca image, and the
// refusal happens before Paca, a registry, or a step is touched. This is the
// path a repository takes when it migrates from an OCI reference.
func TestWorkflowRunRefusesAnOCIImage(t *testing.T) {
	state := fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  image:
    image: golang:1.27-bookworm
    guest: linux-amd64
    steps:
      - run: go version
`)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatal("an OCI image was accepted")
	}
	if !strings.Contains(stderr, "image was removed") {
		t.Fatalf("the migration message was not shown:\n%s", stderr)
	}
	if calls := runtimeCalls(t, state); calls != "" {
		t.Fatalf("Paca ran for a refused image:\n%s", calls)
	}
}

// TestWorkflowRunNeedsPaca: there is no host mode, so a machine with no Paca is
// told what to install instead of having a step fail for an unrelated reason.
func TestWorkflowRunNeedsPaca(t *testing.T) {
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  image:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: printf 'never\n' > never.txt
`)

	// An empty PATH has no paca to find.
	t.Setenv("PATH", t.TempDir())
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatalf("a missing runtime did not fail the run:\n%s", stderr)
	}
	if !strings.Contains(err.Error(), "paca") {
		t.Fatalf("error does not name Paca: %v", err)
	}
	if fileExists(filepath.Join(root, "never.txt")) {
		t.Fatal("a step ran without a runtime")
	}
}

// TestWorkflowRunUsesAJobCache: a local run reuses the same cache layout as a
// runner, so the second run of a job is as fast here as it is there.
func TestWorkflowRunUsesAJobCache(t *testing.T) {
	state := fakeRuntime(t)
	cacheHome := cacheRoot(t)

	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  cached:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: printf 'ok\n' > out.txt
`)
	if _, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	}); err != nil {
		t.Fatalf("run: %v", err)
	}

	name := fmt.Sprintf("vole-workflow-run-%d-cached", os.Getpid())
	// The runner mounts the directory and sets nothing: whether a cache is used is
	// the job's decision, made by pointing its own variables at /cache.
	env := readTestFile(t, filepath.Join(state, "env."+name))
	if strings.Contains(env, "GOCACHE=") || strings.Contains(env, "GOMODCACHE=") {
		t.Fatalf("the runner chose a cache variable for the job:\n%s", env)
	}
	calls := runtimeCalls(t, state)
	if !strings.Contains(calls, ":cache:/cache") {
		t.Fatalf("the cache was not mounted:\n%s", calls)
	}

	// The namespace lives under the user cache directory, not beside the checkout.
	matches, err := filepath.Glob(filepath.Join(cacheHome, "vole", "workflows", "*", "local", "*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("cache namespaces = %v, %v; want one under the user cache directory", matches, err)
	}
}

// TestWorkflowRunCanDisableTheCache: --no-cache still mounts the directory, because
// an image that points at /cache must work, but nothing survives the job.
func TestWorkflowRunCanDisableTheCache(t *testing.T) {
	state := fakeRuntime(t)
	cacheHome := cacheRoot(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  cold:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: printf 'ok\n' > out.txt
`)
	if _, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--no-cache", "--dir", root, "--guest", "linux-amd64"})
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if calls := runtimeCalls(t, state); !strings.Contains(calls, ":cache:/cache") {
		t.Fatalf("the cache directory was not mounted, so an image pointing at /cache would fail:\n%s", calls)
	}
	if matches, _ := filepath.Glob(filepath.Join(cacheHome, "vole", "workflows", "*", "local", "*")); len(matches) != 0 {
		t.Fatalf("a --no-cache run left state behind: %v", matches)
	}
}

// TestWorkflowRunPassesTheJobEnvironment: the job's env reaches the container, which
// is how a local run opts in to the same /cache a runner mounts.
func TestWorkflowRunPassesTheJobEnvironment(t *testing.T) {
	state := fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  env:
    image-file: verify
    guest: linux-amd64
    env:
      GOCACHE: /cache/go-build
      PROBE: hello
    steps:
      - run: printf 'ok\n' > out.txt
`)
	if _, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	name := fmt.Sprintf("vole-workflow-run-%d-env", os.Getpid())
	env := readTestFile(t, filepath.Join(state, "env."+name))
	for _, want := range []string{"GOCACHE=/cache/go-build", "PROBE=hello"} {
		if !strings.Contains(env, want) {
			t.Fatalf("step environment does not contain %q:\n%s", want, env)
		}
	}
}

// TestWorkflowRunAppliesTheJobsNetwork: the job decides the isolation, so a local run
// gives a job exactly what it asked for rather than what the command line would have
// given it. A job that asks for none gets none even though a local run defaults to
// bridge; a job that asks for bridge is refused when the run was started without one,
// because a local run that silently has less than CI does is the difference this
// command exists to remove.
func TestWorkflowRunAppliesTheJobsNetwork(t *testing.T) {
	state := fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  closed:
    image-file: verify
    guest: linux-amd64
    network: none
    steps:
      - run: printf 'ok\n' > closed.txt
  open:
    image-file: verify
    guest: linux-amd64
    network: bridge
    steps:
      - run: printf 'ok\n' > open.txt
`)
	if _, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	// Paca's Linux guest calls its NAT device nat; bridge is the macOS name.
	for job, want := range map[string]string{"closed": "none", "open": "nat"} {
		name := fmt.Sprintf("vole-workflow-run-%d-%s", os.Getpid(), job)
		if got := strings.TrimSpace(readTestFile(t, filepath.Join(state, "network."+name))); got != want {
			t.Fatalf("%s ran with network %q, want %q", job, got, want)
		}
	}

	// The same workflow on a run that cannot provide a bridge: the job that asks for
	// one stops the run with a message that says what to do about it.
	_, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "--network", "none"})
	})
	if err == nil {
		t.Fatal("a bridge job ran on a local run started with --network none")
	}
	if !strings.Contains(err.Error(), "network: bridge") {
		t.Fatalf("error = %q, want it to name the network request", err)
	}
}

// TestWorkflowRunBuildsAnImageFile: an image-file job is built and cached by
// digest the way a runner builds it, from its own PacaFile on this host.
func TestWorkflowRunBuildsAnImageFile(t *testing.T) {
	state := fakeRuntime(t)
	root := t.TempDir()
	writeImageFile(t, root, "go.yaml", `name: go
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - run: echo hello
image:
  env:
    CGO_ENABLED: "0"
`)
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  build:
    image-file: go
    guest: linux-amd64
    steps:
      - run: printf 'built\n' > built.txt
`)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}
	calls := runtimeCalls(t, state)
	if !strings.Contains(calls, "build vole-image-") {
		t.Fatalf("the definition was not built:\n%s", calls)
	}
	if strings.Contains(calls, "import vole-image-") || strings.Contains(calls, "pull vole-paca-") {
		t.Fatalf("the definition used a stored image path:\n%s", calls)
	}
	if got := readTestFile(t, filepath.Join(root, "built.txt")); got != "built\n" {
		t.Fatalf("built.txt = %q", got)
	}
}

// TestWorkflowRunRefusesServices: service containers were a container-runtime
// feature. A Paca VM has no sidecar to start one in, so the workflow is refused at
// validation, before an image is prepared or a guest is created.
func TestWorkflowRunRefusesServices(t *testing.T) {
	state := fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    network: bridge
    services:
      db:
        image-file: verify
    steps:
      - run: printf 'never\n' > ran.txt
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil || !strings.Contains(stderr, "services are not supported") {
		t.Fatalf("error = %v, want the service refusal\n%s", err, stderr)
	}
	if fileExists(filepath.Join(root, "ran.txt")) {
		t.Fatal("a step ran in a job whose services cannot start")
	}
	if calls := runtimeCalls(t, state); strings.Contains(calls, "create ") {
		t.Fatalf("a VM was created before the service refusal:\n%s", calls)
	}
}

// A local run is the run CI performs, so a job for another guest is refused with
// the pair it wanted and the pair this run offers. The image is not built: building
// the wrong guest would only be a slower way to learn the same thing.
func TestWorkflowRunRefusesAJobForAnotherGuest(t *testing.T) {
	state := fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  mac:
    guest: macos-arm64
    image-file: verify
    steps:
      - run: echo never
`)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatal("a macOS job ran in a linux/amd64 local run")
	}
	if !strings.Contains(stderr, "macos/arm64") || !strings.Contains(stderr, "linux/amd64") {
		t.Fatalf("the refusal does not name both pairs: %v\n%s", err, stderr)
	}
	if calls := runtimeCalls(t, state); calls != "" {
		t.Fatalf("Paca was called for a refused guest:\n%s", calls)
	}
}

// The host is not a wildcard, but --guest is a deliberate
// override for an operator who knows what this machine can boot. The override does
// not replace the image contract: an image whose own guest disagrees is still
// refused before a VM starts.
func TestWorkflowRunOverrideStillChecksTheImage(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  mac:
    guest: macos-arm64
    image-file: verify
    steps:
      - run: printf 'ok\n' > ran.txt
`)
	writeImageFile(t, root, "verify.yaml", `name: verify
bootstrap: macos-27.3.1-arm64
resources:
  disk: 64GiB
build:
  shell: /bin/sh -c
  steps:
    - run: true
`)

	_, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "macos-arm64"})
	})
	if err == nil {
		t.Fatal("a linux/amd64 image ran a macos/arm64 job")
	}
	if !strings.Contains(err.Error(), "boots linux/amd64") || !strings.Contains(err.Error(), "asks for macos/arm64") {
		t.Fatalf("the refusal does not name the image guest and the job pair: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "ran.txt")); statErr == nil {
		t.Fatal("the refused job ran a step")
	}
}

// A local run has no server-side pinned artifact manifest, so a job that declares
// an input is refused with a clear message instead of running with the path empty.
func TestWorkflowRunRefusesArtifactInputs(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "handoff.yaml", `version: 1
on:
  workflow-run:
jobs:
  publish:
    image-file: verify
    guest: linux-amd64
    inputs:
      - artifact: binary
        from: run
        path: tools/tool
    steps:
      - run: tools/tool
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64"})
	})
	if err == nil {
		t.Fatal("a local run accepted a job with pinned artifact inputs")
	}
	if !strings.Contains(err.Error(), "declares artifact inputs") {
		t.Fatalf("error = %v\nstderr=%s", err, stderr)
	}
}

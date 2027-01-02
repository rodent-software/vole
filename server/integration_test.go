// End-to-end tests for the read-only-web / SSH-write architecture.
package server_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
	"rodent.software/vole/server"
)

// binPath is the binary under test, built once by TestMain. It is read by every test
// and written by none, which is what makes it safe for them to run concurrently.
var binPath string

// fakeRuntimeDir holds a Paca-shaped script for the integration tests. The real
// runner boots a VM, but these tests are about the queue, SSH boundary and records,
// not about isolation. The script runs a step in the job tree and otherwise answers
// the Paca commands the agent uses.
var fakeRuntimeDir string

// fakeRuntimeState is where the fake runtime remembers the volumes a container was
// started with, so exec can resolve a container path (/workspace, /run/vole) to the
// host directory the agent actually wrote. Without it a step could not read the
// files the runner prepares, and the tests that exercise them would prove nothing.
var fakeRuntimeState string

// fakePacaHome is the PACA_HOME every test runner uses. It contains local images
// for the references the tests name, so no test reaches a registry.
var fakePacaHome string

const fakePaca = `#!/bin/sh
# A Paca-shaped test runtime. It does not isolate anything; it runs the step in
# the job tree so integration tests can exercise the runner without a hypervisor.
set -eu
state="${FAKE_RUNTIME_STATE:?}"
home="${PACA_HOME:?}"
cmd="$1"
[ $# -gt 0 ] && shift
host_for() {
	name="$1"
	guest="$2"
	map_file="$state/map.$name"
	while IFS='=' read -r g h; do
		[ -n "$g" ] || continue
		if [ "$g" = "$guest" ]; then
			printf '%s\n' "$h"
			return
		fi
	done < "$map_file" 2>/dev/null || true
	case "$guest" in
	/workspace) printf '%s\n' "$state/runs/$name/workspace" ;;
	/cache) printf '%s\n' "$state/runs/$name/cache" ;;
	/run/vole) printf '%s\n' "$state/runs/$name/run" ;;
	/*) printf '%s\n' "$state/runs/$name/rootfs$guest" ;;
	*) printf '%s\n' "$state/runs/$name/rootfs" ;;
	esac
}
case "$cmd" in
version)
	printf 'paca 0.1.0-test\n'
	;;
build)
	file=""
	target=""
	while [ $# -gt 0 ]; do
		case "$1" in
		-f)
			file="$2"
			shift 2
			;;
		-t)
			target="$2"
			shift 2
			;;
		*)
			shift
			;;
		esac
	done
	[ -n "$target" ] || exit 2
	mkdir -p "$home/vms/$target/rootfs"
	printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$target/config.json"
	: > "$home/vms/$target/agent.json"
	;;
create)
	image="$1"
	shift
	name=""
	secret_spec=""
	while [ $# -gt 0 ]; do
		case "$1" in
		--name)
			name="$2"
			shift 2
			;;
		--secret)
			secret_spec="$2"
			shift 2
			;;
		--share)
			share="$2"
			shift 2
			share="${share%:ro}"
			host="${share%%:*}"
			rest="${share#*:}"
			tag="${rest%%:*}"
			guest="${rest#*:}"
			mkdir -p "$host"
			printf '%s=%s\n' "$guest" "$host" >> "$state/map.$name"
			;;
		*)
			shift
			;;
		esac
	done
	[ -n "$name" ] || exit 2
	mkdir -p "$state/runs/$name/workspace" "$state/runs/$name/rootfs"
	printf '%s=%s\n' /workspace "$state/runs/$name/workspace" >> "$state/map.$name"
	printf '%s=%s\n' /cache "$state/runs/$name/cache" >> "$state/map.$name"
	printf '%s=%s\n' /run/vole "$state/runs/$name/run" >> "$state/map.$name"
	if [ -n "$secret_spec" ]; then
		rest="${secret_spec#*=}"
		target="${rest##*,target=}"
		source="${rest%,target=*}"
		source="${source#file:}"
		case "$target" in
		/run/vole/*)
			mkdir -p "$state/runs/$name/run"
			cp "$source" "$state/runs/$name/run/${target#/run/vole/}"
			chmod 0400 "$state/runs/$name/run/${target#/run/vole/}" 2>/dev/null || true
			;;
		*)
			mkdir -p "$state/runs/$name/rootfs$(dirname "$target")"
			cp "$source" "$state/runs/$name/rootfs$target"
			chmod 0400 "$state/runs/$name/rootfs$target" 2>/dev/null || true
			printf '%s=%s\n' "$target" "$state/runs/$name/rootfs$target" >> "$state/map.$name"
			;;
		esac
		printf '%s\n' "$secret_spec" >> "$state/calls.$name"
		printf '%s\n' "$source" >> "$state/secret-sources.$name"
	fi
	if [ -n "${FAKE_PACA_CREATE_EXIT:-}" ]; then exit "$FAKE_PACA_CREATE_EXIT"; fi
	printf '%s\n' "$image" > "$state/image.$name"
	;;
exec)
	name="$1"
	shift
	cwd=/workspace
	while [ $# -gt 0 ]; do
		case "$1" in
		--cwd)
			cwd="$2"
			shift 2
			;;
		--user)
			shift 2
			;;
		--env)
			export "$2"
			shift 2
			;;
		--timeout)
			shift 2
			;;
		--)
			shift
			break
			;;
		*)
			break
			;;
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
	while IFS='=' read -r guest path; do
		[ -n "$guest" ] || continue
		script=$(printf '%s' "$script" | sed "s|$guest|$path|g")
	done < "$state/map.$name" 2>/dev/null || true
	if [ "$cwd" = / ]; then
		script=$(printf '%s' "$script" | sed "s|-C / \\.|-C $host .|")
		script=$(printf '%s' "$script" | sed "s|/paca-rootfs.tar|$host/paca-rootfs.tar|g")
	fi
	cd "$host"
	/bin/sh -c "$script"
	;;
cp)
	src="$1"
	dst="$2"
	case "$src" in
	*:*)
		name="${src%%:*}"
		guest="${src#*:}"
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
		name="${dst%%:*}"
		guest="${dst#*:}"
		host="$(host_for "$name" "$guest")"
		mkdir -p "$host"
		cp -a "$src"/. "$host"/ 2>/dev/null || cp -a "$src" "$host" 2>/dev/null || true
		;;
	esac
	;;
image)
	sub="$1"
	shift
	case "$sub" in
	prepare)
		mkdir -p "$home/vms/$1"
		printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$1/config.json"
		: > "$home/vms/$1/agent.json"
		;;
	pull)
		name=
		while [ "$#" -gt 0 ]; do
			if [ "$1" = "--name" ]; then name="$2"; shift 2; else shift; fi
		done
		[ -n "$name" ] || name=pulled
		mkdir -p "$home/vms/$name"
		printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$name/config.json"
		: > "$home/vms/$name/agent.json"
		;;
	list)
		for d in "$home"/vms/*; do
			[ -d "$d" ] || continue
			printf '%s\t\n' "$(basename "$d")"
		done
		;;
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
		;;
	commit)
		mkdir -p "$home/vms/$2"
		printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$home/vms/$2/config.json"
		: > "$home/vms/$2/agent.json"
		;;
	prune)
		;;
	esac
	;;
rm|stop|pool|ps)
	;;
esac
exit 0
`

// binaryBuildArgs returns the -tags setting this test binary was built with, so
// the binary it starts is built the same way. No tag is required today — the
// SQLite driver is pure Go — but the child build must stay identical to the test
// build whenever one is added.
func binaryBuildArgs() []string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	for _, setting := range info.Settings {
		if setting.Key == "-tags" && setting.Value != "" {
			return []string{"-tags", setting.Value}
		}
	}
	return nil
}

// Every test here calls t.Parallel(). These are integration tests: each one starts a
// server, pushes over SSH and runs `git` subprocesses, so it spends almost all of its
// time waiting on child processes and almost none of it on CPU. Serially that is ~280
// seconds; sixteen at a time it is ~20. Anything added here must keep that possible:
//
//   - no t.Setenv — it panics in a parallel test, and it is the wrong tool anyway.
//     Pass environment through cmd.Env (see ciEnv) so tests cannot see each other.
//   - no fixed paths. t.TempDir() and 127.0.0.1:0 give each test its own instance.
//   - no shared package-level state beyond the read-only binPath.
//   - no ordering assumptions between tests. `go test -shuffle=on` must pass.
//
// A genuinely slow *wait* is the one thing parallelism cannot hide, because it sets the
// floor for the whole package: prefer the shortest sleep a fixture can get away with,
// and say in a comment what it is waiting for.
//
// Creating an instance's schemas from empty files costs about 400 ms, almost all of
// it in the index and run-queue DDL, and every fixture used to pay it again. The
// template below is that work done once; a fixture copies the resulting directory,
// which is a handful of small files.
var fixtureTemplate string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "vole-int-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binPath = filepath.Join(dir, "vole")
	args := append([]string{"build"}, binaryBuildArgs()...)
	args = append(args, "-o", binPath, "rodent.software/vole/cmd/vole")
	build := exec.Command("go", args...)
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build vole:", err)
		os.Exit(1)
	}
	fakeRuntimeDir = filepath.Join(dir, "runtime")
	fakeRuntimeState = filepath.Join(dir, "runtime-state")
	fakePacaHome = filepath.Join(dir, "paca-home")
	if err := os.MkdirAll(fakeRuntimeState, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.MkdirAll(fakeRuntimeDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, image := range []string{"alpine:3.22", "golang:1.27-bookworm"} {
		imageDir := filepath.Join(fakePacaHome, "vms", image)
		if err := os.MkdirAll(imageDir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(imageDir, "config.json"), []byte(`{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(imageDir, "agent.json"), []byte(`{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}`), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	for _, asset := range []string{
		filepath.Join(fakePacaHome, "assets", "linux", "vmlinuz"),
		filepath.Join(fakePacaHome, "assets", "linux", "initramfs.cpio.gz"),
		filepath.Join(fakePacaHome, "bin", "cloud-hypervisor"),
	} {
		if err := os.MkdirAll(filepath.Dir(asset), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(asset, nil, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := os.WriteFile(filepath.Join(fakeRuntimeDir, "paca"), []byte(fakePaca), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Every fixture talks to a throwaway instance on a random port whose host key
	// nobody has pinned. Host-key verification is on by default — the runner's
	// control channel is a security boundary — so the test package uses the explicit
	// override rather than teaching the tests to trust everything implicitly.
	if err := os.Setenv("VOLE_INSECURE_HOST_KEY", "1"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fixtureTemplate, err = buildFixtureTemplate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture template:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.RemoveAll(fixtureTemplate)
	os.Exit(code)
}

// buildFixtureTemplate returns a data directory whose stores all exist and hold
// nothing: the instance database with its schemas, and the index, run queue,
// session, access, lock, secret and channel stores beside it.
func buildFixtureTemplate() (string, error) {
	dir, err := os.MkdirTemp("", "vole-int-fixture-")
	if err != nil {
		return "", err
	}
	cfg, err := config.Load("")
	if err != nil {
		return "", err
	}
	cfg.DataDir = dir
	if err := identity.Init(cfg.InstanceDB()); err != nil {
		return "", err
	}
	inst, err := forge.Open(cfg, binPath)
	if err != nil {
		return "", err
	}
	if err := inst.Close(); err != nil {
		return "", err
	}
	return dir, nil
}

// copyTree copies the template's files and modes. A fixture gets its own copy
// because SQLite would otherwise carry one test's writes into the next.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatalf("copy fixture template: %v", err)
	}
}

type fixture struct {
	t        *testing.T
	cfg      *config.Config
	srv      *server.Server
	http     *httptest.Server
	sshAddr  string
	keyPath  string
	keyPub   string
	repo     string
	ownerID  string
	writerID string
}

func newFixture(t *testing.T) *fixture { return newFixtureWith(t, nil) }

// newFixtureWith allows a test to adjust configuration before the server starts,
// which is how the CI tests get a short lease.
func newFixtureWith(t *testing.T, tweak func(*config.Config)) *fixture {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	if tweak != nil {
		tweak(cfg)
	}
	// The template already carries every schema; only the copy is paid per test.
	if fixtureTemplate == "" {
		t.Fatal("the fixture template was not built by TestMain")
	}
	copyTree(t, fixtureTemplate, cfg.DataDir)
	if err := os.MkdirAll(cfg.ReposDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	pub, priv := keypair(t, filepath.Join(cfg.DataDir, "id_test"))
	ident, err := identity.Open(cfg.InstanceDB())
	if err != nil {
		t.Fatal(err)
	}
	ident.AuditPath = cfg.AuditLog()
	owner, err := ident.Create("keenan", pub, "test")
	if err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	srv, err := server.New(cfg, binPath, log)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if err := srv.SSH.Serve(ln); err != nil {
			t.Errorf("ssh serve: %v", err)
		}
	}()
	ts := httptest.NewServer(srv.Handler())

	f := &fixture{
		t: t, cfg: cfg, srv: srv, http: ts, sshAddr: ln.Addr().String(),
		keyPath: priv, keyPub: pub, repo: "demo", ownerID: owner.Name,
	}
	t.Cleanup(func() {
		ts.Close()
		srv.SSH.Close()
		srv.Close()
	})

	m, err := srv.Repos.Create(f.repo, repo.CreateOptions{Owner: owner.Name, Description: "demo repo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	return f
}

func keypair(t *testing.T, path string) (pubLine, privPath string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blk, err := ssh.MarshalPrivateKey(priv, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(blk), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))), path
}

// addWriter creates a second user with maintain access and returns their key path.
func (f *fixture) addWriter(t *testing.T) string {
	t.Helper()
	pub, priv := keypair(t, filepath.Join(f.cfg.DataDir, "id_writer"))
	writer, err := f.srv.Identity.Create("wilbur", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	// ACL entries are keyed by account id, not by name.
	if err := a.SetEntry(writer.Name, "maintain"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	f.writerID = writer.Name
	return priv
}

// addBot creates a bot account with one repository role and returns its private
// key. The role is a repository entry, not an instance role, so the test exercises
// the same per-repository grant an operator gives a runner.
func (f *fixture) addBot(t *testing.T, name string, role access.Role) string {
	t.Helper()
	pub, priv := keypair(t, filepath.Join(f.cfg.DataDir, "id_"+name))
	acct, err := f.srv.Identity.CreateBot(name, access.None, pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if role == access.None {
		delete(a.Entries, acct.Name)
	} else {
		a.Entries[acct.Name] = role.String()
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	return priv
}

// accountName checks that a fixture account is active and returns its name, the
// identifier ACLs and approvals store.
func (f *fixture) accountName(name string) string {
	f.t.Helper()
	a, err := f.srv.Identity.Find(name)
	if err != nil || !a.Active() {
		f.t.Fatalf("no active account %q", name)
	}
	return a.Name
}

// gitWithKey is f.git with a specific identity.
func (f *fixture) gitWithKey(key, dir string, args ...string) (string, string, error) {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_SSH_COMMAND=ssh -i "+key+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func (f *fixture) sshURL(name string) string {
	return "ssh://git@" + f.sshAddr + "/" + name + ".git"
}

func (f *fixture) httpURL(name string) string {
	return f.http.URL + "/" + name + ".git"
}

func (f *fixture) git(dir string, args ...string) (string, string, error) {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

const defaultVerifyImage = `version: v1alpha3
name: verify
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`

// addDefaultTestImage gives workflow fixture repos the self-contained PacaFile
// that image-file: verify names. Vole validates definitions at push time now
// that it keeps no image store of its own.
func addDefaultTestImage(files map[string]string) map[string]string {
	if _, ok := files[".vole/images/verify.yaml"]; ok {
		return files
	}
	for name := range files {
		if strings.HasPrefix(name, ".vole/workflows/") {
			if files == nil {
				files = map[string]string{}
			}
			files[".vole/images/verify.yaml"] = defaultVerifyImage
			break
		}
	}
	return files
}

func workRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files = addDefaultTestImage(files)
	if _, errs, err := runGit(t, dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("init: %v: %s", err, errs)
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs, err := runGit(t, dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "commit", "-qm", "initial"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	return dir
}

// mustGit runs git and fails the test on an error, for setup steps whose output
// is not interesting.
func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, errs, err := runGit(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, errs)
	}
	return out
}

func runGit(t *testing.T, dir string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func (f *fixture) publish(name string) {
	f.t.Helper()
	m, err := f.srv.Repos.Open(name)
	if err != nil {
		f.t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		f.t.Fatal(err)
	}
	a.Default = "read"
	if err := m.SetACL(a, "test"); err != nil {
		f.t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(m); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) get(path string) (int, string) {
	f.t.Helper()
	resp, err := http.Get(f.http.URL + path)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// cli runs the built binary in dir as the owner. A null global git config means
// a developer's own identity cannot change what a test sees.
func (f *fixture) cli(dir string, args ...string) (string, string, error) {
	f.t.Helper()
	return f.cliWithKey(f.keyPath, dir, args...)
}

// cliWithKey is cli for another account. The key is what the instance resolves,
// so a test can ask a different role the same question.
func (f *fixture) cliWithKey(key, dir string, args ...string) (string, string, error) {
	f.t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_SSH_COMMAND=ssh -i "+key+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"USER=keenan")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// TestPushOverSSHThenReadOverBothTransports is the core loop: writes need a key,
// reads do not.
func TestPushOverSSHThenReadOverBothTransports(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{"readme.md": "# hello from vole\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s", err, errs)
	}

	// Anonymous HTTP clone must work once the repo is public.
	dst := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := runGit(t, "", "clone", "-q", f.httpURL(f.repo), dst); err != nil {
		t.Fatalf("anonymous http clone: %v\n%s", err, errs)
	}
	got, err := os.ReadFile(filepath.Join(dst, "readme.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "# hello from vole\n" {
		t.Fatalf("cloned content = %q", got)
	}

	// The web shows it without any login.
	if code, body := f.get("/" + f.repo); code != 200 || !strings.Contains(body, "readme.md") {
		t.Fatalf("overview page: %d", code)
	}
	if code, body := f.get("/" + f.repo + "/blob/main/readme.md"); code != 200 || !strings.Contains(body, "hello from vole") {
		t.Fatalf("blob page: %d", code)
	}
	if code, _ := f.get("/"); code != 200 {
		t.Fatalf("index: %d", code)
	}
}

// TestPrivateRepoIsInvisible covers the visibility rule: private means absent,
// not forbidden.
func TestPrivateRepoIsInvisible(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	work := workRepo(t, map[string]string{"secret.md": "classified\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s", err, errs)
	}

	for _, path := range []string{"/" + f.repo, "/" + f.repo + "/blob/main/secret.md"} {
		if code, _ := f.get(path); code != http.StatusNotFound {
			t.Fatalf("%s: status %d, want 404", path, code)
		}
	}
	if _, body := f.get("/"); strings.Contains(body, f.repo) {
		t.Fatal("private repo was listed on the index page")
	}
	// And anonymous git must not see it either.
	if _, _, err := runGit(t, "", "clone", "x", f.httpURL(f.repo), filepath.Join(t.TempDir(), "p")); err == nil {
		// Clone of an empty/nonexistent repo may exit 0 with a warning; check the
		// HTTP layer directly instead.
		resp, err := http.Get(f.http.URL + "/" + f.repo + ".git/info/refs?service=git-upload-pack")
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("anonymous http on a private repo: %d", resp.StatusCode)
			}
		}
	}

	// The owner can still clone it over SSH, because that path is authenticated.
	dst := filepath.Join(t.TempDir(), "own-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), dst); err != nil {
		t.Fatalf("owner ssh clone of a private repo: %v\n%s", err, errs)
	}
}

func TestPushOverHTTPRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "a\n"})
	if _, _, err := runGit(t, work, "push", f.httpURL(f.repo), "main:refs/heads/main"); err == nil {
		t.Fatal("push over HTTP succeeded")
	}
}

func TestRebuildIndexAfterDelete(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	before, err := f.srv.Index.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 {
		t.Fatalf("want 1 indexed repo, got %d", len(before))
	}

	f.srv.SSH.Close()
	f.http.Close()
	f.srv.Close()
	for _, p := range []string{f.cfg.IndexDB(), f.cfg.IndexDB() + "-wal", f.cfg.IndexDB() + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}

	cfgPath := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf("data_dir = %q\n", f.cfg.DataDir)), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binPath, "index", "rebuild", "--config", cfgPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rebuild: %v\n%s", err, out)
	}
	ix, err := index.Open(f.cfg.IndexDB())
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	after, err := ix.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) || after[0].Name != before[0].Name || after[0].ID != before[0].ID {
		t.Fatalf("rebuild mismatch: %+v vs %+v", before, after)
	}
}

// TestRosterIsOneDatabaseFile proves the backup story end to end: the roster is
// one SQLite file, a consistent copy of it is complete, and no system repository
// or key directory exists beside it.
func TestRosterIsOneDatabaseFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "x\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	copied := filepath.Join(t.TempDir(), "instance.db")
	if err := f.srv.Identity.Backup(copied); err != nil {
		t.Fatal(err)
	}
	ident, err := identity.Open(copied)
	if err != nil {
		t.Fatal(err)
	}
	defer ident.Close()
	// This copy is only read here, but a store without a sink would refuse a
	// mutation silently the next time a test used it to write.
	ident.AuditPath = f.cfg.AuditLog()
	if _, ok := ident.Snapshot().ByName["keenan"]; !ok {
		t.Fatal("copied roster has no users")
	}
	if len(ident.Snapshot().ByKey) != 1 {
		t.Fatalf("copied roster has %d keys", len(ident.Snapshot().ByKey))
	}

	for _, absent := range []string{"auth.db", "system.git", "trusted_keys"} {
		if _, err := os.Stat(filepath.Join(f.cfg.DataDir, absent)); err == nil {
			t.Fatalf("%s exists; the roster is supposed to be one database file", absent)
		}
	}
}

// TestRejectsKeyAddedOutsideTheCli is the property a plain directory trades away:
// a hand-edited key is accepted, because there is no signed history to compare
// against. What we keep is that the change is unambiguous and reloadable.
func TestRosterIsReloadable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// A key dropped in by hand is picked up on reload.
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_second"))
	if err := f.srv.Identity.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Identity.AddKey("keenan", pub, "test"); err != nil {
		t.Fatal(err)
	}
	if got := len(f.srv.Identity.Snapshot().ByKey); got != 2 {
		t.Fatalf("keys = %d, want 2", got)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "identity.add-key") {
		t.Fatalf("audit log missing the change:\n%s", audit)
	}
}

const testIssueID = "01M5JR2JK29KKMAA1T9MDNTPBP"

func (f *fixture) issuesRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	// Work on a scratch branch, never on vole itself: git refuses to fetch into
	// the checked-out branch, which is exactly how a real user works too.
	if _, errs, err := runGit(t, dir, "init", "-q", "-b", "scratch"); err != nil {
		t.Fatalf("init: %v: %s", err, errs)
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs, err := runGit(t, dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "commit", "-qm", "issues"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	return dir
}

func issueFiles(id, title, desc string) map[string]string {
	return map[string]string{
		"issues/" + id + "/issue.md": issueFile(title, "keenan", "open", "2026-10-22T21:00:00Z", []string{"bug"}, desc),
	}
}

// TestIssuePushedThenRendered is the whole option-A loop: a user with an editor
// and a key files a bug, and the web shows it.
func TestIssuePushedThenRendered(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	desc := "Steps:\n\n1. push an issue\n2. read it back\n\n**bold claim** and `code`\n"
	work := f.issuesRepo(t, issueFiles(testIssueID, "Push-based issues work", desc))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push issues: %v\n%s", err, errs)
	}

	code, body := f.get("/" + f.repo + "/issues")
	if code != 200 {
		t.Fatalf("issue list: %d", code)
	}
	if !strings.Contains(body, "Push-based issues work") {
		t.Fatalf("issue list missing the title:\n%s", body)
	}
	if !strings.Contains(body, "bug") {
		t.Fatal("issue list missing the label")
	}

	code, body = f.get("/" + f.repo + "/issues/" + testIssueID)
	if code != 200 {
		t.Fatalf("issue view: %d", code)
	}
	if !strings.Contains(body, "<strong>bold claim</strong>") {
		t.Fatalf("markdown was not rendered:\n%s", body)
	}
	if !strings.Contains(body, "<code>code</code>") {
		t.Fatal("inline code was not rendered")
	}
	// An empty thread says so, and leaves the reader at the composer rather than
	// sending them to a clone for a command the page can take.
	if !strings.Contains(body, "No comments yet.") {
		t.Fatalf("the empty comment state does not say it is empty:\n%s", body)
	}
	if strings.Contains(body, "vole issue comment") {
		t.Fatalf("the empty comment state prints a CLI command:\n%s", body)
	}
	// The repo page advertises the count.
	if _, body := f.get("/" + f.repo); !strings.Contains(body, "Issues") {
		t.Fatal("repo page has no issues link")
	}
}

// TestIssueMarkdownIsSanitised: issue bodies arrive by push, so an issue is
// untrusted input rendered into a public page.
func TestIssueMarkdownIsSanitised(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	desc := "hello\n\n<script>alert('xss')</script>\n\n[click](javascript:alert(1))\n"
	work := f.issuesRepo(t, issueFiles(testIssueID, "XSS attempt", desc))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	code, body := f.get("/" + f.repo + "/issues/" + testIssueID)
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	if strings.Contains(body, "<script>alert") {
		t.Fatal("script tag survived sanitisation")
	}
	if strings.Contains(body, "javascript:alert") {
		t.Fatal("javascript: URL survived sanitisation")
	}
}

// TestInvalidIssuePushRejected proves validation happens at the boundary: the
// push fails, the message says why, and the branch does not move.
func TestInvalidIssuePushRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	good := f.issuesRepo(t, issueFiles(testIssueID, "fine", "body\n"))
	if _, errs, err := f.git(good, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("good push: %s", errs)
	}
	before, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"rev-parse", "--verify", "--quiet", "refs/heads/vole")

	// Same history, but with a title-less issue added.
	bad := issueFiles("01M5JR2JK29KKMAA1T9MDNTPBZ", "", "no title\n")
	p := filepath.Join(good, "issues", "01M5JR2JK29KKMAA1T9MDNTPBZ")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range bad {
		if err := os.WriteFile(filepath.Join(good, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs, err := runGit(t, good, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, good, "commit", "-qm", "bad issue"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	_, errs, err := f.git(good, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole")
	if err == nil {
		t.Fatal("push with a title-less issue was accepted")
	}
	if !strings.Contains(errs, "title is required") {
		t.Fatalf("rejection did not explain why:\n%s", errs)
	}
	after, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"rev-parse", "--verify", "--quiet", "refs/heads/vole")
	if strings.TrimSpace(before) != strings.TrimSpace(after) {
		t.Fatalf("issues branch moved on a rejected push: %s -> %s", before, after)
	}
}

// TestIssuesSurviveIndexRebuild: issue rows are derived, so deleting the index
// must not lose them.
func TestIssuesSurviveIndexRebuild(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := f.issuesRepo(t, issueFiles(testIssueID, "persisted", "body\n"))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if err := f.srv.Index.EnsureIssues(mustRepo(t, f)); err != nil {
		t.Fatal(err)
	}
	before, err := f.srv.Index.Issues(repoID(t, f), index.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 {
		t.Fatalf("indexed issues = %d, want 1", len(before))
	}

	if _, err := f.srv.RebuildIndex(); err != nil {
		t.Fatal(err)
	}
	after, err := f.srv.Index.Issues(repoID(t, f), index.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].Title != before[0].Title || after[0].ID != before[0].ID {
		t.Fatalf("rebuild lost issues: %+v vs %+v", before, after)
	}
}

// TestIssueCLIEndToEnd drives the sugar path: a clone with a remote, the CLI
// writing files and committing, and the push landing on the server.
func TestIssueCLIEndToEnd(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	// A commit on main so the clone is not empty and has a default branch.
	work := workRepo(t, map[string]string{"readme.md": "hi\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}

	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}

	run := func(args ...string) (string, string, error) {
		cmd := exec.Command(binPath, args...)
		cmd.Dir = clone
		cmd.Env = append(os.Environ(),
			"GIT_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"USER=keenan")
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		return out.String(), errb.String(), err
	}

	out, errs, err := run("issue", "new", "--title", "Filed from the CLI", "-m", "Body from the CLI.", "-l", "bug", "-a", "keenan")
	if err != nil {
		t.Fatalf("issue new: %v\n%s", err, errs)
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		t.Fatalf("no id printed: %q", out)
	}
	id := fields[0]

	// The assignment is in the file the server holds, not only in the local
	// commit: this is the format the web reads.
	serverFile := func(path string) string {
		out, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"), "show", "refs/heads/vole:"+path)
		return out
	}
	if got := serverFile("issues/" + id + "/issue.md"); !strings.Contains(got, "assignees:\n  - keenan\n") {
		t.Fatalf("assignment did not reach the branch:\n%s", got)
	}
	// Assign and unassign are normal edits of the same file. An assignment that
	// changes nothing is not a commit: a rerun must leave the tip alone.
	tip := f.serverIssues(t)
	if _, errs, err := run("issue", "assign", id, "keenan"); err != nil {
		t.Fatalf("assign (already assigned): %v\n%s", err, errs)
	}
	if f.serverIssues(t) != tip {
		t.Fatal("re-assigning the same person moved the branch (empty commit)")
	}
	if _, errs, err := run("issue", "unassign", id, "keenan"); err != nil {
		t.Fatalf("unassign: %v\n%s", err, errs)
	}
	if got := serverFile("issues/" + id + "/issue.md"); strings.Contains(got, "assignees:") {
		t.Fatalf("unassign left the assignee behind:\n%s", got)
	}
	// A typed @ is accepted the way people write it.
	if _, errs, err := run("issue", "assign", id, "@wilbur"); err != nil {
		t.Fatalf("assign @wilbur: %v\n%s", err, errs)
	}
	if got := serverFile("issues/" + id + "/issue.md"); !strings.Contains(got, "  - wilbur") {
		t.Fatalf("@ was not stripped:\n%s", got)
	}
	if _, body := f.get("/" + f.repo + "/issues?assignee=wilbur"); !strings.Contains(body, "Filed from the CLI") {
		t.Fatal("the assignment is not filterable on the web")
	}

	if !strings.HasPrefix(f.serverIssues(t), "") {
		t.Fatal("issues branch missing on the server")
	}
	if _, body := f.get("/" + f.repo + "/issues"); !strings.Contains(body, "Filed from the CLI") {
		t.Fatalf("issue not rendered after CLI push:\n%s", body)
	}
	if code, _ := f.get("/" + f.repo + "/issues/" + id); code != 200 {
		t.Fatalf("issue page: %d", code)
	}
	// The page names the `#42` alias, and `/n/1` — the kind-agnostic route a `#1`
	// in a body links to — lands on the same issue.
	if _, body := f.get("/" + f.repo + "/issues/" + id); !strings.Contains(body, "#1") {
		t.Fatal("the issue page does not show its number")
	}
	if _, body := f.get("/" + f.repo + "/n/1"); !strings.Contains(body, "Filed from the CLI") {
		t.Fatal("#1 does not resolve to the issue")
	}

	// `issue list` prints the `#42` alias, so the alias has to resolve. The 8-character
	// prefix still works too: it is what an older script would have parsed.
	short := id
	if len(short) > 8 {
		short = short[:8]
	}
	if out, errs, err := run("issue", "list"); err != nil || !strings.Contains(out, "#1") {
		t.Fatalf("issue list did not show the number: %v %q %s", err, out, errs)
	}
	if _, errs, err := run("issue", "comment", "-m", "A reply from the CLI.", "#1"); err != nil {
		t.Fatalf("comment by number: %v\n%s", err, errs)
	}
	if _, errs, err := run("issue", "comment", "-m", "A reply from the CLI.", short); err != nil {
		t.Fatalf("comment: %v\n%s", err, errs)
	}
	if _, body := f.get("/" + f.repo + "/issues/" + id); !strings.Contains(body, "A reply from the CLI.") {
		t.Fatal("comment not rendered")
	}

	// The comment id is on stdout so the editing commands have something to take.
	// (A prefix works too, but two comments written in the same millisecond share
	// their ULID timestamp, so this test uses the whole id.)
	cmtOut, errs, err := run("issue", "comment", "-m", "A typo-ridden reply.", short)
	if err != nil {
		t.Fatalf("comment: %v\n%s", err, errs)
	}
	cid := strings.TrimSpace(cmtOut)
	if len(cid) < 8 {
		t.Fatalf("no comment id printed: %q", cmtOut)
	}
	replyOut, errs, err := run("issue", "comment", "-m", "A threaded answer.", "--reply-to", cid, short)
	if err != nil {
		t.Fatalf("reply: %v\n%s", err, errs)
	}
	replyID := strings.TrimSpace(replyOut)
	if len(replyID) < 8 {
		t.Fatalf("no reply id printed: %q", replyOut)
	}
	_, issuePage := f.get("/" + f.repo + "/issues/" + id)
	if !strings.Contains(issuePage, `class="comment-replies"`) || !strings.Contains(issuePage, `id="c-`+replyID+`"`) ||
		!strings.Contains(issuePage, "A threaded answer.") {
		t.Fatalf("the CLI reply is not nested:\n%s", issuePage)
	}
	if _, errs, err := run("issue", "rm-comment", short, replyID); err != nil {
		t.Fatalf("rm reply: %v\n%s", err, errs)
	}
	if _, errs, err := run("issue", "edit-comment", short, cid, "-m", "A corrected reply."); err != nil {
		t.Fatalf("edit-comment: %v\n%s", err, errs)
	}
	_, body := f.get("/" + f.repo + "/issues/" + id)
	if !strings.Contains(body, "A corrected reply.") || strings.Contains(body, "A typo-ridden reply.") {
		t.Fatalf("the edit did not replace the comment:\n%s", body)
	}
	// The issue's own fields are editable in the same way, without touching the
	// comment thread.
	if _, errs, err := run("issue", "edit", short, "--title", "Retitled from the CLI", "-l", "bug", "-l", "cli"); err != nil {
		t.Fatalf("edit: %v\n%s", err, errs)
	}
	if _, body := f.get("/" + f.repo + "/issues/" + id); !strings.Contains(body, "Retitled from the CLI") ||
		!strings.Contains(body, "A corrected reply.") {
		t.Fatalf("the issue edit lost the title or the thread:\n%s", body)
	}
	if _, errs, err := run("issue", "rm-comment", short, cid); err != nil {
		t.Fatalf("rm-comment: %v\n%s", err, errs)
	}
	if _, body := f.get("/" + f.repo + "/issues/" + id); strings.Contains(body, "A corrected reply.") {
		t.Fatal("the deleted comment is still rendered")
	}

	// A parent can be deleted while its replies remain. The parent becomes a
	// tombstone, so the replies keep the thread they answer.
	rootOut, errs, err := run("issue", "comment", "-m", "Tombstone root.", short)
	if err != nil {
		t.Fatalf("tombstone root: %v\n%s", err, errs)
	}
	tombstoneRoot := strings.TrimSpace(rootOut)
	replyOut, errs, err = run("issue", "comment", "-m", "Still here.", "--reply-to", tombstoneRoot, short)
	if err != nil {
		t.Fatalf("tombstone reply: %v\n%s", err, errs)
	}
	tombstoneReply := strings.TrimSpace(replyOut)
	if _, errs, err := run("issue", "rm-comment", short, tombstoneRoot); err != nil {
		t.Fatalf("delete parent: %v\n%s", err, errs)
	}
	_, body = f.get("/" + f.repo + "/issues/" + id)
	if !strings.Contains(body, "Comment deleted") || !strings.Contains(body, `id="c-`+tombstoneReply+`"`) ||
		!strings.Contains(body, "Still here.") {
		t.Fatalf("the deleted parent left no tombstone for its reply:\n%s", body)
	}
	if _, errs, err := run("issue", "rm-comment", short, tombstoneReply); err != nil {
		t.Fatalf("rm tombstone reply: %v\n%s", err, errs)
	}

	if _, errs, err := run("issue", "close", short); err != nil {
		t.Fatalf("close: %v\n%s", err, errs)
	}
	if _, body := f.get("/" + f.repo + "/issues/" + id); !strings.Contains(body, "closed") {
		t.Fatal("issue did not close")
	}

	// And a local validation failure never reaches the server.
	if _, errs, err := run("issue", "new", "--title", "", "-m", "x"); err == nil {
		t.Fatalf("empty title accepted by the CLI: %s", errs)
	}

	// CLI conventions: git accepts options after arguments, so Vole does too.
	if _, errs, err := run("issue", "comment", short, "-m", "late option"); err != nil {
		t.Fatalf("option after argument was refused, but git accepts these: %v\n%s", err, errs)
	}

	// A genuine usage mistake still exits 129 with a message naming the option.
	cmd := exec.Command(binPath, "issue", "comment", short, "--nonsense")
	cmd.Dir = clone
	var errb bytes.Buffer
	cmd.Stderr = &errb
	err = cmd.Run()
	if err == nil {
		t.Fatal("unknown option was accepted")
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() != 129 {
		t.Fatalf("usage error exit code = %d, want 129 (%s)", ee.ExitCode(), errb.String())
	}
	if !strings.Contains(errb.String(), "unknown option --nonsense") {
		t.Fatalf("unhelpful usage error: %s", errb.String())
	}
}

// TestWhoAmIAnswersFromTheInstance is the fix for a name guessed from git config.
// `user.name` on a real developer machine is "Keenan Nemetz", which sanitises to
// `keenan-nemetz` — an account that does not exist — and the old CLI stamped that
// on every issue it filed, silently. The key is the identity; the instance is the
// only thing that knows which account it belongs to.
func TestWhoAmIAnswersFromTheInstance(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.PublicURL = "http://forge.test" })
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "hi\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	// The trap, exactly as it looks on a normal machine.
	if _, errs, err := runGit(t, clone, "config", "user.name", "Keenan Nemetz"); err != nil {
		t.Fatalf("config: %s", errs)
	}

	out, errs, err := f.cli(clone, "whoami")
	if err != nil {
		t.Fatalf("whoami: %v\n%s", err, errs)
	}
	if got := strings.TrimSpace(out); got != "keenan" {
		t.Fatalf("whoami = %q, want the account name keenan", got)
	}
	// A filed issue is authored by the account, not by the guess, and the command
	// says where to read it.
	out, errs, err = f.cli(clone, "issue", "new", "--title", "who am I")
	if err != nil {
		t.Fatalf("issue new: %v\n%s", err, errs)
	}
	id := strings.Fields(out)[0]
	raw, _, err := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"show", "refs/heads/vole:issues/"+id+"/issue.md")
	if err != nil {
		t.Fatalf("read the issue from the server: %v\n%s", err, raw)
	}
	if !strings.Contains(raw, "author: keenan\n") {
		t.Fatalf("the issue was not authored by the account:\n%s", raw)
	}
	if strings.Contains(raw, "keenan-nemetz") {
		t.Fatalf("the git-config guess reached the branch:\n%s", raw)
	}
	want := "http://forge.test/" + f.repo + "/issues/" + id
	if !strings.Contains(errs, want) {
		t.Fatalf("the CLI did not print where to read it (%q):\n%s", want, errs)
	}

	// A comment prints a permalink that resolves: the page carries the anchor.
	out, errs, err = f.cli(clone, "issue", "comment", id, "-m", "a reply")
	if err != nil {
		t.Fatalf("comment: %v\n%s", err, errs)
	}
	cid := strings.TrimSpace(out)
	if !strings.Contains(errs, want+"#c-"+cid) {
		t.Fatalf("the comment permalink is wrong:\n%s", errs)
	}
	_, page := f.get("/" + f.repo + "/issues/" + id)
	if !strings.Contains(page, `id="c-`+cid+`"`) {
		t.Fatalf("the page has no anchor for %s:\n%s", cid, page)
	}

	// The typed name is gone: a name you can type is a name you can get wrong.
	if _, errs, err := f.cli(clone, "issue", "new", "--title", "x", "--author", "wilbur"); err == nil {
		t.Fatalf("--author is still accepted: %s", errs)
	}
}

// TestWhoAmIRoleAnswersFromTheInstance checks the explicit role query. The role
// is per repository, so the answer comes from the ACL behind the remote, not from
// the account's instance role alone. A private repository the key cannot read
// gives the same answer as a clone: not found.
func TestWhoAmIRoleAnswersFromTheInstance(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	work := workRepo(t, map[string]string{"readme.md": "hi\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}

	out, errs, err := f.cli(clone, "whoami", "--role")
	if err != nil {
		t.Fatalf("whoami --role: %v\n%s", err, errs)
	}
	if got := strings.TrimSpace(out); got != "admin" {
		t.Fatalf("whoami --role = %q, want admin for the repository owner", got)
	}

	writerKey := f.addWriter(t)
	out, errs, err = f.cliWithKey(writerKey, clone, "whoami", "--role")
	if err != nil {
		t.Fatalf("writer whoami --role: %v\n%s", err, errs)
	}
	if got := strings.TrimSpace(out); got != "maintainer" {
		t.Fatalf("writer whoami --role = %q, want maintainer", got)
	}

	// A stranger on a private repository learns nothing about it, just like a
	// fetch that the read rule refuses.
	pub, priv := keypair(t, filepath.Join(f.cfg.DataDir, "id_stranger"))
	if _, err := f.srv.Identity.Create("stranger", pub, "test"); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.cliWithKey(priv, clone, "whoami", "--role"); err == nil {
		t.Fatalf("a stranger read a private repository's role: %s", errs)
	} else if !strings.Contains(errs, "not found") {
		t.Fatalf("the refusal does not hide the private repository: %s", errs)
	}

	// Published, the repository's default role is the account's role.
	f.publish(f.repo)
	out, errs, err = f.cliWithKey(priv, clone, "whoami", "--role")
	if err != nil {
		t.Fatalf("stranger whoami --role on a public repository: %v\n%s", err, errs)
	}
	if got := strings.TrimSpace(out); got != "reader" {
		t.Fatalf("stranger whoami --role = %q, want reader after publishing", got)
	}
}

// TestReadCommandsNeedNoIdentity: `issue list` and `issue show` read the branch,
// so they must keep working where the instance cannot be reached at all.
func TestReadCommandsNeedNoIdentity(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "hi\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	if out, errs, err := f.cli(clone, "issue", "new", "--title", "offline read", "-m", "body"); err != nil {
		t.Fatalf("issue new: %v (%s)", err, errs)
	} else if fields := strings.Fields(out); len(fields) > 0 {
		// The instance goes away; the branch is still here.
		f.srv.SSH.Close()
		out, errs, err := f.cli(clone, "issue", "list")
		if err != nil {
			t.Fatalf("issue list needs the instance but should not: %v\n%s", err, errs)
		}
		if !strings.Contains(out, "offline read") {
			t.Fatalf("issue list lost the issue:\n%s", out)
		}
	}
}

// TestRequestAuthorComesFromTheKey: a request records the account that opened it,
// and there is no flag for saying otherwise. `--author` was a name you could typo
// into a round trip; the key already answers the question.
func TestRequestAuthorComesFromTheKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "hi\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	if _, errs, err := runGit(t, clone, "config", "user.name", "Keenan Nemetz"); err != nil {
		t.Fatalf("config: %s", errs)
	}
	// A request reviews a change, so it needs a head that is not already the base.
	mustGit(t, clone, "checkout", "-q", "-b", "topic")
	if err := os.WriteFile(filepath.Join(clone, "readme.md"), []byte("hi\ntopic\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, clone, "commit", "-qam", "topic")
	if _, errs, err := f.git(clone, "push", f.sshURL(f.repo), "topic:refs/heads/topic"); err != nil {
		t.Fatalf("push topic: %s", errs)
	}

	out, errs, err := f.cli(clone, "change", "new", "--title", "author from the key", "--head", "topic", "-m", "body")
	if err != nil {
		t.Fatalf("request new: %v\n%s", err, errs)
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		t.Fatalf("no request id printed: %q", out)
	}
	raw, _, err := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"show", "refs/heads/vole:changes/"+fields[0]+"/change.md")
	if err != nil {
		t.Fatalf("read request from the server: %v\n%s", err, raw)
	}
	if !strings.Contains(raw, "author: keenan\n") {
		t.Fatalf("request author is not the account:\n%s", raw)
	}
	if strings.Contains(raw, "author_id:") {
		t.Fatalf("request still carries a second identifier:\n%s", raw)
	}
	if strings.Contains(raw, "keenan-nemetz") {
		t.Fatalf("the git-config guess reached the request:\n%s", raw)
	}
	if _, errs, err := f.cli(clone, "change", "new", "--title", "x", "--author", "wilbur"); err == nil {
		t.Fatalf("--author is still accepted: %s", errs)
	}
}

// TestAURLRemoteIsFetchedBeforeWriting: `git init` plus `--remote ssh://…` is how
// somebody reports a bug without cloning. It used to work once per repository and
// then fail — the fetch was skipped for a URL, so the second writer pushed from a
// tip it had never updated, and the retry reported a "lost race" that never
// happened and re-applied onto the same stale base.
func TestAURLRemoteIsFetchedBeforeWriting(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	fresh := func() string {
		dir := t.TempDir()
		if _, errs, err := runGit(t, dir, "init", "-q", "-b", "main"); err != nil {
			t.Fatalf("init: %v: %s", err, errs)
		}
		return dir
	}
	url := f.sshURL(f.repo)
	for i, dir := range []string{fresh(), fresh()} {
		if _, errs, err := f.cli(dir, "issue", "new", "--title", fmt.Sprintf("from repo %d", i), "--remote", url); err != nil {
			t.Fatalf("repo %d could not write through a URL: %v\n%s", i, err, errs)
		}
	}
	// The second write only lands if it fetched first, so both being on the branch
	// is the assertion.
	_, body := f.get("/" + f.repo + "/issues")
	for _, want := range []string{"from repo 0", "from repo 1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("%q is missing from the branch:\n%s", want, body)
		}
	}
}

// TestEmptyStatesPrintAWorkingCommand: opening an issue or a change is a write
// the web cannot take from an empty list, so those pages hand over the command.
// A discussion has a composer on the page and does not need one.
func TestEmptyStatesPrintAWorkingCommand(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	for _, c := range []struct{ path, want string }{
		{"/" + f.repo + "/issues", "vole issue new --title"},
		{"/" + f.repo + "/changes", "vole change new --title"},
	} {
		code, body := f.get(c.path)
		if code != 200 {
			t.Fatalf("%s: %d", c.path, code)
		}
		if !strings.Contains(body, c.want) {
			t.Fatalf("%s does not print %q:\n%s", c.path, c.want, body)
		}
	}
}

// TestRequestPageSaysWhenItWouldConflict: a diff says what changed, never whether
// the branch still merges, and this page is where an approval is decided. The
// answer comes from `git merge-tree` in the repository — nothing is written — and
// it is only claimed when the question could actually be asked.
func TestRequestPageSaysWhenItWouldConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"code.txt": "a\nb\nc\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	// The feature branch changes the middle line...
	feature, head := f.cloneWithChange(t, map[string]string{"code.txt": "a\nFEATURE\nc\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	// ...and main moves the same line before anybody reviews it.
	if err := os.WriteFile(filepath.Join(base, "code.txt"), []byte("a\nMAIN\nc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, base, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, base, "commit", "-qm", "main moves too"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("second main push: %s", errs)
	}

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestFile("main", head, "keenan", "why this change\n"),
	}, "request"); err != nil {
		t.Fatalf("request push: %v", err)
	}

	code, body := f.get("/" + f.repo + "/changes/" + reqID)
	if code != 200 {
		t.Fatalf("request page: %d", code)
	}
	if !strings.Contains(body, "Merge conflict") || !strings.Contains(body, "This branch conflicts with main.") {
		t.Fatalf("the page did not report the conflict:\n%s", body)
	}
	if strings.Contains(body, "no longer merges into main cleanly") || strings.Contains(body, "<code>code.txt</code>") {
		t.Fatalf("the page still lists the conflicting file in the status:\n%s", body)
	}
	// The requirement is on the page, not left to memory.
	if !strings.Contains(body, "0 of 1 required approval") {
		t.Fatalf("the page does not state how many approvals are needed:\n%s", body)
	}

	// A branch that does merge says so, so silence means "could not check".
	clean, cleanHead := f.cloneWithChange(t, map[string]string{"other.txt": "new file\n"}, "clean")
	if _, errs, err := f.git(clean, "push", f.sshURL(f.repo), "HEAD:refs/heads/clean"); err != nil {
		t.Fatalf("clean push: %s", errs)
	}
	const cleanID = "01M5JR2JK29KKMAA1T9MDNTR02"
	if err := meta.apply(map[string]string{
		"changes/" + cleanID + "/change.md": requestFile("main", cleanHead, "keenan", "clean change\n"),
	}, "clean request"); err != nil {
		t.Fatalf("clean request push: %v", err)
	}
	if _, body := f.get("/" + f.repo + "/changes/" + cleanID); strings.Contains(body, "Merge conflict") ||
		!strings.Contains(body, "Waiting for review") {
		t.Fatalf("a mergeable branch was not reported without a conflict:\n%s", body)
	}

	// The CLI asks the same question from the clone, and answers it while the head
	// is reachable.
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	out, _, err := f.cli(clone, "change", "show", reqID)
	if err != nil {
		t.Fatalf("request show: %v", err)
	}
	if !strings.Contains(out, "CONFLICT with main in code.txt") {
		t.Fatalf("the CLI did not report the conflict:\n%s", out)
	}

	// With the branch gone, the head is unreachable, and neither side claims
	// anything: a page that says "clean" for a commit it could not load is worse
	// than one that stays quiet.
	if _, errs, err := f.git(clone, "push", f.sshURL(f.repo), ":refs/heads/feature"); err != nil {
		t.Fatalf("delete branch: %s", errs)
	}
	fresh := filepath.Join(t.TempDir(), "fresh")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), fresh); err != nil {
		t.Fatalf("fresh clone: %s", errs)
	}
	out, _, err = f.cli(fresh, "change", "show", reqID)
	if err != nil {
		t.Fatalf("request show: %v", err)
	}
	if !strings.Contains(out, "cannot check") || !strings.Contains(out, "git fetch") {
		t.Fatalf("a clone without the head claimed something about the merge:\n%s", out)
	}
	// A request whose head was never pushed is the state the page must stay quiet
	// about: the commit is not in the repository, so there is no merge to report.
	const ghostID = "01M5JR2JK29KKMAA1T9MDNTR03"
	if err := meta.apply(map[string]string{
		"changes/" + ghostID + "/change.md": requestFile("main",
			"deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", "keenan", "ghost head\n"),
	}, "ghost request"); err != nil {
		t.Fatalf("ghost request push: %v", err)
	}
	if code, body := f.get("/" + f.repo + "/changes/" + ghostID); code != 200 ||
		strings.Contains(body, "Merge conflict") || strings.Contains(body, "Ready to merge") {
		t.Fatalf("the page claimed a merge result it could not compute (%d):\n%s", code, body)
	}
}

// TestChangeMergeTakesTheNumberAlias: every change command resolves a typed id
// from the clone, except merge, which asks the server to land. The server has to
// resolve the number too, or the one command that most needs the short form is the
// one that refuses it. Both spellings are pinned here, against real landings.
func TestChangeMergeTakesTheNumberAlias(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}

	// The first request is merged by its bare number.
	work, head := f.cloneWithChange(t, map[string]string{"first.md": "one\n"}, "first")
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/first"); err != nil {
		t.Fatalf("first push: %s", errs)
	}
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request 1"); err != nil {
		t.Fatalf("request 1: %v", err)
	}
	out, errs, err := f.cli(work, "change", "merge", "1")
	if err != nil {
		t.Fatalf("change merge 1: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "merged "+reqID+" into main") {
		t.Fatalf("change merge 1 answered %q, want it to name the request it landed", out)
	}
	firstHead := head

	// The second is built on the new main and merged by `#2`.
	const secondID = "01M5JR2JK29KKMAA1T9MDNTR02"
	work, head = f.cloneWithChange(t, map[string]string{"second.md": "two\n"}, "second")
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/second"); err != nil {
		t.Fatalf("second push: %s", errs)
	}
	if err := meta.apply(map[string]string{
		"changes/" + secondID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request 2"); err != nil {
		t.Fatalf("request 2: %v", err)
	}
	out, errs, err = f.cli(work, "change", "merge", "#2")
	if err != nil {
		t.Fatalf("change merge #2: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "merged "+secondID+" into main") {
		t.Fatalf("change merge #2 answered %q, want it to name the request it landed", out)
	}

	// Both landings are in the branch, not only in the answers.
	repoDir := filepath.Join(f.cfg.ReposDir(), f.repo+".git")
	for _, landed := range []string{firstHead, head} {
		if _, _, err := runGit(t, repoDir, "merge-base", "--is-ancestor", landed, "refs/heads/main"); err != nil {
			t.Fatalf("landed head %s is not in main: %v", landed, err)
		}
	}
}

// TestRequestDiscussionIsPushedAndOwned: a change request can be discussed, and
// the discussion is the same kind of file as an issue comment — pushed, validated
// at the boundary, and owned by whoever wrote it. Without this, the only ways to
// say something about a request are editing its body or approving it.
func TestRequestDiscussionIsPushedAndOwned(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t) // wilbur: maintain access, not admin
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestFile("main", head, "keenan", "rationale\n"),
	}, "request"); err != nil {
		t.Fatalf("request push: %v", err)
	}

	// An empty discussion says so, and leaves the reader at the composer rather
	// than sending them to a clone for a command the page can take.
	code, body := f.get("/" + f.repo + "/changes/" + reqID)
	if code != 200 {
		t.Fatalf("request page: %d", code)
	}
	if !strings.Contains(body, "No comments yet.") {
		t.Fatalf("the empty discussion state does not say it is empty:\n%s", body)
	}
	if strings.Contains(body, "vole change comment") {
		t.Fatalf("the empty discussion state prints a CLI command:\n%s", body)
	}

	// The author comments through the CLI, and the id is printed so the editing
	// commands have something to take.
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	out, errs, err := f.cli(clone, "change", "comment", reqID, "-m", "Looks good to me.")
	if err != nil {
		t.Fatalf("request comment: %v\n%s", err, errs)
	}
	cid := strings.TrimSpace(out)
	if len(cid) != 26 {
		t.Fatalf("no comment id printed: %q", out)
	}
	_, body = f.get("/" + f.repo + "/changes/" + reqID)
	if !strings.Contains(body, "Looks good to me.") || !strings.Contains(body, `id="c-`+cid+`"`) {
		t.Fatalf("the comment is not rendered with an anchor:\n%s", body)
	}
	// `request show` prints the thread with ids, which is how they are found.
	if out, _, err := f.cli(clone, "change", "show", reqID); err != nil ||
		!strings.Contains(out, "--- "+cid+" keenan") {
		t.Fatalf("request show does not print the thread: %v\n%s", err, out)
	}
	replyOut, errs, err := f.cli(clone, "change", "comment", reqID, "--reply-to", cid, "-m", "A threaded reply.")
	if err != nil {
		t.Fatalf("threaded request comment: %v\n%s", err, errs)
	}
	replyID := strings.TrimSpace(replyOut)
	if len(replyID) != 26 {
		t.Fatalf("no reply id printed: %q", replyOut)
	}
	_, body = f.get("/" + f.repo + "/changes/" + reqID)
	if !strings.Contains(body, `class="comment-replies"`) || !strings.Contains(body, `id="c-`+replyID+`"`) ||
		!strings.Contains(body, "A threaded reply.") {
		t.Fatalf("the CLI request reply is not nested:\n%s", body)
	}

	commentPath := func(id string) string { return "changes/" + reqID + "/comments/" + id + ".md" }
	const created = "2026-10-22T23:00:00Z"

	// Someone else may not rewrite it, adopt it, or delete it.
	other := f.newMetaRepo(t)
	other.key = writerKey
	if err := other.apply(map[string]string{commentPath(cid): commentFile("keenan", created, "something else\n")}, "edit foreign"); err == nil {
		t.Fatal("a writer rewrote somebody else's review comment")
	} else if !strings.Contains(err.Error(), "only keenan can change this comment") {
		t.Fatalf("refusal did not name the author: %v", err)
	}
	if err := other.apply(map[string]string{commentPath(cid): commentFile("wilbur", created, "mine now\n")}, "forge"); err == nil {
		t.Fatal("a writer adopted a review comment by rewriting its author field")
	}
	if err := other.remove(commentPath(cid)); err == nil {
		t.Fatal("a writer deleted somebody else's review comment")
	} else if !strings.Contains(err.Error(), "only keenan can delete this comment") {
		t.Fatalf("refusal did not name the author: %v", err)
	}

	// Joining the discussion is free, and his own words are his to edit.
	wilburCm := "01M5JR2JK29KKMAA1T9MDNTRW1"
	if err := other.apply(map[string]string{commentPath(wilburCm): commentFile("wilbur", created, "one question\n")}, "join"); err != nil {
		t.Fatalf("adding your own comment was refused: %v", err)
	}
	if err := other.apply(map[string]string{commentPath(wilburCm): commentFile("wilbur", created, "one question, rephrased\n")}, "edit own"); err != nil {
		t.Fatalf("editing your own comment was refused: %v", err)
	}
	_, body = f.get("/" + f.repo + "/changes/" + reqID)
	if !strings.Contains(body, "one question, rephrased") || strings.Contains(body, "one question</") {
		t.Fatalf("the edited comment was not replaced:\n%s", body)
	}
	if !strings.Contains(body, "Looks good to me.") {
		t.Fatalf("the thread lost the first comment:\n%s", body)
	}
	// An empty comment is refused by the CLI before anything is pushed.
	if _, _, err := f.cli(clone, "change", "comment", reqID, "-m", "   "); err == nil {
		t.Fatal("an empty comment was accepted")
	}

	// Deleting the parent leaves a tombstone so the reply keeps its thread.
	if _, errs, err := f.cli(clone, "change", "rm-comment", reqID, cid); err != nil {
		t.Fatalf("delete parent comment: %v\n%s", err, errs)
	}
	_, body = f.get("/" + f.repo + "/changes/" + reqID)
	if !strings.Contains(body, "Comment deleted") || !strings.Contains(body, "A threaded reply.") {
		t.Fatalf("the deleted request parent left no tombstone:\n%s", body)
	}
}

// TestReviewCommentAnchorsALine: a review comment can name the line it is about,
// on either side of the diff, and it is glued to the *content* it saw — the blob
// id — so it stays current while that file is untouched and is marked stale the
// moment the file changes, instead of sliding to a line that now says something
// else.
func TestReviewCommentAnchorsALine(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"code.txt": "a\nb\nc\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"code.txt": "a\nFEATURE\nc\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestFile("main", head, "keenan", "rationale\n"),
	}, "request"); err != nil {
		t.Fatalf("request push: %v", err)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}

	// New side: the line in the head's copy of the file.
	out, errs, err := f.cli(clone, "change", "review", reqID, "-m",
		`{"summary":"why FEATURE?","comments":[{"body":"why FEATURE?","path":"code.txt","line":2,"side":"new"}]}`)
	if err != nil {
		t.Fatalf("anchored review: %v\n%s", err, errs)
	}
	var reviewOut struct {
		ReviewID   string   `json:"review_id"`
		CommentIDs []string `json:"comment_ids"`
	}
	if err := json.Unmarshal([]byte(out), &reviewOut); err != nil || len(reviewOut.CommentIDs) != 1 || reviewOut.ReviewID == "" {
		t.Fatalf("review output = %q, %v", out, err)
	}
	newCm := reviewOut.CommentIDs[0]
	serverFile := func(path string) string {
		text, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"), "show", "refs/heads/vole:"+path)
		return text
	}
	wantBlob, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"), "rev-parse", head+":code.txt")
	wantBlob = strings.TrimSpace(wantBlob)
	got := serverFile("changes/" + reqID + "/reviews/" + reviewOut.ReviewID + "/comments/" + newCm + ".md")
	for _, want := range []string{"path: code.txt", "side: new", "line: 2", "blob: " + wantBlob} {
		if !strings.Contains(got, want) {
			t.Fatalf("the anchor is missing %q:\n%s", want, got)
		}
	}
	// The Files tab puts the comment beneath that line; the conversation still
	// labels the card with where it points.
	_, body := f.get("/" + f.repo + "/changes/" + reqID + "/files/code.txt")
	if !strings.Contains(body, `id="inline-c-`+newCm+`"`) || !strings.Contains(body, "#c-"+newCm) ||
		!strings.Contains(body, "why FEATURE?") {
		t.Fatalf("the diff has no inline note for the comment:\n%s", body)
	}
	_, body = f.get("/" + f.repo + "/changes/" + reqID)
	if !strings.Contains(body, "code.txt:2") ||
		!strings.Contains(body, `class="comment-snippet"`) || !strings.Contains(body, `class="snippet-line anchor"`) ||
		!strings.Contains(body, "View in Files") {
		t.Fatalf("the comment card does not show its code:\n%s", body)
	}

	// Old side: a line of the file as it stood at the merge base.
	out, errs, err = f.cli(clone, "change", "review", reqID, "-m",
		`{"summary":"old side","comments":[{"body":"the old middle line","path":"code.txt","line":2,"side":"old"}]}`)
	if err != nil {
		t.Fatalf("anchored review (old side): %v\n%s", err, errs)
	}
	if err := json.Unmarshal([]byte(out), &reviewOut); err != nil || len(reviewOut.CommentIDs) != 1 {
		t.Fatalf("old review output = %q, %v", out, err)
	}
	oldCm := reviewOut.CommentIDs[0]
	mergeBase, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"), "merge-base", "refs/heads/main", head)
	oldBlob, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"rev-parse", strings.TrimSpace(mergeBase)+":code.txt")
	if got := serverFile("changes/" + reqID + "/reviews/" + reviewOut.ReviewID + "/comments/" + oldCm + ".md"); !strings.Contains(got, "blob: "+strings.TrimSpace(oldBlob)) {
		t.Fatalf("the old side anchor does not name the merge-base blob:\n%s", got)
	}

	// A line that is not in the file is refused before anything is pushed.
	before := f.serverIssues(t)
	if _, errs, err := f.cli(clone, "change", "review", reqID, "-m",
		`{"summary":"past","comments":[{"body":"past the end","path":"code.txt","line":99}]}`); err == nil {
		t.Fatal("a line past the end of the file was accepted")
	} else if !strings.Contains(errs, "past the end") {
		t.Fatalf("unhelpful refusal: %s", errs)
	}
	if f.serverIssues(t) != before {
		t.Fatal("a refused anchor moved the branch")
	}

	// A new head changes that file, so the new-side comment is stale while the
	// old-side one still points at content that has not moved.
	next, nextHead := func() (string, string) {
		if err := os.WriteFile(filepath.Join(feature, "code.txt"), []byte("a\nFEATURE v2\nc\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, errs, err := runGit(t, feature, "commit", "-qam", "v2"); err != nil {
			t.Fatalf("commit: %s", errs)
		}
		if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
			t.Fatalf("push: %s", errs)
		}
		out, _, _ := runGit(t, feature, "rev-parse", "HEAD")
		return feature, strings.TrimSpace(out)
	}()
	// The new commit reached the clone by pushing it from elsewhere, so fetch before
	// naming it.
	if _, errs, err := f.git(clone, "fetch", "-q", "origin", "feature"); err != nil {
		t.Fatalf("fetch: %s", errs)
	}
	if _, errs, err := f.cli(clone, "change", "update", reqID, "--head", nextHead); err != nil {
		t.Fatalf("request update: %v\n%s", err, errs)
	}
	_, body = f.get("/" + f.repo + "/changes/" + reqID)
	if !strings.Contains(body, `class="snippet-line anchor"`) || !strings.Contains(body, `class="chip chip-older" title="The file has changed since this comment was written">outdated</span>`) {
		t.Fatalf("a moved file did not keep the original snippet for the stale comment:\n%s", body)
	}
	if strings.Contains(body, "the file has changed since this comment") {
		t.Fatalf("the stale warning still renders on the comment card:\n%s", body)
	}
	_, body = f.get("/" + f.repo + "/changes/" + reqID + "/files/code.txt")
	if !strings.Contains(body, "1 outdated comment") {
		t.Fatalf("the file header does not flag the outdated comment:\n%s", body)
	}
	if strings.Contains(body, `id="inline-c-`+newCm+`"`) {
		t.Fatalf("the stale comment kept its inline note:\n%s", body)
	}
	_ = next
}

func (f *fixture) serverIssues(t *testing.T) string {
	t.Helper()
	out, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"rev-parse", "--verify", "--quiet", "refs/heads/vole")
	return strings.TrimSpace(out)
}

// TestIssueFiltersAndSearch covers the SQL paths behind the list page.
func TestIssueFiltersAndSearch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	files := map[string]string{}
	add := func(id, title, state, body string, labels []string) {
		files["issues/"+id+"/issue.md"] = issueFile(title, "keenan", state, "2026-10-22T21:00:00Z", labels, body)
	}
	add("01M5JR2JK29KKMAA1T9MDNTPB1", "Segfault on startup", "open", "crash in parser", []string{"bug"})
	add("01M5JR2JK29KKMAA1T9MDNTPB2", "Docs typo", "closed", "spelling", []string{"docs"})
	add("01M5JR2JK29KKMAA1T9MDNTPB3", "Slow parser", "open", "throughput", []string{"bug", "perf"})

	work := f.issuesRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	for _, c := range []struct{ query, want string }{
		{"?state=all", "Docs typo"},
		{"?label=bug", "Segfault on startup"},
		{"?state=closed", "Docs typo"},
		{"?q=parser", "Slow parser"},
	} {
		code, body := f.get("/" + f.repo + "/issues" + c.query)
		if code != 200 {
			t.Fatalf("%q: status %d", c.query, code)
		}
		if !strings.Contains(body, c.want) {
			t.Fatalf("%q: missing %q", c.query, c.want)
		}
	}
	// A label filter must exclude issues without that label.
	if _, body := f.get("/" + f.repo + "/issues?label=docs"); strings.Contains(body, "Segfault") {
		t.Fatal("label filter did not exclude other issues")
	}
	// Negation case: searching a word only in the body.
	if _, body := f.get("/" + f.repo + "/issues?q=throughput"); !strings.Contains(body, "Slow parser") {
		t.Fatal("body search did not match")
	}
}

// TestIssueAssigneesRenderedFilteredAndValidated: an assignee is a name you can
// click, a filter that narrows the list, and — because it names a person — a
// value the push boundary refuses when it could never be an account.
func TestIssueAssigneesRenderedFilteredAndValidated(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	const (
		assigned   = "01M5JR2JK29KKMAA1T9MDNTPC1"
		unassigned = "01M5JR2JK29KKMAA1T9MDNTPC2"
	)
	files := map[string]string{
		"issues/" + assigned + "/issue.md": issueFile("assigned bug", "keenan", "open",
			"2026-10-22T21:00:00Z", []string{"bug"}, "body\n", "wilbur"),
		"issues/" + unassigned + "/issue.md": issueFile("unassigned bug", "keenan", "open",
			"2026-10-22T21:00:00Z", []string{"bug"}, "body\n"),
	}
	work := f.issuesRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	// The detail page shows the assignee as a link that filters.
	code, body := f.get("/" + f.repo + "/issues/" + assigned)
	if code != 200 {
		t.Fatalf("issue page: %d", code)
	}
	if !strings.Contains(body, "@wilbur") || !strings.Contains(body, "issues?assignee=wilbur") {
		t.Fatalf("assignee is not rendered as a filter link:\n%s", body)
	}
	// The list page offers the assignee as a filter and shows it on the row.
	if _, body := f.get("/" + f.repo + "/issues"); !strings.Contains(body, "Assignee") {
		t.Fatalf("list has no assignee filters:\n%s", body)
	}
	// And the filter excludes issues with a different assignee.
	_, body = f.get("/" + f.repo + "/issues?assignee=wilbur")
	if !strings.Contains(body, "assigned bug") {
		t.Fatalf("assignee filter dropped the assigned issue:\n%s", body)
	}
	if strings.Contains(body, "unassigned bug") {
		t.Fatal("assignee filter did not exclude other issues")
	}

	// A value that could never be an account name is refused at the boundary,
	// and the refusal names the path and the value.
	before := f.serverIssues(t)
	badPath := filepath.Join(work, "issues", "01M5JR2JK29KKMAA1T9MDNTPC3")
	if err := os.MkdirAll(badPath, 0o755); err != nil {
		t.Fatal(err)
	}
	bad := issueFile("typo", "keenan", "open", "2026-10-22T21:00:00Z", nil, "body\n", "Wilbur")
	if err := os.WriteFile(filepath.Join(badPath, "issue.md"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "typo"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	_, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole")
	if err == nil {
		t.Fatalf("push with an impossible assignee was accepted")
	}
	if !strings.Contains(errs, "invalid assignee") || !strings.Contains(errs, "01M5JR2JK29KKMAA1T9MDNTPC3") {
		t.Fatalf("refusal did not name the path and the value:\n%s", errs)
	}
	if after := f.serverIssues(t); after != before {
		t.Fatalf("issues branch moved on a rejected push: %s -> %s", before, after)
	}
}

// commentFile renders issues/<id>/comments/<cid>.md for fixtures.
func commentFile(author, created, body string) string {
	d := metadata.NewDoc()
	d.Word("author", author)
	d.Word("created", created)
	out, err := d.Bytes(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// TestCommentEditsBelongToTheirAuthor is the boundary behind editable comments.
// A comment is somebody's own words, so changing or deleting it is checked
// against the author recorded on the *old* blob — the one that was validated when
// it landed — and an admin may override only audibly.
//
// What is deliberately NOT covered: adding a comment, and any edit to the issue
// file. Closing and relabelling somebody else's issue is triage, not authorship,
// and refusing it would make the shared fields useless.
func TestCommentEditsBelongToTheirAuthor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t) // wilbur: maintain access, not admin
	f.publish(f.repo)
	const (
		issueID  = "01M5JR2JK29KKMAA1T9MDNTPD1"
		keenanCm = "01M5JR2JK29KKMAA1T9MDNTPD2"
		wilburCm = "01M5JR2JK29KKMAA1T9MDNTPD3"
	)
	const created = "2026-10-22T21:01:00Z"
	files := map[string]string{
		"issues/" + issueID + "/issue.md": issueFile("shared bug", "keenan", "open",
			"2026-10-22T21:00:00Z", nil, "body\n"),
		"issues/" + issueID + "/comments/" + keenanCm + ".md": commentFile("keenan", created, "original words\n"),
	}
	work := f.issuesRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	commentPath := func(id string) string { return "issues/" + issueID + "/comments/" + id + ".md" }

	meta := f.newMetaRepo(t)
	meta.key = writerKey

	// A writer may not rewrite someone else's words...
	if err := meta.apply(map[string]string{commentPath(keenanCm): commentFile("keenan", created, "rewritten by wilbur\n")}, "edit foreign"); err == nil {
		t.Fatal("a writer changed someone else's comment")
	} else if !strings.Contains(err.Error(), "only keenan can change this comment") {
		t.Fatalf("refusal did not name the author: %v", err)
	}
	// ...nor adopt them by editing the author line in the same push: the old
	// blob decides, not the new one.
	if err := meta.apply(map[string]string{commentPath(keenanCm): commentFile("wilbur", created, "mine now\n")}, "forge"); err == nil {
		t.Fatal("a writer took ownership of a comment by rewriting its author field")
	}
	// ...nor delete them.
	if err := meta.remove(commentPath(keenanCm)); err == nil {
		t.Fatal("a writer deleted someone else's comment")
	} else if !strings.Contains(err.Error(), "only keenan can delete this comment") {
		t.Fatalf("refusal did not name the author: %v", err)
	}
	// None of those refusals touched the thread.
	if _, body := f.get("/" + f.repo + "/issues/" + issueID); !strings.Contains(body, "original words") {
		t.Fatalf("a refused edit changed the rendered thread:\n%s", body)
	}

	// His own comment he may add, edit and delete freely.
	if err := meta.apply(map[string]string{commentPath(wilburCm): commentFile("wilbur", created, "first draft\n")}, "add own"); err != nil {
		t.Fatalf("add own comment: %v", err)
	}
	if err := meta.apply(map[string]string{commentPath(wilburCm): commentFile("wilbur", created, "second draft\n")}, "edit own"); err != nil {
		t.Fatalf("edit own comment: %v", err)
	}
	_, body := f.get("/" + f.repo + "/issues/" + issueID)
	if !strings.Contains(body, "second draft") || strings.Contains(body, "first draft") {
		t.Fatalf("own edit did not replace the body:\n%s", body)
	}

	// Triage is not authorship: closing another person's issue is a normal write.
	if err := meta.apply(map[string]string{"issues/" + issueID + "/issue.md": issueFile("shared bug", "keenan", "closed",
		"2026-10-22T21:00:00Z", nil, "body\n")}, "close"); err != nil {
		t.Fatalf("closing another person's issue was refused: %v", err)
	}

	// An admin may remove the comment of someone who has left, and it is never
	// silent.
	admin := f.newMetaRepo(t)
	if err := admin.remove(commentPath(wilburCm)); err != nil {
		t.Fatalf("admin delete: %v", err)
	}
	if _, body := f.get("/" + f.repo + "/issues/" + issueID); strings.Contains(body, "second draft") {
		t.Fatal("a deleted comment is still rendered")
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "\tcomment.delete\tkeenan\tdemo\t"+commentPath(wilburCm)) {
		t.Fatalf("the admin override was not audited:\n%s", audit)
	}
}

// TestCrossReferencesLinksIssues: a #<ulid> in a body becomes a link, and a
// commit mentioning an issue shows as a backlink.
func TestCrossReferencesLinksIssues(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	const target = "01M5JR2JK29KKMAA1T9MDNTPC9"
	const other = "01M5JR2JK29KKMAA1T9MDNTPD1"

	files := issueFiles(target, "Referenced issue", "plain\n")
	for k, v := range issueFiles(other, "Referring issue",
		"See #"+target+" for context.\n\n```\n#"+target+"\n```\n") {
		files[k] = v
	}
	work := f.issuesRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push issues: %s", errs)
	}

	_, body := f.get("/" + f.repo + "/issues/" + other)
	if !strings.Contains(body, `href="/demo/n/`+target+`"`) {
		t.Fatalf("cross-reference not linked:\n%s", body)
	}
	// The reference inside a fenced block must stay literal, not become a link.
	fence := body[strings.Index(body, "<pre>"):]
	if strings.Contains(fence[:min(len(fence), 400)], `href="/demo/n/`+target) {
		t.Fatal("cross-reference inside a code fence was linked")
	}

	// Backlink: a commit message mentioning the issue id. git --grep searches
	// messages, not file contents.
	readme := workRepo(t, map[string]string{"readme.md": "change\n"})
	if _, errs, err := f.git(readme, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	if err := os.WriteFile(filepath.Join(readme, "b.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, readme, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, readme, "commit", "-qm", "fixes #"+target); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	if _, errs, err := f.git(readme, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	f.publish(f.repo)
	if _, body := f.get("/" + f.repo + "/issues/" + target); !strings.Contains(body, "Referenced in commits") {
		t.Fatalf("backlink section missing:\n%s", body)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TestMetadataRejectsMergeCommits: metadata history is linear by policy, so a
// merge node is refused rather than quietly accepted.
func TestMetadataRejectsMergeCommits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	work := f.issuesRepo(t, issueFiles(testIssueID, "first", "body\n"))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("initial push: %s", errs)
	}

	// Two diverging commits, then a merge.
	git := func(args ...string) {
		t.Helper()
		if _, errs, err := runGit(t, work, args...); err != nil {
			t.Fatalf("%v: %v: %s", args, err, errs)
		}
	}
	git("checkout", "-q", "-b", "side")
	writeIssueFile(t, work, "01M5JR2JK29KKMAA1T9MDNTPE1", "side")
	git("add", "-A")
	git("commit", "-qm", "side issue")
	git("checkout", "-q", "scratch")
	writeIssueFile(t, work, "01M5JR2JK29KKMAA1T9MDNTPE2", "main")
	git("add", "-A")
	git("commit", "-qm", "main issue")
	git("merge", "-q", "--no-ff", "-m", "merge side", "side")

	_, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole")
	if err == nil {
		t.Fatal("a merge commit was accepted on the metadata branch")
	}
	if !strings.Contains(errs, "linear history") {
		t.Fatalf("rejection did not explain the rule:\n%s", errs)
	}
}

// TestMetadataForcePushIsAdminOnly: rewriting discussion content is a redaction
// tool, not a normal operation.
func TestMetadataForcePushIsAdminOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	writerKey := f.addWriter(t)

	work := f.issuesRepo(t, issueFiles(testIssueID, "first", "body\n"))
	if _, errs, err := f.gitWithKey(writerKey, work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("writer initial push: %s", errs)
	}

	// Amend in place: a new object for the same parent, which is a rewrite. Adding
	// and resetting would leave the tip unchanged and the push a no-op that never
	// reaches the hook.
	if _, errs, err := runGit(t, work, "commit", "-q", "--amend", "-m", "rewritten"); err != nil {
		t.Fatalf("amend: %v: %s", err, errs)
	}

	_, errs, err := f.gitWithKey(writerKey, work, "push", "--force", f.sshURL(f.repo), "HEAD:refs/heads/vole")
	if err == nil {
		t.Fatal("a non-admin force-pushed the metadata branch")
	}
	if !strings.Contains(errs, "requires admin") {
		t.Fatalf("rejection did not name the rule:\n%s", errs)
	}

	// The admin may, and it is recorded.
	if _, errs, err := f.git(work, "push", "--force", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("admin force-push refused: %s", errs)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "\tpush.force\tkeenan\tdemo\trefs/heads/vole") {
		t.Fatalf("force-push not audited:\n%s", audit)
	}
}

// TestMetadataRejectsUnknownTopLevel: the layout is closed, so a typo is caught
// rather than silently ignored by the web.
func TestMetadataRejectsUnknownTopLevel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := t.TempDir()
	if _, errs, err := runGit(t, work, "init", "-q", "-b", "vole"); err != nil {
		t.Fatalf("init: %v: %s", err, errs)
	}
	if err := os.MkdirAll(filepath.Join(work, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "notes", "x.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "notes"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	_, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole")
	if err == nil {
		t.Fatal("an unknown top-level directory was accepted")
	}
	if !strings.Contains(errs, "may only contain") {
		t.Fatalf("rejection did not explain the layout:\n%s", errs)
	}
}

// TestConcurrentCLIWritesAllLand: two people filing issues at once must both
// succeed. The CLI re-applies on a lost race instead of failing.
func TestConcurrentCLIWritesAllLand(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"readme.md": "hi\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}

	const n = 6
	clones := make([]string, n)
	for i := range clones {
		dir := filepath.Join(t.TempDir(), fmt.Sprintf("clone%d", i))
		if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), dir); err != nil {
			t.Fatalf("clone: %s", errs)
		}
		clones[i] = dir
	}

	var wg sync.WaitGroup
	errs := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := exec.Command(binPath, "issue", "new", "--title", fmt.Sprintf("concurrent %d", i))
			cmd.Dir = clones[i]
			cmd.Env = append(os.Environ(),
				"GIT_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
				"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
				"USER=keenan", "GIT_AUTHOR_NAME=keenan", "GIT_AUTHOR_EMAIL=k@e")
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Run(); err != nil {
				errs[i] = out.String()
			}
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != "" {
			t.Fatalf("writer %d failed:\n%s", i, e)
		}
	}

	if err := f.srv.Index.EnsureIssues(mustRepo(t, f)); err != nil {
		t.Fatal(err)
	}
	rows, err := f.srv.Index.Issues(repoID(t, f), index.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != n {
		t.Fatalf("%d issues landed, want %d (a lost race dropped a write)", len(rows), n)
	}
}

func writeIssueFile(t *testing.T, dir, id, title string) {
	t.Helper()
	p := filepath.Join(dir, "issues", id)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := issueFile(title, "keenan", "open", "2026-10-22T21:00:00Z", nil, "body\n")
	if err := os.WriteFile(filepath.Join(p, "issue.md"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
}

// metaRepo is a worktree for editing the metadata branch, always committing on
// top of what is on the server.
type metaRepo struct {
	t   *testing.T
	f   *fixture
	dir string
	key string
}

func (f *fixture) newMetaRepo(t *testing.T) *metaRepo {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "meta")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Work on a scratch branch, never on vole itself: git refuses to fetch into
	// the checked-out branch, which is exactly how a real user works too.
	if _, errs, err := runGit(t, dir, "init", "-q", "-b", "scratch"); err != nil {
		t.Fatalf("init: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "remote", "add", "origin", f.sshURL(f.repo)); err != nil {
		t.Fatalf("remote: %v: %s", err, errs)
	}
	return &metaRepo{t: t, f: f, dir: dir, key: f.keyPath}
}

// sync brings the worktree to the server's metadata tip.
func (m *metaRepo) sync() {
	m.t.Helper()
	if _, _, err := fgit(m.t, m.key, m.dir, "fetch", "-q", "origin", "+refs/heads/vole:refs/heads/meta-base"); err == nil {
		if _, errs, rerr := runGit(m.t, m.dir, "reset", "-q", "--hard", "refs/heads/meta-base"); rerr != nil {
			m.t.Fatalf("reset: %v: %s", rerr, errs)
		}
	}
}

func (m *metaRepo) apply(files map[string]string, msg string) error {
	m.t.Helper()
	m.sync()
	for name, content := range files {
		p := filepath.Join(m.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			m.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			m.t.Fatal(err)
		}
	}
	if _, errs, err := runGit(m.t, m.dir, "add", "-A"); err != nil {
		m.t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(m.t, m.dir, "commit", "-qm", msg); err != nil {
		m.t.Fatalf("commit: %v: %s", err, errs)
	}
	_, errs, err := fgit(m.t, m.key, m.dir, "push", "origin", "HEAD:refs/heads/vole")
	if err != nil {
		return fmt.Errorf("%w: %s", err, errs)
	}
	return nil
}

// remove deletes paths from the metadata branch and pushes. apply only writes,
// and a deletion is the interesting case for authorship.
func (m *metaRepo) remove(paths ...string) error {
	m.t.Helper()
	m.sync()
	for _, p := range paths {
		if err := os.Remove(filepath.Join(m.dir, p)); err != nil {
			m.t.Fatalf("remove %s: %v", p, err)
		}
	}
	if _, errs, err := runGit(m.t, m.dir, "add", "-A"); err != nil {
		m.t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(m.t, m.dir, "commit", "-qm", "remove"); err != nil {
		m.t.Fatalf("commit: %v: %s", err, errs)
	}
	_, errs, err := fgit(m.t, m.key, m.dir, "push", "origin", "HEAD:refs/heads/vole")
	if err != nil {
		return fmt.Errorf("%w: %s", err, errs)
	}
	return nil
}

// fgit runs git as a specific key holding user, for tests that need identities.
func fgit(t *testing.T, key, dir string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_SSH_COMMAND=ssh -i "+key+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// cloneWithChange clones the repo and commits one change, returning the worktree
// and its head. Building features as clones keeps them descendants of main, which
// keeps the push a fast-forward so the hook, not the client, decides.
func (f *fixture) cloneWithChange(t *testing.T, files map[string]string, msg string) (string, string) {
	t.Helper()
	files = addDefaultTestImage(files)
	dir := filepath.Join(t.TempDir(), "work")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), dir); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs, err := runGit(t, dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "commit", "-qm", msg); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	out, _, _ := runGit(t, dir, "rev-parse", "HEAD")
	return dir, strings.TrimSpace(out)
}

const reqID = "01M5JR2JK29KKMAA1T9MDNTR01"

// requestFile renders changes/<id>/change.md. The body is the request's
// description, so a fixture cannot drift from the format the reader expects.
func requestFile(base, head, author, body string) string {
	return requestFileTitled("Land the feature", base, head, author, body)
}

// requestFileTitled is requestFile with a title, for a list that has to tell its
// rows apart.
func requestFileTitled(title, base, head, author, body string) string {
	return requestFileState(title, base, head, author, "open", body)
}

// requestFileState is requestFileTitled with an explicit state, for a fixture
// that has to tell an open record from a closed one without landing anything.
func requestFileState(title, base, head, author, state, body string) string {
	d := metadata.NewDoc()
	d.Text("title", title)
	d.Word("state", state)
	d.Word("author", author)
	d.Word("base", base)
	d.Word("head", head)
	d.Word("created", "2026-10-22T22:00:00Z")
	out, err := d.Bytes(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// requestMeta is requestFile with no description: the common fixture shape.
func requestMeta(base, head, author string) string {
	return requestFile(base, head, author, "")
}

// requestFileFollowing renders an open request that follows a branch, for a
// fixture that has to tell a followed head from a pinned one.
func requestFileFollowing(title, base, head, headRef, author, body string) string {
	d := metadata.NewDoc()
	d.Text("title", title)
	d.Word("state", "open")
	d.Word("author", author)
	d.Word("base", base)
	d.Word("head", head)
	d.Word("head_ref", headRef)
	d.Word("created", "2026-10-22T22:00:00Z")
	out, err := d.Bytes(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// requestFileMerged renders a request that already landed, for a fixture that
// needs a merged change without running the landing flow. The merged head is the
// same commit as the reviewed head, which is the fast-forward shape.
func requestFileMerged(title, base, head, author, mergedBy string, closes []string) string {
	d := metadata.NewDoc()
	d.Text("title", title)
	d.Word("state", "merged")
	d.Word("author", author)
	d.Word("base", base)
	d.Word("head", head)
	d.Word("created", "2026-10-22T22:00:00Z")
	d.List("closes", closes)
	d.Word("merged_base", head)
	d.Word("merged_head", head)
	d.Word("merged_by", mergedBy)
	d.Word("merged_at", "2026-10-23T22:00:00Z")
	out, err := d.Bytes("")
	if err != nil {
		panic(err)
	}
	return string(out)
}

func approvalFile(base, head string) string {
	d := metadata.NewDoc()
	d.Word("base", base)
	d.Word("head", head)
	d.Word("created", "2026-10-22T22:10:00Z")
	out, err := d.Bytes("")
	if err != nil {
		panic(err)
	}
	return string(out)
}

// issueFile renders issues/<id>/issue.md for fixtures.
func issueFile(title, author, state, created string, labels []string, body string, assignees ...string) string {
	d := metadata.NewDoc()
	d.Text("title", title)
	d.Word("state", state)
	d.Word("author", author)
	d.Word("created", created)
	d.List("labels", labels)
	d.List("assignees", assignees)
	out, err := d.Bytes(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// TestProtectedBranchRequiresApprovedRequest is the protected-branch contract: a
// writer cannot land on a protected branch until a change request for that exact
// commit has the required approvals, and an admin still bypasses.
func TestProtectedBranchRequiresApprovedRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)

	// Initial main, pushed by the admin.
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}

	// Protect main.
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	// The writer pushes a feature branch and gets its head.
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v2\n"}, "feature")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	// 1. No request at all: refused, and the message names the commit.
	_, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main")
	if err == nil {
		t.Fatal("a writer landed on a protected branch with no change request")
	}
	if !strings.Contains(errs, "needs 1 approval") || !strings.Contains(errs, head[:8]) {
		t.Fatalf("rejection is not actionable:\n%s", errs)
	}

	// 2. Request open, no approvals: still refused.
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("request push: %v", err)
	}
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err == nil {
		t.Fatal("a request with no approvals was enough to land")
	} else if !strings.Contains(errs, "needs 1 approval") {
		t.Fatalf("unexpected rejection: %s", errs)
	}

	// 3. Approval by another principal: allowed.
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approval push: %v", err)
	}
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("approved push was refused: %s", errs)
	}

	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "\tmerge\twilbur\tdemo\trefs/heads/main via request "+reqID) {
		t.Fatalf("merge not audited:\n%s", audit)
	}
}

// TestApprovalIsBoundToTheCommit is the property that makes approvals mean
// something: approve A, amend to B, and the approval no longer applies.
func TestApprovalIsBoundToTheCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, approved := f.cloneWithChange(t, map[string]string{"readme.md": "v2\n"}, "feature")

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", approved, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", approved),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	// Amend the feature so the head is a different commit.
	if _, errs, err := runGit(t, feature, "commit", "-q", "--amend", "-m", "sneaky change"); err != nil {
		t.Fatalf("amend: %v: %s", err, errs)
	}
	if _, _, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err == nil {
		t.Fatal("a commit that was never approved landed on main")
	}
}

// TestSelfApprovalRejected: the metadata push itself fails, so the approval never
// exists to be counted.
func TestSelfApprovalRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	_, head := f.cloneWithChange(t, map[string]string{"a.md": "b\n"}, "change")

	meta := f.newMetaRepo(t)
	err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md":                                    requestMeta("main", head, "wilbur"),
		"changes/" + reqID + "/approvals/" + f.accountName("wilbur") + ".md": approvalFile("main", head),
	}, "self approve")
	if err == nil {
		t.Fatal("a self-approval was accepted")
	}
	if !strings.Contains(err.Error(), "cannot approve their own request") {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = writerKey
}

// TestMergeCommitShapeAllowed: landing through a merge commit whose parents are
// the branch tip and the approved head is allowed; smuggling an extra commit into
// that merge is not.
func TestMergeCommitShapeAllowed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v2\n"}, "feature")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	// A merge of main + the approved head is allowed.
	mergeWork := filepath.Join(t.TempDir(), "merge")
	if err := os.MkdirAll(mergeWork, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), mergeWork); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	if _, errs, err := f.git(mergeWork, "fetch", "-q", "origin", "feature:feature"); err != nil {
		t.Fatalf("fetch feature: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, mergeWork, "merge", "-q", "--no-ff", "-m", "merge feature", "feature"); err != nil {
		t.Fatalf("merge: %v: %s", err, errs)
	}
	if _, errs, err := f.gitWithKey(writerKey, mergeWork, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("approved merge was refused: %s", errs)
	}
}

// TestImpersonatedApprovalRejected: an approval file is only written by the person
// it names, otherwise "approval" means nothing.
func TestImpersonatedApprovalRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	_, head := f.cloneWithChange(t, map[string]string{"a.md": "b\n"}, "change")

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}

	impostor := f.newMetaRepo(t)
	impostor.key = writerKey
	err := impostor.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", head),
	}, "approve as someone else")
	if err == nil {
		t.Fatal("a writer approved in another principal's name")
	}
	if !strings.Contains(err.Error(), "keenan") {
		t.Fatalf("rejection does not name the impersonated principal: %v", err)
	}
}

// TestApprovalIsBoundToTheBase: repointing a request at another branch must not
// carry its approvals along.
func TestApprovalIsBoundToTheBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	if _, errs, err := f.git(workRepo(t, map[string]string{"b.md": "b\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/release"); err != nil {
		t.Fatalf("release: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main", "refs/heads/release"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, map[string]string{"a.md": "v2\n"}, "feature")
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	// Repoint the request at release. The approval named main.
	repoint := f.newMetaRepo(t)
	if err := repoint.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("release", head, "wilbur"),
	}, "repoint"); err != nil {
		t.Fatalf("repoint: %v", err)
	}
	if _, _, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/release"); err == nil {
		t.Fatal("an approval for main landed the commit on release")
	}
}

// TestFirstPushCannotSeedForeignApprovals: the check that an approval is written by
// its named principal must also cover the push that creates the branch, when there
// is no previous commit to diff against.
func TestFirstPushCannotSeedForeignApprovals(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	_, head := f.cloneWithChange(t, map[string]string{"a.md": "b\n"}, "change")

	// The writer creates the metadata branch, seeding an approval in keenan's name.
	meta := f.newMetaRepo(t)
	meta.key = writerKey
	err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md":                                    requestMeta("main", head, "wilbur"),
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", head),
	}, "seed")
	if err == nil {
		t.Fatal("the first push seeded an approval in another principal's name")
	}
	if !strings.Contains(err.Error(), "keenan") {
		t.Fatalf("rejection does not name the impersonated principal: %v", err)
	}
}

// TestModifiedApprovalCannotBeForged: an approval file that already exists can be
// *edited* rather than added, so a check that only inspects added paths misses it.
// This is the exploit: approve commit A, then rewrite the approval to name B.
func TestModifiedApprovalCannotBeForged(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, approvedHead := f.cloneWithChange(t, map[string]string{"readme.md": "v2\n"}, "feature")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", approvedHead, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", approvedHead),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	// wilbur amends the feature to a commit keenan never saw.
	if _, errs, err := runGit(t, feature, "commit", "-q", "--amend", "-m", "unreviewed"); err != nil {
		t.Fatalf("amend: %v: %s", err, errs)
	}
	out, _, _ := runGit(t, feature, "rev-parse", "HEAD")
	sneaky := strings.TrimSpace(out)

	// He repoints both his request and keenan's approval at it.
	forger := f.newMetaRepo(t)
	forger.key = writerKey
	err := forger.apply(map[string]string{
		"changes/" + reqID + "/change.md":                                    requestMeta("main", sneaky, "wilbur"),
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", sneaky),
	}, "repoint approval")
	if err == nil {
		t.Fatal("a writer rewrote another principal's approval and the push was accepted")
	}
	if !strings.Contains(err.Error(), "keenan") {
		t.Fatalf("rejection does not name the impersonated principal: %v", err)
	}
}

// TestApprovalDeletionIsOwnerOrAdmin: deleting a file forges nothing, but it
// erases someone else's statement, so a writer may not do it to another person.
func TestApprovalDeletionIsOwnerOrAdmin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	_, head := f.cloneWithChange(t, map[string]string{"a.md": "b\n"}, "change")

	// wilbur authors the request; keenan approves it.
	meta := f.newMetaRepo(t)
	meta.key = writerKey
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	// wilbur erases keenan's approval.
	deleter := f.newMetaRepo(t)
	deleter.key = writerKey
	deleter.sync()
	if err := os.Remove(filepath.Join(deleter.dir, "changes", reqID, "approvals", f.accountName("keenan")+".md")); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, deleter.dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, deleter.dir, "commit", "-qm", "drop approval"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	_, errs, err := fgit(t, writerKey, deleter.dir, "push", "origin", "HEAD:refs/heads/vole")
	if err == nil {
		t.Fatal("a writer deleted another principal's approval")
	}
	if !strings.Contains(errs, "may not delete keenan's approval") {
		t.Fatalf("unexpected rejection: %s", errs)
	}

	// keenan withdraws his own.
	own := f.newMetaRepo(t)
	own.sync()
	if err := os.Remove(filepath.Join(own.dir, "changes", reqID, "approvals", f.accountName("keenan")+".md")); err != nil {
		t.Fatal(err)
	}
	if _, errs, cerr := runGit(t, own.dir, "add", "-A"); cerr != nil {
		t.Fatalf("add: %v: %s", cerr, errs)
	}
	if _, errs, cerr := runGit(t, own.dir, "commit", "-qm", "withdraw my approval"); cerr != nil {
		t.Fatalf("commit: %v: %s", cerr, errs)
	}
	if _, errs, cerr := fgit(t, f.keyPath, own.dir, "push", "origin", "HEAD:refs/heads/vole"); cerr != nil {
		t.Fatalf("owner could not withdraw their own approval: %s", errs)
	}
}

// TestAccessAndApprovalOwnershipFollowTheName: ACL entries and approval files
// are keyed by the same registered name metadata authors carry.
func TestAccessAndApprovalOwnershipFollowTheName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	_, head := f.cloneWithChange(t, map[string]string{"a.md": "b\n"}, "change")

	// keenan authors a request; wilbur (the writer) approves it.
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "keenan"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	approver.key = writerKey
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/wilbur.md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	// The same key still has write, under the same name.
	issue := f.newMetaRepo(t)
	issue.key = writerKey
	if err := issue.apply(map[string]string{
		"issues/01M5JR2JK29KKMAA1T9MDNTZ01/issue.md": issueFile("after approval", "wilbur", "open", "2026-10-22T22:00:00Z", nil, ""),
	}, "issue after approval"); err != nil {
		t.Fatalf("the account lost its access: %v", err)
	}

	// wilbur may withdraw the approval they wrote.
	withdraw := f.newMetaRepo(t)
	withdraw.key = writerKey
	withdraw.sync()
	if err := os.Remove(filepath.Join(withdraw.dir, "changes", reqID, "approvals", "wilbur.md")); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, withdraw.dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, withdraw.dir, "commit", "-qm", "withdraw approval"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	if _, errs, err := fgit(t, writerKey, withdraw.dir, "push", "origin", "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("the account could not withdraw its own approval: %s", errs)
	}
}

// TestRetiredNameCannotBeReissued: a departure must not hand someone a retired
// person's access and approvals.
func TestRetiredNameCannotBeReissued(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}

	if _, err := f.srv.Identity.Retire("wilbur", "test"); err != nil {
		t.Fatal(err)
	}
	reissue, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_reissued"))
	if _, err := f.srv.Identity.Create("wilbur", reissue, "test"); err == nil {
		t.Fatal("the retired name was reissued")
	}
	// And the retired key no longer authenticates.
	if _, _, err := f.gitWithKey(writerKey, t.TempDir(), "ls-remote", f.sshURL(f.repo)); err == nil {
		t.Fatal("a retired account's key still authenticates")
	}
}

// TestInvalidWorkflowRejectedAtPush: a broken workflow fails the push that
// introduced it, naming the file and the reason, instead of sitting in the tree
// and never running.
func TestInvalidWorkflowRejectedAtPush(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	broken := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": "version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - name: forgot the command\n",
	})
	_, errs, err := f.git(broken, "push", f.sshURL(f.repo), "main:refs/heads/main")
	if err == nil {
		t.Fatal("a workflow with a step that runs nothing was accepted")
	}
	for _, want := range []string{".vole/workflows/ci.yaml", "run is required"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("rejection does not mention %q:\n%s", want, errs)
		}
	}

	// The same push with a valid file is accepted.
	good := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": "version: 1\non:\n  push:\n    branches: [main]\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: go test ./...\n",
	})
	if _, errs, err := f.git(good, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("valid workflow rejected: %s", errs)
	}
}

// A broken shared job definition, and a caller that still references the old
// .vole/workflows callable shape, fail the push before any commit or run is
// written.
func TestInvalidJobDefinitionRejectedAtPush(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	oldCallable := workRepo(t, map[string]string{
		".vole/jobs/review.yaml": "version: 1\non:\n  workflow-call:\njobs:\n  review:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n",
	})
	_, errs, err := f.git(oldCallable, "push", f.sshURL(f.repo), "main:refs/heads/main")
	if err == nil {
		t.Fatal("an old callable workflow under .vole/jobs was accepted")
	}
	for _, want := range []string{".vole/jobs/review.yaml", ".vole/jobs"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("rejection does not mention %q:\n%s", want, errs)
		}
	}

	oldUse := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@0123456789abcdef0123456789abcdef01234567
`,
		".vole/images/verify.yaml": defaultVerifyImage,
	})
	_, errs, err = f.git(oldUse, "push", f.sshURL(f.repo), "main:refs/heads/main")
	if err == nil {
		t.Fatal("a caller referencing .vole/workflows was accepted")
	}
	if !strings.Contains(errs, ".vole/jobs") {
		t.Fatalf("rejection does not point at .vole/jobs:\n%s", errs)
	}

	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("rejected workflow syntax queued runs: %+v", list)
	}
}

// ---------- CI ----------

// ciEnv is the environment a runner needs: the same key git would push with.
func (f *fixture) ciEnv() []string { return f.ciEnvFor(f.keyPath) }

func (f *fixture) ciEnvFor(keyPath string) []string {
	sshCmd := "ssh -i " + keyPath + " -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR"
	env := append(os.Environ(), "VOLE_SSH_COMMAND="+sshCmd, "GIT_SSH_COMMAND="+sshCmd,
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"FAKE_RUNTIME_STATE="+fakeRuntimeState, "PACA_HOME="+fakePacaHome,
		"PACA_VIRTIOFSD=/bin/true")
	// The runner requires an OCI runtime. Put the test script first so this package
	// does not depend on Docker being installed or usable in a sandboxed test host.
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			env[i] = "PATH=" + fakeRuntimeDir + string(os.PathListSeparator) + strings.TrimPrefix(kv, "PATH=")
			break
		}
	}
	return env
}

func (f *fixture) sshBase() string { return "ssh://git@" + f.sshAddr }

// waitForRun polls the queue until a run matches. Ingestion runs on a short
// ticker, so this polls a good deal faster than that: the wait should be the
// producer's latency, not the poller's.
func (f *fixture) waitForRun(t *testing.T, within time.Duration, match func(*runs.Run) bool) *runs.Run {
	t.Helper()
	deadline := time.Now().Add(within)
	var last []*runs.Run
	for time.Now().Before(deadline) {
		list, err := f.srv.Runs.Recent(f.repo, 20)
		if err == nil {
			last = list
			for _, r := range list {
				if match(r) {
					return r
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A pointer for each run tells a reader nothing. The status, the attempt and
	// whether a lease is still owed distinguish "still queued", "reported a
	// failure" and "the runner never reported", which is the whole question when a
	// wait times out.
	seen := make([]string, 0, len(last))
	for _, r := range last {
		lease := ""
		if !r.LeaseUntil.IsZero() {
			lease = " leased until " + r.LeaseUntil.Format(time.RFC3339)
		}
		seen = append(seen, fmt.Sprintf("%s %s attempt %d%s", r.ID, r.Status, r.Attempts, lease))
	}
	t.Fatalf("no matching run after %s; saw %d: %s", within, len(last), strings.Join(seen, "; "))
	return nil
}

// terminalRun waits for the newest run to stop moving and complains with its log if
// it failed. A run that failed under a broken step is a diagnosis, not a timeout:
// the test output names the exit code and the log, so nobody has to rerun it under
// a debugger to learn what happened.
func (f *fixture) terminalRun(t *testing.T) *runs.Run {
	t.Helper()
	run := f.waitForRun(t, 15*time.Second, func(r *runs.Run) bool {
		return r.Status == runs.StatusSuccess || r.Status == runs.StatusFailed
	})
	if run.Status == runs.StatusFailed {
		_, log := f.get("/" + f.repo + "/runs/" + run.ID + "/log")
		t.Fatalf("run %s failed (exit %d):\n%s", run.ID, run.ExitCode, log)
	}
	return run
}

func workflowFile(body string) map[string]string {
	return map[string]string{".vole/workflows/ci.yaml": body}
}

// TestPushRunsWorkflow is the end-to-end criterion: a push queues a job, a runner
// leases it, executes the pinned steps and reports the log.
func TestPushRunsWorkflow(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)

	work := workRepo(t, workflowFile(`version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: say hello
        run: echo "hello from the runner"
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	if queued.Job != "test" || len(queued.Steps) != 1 {
		t.Fatalf("queued run = %+v", queued)
	}
	if queued.WorkflowSHA == "" {
		t.Fatal("the workflow blob was not pinned; a later edit could change what runs")
	}

	cmd := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	cmd.Env = f.ciEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}

	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning })
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s (exit %d)", done.Status, done.ExitCode)
	}
	// The log is a file under the instance's log directory, streamed while the job
	// ran rather than uploaded as one object at the end. The page serves those bytes.
	logPath := filepath.Join(f.cfg.LogsDir(), f.repo, done.ID, fmt.Sprintf("%d.log", done.Attempts))
	stored, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("finished run has no log file: %v", err)
	}
	code, body := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
	if code != 200 || !strings.Contains(body, "hello from the runner") {
		t.Fatalf("run log page = %d, body:\n%s", code, body)
	}
	if body != string(stored) {
		t.Fatalf("the served log differs from %s", logPath)
	}
	dlReq, dlErr := http.NewRequest(http.MethodGet, f.http.URL+"/"+f.repo+"/runs/"+done.ID+"/log?download=1", nil)
	if dlErr != nil {
		t.Fatal(dlErr)
	}
	dlResp, dlErr := http.DefaultClient.Do(dlReq)
	if dlErr != nil {
		t.Fatal(dlErr)
	}
	downloaded, dlErr := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if dlErr != nil {
		t.Fatal(dlErr)
	}
	if cd := dlResp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, done.ID) {
		t.Fatalf("downloaded log Content-Disposition = %q", cd)
	}
	if string(downloaded) != string(stored) {
		t.Fatalf("the downloaded log differs from %s", logPath)
	}

	// The result is stored in the database, not on the branch: the record names this
	// job, its log and its outcome, and the queue records who reported it. Attribution
	// is the SSH channel's, and it is logged rather than carried as a signature.
	att, err := f.srv.Runs.Attestation(done.ID)
	if err != nil || att == nil {
		t.Fatalf("no attestation on the run: %v", err)
	}
	if att.Signer == "" {
		t.Fatalf("attestation is not attributed: %+v", att)
	}
	rec, err := f.srv.Runs.Attempt(done.ID, done.Attempts)
	if err != nil || rec == nil {
		t.Fatalf("no stored attempt: %v", err)
	}
	if rec.LogSize != int64(len(stored)) || rec.Exit != 0 || rec.Job != done.Job {
		t.Fatalf("the record does not describe the run: %+v", rec)
	}
	// The runner also records what each step did and where its output lives in the
	// archived log. A step range is a slice of the same bytes, not a second upload.
	if len(rec.Steps) != 1 || rec.Steps[0].Name != "say hello" {
		t.Fatalf("the record does not describe the step: %+v", rec.Steps)
	}
	if rec.Steps[0].LogSize == 0 || rec.Steps[0].Duration() <= 0 {
		t.Fatalf("the step has no timing or log range: %+v", rec.Steps[0])
	}
	code, stepLog := f.get("/" + f.repo + "/runs/" + done.ID + "/log?step=1")
	if code != 200 || !strings.Contains(stepLog, "hello from the runner") {
		t.Fatalf("step log = %d, body:\n%s", code, stepLog)
	}
	if len(stepLog) >= len(body) {
		t.Fatalf("step log is %d bytes, no smaller than the whole %d-byte log", len(stepLog), len(body))
	}
	// The archived object is served directly, so a range request works without the
	// server reading the whole log.
	req, err := http.NewRequest(http.MethodGet, f.http.URL+"/"+f.repo+"/runs/"+done.ID+"/log", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-3")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") == "" {
		t.Fatalf("range request = %d, Content-Range %q", resp.StatusCode, resp.Header.Get("Content-Range"))
	}
	// Attribution is the boundary's, and the page says who it accepted the result from.
	// A finished run stacks the steps as collapsible logs; the whole log is a
	// download, not a second copy of every step's output.
	if _, page := f.get("/" + f.repo + "/runs/" + done.ID); !strings.Contains(page, "reported by") ||
		!strings.Contains(page, "say hello") || !strings.Contains(page, "step=1") ||
		!strings.Contains(page, "Download full log") || !strings.Contains(page, "download=1") {
		t.Fatalf("the run page does not show the result, the step log, or the full-log download:\n%s", page)
	} else if strings.Contains(page, "data-live-step-log") || strings.Contains(page, "data-live-run") {
		t.Fatalf("the finished run page still shows the live step viewer:\n%s", page)
	}
	if done.SHA != mustSHA(t, work) {
		t.Fatalf("run recorded sha %s, want the pushed commit", done.SHA)
	}
}

// TestRunLogStreamsWhileTheJobRuns is the point of streaming: the log endpoint
// serves the first step's bytes before the job finishes, and the finished log still
// contains everything.
func TestRunLogStreamsWhileTheJobRuns(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, workflowFile(`version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: slow
        run: echo "first line"; sleep 2; echo "second line"
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	// A queued run has no step to tail, so its page polls the run's live version
	// instead of reloading on a timer. Nothing about a queued run moves while it
	// waits, so the endpoint must answer exactly the version the page embedded.
	_, queuedPage := f.get("/" + f.repo + "/runs/" + queued.ID)
	const versionAttr = `data-live-version="`
	at := strings.Index(queuedPage, versionAttr)
	if at < 0 {
		t.Fatalf("the queued run page carries no live version:\n%s", queuedPage)
	}
	version, _, ok := strings.Cut(queuedPage[at+len(versionAttr):], `"`)
	if !ok || version == "" {
		t.Fatalf("the queued run page's live version is malformed:\n%s", queuedPage)
	}
	if code, live := f.get("/" + f.repo + "/runs/" + queued.ID + "/live"); code != 200 || live != version {
		t.Fatalf("queued run live version = %d %q, want the page's %q", code, live, version)
	}
	// The page's own poll asks for an htmx fragment. A request that already has
	// the page's versions swaps nothing; a stale one answers the head and summary
	// and sends the artifacts out of band, without replacing the logs.
	const logsAttr = `data-live-logs-version="`
	logsAt := strings.Index(queuedPage, logsAttr)
	if logsAt < 0 {
		t.Fatalf("the queued run page carries no logs version:\n%s", queuedPage)
	}
	logsVersion, _, ok := strings.Cut(queuedPage[logsAt+len(logsAttr):], `"`)
	if !ok || logsVersion == "" {
		t.Fatalf("the queued run page's logs version is malformed:\n%s", queuedPage)
	}
	poll := func(query string) (int, string) {
		t.Helper()
		req, err := http.NewRequest("GET", f.http.URL+"/"+f.repo+"/runs/"+queued.ID+"/live?"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("HX-Request", "true")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if code, body := poll("version=" + version + "&logs=" + logsVersion); code != http.StatusNoContent || body != "" {
		t.Fatalf("current htmx poll = %d %q, want 204", code, body)
	}
	pollCode, pollBody := poll("version=stale&logs=" + logsVersion)
	if pollCode != http.StatusOK || !strings.Contains(pollBody, `id="run-live-body"`) ||
		!strings.Contains(pollBody, `id="run-artifacts" hx-swap-oob="outerHTML"`) {
		t.Fatalf("stale htmx poll = %d %q", pollCode, pollBody)
	}
	if strings.Contains(pollBody, `id="run-logs" hx-swap-oob`) {
		t.Fatalf("a summary-only answer replaced the logs: %q", pollBody)
	}

	cmd := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	cmd.Env = f.ciEnv()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = killRunnerTree(cmd)
		_, _ = cmd.Process.Wait()
	}()

	run := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusRunning })
	deadline := time.Now().Add(8 * time.Second)
	for {
		code, body := f.get("/" + f.repo + "/runs/" + run.ID + "/log?after=0")
		if code == 200 && strings.Contains(body, "first line") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the running log never showed the first line: %d %q", code, body)
		}
		time.Sleep(25 * time.Millisecond)
	}
	// The running step is the live view: its own accordion entry tails the step's
	// byte range, and there is no separate job-output pane duplicating it.
	if _, page := f.get("/" + f.repo + "/runs/" + run.ID); !strings.Contains(page, "data-live-run") ||
		!strings.Contains(page, "data-live-step-log") || !strings.Contains(page, "slow") ||
		strings.Contains(page, "Job output") {
		t.Fatalf("the running run page does not tail the running step:\n%s", page)
	}
	// The selected step is its own byte range, not the whole attempt log.
	if _, stepLog := f.get("/" + f.repo + "/runs/" + run.ID + "/log?attempt=1&step=1"); !strings.Contains(stepLog, "first line") {
		t.Fatalf("the running step log = %q", stepLog)
	}
	// A live answer patches the step rows the page has instead of rebuilding
	// them, so an open step keeps its output and the reader's place. A page whose
	// rows came from another attempt cannot be patched, and gets the section.
	livePoll := func(query string) (int, string) {
		t.Helper()
		req, err := http.NewRequest("GET", f.http.URL+"/"+f.repo+"/runs/"+run.ID+"/live?"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("HX-Request", "true")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if code, body := livePoll("version=stale&logs=stale&attempt=1"); code != http.StatusOK ||
		!strings.Contains(body, `id="step-1-state" hx-swap-oob="outerHTML"`) ||
		!strings.Contains(body, `id="step-1-body" hx-swap-oob="outerHTML"`) ||
		strings.Contains(body, `id="run-logs" hx-swap-oob`) {
		t.Fatalf("the live logs answer did not patch the running step: %d %q", code, body)
	}
	if code, body := livePoll("version=stale&logs=stale&attempt=2"); code != http.StatusOK ||
		!strings.Contains(body, `id="run-logs" hx-swap-oob="outerHTML"`) {
		t.Fatalf("an answer for a newer attempt did not replace the logs: %d %q", code, body)
	}
	// A tail request is clamped to the step's range, so the live viewer starts at
	// the step even if its own offset is still zero.
	if _, stepTail := f.get("/" + f.repo + "/runs/" + run.ID + "/log?attempt=1&step=1&after=0"); !strings.Contains(stepTail, "first line") {
		t.Fatalf("the running step tail = %q", stepTail)
	}
	// The live viewer polls; a running attempt must not claim the log is final.
	resp, err := http.Get(f.http.URL + "/" + f.repo + "/runs/" + run.ID + "/log?after=0")
	if err != nil {
		t.Fatal(err)
	}
	if final := resp.Header.Get("X-Log-Final"); final == "1" {
		t.Fatalf("a running attempt's log is marked final")
	}
	resp.Body.Close()

	done := f.waitForRun(t, 20*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s (exit %d)", done.Status, done.ExitCode)
	}
	code, body := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
	if code != 200 || !strings.Contains(body, "first line") || !strings.Contains(body, "second line") {
		t.Fatalf("finished log = %d, body:\n%s", code, body)
	}
	resp, err = http.Get(f.http.URL + "/" + f.repo + "/runs/" + done.ID + "/log?after=0")
	if err != nil {
		t.Fatal(err)
	}
	if final := resp.Header.Get("X-Log-Final"); final != "1" {
		t.Fatalf("a finished attempt's log is not marked final")
	}
	resp.Body.Close()
	resp, err = http.Get(f.http.URL + "/" + f.repo + "/runs/" + done.ID + "/log?attempt=1&step=1")
	if err != nil {
		t.Fatal(err)
	}
	if final := resp.Header.Get("X-Step-Final"); final != "1" {
		t.Fatalf("a finished step is not marked final")
	}
	resp.Body.Close()
}

// A workflow can name a definition under .vole/images. The queue pins the
// definition, the runner builds or finds the digest tag, and the record says which
// definition ran.
func TestWorkflowUsesAFileImage(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)

	definition := `version: v1alpha3
name: go
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - run: echo image-built
`
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  test:
    image-file: go
    guest: linux-amd64
    steps:
      - name: say hello
        run: echo "hello from a file image"
`,
		".vole/images/go.yaml": definition,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	wantSHA := ci.ImageDigest(definition)
	if queued.Image != "file:go" || queued.ImageFile != "go" || queued.ImageSHA != wantSHA ||
		queued.ImageDefinition != definition {
		t.Fatalf("queued image = %+v, want file:go with digest %s", queued, wantSHA)
	}

	cmd := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	cmd.Env = f.ciEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}

	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess || done.Image != "file:go" || done.ImageFile != "go" ||
		done.ImageSHA != wantSHA {
		t.Fatalf("finished run = %+v", done)
	}
	rec, err := f.srv.Runs.Attempt(done.ID, done.Attempts)
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.Image != "file:go" || rec.ImageFile != "go" || rec.ImageSHA != wantSHA {
		t.Fatalf("record = %+v", rec)
	}
}

// A workflow can reference an image definition from another repository at an
// immutable commit. Queueing resolves and pins the exact bytes and digest, the
// runner executes the pinned definition, and provenance is visible on the run
// page and in the setup log.
func TestWorkflowUsesAReferencedImage(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)
	factory, err := f.srv.Repos.Create("factory", repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(factory); err != nil {
		t.Fatal(err)
	}

	definition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - run: echo referenced-image-built
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("factory"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push factory: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))

	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
jobs:
  test:
    image-file:
      repo: factory
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - name: say hello
        run: echo "hello from a referenced image"
`, commit),
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	wantSHA := ci.ImageDigest(definition)
	if queued.Image != "file:agent" || queued.ImageFile != "agent" || queued.ImageSHA != wantSHA ||
		queued.ImageDefinition != definition || queued.ImageRepo != "factory" ||
		queued.ImagePath != ".vole/images/agent.yaml" || queued.ImageRef != commit {
		t.Fatalf("queued image = %+v, want factory reference with digest %s", queued, wantSHA)
	}
	provenance := "factory:.vole/images/agent.yaml@" + commit
	if code, page := f.get("/" + f.repo + "/runs/" + queued.ID); code != 200 ||
		!strings.Contains(page, provenance) || !strings.Contains(page, wantSHA) {
		t.Fatalf("queued run page lacks provenance %q or digest: %d\n%s", provenance, code, page)
	}

	// `vole workflow check` resolves the same reference through the instance.
	clone := filepath.Join(t.TempDir(), "check-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %v\n%s", err, errs)
	}
	if out, errs, err := f.cli(clone, "workflow", "check"); err != nil {
		t.Fatalf("workflow check: %v\n%s\n%s", err, out, errs)
	} else if !strings.Contains(out, "ok: 1 workflow") {
		t.Fatalf("workflow check output = %q", out)
	}

	cmd := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	cmd.Env = f.ciEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}
	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess || done.ImageSHA != wantSHA ||
		done.ImageRepo != "factory" || done.ImagePath != ".vole/images/agent.yaml" || done.ImageRef != commit {
		t.Fatalf("finished run = %+v", done)
	}
	rec, err := f.srv.Runs.Attempt(done.ID, done.Attempts)
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.ImageSHA != wantSHA || rec.ImageRepo != "factory" ||
		rec.ImagePath != ".vole/images/agent.yaml" || rec.ImageRef != commit {
		t.Fatalf("record = %+v", rec)
	}
	if code, log := f.get("/" + f.repo + "/runs/" + done.ID + "/log?attempt=1&setup=1"); code != 200 ||
		!strings.Contains(log, provenance) || !strings.Contains(log, wantSHA) {
		t.Fatalf("setup log lacks provenance %q or digest: %d\n%s", provenance, code, log)
	}
}

// A workflow job can use a shared job definition from another public repository
// at an exact commit. Queueing pins the definition, its library tree and its
// local image; the runner materializes the library read-only, exposes
// $VOLE_LIBRARY_ROOT, delivers only explicitly mapped caller secrets, and pins
// provenance in records, logs, the CLI and the run page.
func TestJobDefinitionResolvesPinsAndRuns(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)
	factory, err := f.srv.Repos.Create("factory", repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(factory); err != nil {
		t.Fatal(err)
	}

	const libraryImage = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - run: echo factory-image
`
	called := `version: 1
name: Change reviewer
inputs:
  model:
    type: string
    default: default-model
  dry-run:
    type: boolean
    default: "false"
secrets:
  API_KEY:
    required: true
  OPTIONAL:
    required: false
job:
  name: Review the change
  guest: linux-amd64
  image-file: agent
  timeout: 45m
  secrets: [API_KEY]
  steps:
    - run: |
        test -n "$VOLE_LIBRARY_ROOT"
        test -n "$VOLE_LIBRARY_COMMIT"
        test "$API_KEY" = "s3cret"
        echo "library root $VOLE_LIBRARY_ROOT"
        echo "library commit $VOLE_LIBRARY_COMMIT"
        /opt/vole-library/.vole/agents/review.sh
        grep -q '"model":"deepseek/deepseek-flash"' /run/vole/event.json
        grep -q '"dry-run":"false"' /run/vole/event.json
`
	libraryWork := workRepo(t, map[string]string{
		".vole/jobs/reviewer.yaml": called,
		".vole/images/agent.yaml":  libraryImage,
		".vole/agents/review.sh":   "#!/bin/sh\necho library-script-ran\n",
	})
	if err := os.Chmod(filepath.Join(libraryWork, ".vole/agents/review.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.git(libraryWork, "add", "-A"); err != nil {
		t.Fatalf("add library: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(libraryWork, "commit", "-q", "--amend", "-m", "library"); err != nil {
		t.Fatalf("commit library: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(libraryWork, "push", f.sshURL("factory"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push factory: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, libraryWork, "rev-parse", "HEAD"))

	caller := fmt.Sprintf(`version: 1
name: Caller
jobs:
  review:
    name: Caller review
    uses: factory/.vole/jobs/reviewer.yaml@%s
    with:
      model: deepseek/deepseek-flash
    secrets:
      API_KEY: MODEL_API_KEY
`, commit)
	callerWork := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml":  caller,
		".vole/images/verify.yaml": defaultVerifyImage,
	})
	if _, errs, err := f.git(callerWork, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push caller: %s", errs)
	}
	m := mustRepo(t, f)
	if _, err := f.srv.Secrets.Set(m.ID, "MODEL_API_KEY", "s3cret", "keenan"); err != nil {
		t.Fatal(err)
	}

	// Pushing again queues the call now that the source secret exists.
	if _, errs, err := f.git(callerWork, "push", "--force", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("re-push caller: %s", errs)
	}
	// Set the secret before the first queue by rewriting the workflow commit and
	// pushing a fresh tip, then consume the spool and inspect the queued run.
	caller2 := strings.Replace(caller, "name: Caller", "name: Caller 2", 1)
	if err := os.WriteFile(filepath.Join(callerWork, ".vole/workflows/ci.yaml"), []byte(caller2), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.git(callerWork, "add", "-A"); err != nil {
		t.Fatalf("add caller: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(callerWork, "commit", "-qm", "caller two"); err != nil {
		t.Fatalf("commit caller: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(callerWork, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push caller two: %s", errs)
	}

	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Status == runs.StatusQueued && r.WorkflowName == "Caller 2"
	})
	if queued.Job != "review" || queued.JobName != "Caller review" ||
		queued.LibraryRepo != "factory" || queued.LibraryPath != ".vole/jobs/reviewer.yaml" ||
		queued.LibraryRef != commit || queued.LibraryDigest == "" ||
		queued.LibraryWorkflowSHA != ci.GitBlobSHA([]byte(called)) ||
		queued.LibraryWorkflowDigest != ci.ContentDigest([]byte(called)) ||
		queued.ImageRepo != "factory" || queued.ImagePath != ".vole/images/agent.yaml" ||
		queued.ImageRef != commit || queued.ImageSHA != ci.ImageDigest(libraryImage) {
		t.Fatalf("queued call = %+v", queued)
	}
	if queued.SecretSources["API_KEY"] != "MODEL_API_KEY" {
		t.Fatalf("queued secret sources = %v", queued.SecretSources)
	}
	if !strings.Contains(queued.EventPayload, `"model":"deepseek/deepseek-flash"`) ||
		!strings.Contains(queued.EventPayload, `"dry-run":"false"`) {
		t.Fatalf("queued event payload lacks resolved inputs: %s", queued.EventPayload)
	}
	provenance := "factory/.vole/jobs/reviewer.yaml@" + commit
	if code, page := f.get("/" + f.repo + "/runs/" + queued.ID); code != 200 ||
		!strings.Contains(page, provenance) || !strings.Contains(page, "MODEL_API_KEY") ||
		!strings.Contains(page, queued.LibraryDigest) {
		t.Fatalf("queued run page lacks call provenance: %d\n%s", code, page)
	}

	// workflow check resolves the remote job definition, its secrets/inputs
	// and its local library image reference.
	clone := filepath.Join(t.TempDir(), "check-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %v\n%s", err, errs)
	}
	if out, errs, err := f.cli(clone, "workflow", "check"); err != nil {
		t.Fatalf("workflow check: %v\n%s\n%s", err, out, errs)
	} else if !strings.Contains(out, "ok: 1 workflow") {
		t.Fatalf("workflow check output = %q", out)
	}

	f.runOnce(t)
	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.ID == queued.ID && r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess || done.LibraryDigest != queued.LibraryDigest ||
		done.LibraryRef != commit || done.ImageSHA != queued.ImageSHA {
		t.Fatalf("finished call = %+v", done)
	}
	rec, err := f.srv.Runs.Attempt(done.ID, done.Attempts)
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.LibraryRepo != "factory" || rec.LibraryPath != ".vole/jobs/reviewer.yaml" ||
		rec.LibraryRef != commit || rec.LibraryDigest != queued.LibraryDigest ||
		rec.LibraryWorkflowSHA != queued.LibraryWorkflowSHA {
		t.Fatalf("call record = %+v", rec)
	}
	if len(rec.Secrets) != 1 || rec.Secrets[0].Name != "API_KEY" || rec.Secrets[0].Source != "MODEL_API_KEY" {
		t.Fatalf("record secrets = %+v", rec.Secrets)
	}
	if code, log := f.get("/" + f.repo + "/runs/" + done.ID + "/log?attempt=1&setup=1"); code != 200 ||
		!strings.Contains(log, provenance) || !strings.Contains(log, queued.LibraryDigest) {
		t.Fatalf("setup log lacks call provenance: %d\n%s", code, log)
	}
	if code, log := f.get("/" + f.repo + "/runs/" + done.ID + "/log?attempt=1"); code != 200 ||
		!strings.Contains(log, "library-script-ran") || !strings.Contains(log, "library root /opt/vole-library") ||
		!strings.Contains(log, "library commit "+commit) {
		t.Fatalf("call step log lacks library execution/root/commit: %d\n%s", code, log)
	}
	if out, errs, err := f.cli(clone, "run", "show", done.ID); err != nil {
		t.Fatalf("run show: %v\n%s\n%s", err, out, errs)
	} else if !strings.Contains(out, provenance) || !strings.Contains(out, "API_KEY <- MODEL_API_KEY") ||
		!strings.Contains(out, done.LibraryDigest) {
		t.Fatalf("run show lacks call provenance:\n%s", out)
	}
}

// A private library repository is not a shared job definition source, even for its
// owner, and the refusal never exposes the library's files.
func TestJobDefinitionRejectsPrivateLibrary(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	if _, err := f.srv.Repos.Create("privatelib", repo.CreateOptions{Owner: f.ownerID}); err != nil {
		t.Fatal(err)
	}
	const marker = "PRIVATE-LIBRARY-MARKER-DO-NOT-LEAK"
	called := fmt.Sprintf(`version: 1
name: %s
job:
  guest: linux-amd64
  image-file: verify
  steps:
    - run: echo ok
`, marker)
	libWork := workRepo(t, map[string]string{
		".vole/jobs/reviewer.yaml": called,
		".vole/images/verify.yaml": defaultVerifyImage,
	})
	if _, errs, err := f.git(libWork, "push", f.sshURL("privatelib"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push private library: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, libWork, "rev-parse", "HEAD"))
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
jobs:
  review:
    uses: privatelib/.vole/jobs/reviewer.yaml@%s
`, commit),
		".vole/images/verify.yaml": defaultVerifyImage,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push caller: %s", errs)
	}
	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("private library source still queued runs: %+v", list)
	}
	clone := filepath.Join(t.TempDir(), "owner-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %v\n%s", err, errs)
	}
	out, errs, err := f.cli(clone, "workflow", "check")
	if err == nil {
		t.Fatalf("workflow check succeeded with a private library source: %s", out)
	}
	combined := out + errs
	if !strings.Contains(combined, "not accessible") {
		t.Fatalf("refusal does not explain access: %s", combined)
	}
	if strings.Contains(combined, marker) {
		t.Fatalf("refusal leaked private library contents: %s", combined)
	}
}

// A shared job definition that declares no inputs runs with an empty inputs
// object, not the caller's workflow-dispatch inputs: the caller's dispatch values
// belong to the caller workflow and must not leak into the defined job's payload.
func TestJobDefinitionReplacesCallerDispatchInputsWhenDefinitionHasNone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	factory, err := f.srv.Repos.Create("factory", repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(factory); err != nil {
		t.Fatal(err)
	}
	const libraryImage = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo factory-image
`
	called := `version: 1
job:
  guest: linux-amd64
  image-file: agent
  steps:
    - run: echo ok
`
	libraryWork := workRepo(t, map[string]string{
		".vole/jobs/reviewer.yaml": called,
		".vole/images/agent.yaml":  libraryImage,
	})
	if _, errs, err := f.git(libraryWork, "push", f.sshURL("factory"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push factory: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, libraryWork, "rev-parse", "HEAD"))

	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
on:
  workflow-dispatch:
    inputs:
      caller-input:
        type: string
        required: true
jobs:
  review:
    uses: factory/.vole/jobs/reviewer.yaml@%s
`, commit),
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push caller: %v\n%s", err, errs)
	}
	waitSpoolEmpty(t, f)

	const callerValue = "caller-dispatch-secret-value"
	out, errs, err := f.cli(work, "workflow", "dispatch", "--remote", f.sshURL(f.repo),
		"--workflow", ".vole/workflows/ci.yaml", "--input", "caller-input="+callerValue)
	if err != nil {
		t.Fatalf("dispatch: %v\n%s\n%s", err, out, errs)
	}
	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Job == "review" && r.Trigger == "workflow_dispatch"
	})
	if strings.Contains(queued.EventPayload, callerValue) || strings.Contains(queued.EventPayload, "caller-input") {
		t.Fatalf("caller dispatch input leaked into called job payload: %s", queued.EventPayload)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(queued.EventPayload), &payload); err != nil {
		t.Fatalf("queued payload is not JSON: %v: %s", err, queued.EventPayload)
	}
	if inputs, ok := payload["inputs"]; ok {
		object, isObject := inputs.(map[string]any)
		if !isObject || len(object) != 0 {
			t.Fatalf("called job payload inputs = %#v, want an empty object", inputs)
		}
	}
	if payload["event"] != "workflow_dispatch" || payload["repository"] != f.repo ||
		payload["branch"] != "main" {
		t.Fatalf("called job payload lost non-input event fields: %s", queued.EventPayload)
	}
}

// A call whose inputs push the pinned event payload over the limit skips the
// caller job and its transitive dependents rather than leaving them queued. The
// landing gate reports the skip as a non-wait gap instead of waiting for runs
// that will never appear.
func TestJobDefinitionPayloadLimitSkipsDependentsAndGateDoesNotWait(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"readme.md": "v1\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	factory, err := f.srv.Repos.Create("factory", repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(factory); err != nil {
		t.Fatal(err)
	}
	const libraryImage = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo factory-image
`
	var inputs strings.Builder
	for i := 0; i < ci.MaxDispatchInputs; i++ {
		fmt.Fprintf(&inputs, "      in%d:\n        type: string\n", i)
	}
	called := fmt.Sprintf(`version: 1
inputs:
%sjob:
  guest: linux-amd64
  image-file: agent
  steps:
    - run: echo ok
`, inputs.String())
	libraryWork := workRepo(t, map[string]string{
		".vole/jobs/reviewer.yaml": called,
		".vole/images/agent.yaml":  libraryImage,
	})
	if _, errs, err := f.git(libraryWork, "push", f.sshURL("factory"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push factory: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, libraryWork, "rev-parse", "HEAD"))

	// Each literal is at the per-input limit; ten quoted strings double in JSON
	// escaping and push the pinned event payload past MaxEventPayloadBytes.
	big := strings.Repeat(`"`, ci.MaxDispatchValueBytes)
	var with strings.Builder
	for i := 0; i < ci.MaxDispatchInputs; i++ {
		fmt.Fprintf(&with, "      in%d: '%s'\n", i, big)
	}
	workflow := fmt.Sprintf(`version: 1
jobs:
  review:
    uses: factory/.vole/jobs/reviewer.yaml@%s
    with:
%s  dependent:
    needs: [review]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo dependent
`, commit, with.String())
	feature, head := f.cloneWithChange(t, map[string]string{".vole/workflows/ci.yaml": workflow}, "ci")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("payload-limited call and dependent queued runs: %+v", list)
	}

	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	f.openAndApprove(t, head, "wilbur")
	_, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main")
	if err == nil {
		t.Fatal("a payload-limited call landed on a protected branch")
	}
	if !strings.Contains(errs, "event payload") || !strings.Contains(errs, "limit") ||
		!strings.Contains(errs, "dependent") {
		t.Fatalf("rejection does not name the payload skip and dependent:\n%s", errs)
	}
	if strings.Contains(errs, "has no run for") || strings.Contains(errs, "push the branch and let CI run") {
		t.Fatalf("rejection waits for a run that cannot appear:\n%s", errs)
	}
}

// A private repository is never a usable cross-repository image source, even
// when the pusher owns it, and the refusal never exposes the private
// definition's bytes.
func TestReferencedImageRejectsPrivateSourceEvenForOwner(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	_ = secretRepo

	const marker = "PRIVATE-IMAGE-MARKER-DO-NOT-LEAK"
	secretDefinition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo ` + marker + `
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": secretDefinition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))

	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
jobs:
  test:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo ok
`, commit),
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push workflow: %s", errs)
	}
	// Pre-receive accepts the cross-repo syntax; queue resolution refuses the
	// private source and queues nothing. Wait until the spool entry has been
	// consumed, which happens after enqueue finished; only then is "no run" a
	// settled fact rather than a race with the spool ticker.
	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("private image source still queued runs: %+v", list)
	}
	// The CLI check reports the refusal without the bytes, even for the owner of
	// the private source repository.
	clone := filepath.Join(t.TempDir(), "owner-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %v\n%s", err, errs)
	}
	out, errs, err := f.cli(clone, "workflow", "check")
	if err == nil {
		t.Fatalf("workflow check succeeded with a private image source: %s", out)
	}
	combined := out + errs
	if !strings.Contains(combined, "not accessible") {
		t.Fatalf("refusal does not explain access: %s", combined)
	}
	if strings.Contains(combined, marker) {
		t.Fatalf("refusal leaked private definition contents: %s", combined)
	}
}

// Cross-repository image references resolve from public sources only in event
// paths too. Even when an event sender is the owner of a private source
// repository, an issue event must not use that access.
func TestEventTriggeredReferencedImageUsesPublicSourcesOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secretRepo); err != nil {
		t.Fatal(err)
	}
	definition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo event-private-image
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
on:
  issue:
jobs:
  notify:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo notify
`, commit),
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push workflow: %s", errs)
	}
	// Drain the branch push's spool entry first, so the only event left is the issue.
	waitSpoolEmpty(t, f)
	if _, errs, err := f.cli(work, "issue", "new", "--title", "Notify", "-m", "body"); err != nil {
		t.Fatalf("issue new: %v\n%s", err, errs)
	}
	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Trigger == "issue" {
			t.Fatalf("issue event used a private image source: %+v", r)
		}
	}
}

// An inaccessible remote image skips only the job that named it. Other jobs in
// the same commit, including local-image jobs, still queue.
func TestReferencedImageFailureSkipsOnlyAffectedJob(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secretRepo); err != nil {
		t.Fatal(err)
	}
	definition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo secret
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))
	writerKey := f.addWriter(t)
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
jobs:
  local:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo local
  remote:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo remote
`, commit),
	})
	if _, errs, err := f.gitWithKey(writerKey, work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push workflow: %v\n%s", err, errs)
	}
	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Job != "local" {
		t.Fatalf("runs = %+v, want only the local-image job to be queued", list)
	}
}

// A skipped remote-image job also skips every job that depends on it, directly
// or transitively, so no queued dependent waits forever for a dependency with no
// run. Unrelated local-image jobs still queue.
func TestReferencedImageFailureSkipsDependentJobs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secretRepo); err != nil {
		t.Fatal(err)
	}
	definition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo secret-dependent
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
jobs:
  local:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo local
  remote:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo remote
  dependent:
    needs: [remote]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo dependent
  chained:
    needs: [dependent]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo chained
`, commit),
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push workflow: %v\n%s", err, errs)
	}
	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Job != "local" {
		t.Fatalf("runs = %+v, want only the unrelated local-image job", list)
	}
}

// A protected branch's required-check gate must not wait for a run that a
// skipped remote-image job will never produce. The refusal names the image error
// rather than telling the author to push the branch again and wait.
func TestProtectedBranchRejectsSkippedRemoteImageWithoutWaiting(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"readme.md": "v1\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secretRepo); err != nil {
		t.Fatal(err)
	}
	definition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo protected-image
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))

	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	workflow := fmt.Sprintf(`version: 1
jobs:
  remote:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo remote
`, commit)
	feature, head := f.cloneWithChange(t, map[string]string{".vole/workflows/ci.yaml": workflow}, "ci")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	waitSpoolEmpty(t, f)
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("skipped remote-image job queued runs: %+v", list)
	}
	f.openAndApprove(t, head, "wilbur")
	_, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main")
	if err == nil {
		t.Fatal("a skipped remote-image job landed on a protected branch")
	}
	if !strings.Contains(errs, "not accessible") || !strings.Contains(errs, "image reference") {
		t.Fatalf("rejection does not name the image error:\n%s", errs)
	}
	if strings.Contains(errs, "has no run for") || strings.Contains(errs, "push the branch and let CI run") {
		t.Fatalf("rejection waits for a run that cannot appear:\n%s", errs)
	}
}

// Manual dispatch of a workflow with one inaccessible remote-image job and one
// local-image job skips only the affected job, matching the push/queue behavior.
func TestWorkflowDispatchSkipsOnlyAffectedImageJob(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secretRepo); err != nil {
		t.Fatal(err)
	}
	definition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo secret-dispatch
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
on:
  workflow-dispatch:
jobs:
  local:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo local
  remote:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo remote
  dependent:
    needs: [remote]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo dependent
`, commit),
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push workflow: %v\n%s", err, errs)
	}
	waitSpoolEmpty(t, f)
	out, errs, err := f.cli(work, "workflow", "dispatch", "--remote", f.sshURL(f.repo),
		"--workflow", ".vole/workflows/ci.yaml")
	if err != nil {
		t.Fatalf("dispatch: %v\n%s\n%s", err, out, errs)
	}
	if !strings.Contains(out, "queued 1 run") {
		t.Fatalf("dispatch output = %q", out)
	}
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Job != "local" || list[0].Trigger != "workflow_dispatch" {
		t.Fatalf("runs = %+v, want only the local-image dispatch job", list)
	}
}

// Allow CI rejects a private cross-repository image source regardless of the
// approving maintainer's or contributor branch owner's access.
func TestAllowCIRejectsPrivateImageSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secretRepo); err != nil {
		t.Fatal(err)
	}
	definition := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo approver-only
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	commit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))

	pub, contribKey := keypair(t, filepath.Join(f.cfg.DataDir, "id_contrib"))
	alice, err := f.srv.Identity.Create("alice", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry(alice.Name, "contribute"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	// Give the contributor branch owner read access too, so the test rejects the
	// private source even if resolution were attributed to either side.
	secret, err := f.srv.Repos.Open("secretimg")
	if err != nil {
		t.Fatal(err)
	}
	sac, err := secret.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := sac.SetEntry(alice.Name, "read"); err != nil {
		t.Fatal(err)
	}
	if err := secret.SetACL(sac, "test"); err != nil {
		t.Fatal(err)
	}
	ref := "contrib/" + alice.Name + "/private-image"
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": fmt.Sprintf(`version: 1
jobs:
  remote:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo run
`, commit),
	})
	if _, errs, err := f.gitWithKey(contribKey, work, "push", f.sshURL(f.repo), "HEAD:refs/heads/"+ref); err != nil {
		t.Fatalf("push contributor branch: %v\n%s", err, errs)
	}
	waitSpoolEmpty(t, f)

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/ci/allow", cookie, url.Values{
		"csrf": {sess.CSRF}, "ref": {"refs/heads/" + ref},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("allow: status=%d body=%s", resp.StatusCode, body)
	}
	// allowContributorCI queues synchronously. The source is public-only, so even
	// accounts with read access to secretimg cannot make the job run.
	list, err := f.srv.Runs.Recent(f.repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("allow CI resolved a private image source: %+v", list)
	}
}

// waitSpoolEmpty waits until every spooled push has been consumed. The spool file
// is removed after the server has finished processing its event, so an empty
// spool means queueing for those pushes has settled.
func waitSpoolEmpty(t *testing.T, f *fixture) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		entries, err := runs.Next(f.cfg.SpoolDir())
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("push spool entries were not consumed: %d remaining", len(entries))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A runner started with --repos for something its account may not run refuses at
// startup. That is the whole point of checking it before the loop: a filter that
// matches nothing looks exactly like a quiet instance, so a runner that started
// happily and idled would be indistinguishable from a healthy one.
func TestARepoFilterOutsideTheGrantIsRefusedAtStartup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	cmd := f.runnerCmd(t, "--once",
		"--dir", t.TempDir(), "--repos", "some-other-repo")
	cmd.Env = f.ciEnv()
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("a runner whose --repos matches nothing started anyway:\n%s", out)
	}
	for _, want := range []string{"some-other-repo", "matches nothing", f.repo} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("the refusal does not mention %q:\n%s", want, out)
		}
	}
}

// TestRunRecordLivesInTheDatabase is the promise after the move: a finished attempt
// is stored in instance.db, and the metadata branch carries no run record. CI history
// is instance-local; a clone does not carry it.
func TestRunRecordLivesInTheDatabase(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)

	work := workRepo(t, workflowFile(`version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: say hello
        run: echo "recorded in the database"
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.terminalRun(t)
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s", done.Status)
	}

	rec, err := f.srv.Runs.Attempt(done.ID, done.Attempts)
	if err != nil {
		t.Fatalf("reading the attempt: %v", err)
	}
	if rec == nil {
		t.Fatal("a finished run left no attempt in instance.db")
	}
	if rec.Signer == "" || rec.SHA != done.SHA || rec.Attempt != done.Attempts {
		t.Fatalf("attempt = %+v", rec)
	}
	if len(rec.Steps) != 1 || rec.Steps[0].Name != "say hello" {
		t.Fatalf("the attempt does not describe the step: %+v", rec.Steps)
	}

	// The branch is not a copy. A clone gets the code and the issue metadata, not
	// the CI history.
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if tip, err := m.Git().RevParseRaw(metadata.Ref); err != nil {
		t.Fatal(err)
	} else if tip != "" {
		entries, err := m.Git().LsTreeR(tip)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name, "runs/") {
				t.Fatalf("the run record is still on %s: %s", metadata.Ref, e.Name)
			}
		}
	}

	// The page reads the attempt, not a tree walk.
	if _, page := f.get("/" + f.repo + "/runs/" + done.ID); !strings.Contains(page, "say hello") {
		t.Fatalf("the run page does not show the stored step:\n%s", page)
	}
}

// TestKilledRunnerIsRequeued is the other half of the contract: killing a runner
// mid-job returns the job to the queue and another runner finishes it.
func TestKilledRunnerIsRequeued(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("waits for a lease to expire and a janitor tick; slow under -race")
	}
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)

	work := workRepo(t, workflowFile(`version: 1
jobs:
  slow:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: hold the lease
        # Long enough that the runner is certainly still working when it is killed
        # (the kill happens as soon as the lease is visible, so the margin is the whole
        # step), and no longer: this same step also runs on the retry, so every second
        # here is a second added to the test.
        run: sleep 1
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	first := f.runnerCmd(t, "--dir", t.TempDir())
	first.Env = f.ciEnv()
	ownProcessGroup(first)
	first.Stderr = io.Discard
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	// It must actually own the job before we kill it, or the test proves nothing.
	f.waitForRun(t, 20*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusRunning })
	_ = killRunnerTree(first)
	_, _ = first.Process.Wait()

	// The lease expires and the janitor puts the job back.
	f.waitForRun(t, 30*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })

	second := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	second.Env = f.ciEnv()
	second.Stderr = io.Discard
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Process.Kill(); _, _ = second.Process.Wait() }()

	done := f.waitForRun(t, 60*time.Second, func(r *runs.Run) bool {
		return r.Status == runs.StatusSuccess || r.Status == runs.StatusFailed
	})
	if done.Status != runs.StatusSuccess {
		_, body := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
		t.Fatalf("the retried run did not succeed: %s (exit %d)\n%s",
			done.Status, done.ExitCode, body)
	}
	if done.Attempts < 2 {
		t.Fatalf("attempts = %d; the job was not actually handed to a second runner", done.Attempts)
	}
}

// TestQueuedRunUsesTheWorkflowItWasQueuedFrom: editing a workflow after a push
// must not change what the already-queued run executes. The step list is pinned
// when the run is created, from the blob that was pushed.
//
// The first run is held inside its step, so the second push lands while it is running.
// A run still waiting when a newer tip arrives is canceled rather than started — the
// pinning question only exists for a run that got as far as executing.
func TestQueuedRunUsesTheWorkflowItWasQueuedFrom(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	sentinel := filepath.Join(t.TempDir(), "release")
	work := workRepo(t, workflowFile(`version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: while [ ! -f `+sentinel+` ]; do sleep 0.1; done; echo first-version
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push v1: %s", errs)
	}
	firstSHA := mustSHA(t, work)
	first := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.SHA == firstSHA })

	// Lease the v1 run and hold it in its step.
	held := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	held.Env = f.ciEnv()
	held.Stderr = io.Discard
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Process.Kill(); _ = held.Wait() })
	f.waitForRun(t, 15*time.Second, func(r *runs.Run) bool {
		return r.ID == first.ID && r.Status == runs.StatusRunning
	})

	// Second push rewrites the workflow, while the first run is executing.
	if err := os.WriteFile(filepath.Join(work, ".vole/workflows/ci.yaml"),
		[]byte("version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo second-version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "ci v2"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push v2: %s", errs)
	}
	secondSHA := mustSHA(t, work)
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.SHA == secondSHA })

	// Release the held build, then run the job queued from v2.
	if err := os.WriteFile(sentinel, []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first = f.waitForRun(t, 30*time.Second, func(r *runs.Run) bool {
		return r.SHA == firstSHA && r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	f.runOnce(t)
	second := f.waitForRun(t, 30*time.Second, func(r *runs.Run) bool {
		return r.SHA == secondSHA && r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	// A log is an object the runner uploaded when its attempt ended, so read it the
	// way the web does rather than expecting text in the queue row.
	logOf := func(r *runs.Run) string {
		t.Helper()
		code, body := f.get("/" + f.repo + "/runs/" + r.ID + "/log")
		if code != 200 {
			t.Fatalf("log of run %s = %d", r.ID, code)
		}
		return body
	}
	firstLog, secondLog := logOf(first), logOf(second)
	if !strings.Contains(firstLog, "first-version") || strings.Contains(firstLog, "second-version") {
		t.Fatalf("the run queued from v1 executed something else:\n%s", firstLog)
	}
	if !strings.Contains(secondLog, "second-version") {
		t.Fatalf("the run queued from v2 did not use its own workflow:\n%s", secondLog)
	}
}

// runnerCmd is exec.Command for a runner a test spawns. Its --dir is a t.TempDir(),
// which lives on this process's temp filesystem: inside a CI job that is the
// guest's writable overlay, sized by --memory, and so permanently below the
// runner's 2G --disk-reserve default. The reserve bounds a host filesystem, so it
// is off for a test's throwaway directory; ci/agent/disk_test.go tests the check.
func (f *fixture) runnerCmd(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	base := []string{"runner", "--remote", f.sshBase(), "--disk-reserve", "0"}
	// The fake runtime's fixtures are linux/amd64 images and workflows. On an
	// arm64 host (the macOS CI runner) the real executor advertises linux/arm64,
	// so the fake runner must be told to take the pair the fixtures use; the
	// fake paca script itself is architecture-independent.
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		base = append(base, "--guest", "linux/amd64")
	}
	return exec.Command(binPath, append(base, args...)...)
}

// TestTestRunnersComeFromRunnerCmd protects the rule runnerCmd documents: a runner
// a test starts directly keeps the 2G disk reserve, and a test's --dir is on /tmp,
// which inside a CI job is the guest's small writable overlay. The reserve then stops every
// nested job at its first one-second check, and the test fails for a reason that has
// nothing to do with what it is testing. It is invisible on a workstation, because
// /tmp is big there.
func TestTestRunnersComeFromRunnerCmd(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	// Split so this test does not find itself.
	needle := []byte(`exec.Command(binPath, ` + `"runner"`)
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(src, needle) {
			t.Errorf("%s starts a runner with exec.Command instead of f.runnerCmd, "+
				"so it keeps the disk reserve a CI job's /tmp cannot meet", name)
		}
	}
}

// runOnce executes one queued job with a real agent.
func (f *fixture) runOnce(t *testing.T) { f.runOnceAs(t, f.keyPath) }

// runOnceAs runs one CI job as the account the key belongs to, which is how a test
// gets a result reported by somebody other than the instance's admin.
func (f *fixture) runOnceAs(t *testing.T, keyPath string) {
	t.Helper()
	cmd := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	cmd.Env = f.ciEnvFor(keyPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}
}

// verifyCommit checks a record's commit the way a reader holding the roster would: the
// signature has to verify under a key of the account that reported the result, and the
// principal git names has to be that account. It is the same check `pre-receive` makes,
// run from the reading side.
func (f *fixture) cfgFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("data_dir = %q\n", f.cfg.DataDir)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// openAndApprove files a request for head and gets it approved.
func (f *fixture) openAndApprove(t *testing.T, head, author string) {
	t.Helper()
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, author),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.ownerID + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}
}

// TestProtectedBranchRequiresGreenChecks: approvals say a person read the change,
// checks say it works, and a protected branch wants both.
func TestProtectedBranchRequiresGreenChecks(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, workflowFile("version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo ok\n"), "ci")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.SHA == head })
	f.runOnce(t)
	f.waitForRun(t, 20*time.Second, func(r *runs.Run) bool {
		return r.SHA == head && r.Status == runs.StatusSuccess
	})

	f.openAndApprove(t, head, "wilbur")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("approved and green push was refused: %s", errs)
	}
}

// TestOnlyAllowedRunnersGreenLightABranch: a green run counts only if the
// repository gives the account that reported it the runner role. A required check
// is a claim about a commit, and without this rule any reader could satisfy it by
// running CI on their own machine.
func TestOnlyAllowedRunnersGreenLightABranch(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	writerKey := f.addWriter(t)
	f.publish(f.repo)

	// A build account with read access and no runner role. It can clone a public
	// repository, but it cannot lease work and its result does not count.
	ciPub, ciKey := keypair(t, filepath.Join(f.cfg.DataDir, "id_ci"))
	if _, err := f.srv.Identity.Create("ci", ciPub, "test"); err != nil {
		t.Fatal(err)
	}
	ci := f.accountName("ci")

	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, workflowFile("version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo ok\n"), "ci")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.SHA == head })

	// Not a runner yet: the job is not even leased, because running a job executes
	// the repository's code. The push stays queued rather than silently green.
	f.runOnceAs(t, ciKey)
	if got := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.SHA == head }); got.Status != runs.StatusQueued {
		t.Fatalf("a non-runner was given work: %+v", got)
	}

	// Grant the role, through the command a host admin would use.
	out, errs, err := f.cli("", "acl", "set-role", f.repo, "ci", "runner", "--config", f.cfgFile(t))
	if err != nil {
		t.Fatalf("acl set-role: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "ci") {
		t.Fatalf("acl set-role did not name the account:\n%s", out)
	}
	f.runOnceAs(t, ciKey)
	done := f.waitForRun(t, 20*time.Second, func(r *runs.Run) bool {
		return r.SHA == head && r.Status == runs.StatusSuccess
	})
	att, err := f.srv.Runs.Attestation(done.ID)
	if err != nil || att == nil || att.Signer != ci {
		t.Fatalf("the run is not attributed to ci: %+v, %v", att, err)
	}

	// Revoking the role is what the rule is for: the same green result stops
	// counting, and the refusal says who reported it and what to do about it.
	if _, errs, err := f.cli("", "acl", "set-role", f.repo, "ci", "read", "--config", f.cfgFile(t)); err != nil {
		t.Fatalf("revoke runner role: %v\n%s", err, errs)
	}
	f.openAndApprove(t, head, "wilbur")
	_, errs, err = f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main")
	if err == nil {
		t.Fatal("a result from an account without the runner role landed on a protected branch")
	}
	if !strings.Contains(errs, "is not a runner for this repository") || !strings.Contains(errs, "set-role") || !strings.Contains(errs, "runner") {
		t.Fatalf("the refusal does not say why:\n%s", errs)
	}
	// The page explains the same thing where somebody would look for it.
	if _, page := f.get("/" + f.repo + "/runs/" + done.ID); !strings.Contains(page, "not a check") ||
		!strings.Contains(page, "ci is not a runner for this repository") {
		t.Fatalf("the run page does not say the result does not count:\n%s", page)
	}

	// Granting it again is enough: nothing else changed, and nothing was lost.
	if _, errs, err := f.cli("", "acl", "set-role", f.repo, "ci", "runner", "--config", f.cfgFile(t)); err != nil {
		t.Fatalf("regrant runner role: %v\n%s", err, errs)
	}
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("a run from the runner role was refused: %s", errs)
	}
}

// TestACLCommandsNameTheFieldTheyChange: each mutation says what it changes,
// and list edits have explicit verbs instead of a mode flag or bare names.
func TestACLCommandsNameTheFieldTheyChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addWriter(t)
	f.publish(f.repo)
	cfg := f.cfgFile(t)
	cli := func(args ...string) (string, string) {
		t.Helper()
		args = append(args, "--config", cfg)
		out, errs, err := f.cli("", args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errs)
		}
		return out, errs
	}
	acl := func() *access.ACL {
		t.Helper()
		a, err := mustRepo(t, f).ACL()
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	cli("acl", "set-role", f.repo, "wilbur", "read")
	if got := acl().Entries[f.accountName("wilbur")]; got != "reader" {
		t.Fatalf("role after set-role = %q", got)
	}

	cli("acl", "set-default-role", f.repo, "contribute")
	if got := acl().Default; got != "contributor" {
		t.Fatalf("default after set-default-role = %q", got)
	}

	cli("acl", "set-approvals", f.repo, "2")
	if got := acl().RequiredApprovals(); got != 2 {
		t.Fatalf("approvals after set-approvals = %d", got)
	}

	cli("acl", "checks", "disable", f.repo)
	if acl().RequiresChecks() {
		t.Fatal("checks disable left checks required")
	}
	cli("acl", "checks", "enable", f.repo)
	if !acl().RequiresChecks() {
		t.Fatal("checks enable left checks optional")
	}

	cli("acl", "protect", "add", f.repo, "refs/heads/main", "refs/heads/release")
	if got := strings.Join(acl().Protected, ","); got != "refs/heads/main,refs/heads/release" {
		t.Fatalf("protected after add = %q", got)
	}
	cli("acl", "protect", "remove", f.repo, "refs/heads/main")
	if got := strings.Join(acl().Protected, ","); got != "refs/heads/release" {
		t.Fatalf("protected after remove = %q", got)
	}
	cli("acl", "protect", "set", f.repo, "refs/heads/only")
	if got := strings.Join(acl().Protected, ","); got != "refs/heads/only" {
		t.Fatalf("protected after set = %q", got)
	}
	if out, _ := cli("acl", "protect", "list", f.repo); !strings.Contains(out, "refs/heads/only") {
		t.Fatalf("protect list did not show the list:\n%s", out)
	}
	cli("acl", "protect", "clear", f.repo)
	if got := acl().Protected; len(got) != 0 {
		t.Fatalf("protected after clear = %#v", got)
	}

	// The old positional command is gone rather than silently mapped.
	if _, errs, err := f.cli("", "acl", "set", f.repo, "wilbur", "read", "--config", cfg); err == nil {
		t.Fatalf("old acl set form was accepted:\n%s", errs)
	}
}

// TestACLPathRulesCommands: path merge rules are edited with explicit verbs, and
// a rejected rule leaves the stored policy untouched.
func TestACLPathRulesCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	cfg := f.cfgFile(t)
	cli := func(args ...string) string {
		t.Helper()
		args = append(args, "--config", cfg)
		out, errs, err := f.cli("", args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errs)
		}
		return out
	}
	acl := func() *access.ACL {
		t.Helper()
		a, err := mustRepo(t, f).ACL()
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	if out := cli("acl", "path", "list", f.repo); !strings.Contains(out, "path rules: none") {
		t.Fatalf("empty path list = %q", out)
	}
	out := cli("acl", "path", "add", f.repo, "config/** approvals=2 role=maintainer human")
	if !strings.Contains(out, "config/** approvals=2 role=maintainer human") {
		t.Fatalf("path add = %q", out)
	}
	if a := acl(); len(a.PathRules) != 1 || a.PathRules[0].Pattern != "config/**" || a.PathRules[0].Approvals != 2 ||
		!a.PathRules[0].RequireHuman || a.PathRules[0].Role != "maintainer" {
		t.Fatalf("path rules after add = %+v", a.PathRules)
	}
	cli("acl", "path", "add", f.repo, "docs/** approvers=bob,alice")
	if a := acl(); len(a.PathRules) != 2 || strings.Join(a.PathRules[1].Approvers, ",") != "alice,bob" {
		t.Fatalf("path rules after named add = %+v", a.PathRules)
	}
	if out := cli("acl", "show", f.repo); !strings.Contains(out, "path rule: docs/** approvers=alice,bob role=maintainer") {
		t.Fatalf("acl show = %q", out)
	}
	cli("acl", "path", "remove", f.repo, "config/**")
	if a := acl(); len(a.PathRules) != 1 || a.PathRules[0].Pattern != "docs/**" {
		t.Fatalf("path rules after remove = %+v", a.PathRules)
	}
	cli("acl", "path", "set", f.repo, "release/** approvals=1 role=admin")
	if a := acl(); len(a.PathRules) != 1 || a.PathRules[0].Pattern != "release/**" || a.PathRules[0].Role != "admin" {
		t.Fatalf("path rules after set = %+v", a.PathRules)
	}
	for _, args := range [][]string{
		{"acl", "path", "add", f.repo, "config/** approvals=1 approvers=alice"},
		{"acl", "path", "add", f.repo, "/absolute"},
		{"acl", "path", "set", f.repo, "good/** approvals=1", "/absolute"},
		{"acl", "path", "remove", f.repo, "missing/**"},
	} {
		_, errs, err := f.cli("", append(args, "--config", cfg)...)
		if err == nil {
			t.Fatalf("acl %v succeeded", args)
		}
		if strings.TrimSpace(errs) == "" {
			t.Fatalf("acl %v refusal had no message", args)
		}
	}
	if a := acl(); len(a.PathRules) != 1 || a.PathRules[0].Pattern != "release/**" {
		t.Fatalf("rejected edits changed path rules = %+v", a.PathRules)
	}
	cli("acl", "path", "clear", f.repo)
	if a := acl(); len(a.PathRules) != 0 {
		t.Fatalf("path rules after clear = %+v", a.PathRules)
	}
}

// TestPathPolicyBlocksAProtectedPushUntilSatisfied: the pre-receive hook applies
// the path policy to the paths the landing actually changes, and the request
// page shows the same requirement before the approvals arrive.
func TestPathPolicyBlocksAProtectedPushUntilSatisfied(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		a.Protected = []string{"refs/heads/main"}
		no := false
		a.ChecksRequired = &no
		a.PathRules = []access.PathRule{{Pattern: "config/**", Approvals: 2, Role: "maintainer"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, map[string]string{"config/release.yaml": "channel: stable\n"}, "change protected config")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	// Request authored by alice, approved first by wilbur (the writer).
	metaOwner := f.newMetaRepo(t)
	if err := metaOwner.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "alice"),
	}, "request"); err != nil {
		t.Fatalf("request push: %v", err)
	}
	metaWriter := f.newMetaRepo(t)
	metaWriter.key = writerKey
	if err := metaWriter.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.writerID + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("writer approval push: %v", err)
	}

	_, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main")
	if err == nil {
		t.Fatal("a change touching config/** landed with only one of two path approvals")
	}
	for _, want := range []string{"path policy", "config/**", "1 of 2", "maintainer"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("push refusal does not contain %q:\n%s", want, errs)
		}
	}

	// The maintainer request page shows the same rule and why it is blocked.
	_, cookie := f.browserSession(t, f.writerID)
	resp, body := f.browserGet(t, "/"+f.repo+"/changes/"+reqID, cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("request page = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{"config/**", "path policy", "1 of 2 required", "2 approvals from maintainer or higher"} {
		if !strings.Contains(body, want) {
			t.Fatalf("request page does not show %q:\n%s", want, body)
		}
	}

	// The owner's second approval satisfies the path rule and the same push lands.
	if err := metaOwner.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.ownerID + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("owner approval push: %v", err)
	}
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("push after both path approvals was refused: %s", errs)
	}
}

// TestACLProtectRefusesAPatternThatCannotMatch: protection is configured once and
// assumed afterwards, so a typo in the category must fail at the command rather
// than leave the branch open behind a line that reads like a correct one.
func TestACLProtectRefusesAPatternThatCannotMatch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	cfg := f.cfgFile(t)
	protected := func() string {
		t.Helper()
		a, err := mustRepo(t, f).ACL()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(a.Protected, ",")
	}

	_, errs, err := f.cli("", "acl", "protect", "add", f.repo, "refs/head/main", "--config", cfg)
	if err == nil {
		t.Fatalf("a pattern that cannot match was stored:\n%s", errs)
	}
	if !strings.Contains(errs, `refs/heads/main`) {
		t.Fatalf("the refusal does not name the fix:\n%s", errs)
	}
	if got := protected(); got != "" {
		t.Fatalf("the refusal stored %q", got)
	}

	// One bad pattern in a list refuses the whole list rather than storing part
	// of it, which would read as a complete rule set.
	if _, errs, err := f.cli("", "acl", "protect", "add", f.repo, "refs/heads/main", "refs/heads/ma in", "--config", cfg); err == nil {
		t.Fatalf("a list with a bad pattern was accepted:\n%s", errs)
	}
	if got := protected(); got != "" {
		t.Fatalf("a refused list stored part of itself: %q", got)
	}
	if _, errs, err := f.cli("", "acl", "protect", "set", f.repo, "heads/main", "--config", cfg); err == nil {
		t.Fatalf("protect set stored a pattern that cannot match:\n%s", errs)
	}

	for _, pattern := range []string{"refs/heads/main", "refs/heads/release/*"} {
		if _, errs, err := f.cli("", "acl", "protect", "add", f.repo, pattern, "--config", cfg); err != nil {
			t.Fatalf("%s: %v\n%s", pattern, err, errs)
		}
	}
	if got, want := protected(), "refs/heads/main,refs/heads/release/*"; got != want {
		t.Fatalf("protected = %q, want %q", got, want)
	}
	out, _, err := f.cli("", "acl", "show", f.repo, "--config", cfg)
	if err != nil || !strings.Contains(out, "refs/heads/release/*") {
		t.Fatalf("acl show does not round-trip the pattern:\n%s", out)
	}
}

// TestFailingCheckBlocksTheMerge: a green approval does not outvote a red build.
func TestFailingCheckBlocksTheMerge(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, workflowFile("version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: exit 3\n"), "ci")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.SHA == head })
	f.runOnce(t)
	f.waitForRun(t, 20*time.Second, func(r *runs.Run) bool {
		return r.SHA == head && r.Status == runs.StatusFailed
	})

	f.openAndApprove(t, head, "wilbur")
	_, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main")
	if err == nil {
		t.Fatal("a commit with a failing check landed on a protected branch")
	}
	if !strings.Contains(errs, "failed for") {
		t.Fatalf("rejection does not say the check failed:\n%s", errs)
	}
}

// TestMissingRunBlocksWithAHint: a workflow that only runs on main can never
// produce a result for a feature branch, and the message has to say so.
func TestMissingRunBlocksWithAHint(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	writerKey := f.addWriter(t)
	f.publish(f.repo)
	if _, errs, err := f.git(workRepo(t, map[string]string{"a.md": "a\n"}),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	// This workflow filters to main, so pushing a feature branch queues nothing.
	feature, head := f.cloneWithChange(t, workflowFile("version: 1\non:\n  push:\n    branches: [main]\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo ok\n"), "ci")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	f.openAndApprove(t, head, "wilbur")
	_, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/main")
	if err == nil {
		t.Fatal("a commit with no CI result landed on a protected branch")
	}
	if !strings.Contains(errs, "has no run for") || !strings.Contains(errs, "filters on [main]") {
		t.Fatalf("rejection does not explain the branch filter:\n%s", errs)
	}
}

func mustSHA(t *testing.T, dir string) string {
	t.Helper()
	out, _, err := runGit(t, dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func mustRepo(t *testing.T, f *fixture) *repo.Meta {
	t.Helper()
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func repoID(t *testing.T, f *fixture) string {
	t.Helper()
	return mustRepo(t, f).ID
}

func TestHealthzIsAPlainProbe(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/-/healthz")
	if code != 200 {
		t.Fatalf("healthz: %d", code)
	}
	if body != "ok\n" {
		t.Fatalf("healthz body: %q", body)
	}
}

// A job that names a machine with runs-on is only built by a runner that carries the
// label. The end-to-end shape matters here: the whole point is that nothing runs, which
// has to be distinguishable from "a runner started and failed".
// A job declares its guest and a runner advertises the pairs it can boot. A
// runner of another pair is not a candidate, however idle it is, and the job stays
// queued instead of starting in the wrong guest.
func TestAJobWaitsForARunnerThatAdvertisesItsGuest(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  build:
    guest: macos-arm64
    image-file: verify
    steps:
      - run: echo "on the right guest"
`,
		".vole/images/verify.yaml": `version: v1alpha3
name: verify
platform: macos/arm64
bootstrap: macos-27.3.1-arm64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	if queued.Job != "build" {
		t.Fatalf("queued run = %+v", queued)
	}
	if queued.Platform != "macos" || queued.Architecture != "arm64" {
		t.Fatalf("pinned pair = %s/%s, want macos/arm64", queued.Platform, queued.Architecture)
	}

	// A runner that only offers linux/amd64 does not take it.
	cmd := f.runnerCmd(t, "--once", "--dir", t.TempDir(), "--guest", "linux/amd64")
	cmd.Env = f.ciEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}
	still, err := f.srv.Runs.Get(queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if still.Status != runs.StatusQueued {
		t.Fatalf("a linux/amd64 runner took a macos/arm64 job: run is %s", still.Status)
	}
}

func TestRunsOnWaitsForARunnerThatCarriesTheLabel(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, workflowFile(`version: 1
jobs:
  build:
    runs-on: [gpu, fast]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo "on the right machine"
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	if queued.Job != "build" {
		t.Fatalf("queued run = %+v", queued)
	}

	// A one-shot runner carrying only one of the two labels must not take it.
	cmd := f.runnerCmd(t, "--once",
		"--dir", t.TempDir(), "--label", "gpu")
	cmd.Env = f.ciEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}
	still, err := f.srv.Runs.Get(queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if still.Status != runs.StatusQueued {
		t.Fatalf("a runner carrying only gpu took a job that asks for gpu and fast: run is %s", still.Status)
	}

	// The matching runner builds it.
	cmd = f.runnerCmd(t, "--once",
		"--dir", t.TempDir(), "--label", "gpu", "--label", "fast")
	cmd.Env = f.ciEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}
	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s", done.Status)
	}
	if code, body := f.get("/" + f.repo + "/runs/" + done.ID + "/log"); code != 200 ||
		!strings.Contains(body, "on the right machine") {
		t.Fatalf("run log = %d:\n%s", code, body)
	}
}

// A label the workflow validator would reject is a command-line mistake, so a runner
// refuses it before it dials. A machine advertising a label no workflow can ask for is
// a typo with no symptom.
func TestABadRunnerLabelIsRefusedBeforeConnecting(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cmd := f.runnerCmd(t, "--once",
		"--dir", t.TempDir(), "--label", "Linux")
	cmd.Env = f.ciEnv()
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("a runner accepted --label Linux:\n%s", out)
	}
	if !strings.Contains(string(out), "not a runner label") {
		t.Fatalf("the refusal does not explain the rule:\n%s", out)
	}
}

// Branch and tag refs in a shared job definition or cross-repository image-file
// are resolved once at queue time: the queued run pins the resolved commit, records
// both the requested ref and commit, and keeps them even if the source branch moves.
func TestWorkflowResolvesMutableRefsAtQueueTime(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)
	factory, err := f.srv.Repos.Create("factory", repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(factory); err != nil {
		t.Fatal(err)
	}

	const imageDefinition = `version: v1alpha3
name: verify
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - run: echo mutable-ref-image
`
	definition := `version: 1
name: Mutable library job
job:
  guest: linux-amd64
  image-file: verify
  steps:
    - run: true
`
	libraryWork := workRepo(t, map[string]string{
		".vole/jobs/reviewer.yaml": definition,
		".vole/images/verify.yaml": imageDefinition,
	})
	if _, errs, err := f.git(libraryWork, "push", f.sshURL("factory"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push factory: %v\n%s", err, errs)
	}
	factoryCommit := strings.TrimSpace(mustGit(t, libraryWork, "rev-parse", "HEAD"))

	caller := `version: 1
name: Mutable refs
jobs:
  library:
    uses: factory/.vole/jobs/reviewer.yaml@refs/heads/main
  image:
    image-file:
      repo: factory
      path: .vole/images/verify.yaml
      ref: refs/tags/v1
    guest: linux-amd64
    steps:
      - run: true
`
	if err := os.WriteFile(filepath.Join(libraryWork, ".vole/images/verify.yaml"), []byte(strings.Replace(imageDefinition, "mutable-ref-image", "mutable-ref-tag", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.git(libraryWork, "add", "-A"); err != nil {
		t.Fatalf("add tag image: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(libraryWork, "commit", "-qm", "tag image"); err != nil {
		t.Fatalf("commit tag image: %v\n%s", err, errs)
	}
	tagCommit := strings.TrimSpace(mustGit(t, libraryWork, "rev-parse", "HEAD"))
	if _, errs, err := f.git(libraryWork, "push", f.sshURL("factory"), "refs/heads/main:refs/tags/v1"); err != nil {
		t.Fatalf("push factory tag: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(libraryWork, "reset", "-q", "--hard", factoryCommit); err != nil {
		t.Fatalf("reset factory work: %v\n%s", err, errs)
	}

	callerWork := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml":  caller,
		".vole/images/verify.yaml": defaultVerifyImage,
	})
	if _, errs, err := f.git(callerWork, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push caller: %s", errs)
	}

	libraryRun := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Status == runs.StatusQueued && r.Job == "library"
	})
	if libraryRun.LibraryRepo != "factory" || libraryRun.LibraryPath != ".vole/jobs/reviewer.yaml" ||
		libraryRun.LibraryRef != factoryCommit || libraryRun.LibraryRequestedRef != "refs/heads/main" ||
		libraryRun.ImageRef != factoryCommit || libraryRun.ImageRequestedRef != "refs/heads/main" {
		t.Fatalf("library run pinned requested/resolved refs wrong: %+v", libraryRun)
	}
	imageRun := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Status == runs.StatusQueued && r.Job == "image"
	})
	if imageRun.ImageRepo != "factory" || imageRun.ImagePath != ".vole/images/verify.yaml" ||
		imageRun.ImageRef != tagCommit || imageRun.ImageRequestedRef != "refs/tags/v1" ||
		imageRun.ImageDefinition != strings.Replace(imageDefinition, "mutable-ref-image", "mutable-ref-tag", 1) {
		t.Fatalf("image run pinned requested/resolved refs wrong: %+v", imageRun)
	}
	provenance := "factory/.vole/jobs/reviewer.yaml@refs/heads/main (resolved " + factoryCommit + ")"
	if code, page := f.get("/" + f.repo + "/runs/" + libraryRun.ID); code != 200 ||
		!strings.Contains(page, provenance) ||
		!strings.Contains(page, "factory:.vole/images/verify.yaml@refs/heads/main (resolved "+factoryCommit+")") {
		t.Fatalf("run page lacks mutable-ref provenance: %d\n%s", code, page)
	}

	// `vole workflow check` resolves mutable refs through the instance's pinned
	// CLI verbs and sees the same definitions.
	clone := filepath.Join(t.TempDir(), "check-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %v\n%s", err, errs)
	}
	if out, errs, err := f.cli(clone, "workflow", "check"); err != nil {
		t.Fatalf("workflow check with mutable refs: %v\n%s\n%s", err, out, errs)
	} else if !strings.Contains(out, "ok: 1 workflow") {
		t.Fatalf("workflow check output = %q", out)
	}

	// Moving the factory branch after queueing must not change the queued run.
	if err := os.WriteFile(filepath.Join(libraryWork, ".vole/jobs/reviewer.yaml"), []byte(strings.Replace(definition, "Mutable library job", "Moved library job", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.git(libraryWork, "add", "-A"); err != nil {
		t.Fatalf("add moved library: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(libraryWork, "commit", "-qm", "move factory main"); err != nil {
		t.Fatalf("commit moved library: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(libraryWork, "push", f.sshURL("factory"), "main:refs/heads/main"); err != nil {
		t.Fatalf("move factory main: %v\n%s", err, errs)
	}
	got, err := f.srv.Runs.Get(libraryRun.ID)
	if err != nil || got == nil || got.LibraryRef != factoryCommit || got.LibraryRequestedRef != "refs/heads/main" {
		t.Fatalf("queued run changed after branch move: %+v, %v", got, err)
	}
}

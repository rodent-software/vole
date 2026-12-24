package paca

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

func fakePaca(t *testing.T) (*Executor, string) {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(filepath.Join(home, "vms", "tahoe", ""), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "vms", "tahoe", "agent.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A Linux base for the image-file build path; the marker is enough for
	// Prepare, and facts reads the config.
	if err := os.MkdirAll(filepath.Join(home, "vms", "linux-base", "rootfs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "vms", "linux-base", "config.json"), []byte(`{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "vms", "linux-base", "agent.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The guest kernel and initramfs are what makes the Linux pair real. The
	// capability test reads the same files the start path does; both initramfs
	// names are present so the fixture works on every host OS.
	for _, path := range []string{
		filepath.Join(home, "assets", "linux", "vmlinuz"),
		filepath.Join(home, "assets", "linux", "initramfs.cpio.gz"),
		filepath.Join(home, "assets", "linux", "paca-initramfs.cpio.gz"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(dir, "calls")
	script := filepath.Join(dir, "paca")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "$PACA_TEST_LOG"
case "$1" in
  version) echo "paca 0.1.0 (OCI protocol v1)";;
  build)
    shift
    target=""
    file=""
    while [ "$#" -gt 0 ]; do
      case "$1" in
        -f) file="$2"; shift 2 ;;
        -t) target="$2"; shift 2 ;;
        *) shift ;;
      esac
    done
    if [ -n "$PACA_TEST_BUILD_STDERR" ]; then printf '%s\n' "$PACA_TEST_BUILD_STDERR" >&2; fi
    if [ -n "$PACA_TEST_BUILD_EXIT" ] && [ "$PACA_TEST_BUILD_EXIT" != "0" ]; then exit "$PACA_TEST_BUILD_EXIT"; fi
    name="${target#paca://local/}"
    name="${name%%:*}"
    mkdir -p "$PACA_HOME/vms/$name"
    if grep -q '^  os: macos' "$file" 2>/dev/null; then
      printf '{"os":"macos","arch":"arm64","boot":"disk","diskFormat":"raw"}\n' > "$PACA_HOME/vms/$name/config.json"
    elif grep -q '^  os: windows' "$file" 2>/dev/null; then
      printf '{"os":"windows","arch":"amd64","boot":"disk","diskFormat":"vhdx"}\n' > "$PACA_HOME/vms/$name/config.json"
    else
      printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$PACA_HOME/vms/$name/config.json"
    fi
    : > "$PACA_HOME/vms/$name/agent.json"
    echo "built $target"
    ;;
  image)
    if [ "$2" = "pull" ]; then
      shift 2
      name=""
      while [ "$#" -gt 0 ]; do
        if [ "$1" = "--name" ]; then name="$2"; shift 2; else shift; fi
      done
      if [ -n "$PACA_TEST_PULL_STDERR" ]; then printf '%s\n' "$PACA_TEST_PULL_STDERR" >&2; fi
      if [ -n "$PACA_TEST_PULL_EXIT" ] && [ "$PACA_TEST_PULL_EXIT" != "0" ]; then
        exit "$PACA_TEST_PULL_EXIT"
      fi
      if [ "$PACA_TEST_NO_AGENT" = "1" ]; then exit 0; fi
      mkdir -p "$PACA_HOME/vms/$name"
      : > "$PACA_HOME/vms/$name/agent.json"
      echo "pulled"
    elif [ "$2" = "import" ]; then
      name="$3"
      shift 3
      mkdir -p "$PACA_HOME/vms/$name/rootfs"
      rootfs=""
      while [ "$#" -gt 0 ]; do
        if [ "$1" = "--rootfs" ]; then rootfs="$2"; shift 2; else shift; fi
      done
      [ -z "$rootfs" ] || cp -a "$rootfs"/. "$PACA_HOME/vms/$name/rootfs"/
      printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$PACA_HOME/vms/$name/config.json"
      echo "imported"
    elif [ "$2" = "prepare" ]; then
      mkdir -p "$PACA_HOME/vms/$3"
      : > "$PACA_HOME/vms/$3/agent.json"
      echo "prepared"
    elif [ "$2" = "prune" ]; then
      echo "reclaimed 12345 bytes"
    elif [ "$2" = "commit" ]; then
      mkdir -p "$PACA_HOME/vms/$4"
      [ -f "$PACA_HOME/vms/$3/config.json" ] && cp "$PACA_HOME/vms/$3/config.json" "$PACA_HOME/vms/$4/config.json"
      [ -f "$PACA_HOME/vms/$4/config.json" ] || printf '{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}\n' > "$PACA_HOME/vms/$4/config.json"
      [ -f "$PACA_HOME/vms/$3/agent.json" ] && cp "$PACA_HOME/vms/$3/agent.json" "$PACA_HOME/vms/$4/agent.json"
      [ -f "$PACA_HOME/vms/$4/agent.json" ] || : > "$PACA_HOME/vms/$4/agent.json"
      echo "committed"
    else
      printf 'tahoe\tghcr.io/example/tahoe:latest@sha256:abc\t1\tnow\n'
    fi;;
  ps) echo '[{"id":"vole-old"},{"id":"other"}]';;
  create)
    if [ -n "$PACA_TEST_CREATE_STDERR" ]; then printf '%s\n' "$PACA_TEST_CREATE_STDERR" >&2; fi
    if [ -n "$PACA_TEST_CREATE_EXIT" ] && [ "$PACA_TEST_CREATE_EXIT" != "0" ]; then exit "$PACA_TEST_CREATE_EXIT"; fi
    shift
    base="$1"; shift
    build=""
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --name) build="$2"; shift 2 ;;
        *) shift ;;
      esac
    done
    if [ -n "$build" ]; then
      mkdir -p "$PACA_HOME/vms/$build"
      [ -f "$PACA_HOME/vms/$base/config.json" ] && cp "$PACA_HOME/vms/$base/config.json" "$PACA_HOME/vms/$build/config.json"
      [ -f "$PACA_HOME/vms/$base/agent.json" ] && cp "$PACA_HOME/vms/$base/agent.json" "$PACA_HOME/vms/$build/agent.json"
    fi
    ;;
esac
exit 0
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_HOME", home)
	t.Setenv("PACA_TEST_LOG", log)
	exec, err := New(script)
	if err != nil {
		t.Fatal(err)
	}
	return exec, log
}

func TestProbeAndPrepare(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	if err := exec.Probe(ctx); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	name, release, err := exec.Prepare(ctx, execute.Image{Ref: "tahoe"}, &out, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if name != "tahoe" {
		t.Fatalf("name = %q", name)
	}
	if calls, err := os.ReadFile(log); err != nil {
		t.Fatal(err)
	} else if strings.Contains(string(calls), "image pull") {
		t.Fatalf("a local image was pulled:\n%s", calls)
	}
	caps := exec.Capabilities()
	if caps.Backend != "paca" || !caps.Network || !caps.Limits {
		t.Fatalf("caps = %+v", caps)
	}
}

func TestPreparePullsPacaReference(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	ref := pacaRef(t, "paca://forge.example.com/paca/acme/images/tahoe:latest")

	name, release, err := exec.Prepare(ctx, execute.Image{Ref: ref.String()}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if want := imageNameForPacaRef(ref); name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
	calls := readCalls(t, log)
	if want := "image pull " + ref.String() + " --name " + name; !strings.Contains(calls, want) {
		t.Fatalf("calls:\n%s\nmissing %q", calls, want)
	}
	if strings.Contains(calls, "image prepare ") {
		t.Fatalf("a published image was prepared again:\n%s", calls)
	}

	// The second job with the same reference reuses the pulled image.
	if _, release, err := exec.Prepare(ctx, execute.Image{Ref: ref.String()}, io.Discard, execute.Direct{}); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	if got := strings.Count(readCalls(t, log), "image pull "); got != 1 {
		t.Fatalf("pull count = %d, want 1:\n%s", got, readCalls(t, log))
	}
}

func TestPreparePrefersDigestPinnedPacaReference(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	digest := "sha256:" + strings.Repeat("a", 64)
	latest := pacaRef(t, "paca://forge.example.com/paca/acme/images/tahoe:latest@"+digest)
	stable := pacaRef(t, "paca://forge.example.com/paca/acme/images/tahoe:stable@"+digest)

	first, release, err := exec.Prepare(ctx, execute.Image{Ref: latest.String()}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	second, release, err := exec.Prepare(ctx, execute.Image{Ref: stable.String()}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if first != second {
		t.Fatalf("two tags for one digest resolved to %q and %q", first, second)
	}
	if got := strings.Count(readCalls(t, log), "image pull "); got != 1 {
		t.Fatalf("pull count = %d, want 1:\n%s", got, readCalls(t, log))
	}
}

func TestPrepareUsesRunnerRemoteWhenPacaHasNoRemote(t *testing.T) {
	exec, log := fakePaca(t)
	t.Setenv("PACA_REMOTE", "")
	exec.instanceRemote = "ssh://git@forge.example.com:2222"
	digest := "sha256:" + strings.Repeat("a", 64)
	ref := pacaRef(t, "paca://forge.example.com/paca/images/golang:1.27.4-bookworm-amd64@"+digest)
	name, release, err := exec.Prepare(context.Background(), execute.Image{Ref: ref.String()}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	want := "image pull ssh://git@forge.example.com:2222/paca.git/images/golang:1.27.4-bookworm-amd64@" + digest + " --name " + name
	if calls := readCalls(t, log); !strings.Contains(calls, want) {
		t.Fatalf("calls:\n%s\nmissing %q", calls, want)
	}
}

func TestPullReferenceHonorsPacaConfiguration(t *testing.T) {
	const logical = "paca://forge.example.com/paca/images/tahoe:latest"
	ref := pacaRef(t, logical)
	home := t.TempDir()
	exec := &Executor{home: home, instanceRemote: "ssh://git@forge.example.com"}

	t.Setenv("PACA_REMOTE", "")
	if got := exec.pullReference(ref); got != "ssh://git@forge.example.com/paca.git/images/tahoe:latest" {
		t.Fatalf("fallback pull reference = %q", got)
	}

	t.Setenv("PACA_REMOTE", "ssh://git@mirror.example.com/paca.git")
	if got := exec.pullReference(ref); got != logical {
		t.Fatalf("explicit remote pull reference = %q, want %q", got, logical)
	}

	t.Setenv("PACA_REMOTE", "")
	if err := os.WriteFile(filepath.Join(home, "remotes.json"), []byte(`{"remotes":{"forge.example.com/paca":"ssh://git@forge.example.com/paca.git"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := exec.pullReference(ref); got != logical {
		t.Fatalf("remotes.json pull reference = %q, want %q", got, logical)
	}
}

func TestPullReferenceLeavesOtherRemotesToPaca(t *testing.T) {
	t.Setenv("PACA_REMOTE", "")
	exec := &Executor{home: t.TempDir(), instanceRemote: "ssh://git@forge.example.com"}
	for _, logical := range []string{
		"paca://other.example.com/paca/images/tahoe:latest",
		"paca://forge.example.com/acme/images/tahoe:latest",
		"paca://forge.example.com/paca:latest",
	} {
		ref := pacaRef(t, logical)
		if got := exec.pullReference(ref); got != logical {
			t.Fatalf("pullReference(%q) = %q, want the logical reference", logical, got)
		}
	}
}

func TestPreparePullsDirectGitLocator(t *testing.T) {
	exec, log := fakePaca(t)
	t.Setenv("PACA_REMOTE", "")
	digest := "sha256:" + strings.Repeat("e", 64)
	locator := "ssh://git@forge.example.com:2222/paca.git/images/golang:1.27.4-bookworm-amd64@" + digest
	name, release, err := exec.Prepare(context.Background(), execute.Image{Ref: locator}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	want := "image pull " + locator + " --name " + name
	if calls := readCalls(t, log); !strings.Contains(calls, want) {
		t.Fatalf("calls:\n%s\nmissing %q", calls, want)
	}
}

func TestPrepareFailsClosedWhenPacaPullFails(t *testing.T) {
	exec, log := fakePaca(t)
	t.Setenv("PACA_TEST_PULL_EXIT", "1")
	t.Setenv("PACA_TEST_PULL_STDERR", "no Git LFS remote configured")
	ref := pacaRef(t, "paca://forge.example.com/paca/acme/images/tahoe:latest")
	var out bytes.Buffer
	name, release, err := exec.Prepare(context.Background(), execute.Image{Ref: ref.String()}, &out, execute.Direct{})
	if err == nil {
		t.Fatal("a failed pull was reported as success")
	}
	if release != nil {
		t.Fatal("a failed pull returned a release")
	}
	if name != "" {
		t.Fatalf("name = %q", name)
	}
	if !strings.Contains(err.Error(), "pull "+ref.String()) {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(out.String(), "no Git LFS remote configured") {
		t.Fatalf("log = %q", out.String())
	}
	if !strings.Contains(readCalls(t, log), "image pull "+ref.String()) {
		t.Fatal("pull was not attempted")
	}
}

func TestPrepareFailsClosedWhenPulledImageHasNoAgent(t *testing.T) {
	exec, _ := fakePaca(t)
	t.Setenv("PACA_TEST_NO_AGENT", "1")
	ref := pacaRef(t, "paca://forge.example.com/paca/acme/images/tahoe:latest")
	_, release, err := exec.Prepare(context.Background(), execute.Image{Ref: ref.String()}, io.Discard, execute.Direct{})
	if err == nil || !strings.Contains(err.Error(), "no agent.json") {
		t.Fatalf("error = %v", err)
	}
	if release != nil {
		t.Fatal("a failed pull returned a release")
	}
}

func TestPrepareRejectsMalformedPacaReference(t *testing.T) {
	exec, log := fakePaca(t)
	_, release, err := exec.Prepare(context.Background(),
		execute.Image{Ref: "paca://forge.example.com/paca/acme/images/tahoe@sha256:abc"},
		io.Discard, execute.Direct{})
	if err == nil || !strings.Contains(err.Error(), "invalid digest") {
		t.Fatalf("error = %v", err)
	}
	if release != nil {
		t.Fatal("a malformed reference returned a release")
	}
	if calls, err := os.ReadFile(log); err == nil && strings.Contains(string(calls), "image pull") {
		t.Fatalf("a malformed reference was pulled:\n%s", calls)
	}
}

func pacaRef(t *testing.T, s string) ci.PacaImageRef {
	t.Helper()
	ref, ok, err := ci.ParsePacaImageRef(s)
	if !ok || err != nil {
		t.Fatalf("ParsePacaImageRef(%q): ok=%v err=%v", s, ok, err)
	}
	return ref
}

func readCalls(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDefaultPacaHome(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	userHome := func() (string, error) { return filepath.Join("users", "ci"), nil }
	cases := []struct {
		name string
		goos string
		env  map[string]string
		want string
	}{
		{"explicit PACA_HOME wins", "windows", map[string]string{"PACA_HOME": "C:/custom"}, "C:/custom"},
		{"windows ProgramData default", "windows", map[string]string{"ProgramData": "C:/ProgramData"}, filepath.Join("C:/ProgramData", "Paca")},
		{"windows falls back to home", "windows", map[string]string{}, filepath.Join("users", "ci", ".paca")},
		{"linux home default", "linux", map[string]string{"ProgramData": "ignored"}, filepath.Join("users", "ci", ".paca")},
	}
	for _, tc := range cases {
		got, err := defaultPacaHome(tc.goos, env(tc.env), userHome)
		if err != nil || got != tc.want {
			t.Errorf("%s = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestHostGuestsFor(t *testing.T) {
	cases := []struct {
		goos, arch string
		assetsOK   bool
		want       string
	}{
		{"linux", "amd64", true, "linux/amd64"},
		{"linux", "arm64", true, "linux/arm64"},
		{"darwin", "arm64", true, "macos/arm64,linux/arm64"},
		{"darwin", "amd64", true, "linux/amd64"},
		{"windows", "amd64", true, "windows/amd64,linux/amd64"},
		{"windows", "arm64", true, ""},
		{"windows", "amd64", false, "windows/amd64"},
		{"linux", "amd64", false, ""},
		{"linux", "riscv64", true, ""},
	}
	for _, tc := range cases {
		var assetsErr error
		if !tc.assetsOK {
			assetsErr = os.ErrNotExist
		}
		got := strings.Join(hostGuestsFor(tc.goos, tc.arch, assetsErr), ",")
		if got != tc.want {
			t.Errorf("hostGuestsFor(%s/%s, ok=%v) = %q, want %q", tc.goos, tc.arch, tc.assetsOK, got, tc.want)
		}
	}
}

func TestCheckLinuxAssets(t *testing.T) {
	t.Setenv("PACA_LINUX_KERNEL", "")
	t.Setenv("PACA_LINUX_INITRAMFS", "")
	t.Setenv("PACA_CLOUD_HYPERVISOR", "")
	write := func(dir string, names ...string) {
		t.Helper()
		linuxDir := filepath.Join(dir, "assets", "linux")
		if err := os.MkdirAll(linuxDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(linuxDir, name), nil, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	linuxHome := t.TempDir()
	write(linuxHome, "vmlinuz", "initramfs.cpio.gz")
	if err := checkLinuxAssets("linux", linuxHome); err != nil {
		t.Fatalf("linux assets without cloud-hypervisor: %v", err)
	}
	windowsHome := t.TempDir()
	write(windowsHome, "vmlinuz", "paca-initramfs.cpio.gz")
	if err := checkLinuxAssets("windows", windowsHome); err != nil {
		t.Fatalf("windows HCS assets: %v", err)
	}
	windowsMissing := t.TempDir()
	write(windowsMissing, "vmlinuz", "initramfs.cpio.gz")
	if err := checkLinuxAssets("windows", windowsMissing); err == nil {
		t.Fatal("windows accepted the Linux initramfs name")
	}
}

func TestMemoryMiB(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
	}{
		{"2G", 2048}, {"2048MiB", 2048}, {"1.5g", 1536}, {"512m", 512}, {"1GB", 954},
	} {
		got, err := memoryMiB(c.in)
		if err != nil || got != c.want {
			t.Fatalf("memoryMiB(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	if _, err := memoryMiB("nope"); err == nil {
		t.Fatal("garbage memory limit was accepted")
	}
}

func TestPrepareRejectsOCIReference(t *testing.T) {
	exec, log := fakePaca(t)
	_, release, err := exec.Prepare(context.Background(),
		execute.Image{Ref: "golang:1.27.4-bookworm"},
		io.Discard, execute.Direct{})
	if err == nil || !strings.Contains(err.Error(), "OCI image reference") {
		t.Fatalf("error = %v", err)
	}
	if release != nil {
		t.Fatal("an OCI reference returned a release")
	}
	if calls, err := os.ReadFile(log); err == nil && strings.Contains(string(calls), "image ") {
		t.Fatalf("an OCI reference reached Paca:\n%s", calls)
	}
}

func TestPrepareRejectsUnknownLocalName(t *testing.T) {
	exec, _ := fakePaca(t)
	_, release, err := exec.Prepare(context.Background(),
		execute.Image{Ref: "tahoe-missing"},
		io.Discard, execute.Direct{})
	if err == nil || !strings.Contains(err.Error(), "not a local prepared Paca image") {
		t.Fatalf("error = %v", err)
	}
	if release != nil {
		t.Fatal("an unknown local name returned a release")
	}
}

func TestPrepareBuildsAnImageFileRecipe(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	ref := pacaRef(t, "paca://forge.example.com/paca/images/base@sha256:"+strings.Repeat("a", 64))
	base := preparedBase(t, exec, ref, false)
	definition := imageFileDefinition("build", ref.String(), "echo built")
	name, release, err := exec.Prepare(ctx, execute.Image{
		File: "build", Definition: definition, Digest: "recipe-digest",
	}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	want := imageNameForDigest("recipe-digest", definition)
	if name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"create " + base + " --name " + want + "-build",
		"exec " + want + "-build --user root --cwd / -- /bin/sh -c echo built",
		"image commit " + want + "-build " + want + " --force",
	} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
}

func TestPrepareBuildsALinuxImageFileRecipe(t *testing.T) {
	exec, log := fakePaca(t)
	ref := pacaRef(t, "paca://forge.example.com/paca/images/linux-base@sha256:"+strings.Repeat("b", 64))
	base := preparedBase(t, exec, ref, true)
	definition := imageFileDefinition("build", ref.String(), "echo built")
	name, release, err := exec.Prepare(context.Background(), execute.Image{
		File: "build", Definition: definition, Digest: "linux-recipe-digest",
	}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	want := imageNameForDigest("linux-recipe-digest", definition)
	if name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
	calls := readCalls(t, log)
	for _, want := range []string{
		"create " + base + " --name " + want + "-build",
		"exec " + want + "-build --user root --cwd / -- /bin/sh -c echo built",
		"image commit " + want + "-build " + want + " --force",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	if strings.Contains(calls, "image import ") || strings.Contains(calls, "image prepare ") {
		t.Fatalf("a Linux image-file build still exported and re-imported:\n%s", calls)
	}
}

func TestPrepareBuildsAScratchImageFileRecipe(t *testing.T) {
	exec, log := fakePaca(t)
	definition := `version: v1alpha2
name: build
platform:
  os: linux
  arch: amd64
from: scratch
bootstrap:
  linux:
    rootfs:
      url: https://example.test/alpine.tar.gz
      sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
build:
  steps:
    - run: echo built
image:
  env:
    SCRATCH_ENV: "1"
`
	name, release, err := exec.Prepare(context.Background(), execute.Image{
		File: "build", Definition: definition, Digest: "scratch-recipe-digest",
	}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	want := imageNameForDigest("scratch-recipe-digest", definition)
	if name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
	calls := readCalls(t, log)
	if !strings.Contains(calls, "build -f ") || !strings.Contains(calls, "-t paca://local/"+want+":latest") {
		t.Fatalf("calls:\n%s\nmissing paca build command", calls)
	}
	if strings.Contains(calls, "create ") || strings.Contains(calls, "image commit ") {
		t.Fatalf("scratch build used the derived-image path:\n%s", calls)
	}
	config, err := os.ReadFile(filepath.Join(exec.home, "vms", name, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), "SCRATCH_ENV") || !strings.Contains(string(config), "=1") {
		t.Fatalf("image env was not merged into config: %s", config)
	}
}

// preparedBase makes a paca:// base already present, the way an earlier job or a
// manual pull would leave it, and returns its local name.
func preparedBase(t *testing.T, exec *Executor, ref ci.PacaImageRef, linux bool) string {
	t.Helper()
	name := imageNameForPacaRef(ref)
	dir := filepath.Join(exec.home, "vms", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if linux {
		config := `{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

func imageFileDefinition(name, from string, steps ...string) string {
	var b strings.Builder
	b.WriteString("version: v1alpha2\n")
	b.WriteString("name: " + name + "\n")
	b.WriteString("platform:\n  os: linux\n  arch: amd64\n")
	b.WriteString("from: " + from + "\n")
	b.WriteString("build:\n  shell: /bin/sh -c\n  steps:\n")
	for _, step := range steps {
		b.WriteString("    - run: " + step + "\n")
	}
	return b.String()
}

func TestPrepareImageFileSeparatesBuildAndImageEnv(t *testing.T) {
	exec, log := fakePaca(t)
	ref := pacaRef(t, "paca://forge.example.com/paca/images/linux-base@sha256:"+strings.Repeat("c", 64))
	preparedBase(t, exec, ref, true)
	definition := `version: v1alpha2
name: build
platform:
  os: linux
  arch: amd64
from: ` + ref.String() + `
build:
  shell: /bin/sh -c
  env:
    B: "2"
  steps:
    - run: echo built
      env:
        A: "1"
image:
  env:
    C: "3"
`
	name, release, err := exec.Prepare(context.Background(), execute.Image{
		File: "build", Definition: definition, Digest: "env-digest",
	}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	calls := readCalls(t, log)
	want := "exec " + name + "-build --user root --cwd / --env A=1 --env B=2 -- /bin/sh -c echo built"
	if !strings.Contains(calls, want) {
		t.Fatalf("calls:\n%s\nmissing %q", calls, want)
	}
	// image.env is recorded in the image, not passed to the build step.
	config, err := os.ReadFile(filepath.Join(exec.home, "vms", name, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), "C=3") {
		t.Fatalf("image config has no image env:\n%s", config)
	}
	if strings.Contains(calls, "C=3") {
		t.Fatalf("the image env reached a build step:\n%s", calls)
	}
}

func TestPruneImagesByAge(t *testing.T) {
	exec, log := fakePaca(t)
	got, err := exec.Prune(context.Background(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got != 12345 {
		t.Fatalf("reclaimed = %d, want 12345", got)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "image prune --images --age 3600") {
		t.Fatalf("calls:\n%s\nmissing prune", calls)
	}
	if got, err := exec.Prune(context.Background(), 0); err != nil || got != 0 {
		t.Fatalf("age zero prune = %d, %v", got, err)
	}
}

func TestStartAttachesSharesLive(t *testing.T) {
	exec, log := fakePaca(t)
	_, err := exec.Start(context.Background(), execute.Spec{
		Name:  "vole-job-1",
		Image: "tahoe",
		Work:  execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Shares: []execute.Share{
			{Host: "/tmp/cache", Path: "/cache"},
			{Host: "/tmp/run", Path: "/run/vole"},
		},
		Network: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	text := string(calls)
	for _, want := range []string{
		"--share /tmp/cache:cache:/cache",
		"--share /tmp/run:run:/run/vole",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("calls:\n%s\nmissing %q", text, want)
		}
	}
	for _, unwanted := range []string{
		"--pool",
		"cp /tmp/cache vole-job-1:/cache",
		"cp /tmp/run vole-job-1:/run/vole",
	} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("calls:\n%s\nunexpected %q", text, unwanted)
		}
	}
}

func TestStartExecAndCleanup(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	sandbox, err := exec.Start(ctx, execute.Spec{
		Name:  "vole-job-1",
		Image: "tahoe",
		Work:  execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Shares: []execute.Share{
			{Host: "/tmp/cache", Path: "/cache"},
			{Host: "/tmp/run", Path: "/run/vole"},
		},
		Env:     map[string]string{"FOO": "bar"},
		Network: "none",
		Memory:  "2G",
		CPUs:    "2",
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := sandbox.Exec(ctx, "echo hi")
	args := strings.Join(cmd.Args, " ")
	for _, want := range []string{
		"exec vole-job-1", "--cwd /workspace", "--user admin",
		"--env FOO=bar", "-- /bin/sh -c echo hi",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("exec args %q missing %q", args, want)
		}
	}
	if strings.Contains(args, "secrets.env") {
		t.Fatalf("a job without secrets sourced a secrets file: %q", args)
	}
	if err := sandbox.CopyOut(ctx); err != nil {
		t.Fatal(err)
	}
	if err := exec.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"create tahoe --name vole-job-1",
		"--network none",
		"--share /tmp/cache:cache:/cache",
		"--share /tmp/run:run:/run/vole",
		"--memory 2048",
		"--cpu 2",
		"cp /tmp/work vole-job-1:/workspace",
		"cp vole-job-1:/workspace /tmp/work",
		"rm --force vole-old",
	} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	for _, unwanted := range []string{
		"--pool",
		"--secret",
		"cp /tmp/cache vole-job-1:/cache",
		"cp /tmp/run vole-job-1:/run/vole",
		"cp vole-job-1:/cache /tmp/cache",
		"cp vole-job-1:/run/vole /tmp/run",
	} {
		if strings.Contains(string(calls), unwanted) {
			t.Fatalf("calls:\n%s\nunexpected %q", calls, unwanted)
		}
	}
	sandbox.Stop()
}

func TestStartSecretJobUsesReadOnlyMount(t *testing.T) {
	exec, log := fakePaca(t)
	source := filepath.Join(t.TempDir(), "secrets.env")
	const value = "TOPSECRETVALUE"
	if err := os.WriteFile(source, []byte("export DEPLOY_TOKEN='"+value+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sandbox, err := exec.Start(ctx, execute.Spec{
		Name:  "vole-secret-job",
		Image: "tahoe",
		Work:  execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Shares: []execute.Share{
			{Host: "/tmp/cache", Path: "/cache"},
			{Host: "/tmp/run", Path: "/run/vole"},
		},
		SecretsSource: source,
		SecretsFile:   "/run/vole/secrets.env",
		Network:       "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := readCalls(t, log)
	for _, want := range []string{
		"--secret vole-secrets=file:" + source + ",target=/run/vole/secrets.env",
		"--share /tmp/cache:cache:/cache",
		"--share /tmp/run:run:/run/vole",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	for _, unwanted := range []string{
		"--pool",
		"cp /tmp/cache vole-secret-job:/cache",
		"cp /tmp/run vole-secret-job:/run/vole",
		value,
	} {
		if strings.Contains(calls, unwanted) {
			t.Fatalf("calls:\n%s\nunexpected %q", calls, unwanted)
		}
	}
	cmd := sandbox.Exec(ctx, "echo hi")
	args := strings.Join(cmd.Args, " ")
	if !strings.Contains(args, "-- /bin/sh -c . /run/vole/secrets.env") {
		t.Fatalf("exec args %q do not source the mounted secrets", args)
	}
	if err := sandbox.CopyOut(ctx); err != nil {
		t.Fatal(err)
	}
	calls = readCalls(t, log)
	if strings.Contains(calls, "cp vole-secret-job:/cache") || strings.Contains(calls, "cp vole-secret-job:/run/vole") {
		t.Fatalf("a secret job copied shares back:\n%s", calls)
	}
	sandbox.Stop()
}

func TestStartRefusesPartialSecretSpec(t *testing.T) {
	cases := []execute.Spec{
		{Name: "vole-a", Image: "tahoe", SecretsFile: "/run/vole/secrets.env"},
		{Name: "vole-b", Image: "tahoe", SecretsSource: "/tmp/secrets.env"},
		{Name: "vole-c", Image: "tahoe", SecretsSource: "/tmp/secrets.env", SecretsFile: "run/vole/secrets.env"},
	}
	for _, spec := range cases {
		exec, log := fakePaca(t)
		if _, err := exec.Start(context.Background(), spec); err == nil {
			t.Fatalf("%s was accepted", spec.Name)
		} else if !strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s error = %v", spec.Name, err)
		}
		if _, err := os.Stat(log); err == nil {
			if calls := readCalls(t, log); strings.Contains(calls, "create ") {
				t.Fatalf("%s started a VM:\n%s", spec.Name, calls)
			}
		}
	}
}

func TestStartSecretCreateFailureDoesNotLeakValue(t *testing.T) {
	exec, log := fakePaca(t)
	t.Setenv("PACA_TEST_CREATE_EXIT", "1")
	t.Setenv("PACA_TEST_CREATE_STDERR", "cannot resolve secret source")
	source := filepath.Join(t.TempDir(), "secrets.env")
	const value = "TOPSECRETVALUE"
	if err := os.WriteFile(source, []byte("export K='"+value+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := exec.Start(context.Background(), execute.Spec{
		Name:          "vole-secret-fail",
		Image:         "tahoe",
		Work:          execute.Share{Host: "/tmp/work", Path: "/workspace"},
		SecretsSource: source,
		SecretsFile:   "/run/vole/secrets.env",
		Network:       "none",
	})
	if err == nil {
		t.Fatal("a failed create was reported as success")
	}
	if !strings.Contains(err.Error(), "cannot resolve secret source") {
		t.Fatalf("create error = %v", err)
	}
	if strings.Contains(err.Error(), value) {
		t.Fatalf("create error leaked the secret value: %v", err)
	}
	calls := readCalls(t, log)
	if !strings.Contains(calls, "rm --force vole-secret-fail") {
		t.Fatalf("a failed secret create left the VM behind:\n%s", calls)
	}
	if strings.Contains(calls, value) {
		t.Fatalf("a secret value reached Paca's arguments:\n%s", calls)
	}
}

// An image records the guest it boots, and a job that asks for another pair is
// refused before the VM starts. Paca writes the macOS guest as darwin; the
// workflow spelling is macos, and the comparison goes through that mapping.
func TestCheckImageGuestRefusesAMismatch(t *testing.T) {
	e, _ := fakePaca(t)
	write := func(name, config string) {
		dir := filepath.Join(e.home, "vms", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "agent.json"), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mac-arm", `{"os":"darwin","arch":"arm64"}`)
	write("linux-arm", `{"os":"linux","arch":"arm64"}`)

	cases := []struct {
		name, image, platform, arch string
		ok                          bool
	}{
		{"mac match", "mac-arm", "macos", "arm64", true},
		{"manifest spelling matches", "mac-arm", "darwin", "arm64", false},
		{"mac wrong arch", "mac-arm", "macos", "amd64", false},
		{"linux match", "linux-arm", "linux", "arm64", true},
		{"linux on mac image", "mac-arm", "linux", "arm64", false},
		{"no pair is not checked", "mac-arm", "", "", true},
	}
	for _, tc := range cases {
		err := e.checkImageGuest(tc.image, execute.Image{Platform: tc.platform, Architecture: tc.arch})
		if tc.ok && err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("%s: the mismatch was accepted", tc.name)
		}
		if !tc.ok && err != nil && !strings.Contains(err.Error(), "boots") {
			t.Fatalf("%s: the error does not say what the image boots: %v", tc.name, err)
		}
	}
}

// The advertised guest set is what this Paca installation can actually boot, not
// the host's own pair alone. Every pair must be one the schema accepts.
func TestCapabilitiesAdvertisesBootableGuests(t *testing.T) {
	e, _ := fakePaca(t)
	guests := e.Capabilities().Guests
	if len(guests) == 0 {
		t.Fatalf("no guest was advertised on %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	for _, raw := range guests {
		if _, err := ci.ParseGuest(raw); err != nil {
			t.Fatalf("advertised guest %q: %v", raw, err)
		}
	}
	switch runtime.GOOS {
	case "linux":
		for _, raw := range guests {
			if !strings.HasPrefix(raw, "linux/") {
				t.Fatalf("a Linux host advertised %q", raw)
			}
		}
	case "windows":
		if runtime.GOARCH == "amd64" {
			want := map[string]bool{"windows/amd64": true, "linux/amd64": true}
			for _, raw := range guests {
				delete(want, raw)
			}
			if len(want) > 0 {
				t.Fatalf("a Windows amd64 host did not advertise %v: %v", want, guests)
			}
		}
	case "darwin":
		if runtime.GOARCH == "arm64" {
			want := map[string]bool{"macos/arm64": true, "linux/arm64": true}
			for _, raw := range guests {
				delete(want, raw)
			}
			if len(want) > 0 {
				t.Fatalf("a macOS arm64 host did not advertise %v: %v", want, guests)
			}
		}
	}
}

func windowsImage(t *testing.T, e *Executor, name string) {
	t.Helper()
	dir := filepath.Join(e.home, "vms", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"),
		[]byte(`{"os":"windows","arch":"amd64","boot":"disk","diskFormat":"vhdx"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.json"),
		[]byte(`{"guestOS":"windows","port":1024}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStartWindowsGuestUsesWindowsPathsAndShell(t *testing.T) {
	exec, log := fakePaca(t)
	windowsImage(t, exec, "win")
	source := filepath.Join(t.TempDir(), "secrets.env")
	if err := os.WriteFile(source, []byte("$env:TOKEN = 'value'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sandbox, err := exec.Start(ctx, execute.Spec{
		Name:  "vole-win-1",
		Image: "win",
		Work:  execute.Share{Host: "/tmp/work", Path: `C:\workspace`},
		Shares: []execute.Share{
			{Host: "/tmp/cache", Path: `C:\cache`},
			{Host: "/tmp/run", Path: `C:\run\vole`},
		},
		SecretsSource: source,
		SecretsFile:   `C:\run\vole\secrets.env`,
		Network:       "bridge",
		Memory:        "2G",
		CPUs:          "2",
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := readCalls(t, log)
	for _, want := range []string{
		"create win --name vole-win-1",
		"--network nat",
		"--secret vole-secrets=file:" + source + `,target=C:\run\vole\secrets.env`,
		`--share /tmp/cache:cache:C:\cache`,
		`--share /tmp/run:run:C:\run\vole`,
		`cp /tmp/work vole-win-1:C:\workspace`,
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	for _, unwanted := range []string{
		"--user",
		"cp /tmp/cache",
		"cp /tmp/run",
	} {
		if strings.Contains(calls, unwanted) {
			t.Fatalf("calls:\n%s\nunexpected %q", calls, unwanted)
		}
	}
	args := strings.Join(sandbox.Exec(ctx, "Write-Output hi").Args, " ")
	for _, want := range []string{
		`exec vole-win-1 --cwd C:\workspace`,
		`powershell.exe -NoProfile -NonInteractive -Command`,
		`. 'C:\run\vole\secrets.env'`,
		"Write-Output hi",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("exec args %q missing %q", args, want)
		}
	}
	for _, unwanted := range []string{
		"--user",
		"HOME=/tmp",
		"TMPDIR=/tmp",
	} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("exec args %q unexpectedly contain %q", args, unwanted)
		}
	}
	if err := sandbox.CopyOut(ctx); err != nil {
		t.Fatal(err)
	}
	calls = readCalls(t, log)
	if !strings.Contains(calls, `cp vole-win-1:C:\workspace /tmp/work`) {
		t.Fatalf("calls:\n%s\nmissing workspace copy-out", calls)
	}
	if strings.Contains(calls, "cp vole-win-1:/cache") || strings.Contains(calls, "cp vole-win-1:/run/vole") {
		t.Fatalf("a Windows job copied shares back:\n%s", calls)
	}
	// General Windows paths are sanitized into tags Paca accepts.
	if got := shareTag("windows", `D:\Build Output`); got != "D-Build-Output" {
		t.Fatalf("windows share tag = %q", got)
	}
}

func TestStartWindowsGuestValidatesSecretsPath(t *testing.T) {
	exec, log := fakePaca(t)
	windowsImage(t, exec, "win")
	source := filepath.Join(t.TempDir(), "secrets.env")
	if err := os.WriteFile(source, []byte("$env:A = '1'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := exec.Start(context.Background(), execute.Spec{
		Name:          "vole-win-2",
		Image:         "win",
		SecretsSource: source,
		SecretsFile:   "/run/vole/secrets.env",
	})
	if err == nil || !strings.Contains(err.Error(), "secrets file") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(log); statErr == nil {
		if calls := readCalls(t, log); strings.Contains(calls, "create ") {
			t.Fatalf("invalid Windows secrets path started a VM:\n%s", calls)
		}
	}
}

func TestPrepareBuildsAWindowsImageFileRecipe(t *testing.T) {
	exec, log := fakePaca(t)
	ref := pacaRef(t, "paca://forge.example.com/paca/images/win-base@sha256:"+strings.Repeat("d", 64))
	base := imageNameForPacaRef(ref)
	windowsImage(t, exec, base)
	definition := `version: v1alpha2
name: win-build
platform:
  os: windows
  arch: amd64
from: ` + ref.String() + `
build:
  steps:
    - run: echo built
image:
  env:
    WINDOWS_TEST: "1"
`
	name, release, err := exec.Prepare(context.Background(), execute.Image{
		File: "win-build", Definition: definition, Digest: "windows-recipe-digest",
		Platform: ci.PlatformWindows, Architecture: ci.ArchAMD64,
	}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	wantName := imageNameForDigest("windows-recipe-digest", definition)
	if name != wantName {
		t.Fatalf("name = %q, want %q", name, wantName)
	}
	calls := readCalls(t, log)
	for _, want := range []string{
		"create " + base + " --name " + wantName + "-build",
		"--network nat",
		"exec " + wantName + "-build --cwd C:\\ -- cmd /c echo built",
		"image commit " + wantName + "-build " + wantName + " --force",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
	for _, unwanted := range []string{
		"--user",
		"exec " + wantName + "-build -- /bin/sync",
	} {
		if strings.Contains(calls, unwanted) {
			t.Fatalf("calls:\n%s\nunexpected %q", calls, unwanted)
		}
	}
	config, err := os.ReadFile(filepath.Join(exec.home, "vms", name, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), `"os": "windows"`) || !strings.Contains(string(config), "WINDOWS_TEST=1") {
		t.Fatalf("Windows image config:\n%s", config)
	}
}

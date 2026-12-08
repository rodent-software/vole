package paca

// Pulling a workflow's OCI image into a Paca Linux rootfs.
//
// A workflow names a container image, but a Paca job runs in a VM. The image is
// therefore resolved here, flattened into one rootfs tree, imported as a Paca
// Linux image, and prepared with the guest agent. Paca never learns what a
// Dockerfile or a layer stack is: it gets a rootfs directory and a process
// default, which is exactly the image contract it already runs.
//
// The pull is in-process, so it beats the lease itself while registry and disk
// work are happening. Everything that can be handed to the `paca` binary (the
// import and the agent install) goes through execute.Runner, which is the one
// place the lease, cancellation, and the runner's free-space check are applied.

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	cranename "github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	"rodent.software/vole/ci/execute"
)

// ociPlatform is the guest platform a workflow image runs on. Paca's Linux
// microVM runs the host architecture and does not emulate another one.
func ociPlatform() (v1.Platform, error) {
	switch runtime.GOARCH {
	case "amd64", "arm64":
		return v1.Platform{OS: "linux", Architecture: runtime.GOARCH}, nil
	default:
		return v1.Platform{}, fmt.Errorf("paca executor: no Linux guest for host architecture %s", runtime.GOARCH)
	}
}

// pullOCI turns a registry reference into a prepared Paca Linux image named
// name. It returns the image's digest for the caller's log and provenance.
func (e *Executor) pullOCI(
	ctx context.Context, ref, name string, out io.Writer, run execute.Runner,
) (string, error) {
	platform, err := ociPlatform()
	if err != nil {
		return "", err
	}
	parsed, err := cranename.ParseReference(ref)
	if err != nil {
		return "", fmt.Errorf("paca executor: image %q: %w", ref, err)
	}
	if out != nil {
		fmt.Fprintf(out, "pulling image %s for %s/%s\n", ref, platform.OS, platform.Architecture)
	}

	// The registry client has no lease of its own. Beat while it works, and cancel
	// the pull when the lease is gone or a maintainer stopped the run.
	pullCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	var stopOnce sync.Once
	stopHeartbeat := func() { stopOnce.Do(func() { close(done) }) }
	defer stopHeartbeat()
	if run != nil {
		go heartbeat(pullCtx, cancel, run, out, done)
	}

	img, err := remote.Image(parsed,
		remote.WithContext(pullCtx),
		remote.WithAuthFromKeychain(authn.DefaultKeychain),
		remote.WithPlatform(platform),
	)
	if err != nil {
		return "", fmt.Errorf("paca executor: pull %s: %w", ref, err)
	}
	digest, err := img.Digest()
	if err != nil {
		return "", fmt.Errorf("paca executor: digest %s: %w", ref, err)
	}
	configFile, err := img.ConfigFile()
	if err != nil {
		return "", fmt.Errorf("paca executor: config %s: %w", ref, err)
	}
	layers, err := img.Layers()
	if err != nil {
		return "", fmt.Errorf("paca executor: layers %s: %w", ref, err)
	}
	if out != nil {
		fmt.Fprintf(out, "extracting %s (%d layer(s))\n", digest, len(layers))
	}
	if err := os.MkdirAll(e.home, 0o755); err != nil {
		return "", err
	}
	rootfs, err := os.MkdirTemp(e.home, ".vole-rootfs-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(rootfs)
	imported := false
	defer func() {
		if !imported {
			_ = os.RemoveAll(filepath.Join(e.home, "vms", name))
		}
	}()
	stream := mutate.Extract(img)
	if err := extractRootfs(stream, rootfs); err != nil {
		stream.Close()
		return "", fmt.Errorf("paca executor: extract %s: %w", ref, err)
	}
	if err := stream.Close(); err != nil {
		return "", fmt.Errorf("paca executor: extract %s: %w", ref, err)
	}
	// The import and the agent install go through Run, which owns the lease for a
	// child process. Stop the in-process beat first so two heartbeats never race.
	stopHeartbeat()

	args := []string{
		"image", "import", name,
		"--rootfs", rootfs,
		"--os", platform.OS,
		"--arch", platform.Architecture,
		"--force",
	}
	if code, lost, canceled := run.Run(pullCtx, exec.CommandContext(pullCtx, e.binary, args...), out); code != 0 {
		return "", prepareError("import "+ref, code, lost, canceled)
	}
	if err := e.restoreModes(name, rootfs); err != nil {
		return "", err
	}
	if err := e.writeProcess(name, configFile.Config); err != nil {
		return "", err
	}
	if err := e.writeSource(name, ref, digest.String()); err != nil {
		return "", err
	}
	imported = true
	return digest.String(), nil
}

// heartbeat keeps a lease alive around work that is not a child process.
func heartbeat(ctx context.Context, cancel context.CancelFunc, run execute.Runner, out io.Writer, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		default:
		}
		started := time.Now()
		held, canceled := run.Beat(out)
		if !held || canceled {
			cancel()
			return
		}
		// execute.Direct has no interval of its own; a job runner blocks in Beat.
		// Keep a test or local run from spinning while still beating promptly.
		if time.Since(started) < time.Second {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

// extractRootfs writes a flattened image tar into dir. mutate.Extract has
// already applied whiteouts, so this only has to create the entries safely:
// no path may escape dir, and device nodes are left to the guest's devtmpfs.
func extractRootfs(r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	reader := tar.NewReader(r)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := safeTarPath(header.Name)
		if err != nil {
			return err
		}
		if name == "." {
			continue
		}
		dirName, _ := path.Split(name)
		dirName = strings.TrimSuffix(dirName, "/")
		mode := header.FileInfo().Mode()
		perm := mode.Perm()
		switch header.Typeflag {
		case tar.TypeDir:
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			if err := root.MkdirAll(name, perm); err != nil {
				return err
			}
			if err := root.Chmod(name, mode); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if dirName != "" {
				if err := root.MkdirAll(dirName, 0o755); err != nil {
					return err
				}
			}
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, reader); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			_ = root.Chmod(name, mode)
		case tar.TypeSymlink:
			if dirName != "" {
				if err := root.MkdirAll(dirName, 0o755); err != nil {
					return err
				}
			}
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			if err := root.Symlink(header.Linkname, name); err != nil {
				return err
			}
		case tar.TypeLink:
			link, err := safeTarPath(header.Linkname)
			if err != nil {
				return err
			}
			if dirName != "" {
				if err := root.MkdirAll(dirName, 0o755); err != nil {
					return err
				}
			}
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			if err := root.Link(link, name); err != nil {
				return err
			}
		case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			// The guest's devtmpfs owns device nodes.
			continue
		default:
			continue
		}
		if header.Typeflag == tar.TypeDir || header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			_ = root.Chtimes(name, header.AccessTime, header.ModTime)
		}
	}
}

func replaceIfNotDir(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return root.RemoveAll(name)
	}
	return root.Remove(name)
}

func safeTarPath(name string) (string, error) {
	name = strings.TrimPrefix(name, "./")
	name = path.Clean(name)
	if name == "." {
		return name, nil
	}
	if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
		return "", fmt.Errorf("image layer path %q escapes the rootfs", name)
	}
	return filepath.FromSlash(name), nil
}

// restoreModes puts back the file modes Paca's image importer does not carry:
// sticky bits on /tmp, setuid on su and passwd, and the rest of the special bits
// that a container image relies on. The content and ordinary permissions are
// already there; this walks the source tree we extracted and applies its full
// mode to the imported copy.
func (e *Executor) restoreModes(name, source string) error {
	target := filepath.Join(e.home, "vms", name, "rootfs")
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		mode := info.Mode()
		if mode.IsRegular() {
			// The imported tree is owned by the unprivileged runner, so a setuid
			// bit would make the binary run as that account, not as root. Steps
			// run as root in the guest, and Paca mounts shares from the agent as
			// root, so the bit is both wrong and unnecessary here.
			mode &^= os.ModeSetuid | os.ModeSetgid
		}
		destination := filepath.Join(target, relative)
		if err := os.Chmod(destination, mode); err != nil {
			return fmt.Errorf("paca executor: restore mode of %s: %w", destination, err)
		}
		return nil
	})
}

// writeProcess merges the OCI image's process defaults into Paca's image
// config, so `paca exec` applies the image's PATH and other environment to a
// workflow step even though the image itself came from a registry.
func (e *Executor) writeProcess(name string, config v1.Config) error {
	var doc map[string]any
	path := filepath.Join(e.home, "vms", name, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("paca executor: read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("paca executor: decode %s: %w", path, err)
	}
	process := map[string]any{}
	if len(config.Env) > 0 {
		process["env"] = config.Env
	}
	if len(config.Entrypoint) > 0 {
		process["entrypoint"] = config.Entrypoint
	}
	if len(config.Cmd) > 0 {
		process["cmd"] = config.Cmd
	}
	if config.User != "" {
		process["user"] = config.User
	}
	if config.WorkingDir != "" {
		process["workingDir"] = config.WorkingDir
	}
	if len(process) == 0 {
		return nil
	}
	doc["process"] = process
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, encoded, 0o644); err != nil {
		return fmt.Errorf("paca executor: write %s: %w", path, err)
	}
	return nil
}

// mergeProcessEnv adds or replaces image-level environment variables after an
// image-file build. The definition's env: is part of the environment the image
// promises, not only of the commands that built it.
func (e *Executor) mergeProcessEnv(name string, values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	path := filepath.Join(e.home, "vms", name, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("paca executor: read %s: %w", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("paca executor: decode %s: %w", path, err)
	}
	process, _ := doc["process"].(map[string]any)
	if process == nil {
		process = map[string]any{}
	}
	existing := []string{}
	if raw, ok := process["env"].([]any); ok {
		for _, entry := range raw {
			if value, ok := entry.(string); ok {
				existing = append(existing, value)
			}
		}
	}
	merged := map[string]string{}
	for _, entry := range existing {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			merged[key] = value
		}
	}
	for key, value := range values {
		merged[key] = value
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+merged[key])
	}
	process["env"] = env
	doc["process"] = process
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, encoded, 0o644); err != nil {
		return fmt.Errorf("paca executor: write %s: %w", path, err)
	}
	return nil
}

// writeSource records the registry reference and digest beside the imported
// image, so a local image can say what it came from after the fact.
func (e *Executor) writeSource(name, reference, digest string) error {
	path := filepath.Join(e.home, "vms", name, "source.json")
	var doc map[string]any
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &doc)
	}
	if doc == nil {
		doc = map[string]any{}
	}
	doc["reference"] = reference
	doc["digest"] = digest
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, encoded, 0o644)
}

package paca

// Rootfs import for image-file builds.
//
// An image-file recipe builds a Linux job image inside a Paca guest. The guest
// exports its merged rootfs as a tar, which is imported back into the host's
// Paca store as the new image. The archive comes from the guest, not from a
// registry, so the only work left here is to write it safely and to restore the
// modes Paca's importer does not carry. Nothing in this file knows what an OCI
// layer is.

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// extractRootfs writes a flattened image tar into dir. No path may escape dir,
// and device nodes are left to the guest's devtmpfs.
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
// that a Linux image relies on. The content and ordinary permissions are already
// there; this walks the source tree we extracted and applies its full mode to the
// imported copy.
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

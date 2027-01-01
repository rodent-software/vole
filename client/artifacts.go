package client

// Reading and downloading the artifacts a run published, over the same
// key-authenticated SSH channel as the run log and metadata.

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// RunArtifactFile is one regular file in a run artifact. Path and Name are both
// the slash-separated published path; the duplicated shape matches the server
// metadata and the CLI's JSON output.
type RunArtifactFile struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	SizeInBytes int64  `json:"size_in_bytes"`
	ContentType string `json:"content_type"`
}

// RunArtifact is one addressable artifact set (or an unnamed flat output) a run
// published.
type RunArtifact struct {
	ID          string            `json:"id"`
	RunID       string            `json:"run_id"`
	Name        string            `json:"name"`
	Size        int64             `json:"size"`
	SizeInBytes int64             `json:"size_in_bytes"`
	ContentType string            `json:"content_type"`
	Files       []RunArtifactFile `json:"files"`
}

// RunArtifactsJSON asks the instance for one run's artifact metadata as JSON.
func RunArtifactsJSON(gitDir, remote, runID string) ([]byte, error) {
	host, port, command, err := runCommand(gitDir, remote, runID, "vole-run-artifacts")
	if err != nil {
		return nil, err
	}
	out, err := RunSSH(host, port, command)
	if err != nil {
		return nil, err
	}
	raw := []byte(out)
	if len(bytes.TrimSpace(raw)) == 0 {
		return []byte("[]\n"), nil
	}
	return raw, nil
}

// ParseRunArtifacts reads the metadata JSON, accepting either a bare array or an
// object with an "artifacts" array.
func ParseRunArtifacts(raw []byte) ([]RunArtifact, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if trimmed[0] == '{' {
		var envelope struct {
			Artifacts []RunArtifact `json:"artifacts"`
		}
		if err := json.Unmarshal(trimmed, &envelope); err != nil {
			return nil, fmt.Errorf("parse run artifacts: %w", err)
		}
		return envelope.Artifacts, nil
	}
	var list []RunArtifact
	if err := json.Unmarshal(trimmed, &list); err != nil {
		return nil, fmt.Errorf("parse run artifacts: %w", err)
	}
	return list, nil
}

// DownloadRunArtifact asks the instance for one artifact and extracts its tar
// stream into outDir. Existing regular files are replaced; symlinks, special
// files, and paths outside outDir are refused.
func DownloadRunArtifact(gitDir, remote, runID, artifact, outDir string) error {
	artifact = strings.TrimSpace(artifact)
	if artifact == "" || len(artifact) > 256 || strings.ContainsAny(artifact, "\x00\r\n") || strings.HasPrefix(artifact, "-") {
		return fmt.Errorf("invalid artifact name %q", artifact)
	}
	if strings.TrimSpace(outDir) == "" {
		return errors.New("an output directory is required")
	}
	host, port, command, err := runCommand(gitDir, remote, runID, "vole-run-artifact", artifact)
	if err != nil {
		return err
	}
	cmd := SSHCommand(host, port, command)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	extractErr := ExtractArtifactTar(stdout, outDir)
	if extractErr != nil {
		_ = stdout.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return extractErr
	}
	if err := cmd.Wait(); err != nil {
		reason := strings.TrimSpace(stderr.String())
		if msg, ok := strings.CutPrefix(reason, "vole:"); ok {
			return errors.New(strings.TrimSpace(msg))
		}
		if reason != "" {
			return fmt.Errorf("%s: %w: %s", host, err, reason)
		}
		return fmt.Errorf("%s: %w", host, err)
	}
	return nil
}

// ExtractArtifactTar reads a tar stream of regular files and directories and
// writes it under outDir. Entry names are validated before any write; symlinks,
// hard links, devices, absolute paths, traversal, and path-escape attempts are
// rejected. The archive is expected to contain only regular files (and optional
// directory entries).
func ExtractArtifactTar(r io.Reader, outDir string) error {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read artifact archive: %w", err)
		}
		clean, err := safeArchivePath(hdr.Name)
		if err != nil {
			return err
		}
		target := filepath.Join(absOut, filepath.FromSlash(clean))
		rel, err := filepath.Rel(absOut, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("artifact path %q escapes the output directory", hdr.Name)
		}
		if hdr.Typeflag == 0 {
			hdr.Typeflag = tar.TypeReg
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := ensureSafeDir(absOut, target); err != nil {
				return err
			}
			continue
		case tar.TypeReg:
			if err := ensureSafeDir(absOut, filepath.Dir(target)); err != nil {
				return err
			}
			if info, err := os.Lstat(target); err == nil {
				if !info.Mode().IsRegular() {
					return fmt.Errorf("artifact path %q is not a regular file", hdr.Name)
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return fmt.Errorf("extract artifact file %q: %w", hdr.Name, copyErr)
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return fmt.Errorf("artifact entry %q has unsupported type %d", hdr.Name, hdr.Typeflag)
		}
	}
}

func safeArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\x00\r\n\\") {
		return "", fmt.Errorf("artifact path %q is not a relative forward-slash path", name)
	}
	// A directory entry may have one trailing slash; path.Clean removes it.
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("artifact path %q escapes the output directory", name)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("artifact path %q contains an unsafe component", name)
		}
	}
	return clean, nil
}

// ensureSafeDir creates dir (which must be inside root) and refuses if any
// existing component along the way is a symlink or not a directory.
func ensureSafeDir(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("artifact path escapes the output directory")
	}
	if rel == "." {
		return nil
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("artifact directory %q is a symlink", cur)
			}
			if !info.IsDir() {
				return fmt.Errorf("artifact path %q is not a directory", cur)
			}
		case os.IsNotExist(err):
			if err := os.Mkdir(cur, 0o755); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return nil
}

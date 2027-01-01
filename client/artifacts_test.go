package client

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tarBytes(t *testing.T, entries []struct {
	hdr  tar.Header
	body string
}) []byte {
	t.Helper()
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	for _, entry := range entries {
		hdr := entry.hdr
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == 0 {
			hdr.Typeflag = tar.TypeReg
			hdr.Size = int64(len(entry.body))
		}
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatal(err)
		}
		if entry.body != "" {
			if _, err := tw.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestExtractArtifactTarWritesRegularFilesAndChecksPaths(t *testing.T) {
	dir := t.TempDir()
	archive := tarBytes(t, []struct {
		hdr  tar.Header
		body string
	}{
		{hdr: tar.Header{Name: "screens/", Typeflag: tar.TypeDir, Mode: 0o755}},
		{hdr: tar.Header{Name: "screens/desktop.png", Typeflag: tar.TypeReg, Mode: 0o644}, body: "png"},
		{hdr: tar.Header{Name: "run.sh", Typeflag: tar.TypeReg, Mode: 0o755}, body: "#!/bin/sh\n"},
	})
	if err := ExtractArtifactTar(bytes.NewReader(archive), dir); err != nil {
		t.Fatalf("extract: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "screens", "desktop.png"))
	if err != nil || string(data) != "png" {
		t.Fatalf("extracted file = %q, %v", data, err)
	}
	info, err := os.Stat(filepath.Join(dir, "run.sh"))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("executable mode = %v, %v", info, err)
	}
}

func TestExtractArtifactTarRejectsUnsafeEntries(t *testing.T) {
	cases := []struct {
		name string
		hdr  tar.Header
		body string
	}{
		{"traversal", tar.Header{Name: "../escape.txt", Typeflag: tar.TypeReg}, "x"},
		{"absolute", tar.Header{Name: "/tmp/escape.txt", Typeflag: tar.TypeReg}, "x"},
		{"backslash", tar.Header{Name: `dir\escape.txt`, Typeflag: tar.TypeReg}, "x"},
		{"symlink", tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, ""},
		{"hardlink", tar.Header{Name: "hard", Typeflag: tar.TypeLink, Linkname: "target"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			archive := tarBytes(t, []struct {
				hdr  tar.Header
				body string
			}{{hdr: tc.hdr, body: tc.body}})
			if err := ExtractArtifactTar(bytes.NewReader(archive), dir); err == nil {
				t.Fatalf("unsafe tar entry %q was accepted", tc.name)
			}
		})
	}
}

func TestExtractArtifactTarRejectsPreexistingSymlinkParent(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "screens")); err != nil {
		t.Fatal(err)
	}
	archive := tarBytes(t, []struct {
		hdr  tar.Header
		body string
	}{{hdr: tar.Header{Name: "screens/escape.txt", Typeflag: tar.TypeReg}, body: "x"}})
	if err := ExtractArtifactTar(bytes.NewReader(archive), dir); err == nil {
		t.Fatal("writing through a symlinked artifact directory was accepted")
	}
	if _, err := os.Stat(filepath.Join(outside, "escape.txt")); err == nil {
		t.Fatal("artifact file escaped through the symlink")
	}
}

func TestParseRunArtifactsAcceptsArrayAndEnvelope(t *testing.T) {
	for _, raw := range []string{
		`[{"id":"ui-screenshots","name":"ui-screenshots","files":[{"path":"a.png","size":3}]}]`,
		`{"artifacts":[{"id":"ui-screenshots","name":"ui-screenshots","files":[{"name":"a.png","size_in_bytes":3}]}]}`,
	} {
		got, err := ParseRunArtifacts([]byte(raw))
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		if len(got) != 1 || got[0].Name != "ui-screenshots" || len(got[0].Files) != 1 {
			t.Fatalf("parsed = %+v", got)
		}
	}
	if _, err := ParseRunArtifacts([]byte("{bad")); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("bad JSON error = %v", err)
	}
}

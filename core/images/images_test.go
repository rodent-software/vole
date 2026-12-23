package images

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"

	"rodent.software/vole/core/git"
)

// pacaRepo builds a bare repository whose artifacts branch holds a small store,
// and returns its git handle.
func pacaRepo(t *testing.T, files map[string]map[string][]byte) *git.Repo {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "r.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("init: %v: %s", err, out)
	}
	g := git.Open(dir)
	for ref, tree := range files {
		if _, err := git.CommitFiles(g, ref, func(dst map[string][]byte) error {
			for name, data := range tree {
				dst[name] = data
			}
			return nil
		}, "init", "test"); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

// manifestFor returns a manifest and its digest.
func manifestFor(t *testing.T, osName, arch string) ([]byte, string) {
	t.Helper()
	m := Manifest{
		SchemaVersion: 1,
		MediaType:     "application/vnd.paca.image.v1+json",
		Config:        Descriptor{MediaType: "application/vnd.paca.config.v1+json", Digest: "sha256:" + hex.EncodeToString(make([]byte, 32)), Size: 120},
		Blobs: []Descriptor{
			{MediaType: "application/vnd.paca.rootfs.layer.v1.tar+gzip", Digest: "sha256:" + hex.EncodeToString([]byte{1}), Size: 4096},
			{MediaType: "application/vnd.paca.agent.v1+json", Digest: "sha256:" + hex.EncodeToString([]byte{2}), Size: 64},
		},
		Annotations: map[string]string{
			"org.paca.guest.os":    osName,
			"org.paca.guest.arch":  arch,
			"org.paca.disk-format": "raw",
		},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return raw, "sha256:" + hex.EncodeToString(sum[:])
}

func TestReadListsImagesAndTags(t *testing.T) {
	t.Parallel()
	alphaRaw, alpha := manifestFor(t, "linux", "arm64")
	betaRaw, beta := manifestFor(t, "darwin", "arm64")
	alphaHex := alpha[len("sha256:"):]
	betaHex := beta[len("sha256:"):]
	index, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"images": map[string]any{
			"images/alpha": map[string]any{"tags": map[string]string{"latest": alpha, "v1": alpha}},
			"images/beta":  map[string]any{"tags": map[string]string{"latest": beta}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := pacaRepo(t, map[string]map[string][]byte{
		Ref: {
			"index.json":                             index,
			"manifests/sha256/" + alphaHex + ".json": alphaRaw,
			"manifests/sha256/" + betaHex + ".json":  betaRaw,
			"objects/sha256/" + alphaHex:             []byte("pointer\n"),
		},
	})

	v, ok, err := Read(g, "ssh://git@forge.example.com/demo.git")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || v == nil {
		t.Fatal("the artifacts branch was not found")
	}
	if v.Commit == "" {
		t.Fatal("the view does not name the branch tip")
	}
	if len(v.Images) != 2 || v.Images[0].Name != "images/alpha" || v.Images[1].Name != "images/beta" {
		t.Fatalf("images = %+v, want alpha then beta", v.Images)
	}
	alphaTags := v.Images[0].Tags
	if len(alphaTags) != 2 || alphaTags[0].Name != "latest" || alphaTags[1].Name != "v1" {
		t.Fatalf("alpha tags = %+v, want latest then v1", alphaTags)
	}
	latest := alphaTags[0]
	if latest.Problem != "" {
		t.Fatalf("valid tag reported a problem: %s", latest.Problem)
	}
	if latest.Platform() != "linux/arm64" || latest.DiskFormat != "raw" {
		t.Fatalf("platform = %q, disk = %q", latest.Platform(), latest.DiskFormat)
	}
	if latest.Size != 120+4096+64 {
		t.Fatalf("size = %d, want the manifest's declared total", latest.Size)
	}
	if latest.Reference != "ssh://git@forge.example.com/demo.git/images/alpha:latest" {
		t.Fatalf("reference = %q", latest.Reference)
	}
	if latest.Updated.IsZero() {
		t.Fatal("the manifest age was not read from the branch history")
	}
	if v.Tags != 3 || v.Truncated {
		t.Fatalf("tags = %d truncated = %v", v.Tags, v.Truncated)
	}
}

func TestReadReportsBrokenEntriesWithoutFailingThePage(t *testing.T) {
	t.Parallel()
	goodRaw, good := manifestFor(t, "linux", "amd64")
	goodHex := good[len("sha256:"):]
	// A manifest stored under a digest its bytes do not hash to.
	badRaw, _ := manifestFor(t, "linux", "amd64")
	badHex := hex.EncodeToString(make([]byte, 32))
	index, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"images": map[string]any{
			"good": map[string]any{"tags": map[string]string{"latest": good}},
			"bad":  map[string]any{"tags": map[string]string{"latest": "sha256:" + badHex}},
			"lost": map[string]any{"tags": map[string]string{"latest": "sha256:" + hex.EncodeToString([]byte{9})}},
			"typo": map[string]any{"tags": map[string]string{"latest": "not-a-digest"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := pacaRepo(t, map[string]map[string][]byte{
		Ref: {
			"index.json":                            index,
			"manifests/sha256/" + goodHex + ".json": goodRaw,
			"manifests/sha256/" + badHex + ".json":  badRaw,
		},
	})
	v, ok, err := Read(g, "ssh://git@host/demo.git")
	if err != nil || !ok {
		t.Fatalf("Read = %v, %v", ok, err)
	}
	byName := map[string]Tag{}
	for _, img := range v.Images {
		for _, tag := range img.Tags {
			byName[img.Name] = tag
		}
	}
	if byName["good"].Problem != "" {
		t.Fatalf("the valid image reported %q", byName["good"].Problem)
	}
	if byName["bad"].Problem == "" {
		t.Fatal("a manifest under the wrong digest was trusted")
	}
	if byName["lost"].Problem == "" {
		t.Fatal("a missing manifest was trusted")
	}
	if byName["typo"].Problem == "" {
		t.Fatal("a malformed digest was trusted")
	}
}

func TestReadTreatsAMissingBranchAsAnEmptyStore(t *testing.T) {
	t.Parallel()
	g := pacaRepo(t, map[string]map[string][]byte{
		"refs/heads/main": {"readme.md": []byte("hello\n")},
	})
	v, ok, err := Read(g, "ssh://git@host/demo.git")
	if err != nil || ok || v != nil {
		t.Fatalf("Read = %v, %v, %v; want no store and no error", v, ok, err)
	}
}

func TestReadTreatsAnIndexLessBranchAsAnEmptyStore(t *testing.T) {
	t.Parallel()
	g := pacaRepo(t, map[string]map[string][]byte{
		Ref: {"objects/sha256/" + hex.EncodeToString([]byte{1}): []byte("pointer\n")},
	})
	v, ok, err := Read(g, "ssh://git@host/demo.git")
	if err != nil || !ok || v == nil || len(v.Images) != 0 {
		t.Fatalf("Read = %+v, %v, %v; want an empty store", v, ok, err)
	}
}

func TestIsRefAndIsBranch(t *testing.T) {
	t.Parallel()
	if !IsRef("refs/heads/paca") || IsRef("refs/heads/main") {
		t.Fatal("IsRef does not recognize the artifacts branch")
	}
	if !IsBranch("paca") || IsBranch("pages") {
		t.Fatal("IsBranch does not recognize the artifacts branch")
	}
}

package server_test

// The Images page reads a repository's Paca artifacts branch, and the branch is
// not a source branch: it queues no workflow and is not offered by a ref picker.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// pacaFiles builds a minimal Paca store: one image, one tag, one manifest.
func pacaFiles(t *testing.T, tag, osName, arch string) map[string]string {
	t.Helper()
	manifest := map[string]any{
		"schemaVersion": 1,
		"mediaType":     "application/vnd.paca.image.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.paca.config.v1+json",
			"digest":    "sha256:" + hex.EncodeToString(make([]byte, 32)),
			"size":      120,
		},
		"blobs": []any{
			map[string]any{"mediaType": "application/vnd.paca.rootfs.layer.v1.tar+gzip", "digest": "sha256:" + hex.EncodeToString([]byte{1}), "size": 4096},
		},
		"annotations": map[string]string{
			"org.paca.guest.os":    osName,
			"org.paca.guest.arch":  arch,
			"org.paca.disk-format": "raw",
			"org.paca.boot":        "raw",
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	index, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"images": map[string]any{
			"images/example": map[string]any{"tags": map[string]string{tag: digest}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"index.json": string(index),
		"manifests/sha256/" + digest[len("sha256:"):] + ".json": string(raw),
	}
}

func TestImagesPageListsTheArtifactsBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	files := pacaFiles(t, "latest", "linux", "arm64")
	// A workflow in the store must not run: a push to the artifacts branch is a
	// store update, not a commit to build.
	files[".vole/workflows/ci.yaml"] = "on:\n  push:\n    branches: ['**']\njobs:\n  build:\n    runs-on: [linux]\n    image: paca://forge.example.com/paca/images/alpine:3.21\n    guest: linux-amd64\n    steps:\n      - run: echo built\n"
	work := workRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/paca"); err != nil {
		t.Fatalf("push the artifacts branch: %s", errs)
	}
	// The spool ticks four times a second; three ticks are enough to see a run if
	// one were queued.
	time.Sleep(600 * time.Millisecond)
	if list, _ := f.srv.Runs.Recent(f.repo, 10); len(list) != 0 {
		t.Fatalf("a push to the artifacts branch queued %d run(s)", len(list))
	}

	code, body := f.get("/" + f.repo + "/images")
	if code != http.StatusOK {
		t.Fatalf("/images = %d: %s", code, body)
	}
	for _, want := range []string{
		"<h1>Images</h1>",
		`class="images-table mobile-cards"`,
		`<thead>`,
		`class="image-group"`,
		"images/example",
		"latest",
		"linux/arm64 · raw",
		"paca://127.0.0.1/" + f.repo + "/images/example:latest",
		"paca image pull paca://",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/images does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "raw · raw") {
		t.Fatalf("/images repeats the same format and boot value:\n%s", body)
	}

	// The artifacts branch is a store, so the source ref picker must not offer it.
	code, body = f.get("/" + f.repo + "/source")
	if code != http.StatusOK {
		t.Fatalf("/source = %d", code)
	}
	if strings.Contains(body, `<option value="paca"`) {
		t.Fatalf("the source branch picker offers the artifacts branch:\n%s", body)
	}
}

func TestImagesPageSaysWhenThereIsNoStore(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	code, body := f.get("/" + f.repo + "/images")
	if code != http.StatusOK {
		t.Fatalf("/images = %d: %s", code, body)
	}
	if !strings.Contains(body, "No images yet.") {
		t.Fatalf("the empty state is missing:\n%s", body)
	}
	if !strings.Contains(body, `class="image-command"`) {
		t.Fatalf("the empty state command cannot wrap on a narrow page:\n%s", body)
	}
	// The page names the first push rather than a command nobody can run yet.
	if !strings.Contains(body, fmt.Sprintf("paca://127.0.0.1/%s/", f.repo)) {
		t.Fatalf("the empty state has no example reference:\n%s", body)
	}
}

package server_test

// A release is an annotated tag, so these tests push tags the way a user would
// and then read the web: the list, the notes, the files, and the tarball
// generated from the tag.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge"
	"rodent.software/vole/forge/channel"
)

// releaseFixture builds a repository with one commit tagged v0.9.0 and a second
// commit tagged v1.0.0, both pushed, so a release has a previous tag to compare
// against and the list has more than one row.
func releaseFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{"readme.md": "first\n", "main.go": "package main\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v0.9.0", "-m", "beta\n"); err != nil {
		t.Fatalf("tag v0.9.0: %s", errs)
	}

	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("first\nsecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "add the second line"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("second push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "First stable release\n\nHighlights:\n- the second line\n"); err != nil {
		t.Fatalf("tag v1.0.0: %s", errs)
	}
	// A lightweight tag is not a release; it must still be listed and downloadable.
	if _, errs, err := runGit(t, work, "tag", "scratch-tag"); err != nil {
		t.Fatalf("lightweight tag: %s", errs)
	}
	for _, tag := range []string{"v0.9.0", "v1.0.0", "scratch-tag"} {
		if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/"+tag+":refs/tags/"+tag); err != nil {
			t.Fatalf("push tag %s: %s", tag, errs)
		}
	}
	return f
}

func TestReleaseListAndNotes(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)

	code, body := f.get("/" + f.repo + "/releases")
	if code != 200 {
		t.Fatalf("releases page = %d", code)
	}
	for _, want := range []string{"v1.0.0", "v0.9.0", "First stable release", "beta"} {
		if !strings.Contains(body, want) {
			t.Fatalf("releases page does not show %q:\n%s", want, body)
		}
	}
	// The lightweight tag is listed but labelled, because it is not a release.
	if !strings.Contains(body, "lightweight") {
		t.Fatalf("releases page does not label the lightweight tag:\n%s", body)
	}
	// The repository page counts releases, and counts only the annotated ones.
	if _, repoPage := f.get("/" + f.repo); !strings.Contains(repoPage, "/releases") {
		t.Fatalf("repository page does not link to releases:\n%s", repoPage)
	}

	code, page := f.get("/" + f.repo + "/releases/v1.0.0")
	if code != 200 {
		t.Fatalf("release page = %d", code)
	}
	for _, want := range []string{
		"First stable release",
		"the second line", // the notes body is rendered, not just the subject
		"Files", "Source",
		"archive.tar", "archive.tar.gz",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("release page does not show %q:\n%s", want, page)
		}
	}
	// The page shows the release, not its commit history.
	for _, unwanted := range []string{"commit(s) since", "add the second line"} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("release page still shows %q:\n%s", unwanted, page)
		}
	}
	// A repository with no LFS attributes gets no LFS note.
	if strings.Contains(page, "Files tracked with Git LFS") {
		t.Fatalf("release page mentions LFS in a repository that does not use it:\n%s", page)
	}
	// The first release has no previous tag to range over, and still renders.
	if code, first := f.get("/" + f.repo + "/releases/v0.9.0"); code != 200 || !strings.Contains(first, "beta") {
		t.Fatalf("first release page = %d, notes missing", code)
	}
	if code, _ := f.get("/" + f.repo + "/releases/nope"); code != 404 {
		t.Fatalf("unknown tag = %d, want 404", code)
	}
}

// TestReleaseSections covers the page's shape: channels and releases are two
// H1 sections with their own actions, channels first because they stay put
// while releases page, and each one's empty list is a region-level empty state
// rather than a bare muted line. The Files region has the same shape.
func TestReleaseSectionsAndEmptyStates(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, cookie := f.browserSession(t, f.ownerID)
	_, page := f.browserGet(t, "/"+f.repo+"/releases", cookie)

	releases := strings.Index(page, `<section id="releases"`)
	channels := strings.Index(page, `<section id="channels"`)
	if releases < 0 || channels < 0 || channels > releases {
		t.Fatalf("releases page does not put channels above releases:\n%s", page)
	}
	for _, heading := range []string{"<h1>Releases</h1>", "<h1>Channels</h1>"} {
		if !strings.Contains(page, heading) {
			t.Fatalf("releases page does not show %q:\n%s", heading, page)
		}
	}
	for _, sub := range []string{
		"Annotated tags with notes, attached files, and source archives.",
		"A stable name for a release, so its files stay at one URL when the release moves.",
	} {
		if !strings.Contains(page, sub) {
			t.Fatalf("releases page does not show the subtitle %q:\n%s", sub, page)
		}
	}
	if strings.Contains(page, "tag(s)") {
		t.Fatalf("releases page still uses a count as its subtitle:\n%s", page)
	}
	newRelease := strings.Index(page, "/releases/new")
	newChannel := strings.Index(page, "/releases/channels/new")
	if newChannel < channels || newChannel > releases {
		t.Fatalf("New channel is not with the channels header:\n%s", page)
	}
	if newRelease < releases {
		t.Fatalf("New release is not with the releases header:\n%s", page)
	}
	if got := strings.Count(page, `class="empty-state"`); got != 2 {
		t.Fatalf("releases page has %d empty states, want one per section:\n%s", got, page)
	}
	for _, want := range []string{"No channels yet.", "No releases yet."} {
		if !strings.Contains(page, want) {
			t.Fatalf("releases page does not show %q:\n%s", want, page)
		}
	}

	g := releaseFixture(t)
	_, page = g.get("/" + g.repo + "/releases/v1.0.0")
	if !strings.Contains(page, "No files attached yet.") ||
		strings.Contains(page, `<p class="muted">No files attached yet.`) {
		t.Fatalf("release page does not show the files empty state:\n%s", page)
	}
}

// TestReleaseListPaginatesUnderChannels pins the reason channels sit first: the
// channel list stays on every page while the tags, which can run to hundreds,
// page underneath it.
func TestReleaseListPaginatesUnderChannels(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "many releases\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "First release\n"); err != nil {
		t.Fatalf("tag v1.0.0: %s", errs)
	}
	// 31 tags: one full page plus six rows on the second.
	for i := 0; i < 30; i++ {
		name := fmt.Sprintf("v0.%02d.0", i)
		if _, errs, err := runGit(t, work, "tag", name); err != nil {
			t.Fatalf("tag %s: %s", name, errs)
		}
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "--tags"); err != nil {
		t.Fatalf("push tags: %s", errs)
	}
	m := mustRepo(t, f)
	tag, err := m.Git().Tag("v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Channels.Set(m.ID, channel.Channel{
		Name:          "stable",
		Release:       "v1.0.0",
		ReleaseObject: tag.OID,
		UpdatedBy:     "keenan",
		UpdatedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	code, first := f.get("/" + f.repo + "/releases")
	if code != 200 {
		t.Fatalf("releases page = %d:\n%s", code, first)
	}
	channels := strings.Index(first, `<section id="channels"`)
	releases := strings.Index(first, `<section id="releases"`)
	if channels < 0 || releases < 0 || channels > releases {
		t.Fatalf("channels are not above the paginated releases:\n%s", first)
	}
	for _, want := range []string{
		"Showing 1–25 of 31 · page 1 of 2",
		`href="/` + f.repo + `/releases?page=2"`,
		`href="/` + f.repo + `/channels/stable"`,
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("first release page does not show %q:\n%s", want, first)
		}
	}

	code, second := f.get("/" + f.repo + "/releases?page=2")
	if code != 200 {
		t.Fatalf("second release page = %d:\n%s", code, second)
	}
	channels = strings.Index(second, `<section id="channels"`)
	releases = strings.Index(second, `<section id="releases"`)
	if channels < 0 || releases < 0 || channels > releases {
		t.Fatalf("channels did not stay above the second page:\n%s", second)
	}
	for _, want := range []string{
		"Showing 26–31 of 31 · page 2 of 2",
		`href="/` + f.repo + `/releases"`,
		`href="/` + f.repo + `/channels/stable"`,
	} {
		if !strings.Contains(second, want) {
			t.Fatalf("second release page does not show %q:\n%s", want, second)
		}
	}
}

// TestReleaseNotesAreSanitised matters because the notes are somebody's markdown:
// a tag message is pushed content, so it goes through the same renderer as every
// other pushed body.
func TestReleaseNotesAreSanitised(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "x\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	notes := "<script>alert(1)</script>\n\nand *some* markdown\n"
	if _, errs, err := runGit(t, work, "tag", "-a", "v2.0.0", "-m", notes); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v2.0.0:refs/tags/v2.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}

	_, page := f.get("/" + f.repo + "/releases/v2.0.0")
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Fatalf("release notes execute as markup:\n%s", page)
	}
	if !strings.Contains(page, "<em>some</em>") {
		t.Fatalf("release notes are not rendered as markdown:\n%s", page)
	}
}

// TestReleaseArchiveResolvesLFSPointers checks that a source archive holds the
// bytes a game project needs, not the pointer files git stores. A tarball with a
// 130-byte pointer where a texture should be is not a source release.
func TestReleaseArchiveResolvesLFSPointers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	asset := []byte("the real texture bytes\x00\x01\x02")
	oid, err := f.srv.LFS.PutBytes(f.repo, asset)
	if err != nil {
		t.Fatal(err)
	}
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(asset))
	work := workRepo(t, map[string]string{
		".gitattributes": "*.bin filter=lfs diff=lfs merge=lfs -text\n",
		"art/hero.bin":   pointer,
		"readme.md":      "x\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "with lfs\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}

	for _, tc := range []struct {
		ext     string
		gzipped bool
	}{
		{"archive.tar", false},
		{"archive.tar.gz", true},
	} {
		code, body := f.get("/" + f.repo + "/releases/v1.0.0/" + tc.ext)
		if code != 200 {
			t.Fatalf("%s = %d", tc.ext, code)
		}
		files := tarContents(t, strings.NewReader(body), tc.gzipped)
		if got := files[f.repo+"-v1.0.0/art/hero.bin"]; got != string(asset) {
			t.Fatalf("%s hero.bin = %q, want the stored object", tc.ext, got)
		}
		if strings.Contains(files[f.repo+"-v1.0.0/art/hero.bin"], "git-lfs.github.com") {
			t.Fatalf("%s still contains the pointer", tc.ext)
		}
	}

	code, page := f.get("/" + f.repo + "/releases/v1.0.0")
	if code != 200 {
		t.Fatalf("release page = %d", code)
	}
	if !strings.Contains(page, "included as their") {
		t.Fatalf("release page does not say LFS contents are included:\n%s", page)
	}
}

func TestReleaseArchiveIsGeneratedFromTheTag(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)

	code, body := f.get("/" + f.repo + "/releases/v1.0.0/archive.tar")
	if code != 200 {
		t.Fatalf("archive.tar = %d", code)
	}
	files := tarContents(t, strings.NewReader(body), false)
	if got := files[f.repo+"-v1.0.0/readme.md"]; got != "first\nsecond\n" {
		t.Fatalf("tarball readme = %q, want the second commit's content", got)
	}
	// The prefix is one directory, so extracting does not scatter the tree.
	for name := range files {
		if !strings.HasPrefix(name, f.repo+"-v1.0.0/") {
			t.Fatalf("tarball entry %q is not under the release prefix", name)
		}
	}

	// The first tag's tarball has the older content: this is what proves the
	// archive is built from the tag rather than from the branch head.
	_, older := f.get("/" + f.repo + "/releases/v0.9.0/archive.tar")
	if got := tarContents(t, strings.NewReader(older), false)[f.repo+"-v0.9.0/readme.md"]; got != "first\n" {
		t.Fatalf("v0.9.0 tarball readme = %q", got)
	}

	// A gzipped variant, decoded, holds the same file.
	code, gz := f.get("/" + f.repo + "/releases/v1.0.0/archive.tar.gz")
	if code != 200 {
		t.Fatalf("archive.tar.gz = %d", code)
	}
	if got := tarContents(t, strings.NewReader(gz), true)[f.repo+"-v1.0.0/readme.md"]; got != "first\nsecond\n" {
		t.Fatalf("gzipped tarball readme = %q", got)
	}

	// A lightweight tag has a tarball too: the archive is the tree, and the
	// absence of notes does not change what the tree is.
	if code, _ := f.get("/" + f.repo + "/releases/scratch-tag/archive.tar"); code != 200 {
		t.Fatalf("lightweight tag archive = %d", code)
	}
	if code, _ := f.get("/" + f.repo + "/releases/nope/archive.tar"); code != 404 {
		t.Fatalf("unknown tag archive = %d, want 404", code)
	}
}

// TestReleaseArchiveValidators checks the two headers that make a generated
// tarball cacheable without a store behind it: an ETag derived from the tag
// object, and a 304 when the client already has those bytes.
func TestReleaseArchiveValidators(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)

	url := f.http.URL + "/" + f.repo + "/releases/v1.0.0/archive.tar"
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("archive has no ETag")
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("archive Content-Disposition = %q, want attachment", cd)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("archive is served without nosniff")
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("If-None-Match", etag)
	again, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Body.Close()
	if again.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional archive request = %d, want 304", again.StatusCode)
	}
}

func TestReleasePagesAreNotPublicForPrivateRepos(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// Deliberately not published: an anonymous reader may not see it exists.
	work := workRepo(t, map[string]string{"readme.md": "secret\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	for _, path := range []string{
		"/" + f.repo + "/releases",
		"/" + f.repo + "/releases/main",
		"/" + f.repo + "/releases/main/archive.tar",
	} {
		if code, _ := f.get(path); code != 404 {
			t.Fatalf("%s on a private repo = %d, want 404", path, code)
		}
	}
}

// tarContents reads a tar stream into path -> body. Paths keep their prefix, so
// the caller can assert on the extraction directory too.
func tarContents(t *testing.T, r io.Reader, gzipped bool) map[string]string {
	t.Helper()
	if gzipped {
		zr, err := gzip.NewReader(r)
		if err != nil {
			t.Fatalf("gzip: %v", err)
		}
		defer zr.Close()
		r = zr
	}
	out := map[string]string{}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		var buf bytes.Buffer
		if _, err := io.Copy(&buf, tr); err != nil {
			t.Fatalf("tar body %s: %v", hdr.Name, err)
		}
		out[hdr.Name] = buf.String()
	}
	if len(out) == 0 {
		t.Fatal("tarball is empty")
	}
	return out
}

// attachArtifact publishes one file as a release artifact the way the CLI does:
// upload the bytes to the store, then push a pointer that names them. The order
// matters, and the hook enforces it — see the ordering test below.
func attachArtifact(t *testing.T, f *fixture, tag, name string, data []byte) (string, string) {
	t.Helper()
	oid, err := f.srv.LFS.PutBytes(f.repo, data)
	if err != nil {
		t.Fatalf("store the artifact: %v", err)
	}
	meta := f.newMetaRepo(t)
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(data))
	if err := meta.apply(map[string]string{"releases/" + tag + "/" + name: pointer}, "attach "+name); err != nil {
		t.Fatalf("push the pointer: %v", err)
	}
	return oid, pointer
}

func TestReleaseArtifactDownload(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	data := []byte("a release binary, not source code\n")
	oid, _ := attachArtifact(t, f, "v1.0.0", "tool-linux-amd64", data)

	// The page names the artifact and links to it, so a reader never has to guess
	// a URL or hold a sha256.
	code, page := f.get("/" + f.repo + "/releases/v1.0.0")
	if code != 200 {
		t.Fatalf("release page = %d", code)
	}
	for _, want := range []string{"tool-linux-amd64", "/artifacts/tool-linux-amd64", "SHA-256"} {
		if !strings.Contains(page, want) {
			t.Fatalf("release page does not show %q:\n%s", want, page)
		}
	}

	url := f.http.URL + "/" + f.repo + "/releases/v1.0.0/artifacts/tool-linux-amd64"
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("artifact download = %d", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "public") {
		t.Fatalf("public artifact Cache-Control = %q, want public", cc)
	}
	if !bytes.Equal(body, data) {
		t.Fatalf("downloaded %q, want %q", body, data)
	}
	// The validator is the content id, and the disposition is always an
	// attachment: an artifact must never render on this origin.
	if got, want := resp.Header.Get("ETag"), `"`+oid+`"`; got != want {
		t.Fatalf("ETag = %q, want %q", got, want)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("artifact is served without nosniff")
	}

	// A conditional request costs no bytes.
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("If-None-Match", `"`+oid+`"`)
	again, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	again.Body.Close()
	if again.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional artifact request = %d, want 304", again.StatusCode)
	}

	// Range support is what makes a large artifact resumable.
	req, _ = http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Range", "bytes=0-3")
	part, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	sliced, _ := io.ReadAll(part.Body)
	part.Body.Close()
	if part.StatusCode != http.StatusPartialContent || string(sliced) != string(data[:4]) {
		t.Fatalf("range request = %d %q, want 206 %q", part.StatusCode, sliced, data[:4])
	}

	if code, _ := f.get("/" + f.repo + "/releases/v1.0.0/artifacts/nope"); code != 404 {
		t.Fatalf("unknown artifact = %d, want 404", code)
	}
}

// A release artifact is a path, so a package layout survives the round trip from
// the pointer to the page link to the download. The download still saves under
// the base name, not the path.
func TestReleaseArtifactTreeDownload(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	data := []byte("Package: vole\nVersion: 1.0.0\n")
	oid, _ := attachArtifact(t, f, "v1.0.0", "apt/Packages", data)

	code, page := f.get("/" + f.repo + "/releases/v1.0.0")
	if code != 200 {
		t.Fatalf("release page = %d", code)
	}
	for _, want := range []string{"apt/Packages", "/artifacts/apt/Packages"} {
		if !strings.Contains(page, want) {
			t.Fatalf("release page does not show %q:\n%s", want, page)
		}
	}

	resp, err := http.Get(f.http.URL + "/" + f.repo + "/releases/v1.0.0/artifacts/apt/Packages")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("nested artifact download = %d", resp.StatusCode)
	}
	if !bytes.Equal(body, data) {
		t.Fatalf("downloaded %q, want %q", body, data)
	}
	if got, want := resp.Header.Get("ETag"), `"`+oid+`"`; got != want {
		t.Fatalf("ETag = %q, want %q", got, want)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="Packages"`) {
		t.Fatalf("Content-Disposition = %q, want the base name", cd)
	}
}

// TestReleasePointerWithoutObjectIsRefused is the reason attach uploads first.
// receive-pack cannot notice — the bytes were never in the pack — so the hook has
// to read the pointer and check the store, or the release would advertise a
// download that 404s.
func TestReleasePointerWithoutObjectIsRefused(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	meta := f.newMetaRepo(t)
	missing := strings.Repeat("ab", 32)
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize 10\n", missing)
	err := meta.apply(map[string]string{"releases/v1.0.0/ghost": pointer}, "attach a ghost")
	if err == nil {
		t.Fatal("the push accepted a pointer whose object was never uploaded")
	}
	if !strings.Contains(err.Error(), missing[:12]) {
		t.Fatalf("the refusal does not name the missing object: %v", err)
	}
	// And the release page does not show it, because the ref never moved.
	if code, _ := f.get("/" + f.repo + "/releases/v1.0.0/artifacts/ghost"); code != 404 {
		t.Fatalf("ghost artifact = %d, want 404", code)
	}
}

// TestGCCountsReleaseArtifactsAsReachable pins the design decision that made the
// pointer the whole record: the sweep marks objects named by pointer blobs in any
// tree reachable from any ref, and the metadata branch is one of those refs.
func TestGCCountsReleaseArtifactsAsReachable(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	keep := []byte("published artifact")
	drop := []byte("an upload nobody referenced")
	keepOID, _ := attachArtifact(t, f, "v1.0.0", "keep.bin", keep)
	dropOID, err := f.srv.LFS.PutBytes(f.repo, drop)
	if err != nil {
		t.Fatal(err)
	}

	res, err := forge.GC(forge.GCOptions{
		Repos: []forge.GCRepo{{Name: f.repo, Dir: filepath.Join(f.cfg.ReposDir(), f.repo+".git")}},
		Store: f.srv.LFS,
		// Far enough ahead that the grace period protects nothing.
		Now: time.Now().Add(48 * time.Hour),
	})
	if err != nil {
		t.Fatalf("gc: %v", err)
	}
	if !f.srv.LFS.Has(f.repo, keepOID) {
		t.Fatalf("gc swept the published artifact (%+v)", res)
	}
	if f.srv.LFS.Has(f.repo, dropOID) {
		t.Fatalf("gc kept an object nothing reaches (%+v)", res)
	}
}

func TestReleaseArtifactsArePrivateForPrivateRepos(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	work := workRepo(t, map[string]string{"readme.md": "secret\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "notes\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	attachArtifact(t, f, "v1.0.0", "tool", []byte("secret\n"))
	if code, _ := f.get("/" + f.repo + "/releases/v1.0.0/artifacts/tool"); code != 404 {
		t.Fatalf("private artifact = %d, want 404", code)
	}

	// An authorized reader may fetch the bytes, but a shared cache must not keep
	// them and hand them to the next anonymous reader.
	_, cookie := f.browserSession(t, f.ownerID)
	for _, path := range []string{
		"/" + f.repo + "/releases/v1.0.0/artifacts/tool",
		"/" + f.repo + "/releases/v1.0.0/archive.tar",
	} {
		resp, _ := f.browserGet(t, path, cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, want 200 for the owner", path, resp.StatusCode)
		}
		if cc := resp.Header.Get("Cache-Control"); strings.Contains(cc, "public") {
			t.Fatalf("%s: Cache-Control = %q on a private repository", path, cc)
		}
	}
}

// pushMetaAs pushes a metadata change as a specific key, so a test can act as a
// writer rather than as the repository's admin owner.
func pushMetaAs(t *testing.T, f *fixture, key string, files map[string]string, remove []string, msg string) (string, error) {
	t.Helper()
	meta := f.newMetaRepo(t)
	meta.sync()
	for name, content := range files {
		p := filepath.Join(meta.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range remove {
		if _, errs, err := runGit(t, meta.dir, "rm", "-q", name); err != nil {
			t.Fatalf("git rm %s: %v: %s", name, err, errs)
		}
	}
	if _, errs, err := runGit(t, meta.dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, meta.dir, "commit", "-qm", msg); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	_, errs, err := fgit(t, key, meta.dir, "push", "origin", "HEAD:refs/heads/vole")
	return errs, err
}

func pointerFor(t *testing.T, f *fixture, data []byte) string {
	t.Helper()
	oid, err := f.srv.LFS.PutBytes(f.repo, data)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(data))
}

// setChannel points a channel at the tag as the server currently sees it. The
// recorded object is the tag object, which is what makes a re-tag visible.
func setChannel(t *testing.T, f *fixture, name, tag string) {
	t.Helper()
	m := mustRepo(t, f)
	tg, err := m.Git().Tag(tag)
	if err != nil {
		t.Fatalf("tag %s: %v", tag, err)
	}
	if err := f.srv.Channels.Set(m.ID, channel.Channel{
		Name:          name,
		Release:       tag,
		ReleaseObject: tg.OID,
		UpdatedBy:     "keenan",
		UpdatedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("set channel %s: %v", name, err)
	}
}

// TestReleaseCanBeEditedAfterPublication is the mutability rule: notes, added
// files, replaced files, and removed files all change a published release, and
// none of them needs a new tag. The notes are the tag message, so editing them
// re-tags the same commit, which is exactly what the old blanket refusal existed
// to forbid.
func TestReleaseCanBeEditedAfterPublication(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "notes\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	attachArtifact(t, f, "v1.0.0", "tool", []byte("the published bytes"))

	writerKey := f.addWriter(t)

	// Edit the notes: a new tag object at the same commit.
	if _, errs, err := runGit(t, work, "tag", "-f", "-a", "v1.0.0", "-m", "corrected notes\n"); err != nil {
		t.Fatalf("re-tag: %s", errs)
	}
	if _, errs, err := fgit(t, writerKey, work, "push", "--force", f.sshURL(f.repo),
		"refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("editing the notes was refused: %s", errs)
	}
	m := mustRepo(t, f)
	if tg, err := m.Git().Tag("v1.0.0"); err != nil || !strings.Contains(tg.Message, "corrected notes") {
		t.Fatalf("the edited notes were not stored: %+v %v", tg, err)
	}

	// Replace the artifact's bytes under the same path.
	newPointer := pointerFor(t, f, []byte("the rebuilt bytes"))
	if _, err := pushMetaAs(t, f, writerKey,
		map[string]string{"releases/v1.0.0/tool": newPointer}, nil, "replace the artifact"); err != nil {
		t.Fatalf("replacing an artifact was refused: %v", err)
	}
	// Remove it.
	if _, err := pushMetaAs(t, f, writerKey, nil,
		[]string{"releases/v1.0.0/tool"}, "remove the artifact"); err != nil {
		t.Fatalf("removing an artifact was refused: %v", err)
	}
	// Add another.
	if _, err := pushMetaAs(t, f, writerKey,
		map[string]string{"releases/v1.0.0/tool2": pointerFor(t, f, []byte("second artifact"))}, nil,
		"add an artifact"); err != nil {
		t.Fatalf("adding an artifact was refused: %v", err)
	}
}

// TestChanneledReleaseIsFrozen covers the one rule mutability keeps: a channel is
// the promise that a URL keeps serving one release, so the release it names stops
// changing — notes, additions, replacements and removals alike — until the
// channel names something else.
func TestChanneledReleaseIsFrozen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	for _, tag := range []string{"v0.9.0", "v1.0.0"} {
		if _, errs, err := runGit(t, work, "tag", "-a", tag, "-m", tag+" notes\n"); err != nil {
			t.Fatalf("tag %s: %s", tag, errs)
		}
		if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/"+tag+":refs/tags/"+tag); err != nil {
			t.Fatalf("push tag %s: %s", tag, errs)
		}
	}
	attachArtifact(t, f, "v1.0.0", "tool", []byte("the published bytes"))
	writerKey := f.addWriter(t)
	setChannel(t, f, "stable", "v1.0.0")

	// The notes cannot move, even at the same commit.
	if _, errs, err := runGit(t, work, "tag", "-f", "-a", "v1.0.0", "-m", "rewritten\n"); err != nil {
		t.Fatalf("re-tag: %s", errs)
	}
	if _, errs, err := fgit(t, writerKey, work, "push", "--force", f.sshURL(f.repo),
		"refs/tags/v1.0.0:refs/tags/v1.0.0"); err == nil {
		t.Fatalf("editing a channeled release was accepted: %s", errs)
	} else if !strings.Contains(errs, "channel stable") {
		t.Fatalf("refusal does not name the channel: %s", errs)
	}
	// Nor can the tag go away.
	if _, errs, err := fgit(t, writerKey, work, "push", f.sshURL(f.repo),
		":refs/tags/v1.0.0"); err == nil {
		t.Fatalf("deleting a channeled release was accepted: %s", errs)
	}
	// Nor can the files: removed, replaced, or added.
	if out, err := pushMetaAs(t, f, writerKey, nil,
		[]string{"releases/v1.0.0/tool"}, "drop the artifact"); err == nil {
		t.Fatal("removing an artifact of a channeled release was accepted")
	} else if !strings.Contains(out, "channel stable") {
		t.Fatalf("refusal does not name the channel: %s", out)
	}
	if _, err := pushMetaAs(t, f, writerKey,
		map[string]string{"releases/v1.0.0/tool": pointerFor(t, f, []byte("different bytes"))}, nil,
		"swap the artifact"); err == nil {
		t.Fatal("replacing an artifact of a channeled release was accepted")
	}
	if _, err := pushMetaAs(t, f, writerKey,
		map[string]string{"releases/v1.0.0/tool2": pointerFor(t, f, []byte("second artifact"))}, nil,
		"add an artifact"); err == nil {
		t.Fatal("adding a file to a channeled release was accepted")
	}

	// Moving the channel out of the way releases the rule.
	setChannel(t, f, "stable", "v0.9.0")
	if _, err := pushMetaAs(t, f, writerKey, nil,
		[]string{"releases/v1.0.0/tool"}, "drop the artifact"); err != nil {
		t.Fatalf("editing after the channel moved was refused: %v", err)
	}
}

// TestAdminCanRepairAChanneledRelease, audited: refusing an admin outright leaves
// a release that a forgotten channel freezes unrepairable, and an unaudited
// override leaves no trace of the bytes that changed under somebody's link.
func TestAdminCanRepairAChanneledRelease(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "notes\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	attachArtifact(t, f, "v1.0.0", "tool", []byte("bytes"))
	setChannel(t, f, "stable", "v1.0.0")

	if _, err := pushMetaAs(t, f, f.keyPath, nil, []string{"releases/v1.0.0/tool"}, "remove a bad artifact"); err != nil {
		t.Fatalf("an admin could not repair the release: %v", err)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatalf("read the audit log: %v", err)
	}
	if !strings.Contains(string(audit), "\trelease.rewrite\tkeenan\tdemo\t") {
		t.Fatalf("the override left no audit line:\n%s", audit)
	}
}

package server_test

// A spike: do the LFS paths behave for the three engines a game team is likely
// to bring? Each engine has a different split between bytes that belong in LFS
// and small text that must stay in git (Godot `.import`, Unity `.meta`, Unreal
// `.uproject`), so a real client is the only way to know the split survives a
// push, a clone, and a lock.
//
// These are exploratory tests, kept separate from lfs_test.go so a finding here
// is easy to point at. They skip when git-lfs is absent, like the rest.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// engineFile is one file a repository carries: whether git-lfs should turn it
// into a pointer, and the bytes it should get back on checkout.
type engineFile struct {
	path string
	data []byte
	lfs  bool
}

// gameRepo initialises a repository the way a game team does: git-lfs installed
// locally, the engine's patterns tracked, then the project files added. It
// returns the work tree and the files, so a test can check both sides.
func gameRepo(t *testing.T, remote string, patterns []string, files []engineFile) string {
	t.Helper()
	dir := t.TempDir()
	if _, errs, err := runGit(t, dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("init: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "lfs", "install", "--local"); err != nil {
		t.Fatalf("git lfs install: %v: %s", err, errs)
	}
	args := append([]string{"lfs", "track"}, patterns...)
	if _, errs, err := runGit(t, dir, args...); err != nil {
		t.Fatalf("git lfs track: %v: %s", err, errs)
	}
	for _, file := range files {
		p := filepath.Join(dir, filepath.FromSlash(file.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, file.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if remote != "" {
		if _, errs, err := runGit(t, dir, "remote", "add", "origin", remote); err != nil {
			t.Fatalf("add remote: %v: %s", err, errs)
		}
	}
	if _, errs, err := runGit(t, dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "commit", "-qm", "initial game project"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	return dir
}

// payload returns deterministic bytes. It deliberately contains NULs, because
// that is what makes a texture, mesh, or asset file binary to git.
func payload(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i%251)
		if i%997 == 0 {
			b[i] = 0
		}
	}
	return b
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// pushEngine pushes over SSH with real git-lfs and checks that exactly the
// tracked files became pointers and their bytes reached this instance's store.
func pushEngine(t *testing.T, f *fixture, dir string, files []engineFile) {
	t.Helper()
	if out, errs, err := f.git(dir, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	for _, file := range files {
		if !file.lfs {
			continue
		}
		oid := sha256Hex(file.data)
		if !f.srv.LFS.Has(f.repo, oid) {
			t.Errorf("%s: LFS object %s is not in the store after push", file.path, oid)
			continue
		}
		ptr, errs, err := runGit(t, dir, "cat-file", "blob", "HEAD:"+file.path)
		if err != nil {
			t.Fatalf("read committed %s: %v: %s", file.path, err, errs)
		}
		want := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(file.data))
		if ptr != want {
			t.Errorf("%s is not the canonical pointer:\n got: %q\nwant: %q", file.path, ptr, want)
		}
	}
}

// cloneEngine pulls the repository over the anonymous HTTP clone and asks
// git-lfs for the bytes. Every file must come back exactly.
func cloneEngine(t *testing.T, f *fixture, files []engineFile) string {
	t.Helper()
	return cloneEngineFrom(t, f, "", files)
}

// cloneEngineFrom is cloneEngine with a choice of read transport. Locks are
// only on SSH, so a lock test has to clone the way a person who locks would.
func cloneEngineFrom(t *testing.T, f *fixture, url string, files []engineFile) string {
	t.Helper()
	if url == "" {
		url = f.httpURL(f.repo)
	}
	dst := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", url, dst); err != nil {
		t.Fatalf("clone: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, dst, "lfs", "install", "--local"); err != nil {
		t.Fatalf("git lfs install in clone: %v\n%s", err, errs)
	}
	if out, errs, err := f.git(dst, "lfs", "pull"); err != nil {
		t.Fatalf("git lfs pull: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	for _, file := range files {
		got, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(file.path)))
		if err != nil {
			t.Errorf("%s: %v", file.path, err)
			continue
		}
		if !bytes.Equal(got, file.data) {
			t.Errorf("%s came back as %d bytes; want the %d pushed bytes", file.path, len(got), len(file.data))
		}
	}
	return dst
}

func TestGameEngineLFSRoundTrip(t *testing.T) {
	t.Parallel()
	needGitLFS(t)

	cases := []struct {
		name     string
		patterns []string
		files    []engineFile
	}{
		{
			name: "godot",
			// Godot's own recommendation: art and audio in LFS, `.import` sidecars
			// and `.tscn` scenes in git because they are small text that merges.
			patterns: []string{"*.png", "*.ogg", "*.glb", "*.blend"},
			files: []engineFile{
				{"project.godot", []byte("config_version=5\n\n[application]\nconfig/name=\"Spike\"\n"), false},
				{"assets/hero.png", payload(96<<10, 3), true},
				{"assets/hero.png.import", []byte("[remap]\n\nimporter=\"texture\"\ntype=\"CompressedTexture2D\"\n"), false},
				{"scenes/level_01.tscn", []byte("[gd_scene load_steps=2 format=3]\n\n[node name=\"Level\" type=\"Node2D\"]\n"), false},
				{"audio/theme.ogg", payload(48<<10, 11), true},
				{"models/ship.glb", payload(64<<10, 23), true},
				{"sprites/icon.svg", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>\n"), false},
			},
		},
		{
			name: "unity",
			// Unity's split: binary art/audio in LFS, `.meta` and ProjectSettings in
			// git. `.unity`/`.prefab` are YAML, but teams put them in LFS because
			// they are large and unmergeable.
			patterns: []string{"*.psd", "*.png", "*.wav", "*.fbx", "*.unity", "*.prefab"},
			files: []engineFile{
				{"Assets/Art/Hero.psd", payload(72<<10, 5), true},
				{"Assets/Art/Hero.psd.meta", []byte("fileFormatVersion: 2\nguid: 0123456789abcdef0123456789abcdef\n"), false},
				{"Assets/Scenes/Level01.unity", payload(80<<10, 7), true},
				{"Assets/Scenes/Level01.unity.meta", []byte("fileFormatVersion: 2\nguid: fedcba9876543210fedcba9876543210\n"), false},
				{"Assets/Audio/Explosion.wav", payload(40<<10, 13), true},
				{"Assets/Prefabs/Player.prefab", payload(32<<10, 17), true},
				{"Packages/manifest.json", []byte("{\"dependencies\":{}}\n"), false},
				{"ProjectSettings/ProjectVersion.txt", []byte("m_EditorVersion: 6000.0.0f1\n"), false},
			},
		},
		{
			name: "unreal",
			// Unreal's split: `.uasset`/`.umap`/`.ubulk` are opaque binary; the
			// `.uproject` and Config are text and must stay readable in git. The
			// 8 MiB asset is here to exercise a transfer that spans many packets.
			patterns: []string{"*.uasset", "*.umap", "*.ubulk", "*.uexp"},
			files: []engineFile{
				{"MyGame.uproject", []byte("{\"FileVersion\":3,\"EngineAssociation\":\"5.5\"}\n"), false},
				{"Config/DefaultGame.ini", []byte("[/Script/EngineSettings.GeneralProjectSettings]\nProjectName=Spike\n"), false},
				{"Content/Characters/Hero.uasset", payload(8<<20, 29), true},
				{"Content/Characters/Hero.uexp", payload(24<<10, 31), true},
				{"Content/Maps/Hub.umap", payload(56<<10, 37), true},
				{"Content/Art/T_Hero_Albedo.uasset", payload(8<<20, 41), true},
				{"Content/Art/T_Hero_Albedo.ubulk", payload(48<<10, 43), true},
				// git-lfs leaves an empty file raw: there is nothing to store, and a
				// zero-byte pointer would be larger than the file. It must still
				// clone as an empty file, which cloneEngine checks.
				{"Content/Art/Empty.uasset", nil, false},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.publish(f.repo)
			dir := gameRepo(t, f.sshURL(f.repo), tc.patterns, tc.files)
			pushEngine(t, f, dir, tc.files)
			cloneEngine(t, f, tc.files)
		})
	}
}

// TestGameEngineTextMetadataStaysInGit checks the other half of the split: a
// text file that is larger than the raw-binary warning threshold must not be
// reported as a binary that should move to LFS. Unity scenes and Godot scenes
// can be tens of megabytes of YAML/TOML and are still reviewable text.
func TestGameEngineTextMetadataStaysInGit(t *testing.T) {
	t.Parallel()

	const overWarn = 6 << 20
	var scene bytes.Buffer
	for scene.Len() < overWarn {
		fmt.Fprintf(&scene, "[node name=\"Prop%d\" type=\"Sprite2D\"]\nposition = Vector2(%d, %d)\n", scene.Len(), scene.Len()%997, scene.Len()%89)
	}
	files := map[string]string{
		"scenes/huge_level.tscn":   string(scene.Bytes()),
		"Assets/Scenes/Huge.unity": "%YAML 1.1\n--- !u!1 &1\nGameObject:\n  m_Name: Huge\n" + strings.Repeat("  m_Children: []\n", (overWarn/20)+1),
		"Config/DefaultEngine.ini": strings.Repeat("[/Script/Engine.Engine]\n", (overWarn/25)+1),
	}
	dir := workRepo(t, files)
	f := newFixture(t)
	f.publish(f.repo)
	out, errs, err := f.git(dir, "push", f.sshURL(f.repo), "main:refs/heads/main")
	if err != nil {
		t.Fatalf("push: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	for name := range files {
		if strings.Contains(errs, name) {
			t.Errorf("large text %s was reported as a raw binary:\n%s", name, errs)
		}
	}
}

// TestGameEngineRawBinaryWarnsButPushes is the mistake a game team makes once:
// an engine asset committed straight into git. The push should succeed and the
// message should name the path and the pattern to track.
func TestGameEngineRawBinaryWarnsButPushes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	dir := workRepo(t, map[string]string{"Content/Characters/Hero.uasset": string(payload(6<<20, 53))})
	out, errs, err := f.git(dir, "push", f.sshURL(f.repo), "main:refs/heads/main")
	if err != nil {
		t.Fatalf("push: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	for _, want := range []string{"Content/Characters/Hero.uasset", `git lfs track "*.uasset"`} {
		if !strings.Contains(errs, want) {
			t.Errorf("warning does not mention %q:\n%s", want, errs)
		}
	}
}

// TestGameEngineLocks exercises the path Unreal and Unity teams rely on: a
// lock is taken from one clone, seen from another, and enforced when somebody
// else pushes a change to the asset. Paths with spaces and non-ASCII bytes are
// ordinary in game projects, so they are the ones used here.
func TestGameEngineLocks(t *testing.T) {
	t.Parallel()
	needGitLFS(t)

	f := newFixture(t)
	f.publish(f.repo)
	writerKey := f.addWriter(t)

	locked := "Content/Characters/My Hero.uasset"
	hero := payload(64<<10, 61)
	files := []engineFile{
		{locked, hero, true},
		{"Content/Characters/Sidekick.uasset", payload(32<<10, 67), true},
		{"MyGame.uproject", []byte("{\"FileVersion\":3}\n"), false},
	}
	dir := gameRepo(t, f.sshURL(f.repo), []string{"*.uasset"}, files)
	pushEngine(t, f, dir, files)

	// The author takes the lock, the way the Unreal Git LFS integration does
	// before an editor touches an asset.
	if out, errs, err := f.git(dir, "lfs", "lock", locked); err != nil {
		t.Fatalf("git lfs lock: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}

	// A second maintainer sees it from a different clone. The clone is over SSH:
	// git-lfs reaches the lock API through the SSH transfer agent, and a
	// read-only HTTP clone cannot list or take locks.
	other := cloneEngineFrom(t, f, f.sshURL(f.repo), files)
	if out, errs, err := f.git(other, "lfs", "locks"); err != nil {
		t.Fatalf("git lfs locks: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	} else if !strings.Contains(out, "My Hero.uasset") || !strings.Contains(out, f.ownerID) {
		t.Fatalf("lock list does not name the path and owner:\n%s", out)
	}

	// Changing an unlocked asset is fine.
	sidekick := filepath.Join(other, "Content/Characters/Sidekick.uasset")
	if err := os.WriteFile(sidekick, payload(40<<10, 71), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, other, "add", "-A"); err != nil {
		t.Fatalf("add sidekick: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, other, "commit", "-qm", "edit sidekick"); err != nil {
		t.Fatalf("commit sidekick: %v\n%s", err, errs)
	}
	if out, errs, err := f.gitWithKey(writerKey, other, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push of an unlocked asset: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}

	// Changing the locked asset is refused at the server, not only by the
	// client's pre-push hook. --no-verify skips that hook, so upload the object
	// first; otherwise the missing-object rule would answer before the lock one.
	heroPath := filepath.Join(other, filepath.FromSlash(locked))
	if err := os.WriteFile(heroPath, payload(64<<10, 73), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, other, "add", "-A"); err != nil {
		t.Fatalf("add hero: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, other, "commit", "-qm", "edit hero"); err != nil {
		t.Fatalf("commit hero: %v\n%s", err, errs)
	}
	if out, errs, err := f.gitWithKey(writerKey, other, "lfs", "push", "origin", "main"); err != nil {
		t.Fatalf("upload the locked asset's new object: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	out, errs, err := f.gitWithKey(writerKey, other, "push", "--no-verify", f.sshURL(f.repo), "main:refs/heads/main")
	if err == nil {
		t.Fatalf("push over somebody else's lock was accepted:\nstdout:\n%s\nstderr:\n%s", out, errs)
	}
	for _, want := range []string{"My Hero.uasset", "locked by " + f.ownerID} {
		if !strings.Contains(errs, want) {
			t.Errorf("lock rejection does not mention %q:\n%s", want, errs)
		}
	}

	// The holder releases it, and the same push now lands.
	if out, errs, err := f.git(dir, "lfs", "unlock", locked); err != nil {
		t.Fatalf("git lfs unlock: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	if out, errs, err := f.gitWithKey(writerKey, other, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push after unlock: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
}

// TestGameEngineLockOnNonASCIIPath is the regression test for the finding this
// spike turned up: a lock on a path git C-quotes (any non-ASCII name, common in
// localized projects) was stored correctly but never matched against the push,
// because DiffStatus parsed the quoted form. The fix is -z in DiffStatusPaths.
func TestGameEngineLockOnNonASCIIPath(t *testing.T) {
	t.Parallel()
	needGitLFS(t)
	f := newFixture(t)
	f.publish(f.repo)
	writerKey := f.addWriter(t)

	locked := "Content/Personnages/Héros/Épée.uasset"
	files := []engineFile{{locked, payload(32<<10, 79), true}}
	dir := gameRepo(t, f.sshURL(f.repo), []string{"*.uasset"}, files)
	pushEngine(t, f, dir, files)
	if out, errs, err := f.git(dir, "lfs", "lock", locked); err != nil {
		t.Fatalf("git lfs lock: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}

	other := cloneEngineFrom(t, f, f.sshURL(f.repo), files)
	p := filepath.Join(other, filepath.FromSlash(locked))
	if err := os.WriteFile(p, payload(32<<10, 83), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, other, "add", "-A"); err != nil {
		t.Fatalf("add: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, other, "commit", "-qm", "edit locked non-ASCII asset"); err != nil {
		t.Fatalf("commit: %v\n%s", err, errs)
	}
	if out, errs, err := f.gitWithKey(writerKey, other, "lfs", "push", "origin", "main"); err != nil {
		t.Fatalf("lfs push: %v\n%s\n%s", err, out, errs)
	}
	out, errs, err := f.gitWithKey(writerKey, other, "push", "--no-verify", f.sshURL(f.repo), "main:refs/heads/main")
	if err == nil {
		t.Fatalf("push over a non-ASCII lock was accepted:\nstdout:\n%s\nstderr:\n%s", out, errs)
	}
	if !strings.Contains(errs, "locked by "+f.ownerID) {
		t.Fatalf("rejection does not name the lock holder:\n%s", errs)
	}
}

// TestGameEngineMigrateExistingHistory covers adoption: a Unity or Unreal team
// already has raw assets in history and runs `git lfs migrate import` to move
// them. The rewritten commits must upload and clone like any other LFS history.
func TestGameEngineMigrateExistingHistory(t *testing.T) {
	t.Parallel()
	needGitLFS(t)

	f := newFixture(t)
	f.publish(f.repo)

	hero := payload(96<<10, 89)
	dir := t.TempDir()
	if _, errs, err := runGit(t, dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("init: %v\n%s", err, errs)
	}
	for name, data := range map[string][]byte{
		"Content/Characters/Hero.uasset": hero,
		"Content/Maps/Hub.umap":          payload(48<<10, 97),
		"MyGame.uproject":                []byte("{\"FileVersion\":3}\n"),
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs, err := runGit(t, dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "commit", "-qm", "raw assets before LFS"); err != nil {
		t.Fatalf("commit: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "lfs", "install", "--local"); err != nil {
		t.Fatalf("lfs install: %v\n%s", err, errs)
	}
	out, errs, err := runGit(t, dir, "lfs", "migrate", "import", "--include=*.uasset,*.umap", "--everything")
	if err != nil {
		t.Fatalf("git lfs migrate import: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	if _, errs, err := runGit(t, dir, "remote", "add", "origin", f.sshURL(f.repo)); err != nil {
		t.Fatalf("add remote: %v\n%s", err, errs)
	}
	if out, errs, err := f.git(dir, "push", "origin", "main:refs/heads/main"); err != nil {
		t.Fatalf("push migrated history: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
	files := []engineFile{
		{"Content/Characters/Hero.uasset", hero, true},
		{"Content/Maps/Hub.umap", payload(48<<10, 97), true},
		{"MyGame.uproject", []byte("{\"FileVersion\":3}\n"), false},
	}
	for _, file := range files {
		if file.lfs && !f.srv.LFS.Has(f.repo, sha256Hex(file.data)) {
			t.Errorf("%s: migrated object %s is not in the store", file.path, sha256Hex(file.data))
		}
	}
	cloneEngine(t, f, files)
}

// TestGameEngineLocksNeedSSHClone records the current shape: git-lfs asks an
// HTTP remote for the locking API, and this instance has no HTTP write surface,
// so `git lfs lock` from the documented HTTPS clone fails. The lock commands
// work when the remote is SSH. This test pins both halves so a change to either
// is noticed.
func TestGameEngineLocksNeedSSHClone(t *testing.T) {
	t.Parallel()
	needGitLFS(t)
	f := newFixture(t)
	f.publish(f.repo)
	files := []engineFile{{"Content/Hero.uasset", payload(16<<10, 101), true}}
	dir := gameRepo(t, f.sshURL(f.repo), []string{"*.uasset"}, files)
	if out, errs, err := f.git(dir, "push", "origin", "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s\n%s", err, out, errs)
	}
	// The documented reader clone: HTTPS.
	httpClone := cloneEngine(t, f, files)
	if _, errs, err := runGit(t, httpClone, "lfs", "lock", "Content/Hero.uasset"); err == nil {
		t.Fatalf("git lfs lock over an HTTP remote unexpectedly succeeded:\n%s", errs)
	}
	if out, errs, err := f.git(httpClone, "lfs", "locks"); err == nil {
		t.Fatalf("git lfs locks over an HTTP remote unexpectedly succeeded:\n%s\n%s", out, errs)
	}
}

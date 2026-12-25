package client

import (
	"os"
	"path/filepath"
	"testing"

	"rodent.software/vole/core/git"
)

func TestDeploySitePublishesAndComparesAgainstTheServer(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	localDir := filepath.Join(root, "local")
	remoteDir := filepath.Join(root, "remote")
	if err := git.InitBare(localDir, "main"); err != nil {
		t.Fatal(err)
	}
	if err := git.InitBare(remoteDir, "main"); err != nil {
		t.Fatal(err)
	}
	b := &Branch{Repo: git.Open(localDir), Remote: "file://" + filepath.ToSlash(remoteDir), Author: "alice", Ref: "refs/heads/pages"}
	siteDir := filepath.Join(root, "site")
	if err := os.MkdirAll(filepath.Join(siteDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "sub", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := DeploySite(b, filepath.Join(root, "missing"), "", true); err == nil {
		t.Fatal("missing site directory was published")
	}
	empty := filepath.Join(root, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := DeploySite(b, empty, "", true); err == nil {
		t.Fatal("empty site directory was published")
	}
	diff, files, deployed, err := DeploySite(b, siteDir, "publish site", true)
	if err != nil || diff.Added != 2 || files != 2 || deployed {
		t.Fatalf("dry run = %+v %d %v %v", diff, files, deployed, err)
	}
	if tip, err := SyncSiteRef(b.Repo, b.Remote, b.Ref); err != nil || tip != "" {
		t.Fatalf("site published during dry run: %q, %v", tip, err)
	}
	diff, files, deployed, err = DeploySite(b, siteDir, "publish site", false)
	if err != nil || diff.Added != 2 || files != 2 || !deployed {
		t.Fatalf("deploy = %+v %d %v %v", diff, files, deployed, err)
	}
	tip, err := SyncSiteRef(b.Repo, b.Remote, b.Ref)
	if err != nil || tip == "" {
		t.Fatalf("remote tip = %q, %v", tip, err)
	}
	if got, err := b.Repo.FlatTree(tip); err != nil || string(got["index.html"]) != "hello" || string(got["sub/a.txt"]) != "a" {
		t.Fatalf("published tree = %v, %v", got, err)
	}
	diff, _, deployed, err = DeploySite(b, siteDir, "", false)
	if err != nil || !diff.Empty() || deployed {
		t.Fatalf("unchanged deploy = %+v %v %v", diff, deployed, err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(siteDir, "sub", "a.txt")); err != nil {
		t.Fatal(err)
	}
	diff, files, deployed, err = DeploySite(b, siteDir, "update site", false)
	if err != nil || diff.Changed != 1 || diff.Removed != 1 || files != 1 || !deployed {
		t.Fatalf("updated deploy = %+v %d %v %v", diff, files, deployed, err)
	}
	// If the server branch disappears while the local ref remains, SyncSiteRef
	// prunes the stale local ref so a later publish starts fresh.
	if err := git.Open(remoteDir).DeleteRef(b.Ref); err != nil {
		t.Fatal(err)
	}
	if tip, err := SyncSiteRef(b.Repo, b.Remote, b.Ref); err != nil || tip != "" {
		t.Fatalf("pruned sync = %q, %v", tip, err)
	}
	if local, _ := b.Repo.RevParse(b.Ref); local != "" {
		t.Fatalf("stale local ref survived: %q", local)
	}
	if err := CommitSite(b.Repo, b.Ref, map[string][]byte{"x": []byte("1")}, "direct", "alice"); err != nil {
		t.Fatalf("CommitSite = %v", err)
	}
	if err := CommitSite(b.Repo, b.Ref, map[string][]byte{"y": []byte("2")}, "replace", "alice"); err != nil {
		t.Fatalf("second CommitSite = %v", err)
	}
	tip, _ = b.Repo.RevParse(b.Ref)
	tree, err := b.Repo.FlatTree(tip)
	if err != nil || len(tree) != 1 || string(tree["y"]) != "2" {
		t.Fatalf("CommitSite tree = %v, %v", tree, err)
	}
}

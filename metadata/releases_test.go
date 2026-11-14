package metadata

import (
	"fmt"
	"strings"
	"testing"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/internal/artifactpath"
)

const testOID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func putReleaseBlob(t *testing.T, g *git.Repo, path string, body []byte) {
	t.Helper()
	if _, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[path] = body
		return nil
	}, "release hand edit", "keenan"); err != nil {
		t.Fatal(err)
	}
}

func putReleasePointer(t *testing.T, g *git.Repo, path string, size int64) {
	t.Helper()
	putReleaseBlob(t, g, path, lfs.Pointer{OID: testOID, Size: size}.Encode())
}

func TestValidArtifactPath(t *testing.T) {
	t.Parallel()
	longSegment := strings.Repeat("a", artifactpath.MaxSegment)
	if err := ValidArtifactPath(longSegment); err != nil {
		t.Fatalf("a segment at the limit was refused: %v", err)
	}
	deep := strings.TrimSuffix(strings.Repeat("a/", artifactpath.MaxDepth), "/")
	if err := ValidArtifactPath(deep); err != nil {
		t.Fatalf("a path at the depth limit was refused: %v", err)
	}

	valid := []string{
		"vole-linux-amd64",
		"apt/Packages",
		"yum/repodata/repomd.xml",
		"a/.hidden",
		"a/b/c/d",
		longSegment,
		deep,
	}
	for _, p := range valid {
		if err := ValidArtifactPath(p); err != nil {
			t.Errorf("ValidArtifactPath(%q) = %v, want nil", p, err)
		}
	}

	invalid := map[string]string{
		"":       "needs a path",
		"/a":     "empty segment",
		"a/":     "empty segment",
		"a//b":   "empty segment",
		".":      "must not contain",
		"..":     "must not contain",
		"a/./b":  "must not contain",
		"a/../b": "must not contain",
		`a\b`:    "backslash",
		"a\nb":   "control",
		"a\tb":   "control",
		strings.Repeat("a", artifactpath.MaxSegment+1): "limit",
		deep + "/a": "segments",
	}
	for p, want := range invalid {
		err := ValidArtifactPath(p)
		if err == nil {
			t.Errorf("ValidArtifactPath(%q) = nil, want an error", p)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ValidArtifactPath(%q) = %q, want it to mention %q", p, err, want)
		}
	}
}

func TestReleaseArtifactsNested(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	putReleasePointer(t, g, "releases/v1/vole.deb", 10)
	putReleasePointer(t, g, "releases/v1/apt/Packages", 20)
	putReleasePointer(t, g, "releases/v1/yum/repodata/repomd.xml", 30)

	list, err := ListReleaseArtifacts(g, "v1")
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(list))
	for i, a := range list {
		got[i] = a.Name
	}
	want := []string{"apt/Packages", "vole.deb", "yum/repodata/repomd.xml"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("artifacts = %v, want %v", got, want)
	}
	if list[0].Size != 20 || list[0].OID != testOID {
		t.Fatalf("nested artifact = %+v", list[0])
	}

	byTag, err := LoadArtifactsAt(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(byTag["v1"]) != 3 {
		t.Fatalf("LoadArtifactsAt = %+v, want three artifacts", byTag)
	}
	if !TagWithArtifacts(g, "v1") {
		t.Fatal("TagWithArtifacts = false for a tag with nested artifacts")
	}
	if TagWithArtifacts(g, "missing") {
		t.Fatal("TagWithArtifacts = true for a tag with no artifacts")
	}
	if missing, err := ListReleaseArtifacts(g, "missing"); err != nil || len(missing) != 0 {
		t.Fatalf("missing tag = %v, %v; want an empty list", missing, err)
	}
}

func TestReleaseProblemsNested(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	putReleasePointer(t, g, "releases/v1/apt/Packages", 20)
	putReleasePointer(t, g, "releases/v1/yum/repodata/repomd.xml", 30)
	if problems := ReleaseProblems(g, Ref); len(problems) != 0 {
		t.Fatalf("nested pointers were refused: %v", problems)
	}

	putReleaseBlob(t, g, "releases/v1/apt/Release", []byte("not a pointer\n"))
	problems := ReleaseProblems(g, Ref)
	if len(problems) != 1 || !strings.Contains(problems[0], "git-lfs pointer") {
		t.Fatalf("ReleaseProblems = %v, want one pointer problem", problems)
	}
}

func TestReleaseProblemsRejectsBadPaths(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	putReleasePointer(t, g, "releases/v1/a\\b", 10)
	problems := ReleaseProblems(g, Ref)
	if len(problems) != 1 || !strings.Contains(problems[0], "backslash") {
		t.Fatalf("ReleaseProblems = %v, want a bad-path problem", problems)
	}

	deep := "releases/v1/" + strings.TrimSuffix(strings.Repeat("a/", artifactpath.MaxDepth+1), "/")
	putReleasePointer(t, g, deep, 10)
	problems = ReleaseProblems(g, Ref)
	if len(problems) != 2 {
		t.Fatalf("ReleaseProblems = %v, want the backslash and depth problems", problems)
	}
}

func TestWriteReleasePointersValidates(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	art := Artifact{Name: "apt/Packages", OID: testOID, Size: 1}
	if err := WriteReleasePointers(g, Ref, "release/v1", []Artifact{art}, "attach", "keenan"); err == nil {
		t.Fatal("a tag containing / was accepted")
	}
	bad := Artifact{Name: "../escape", OID: testOID, Size: 1}
	if err := WriteReleasePointers(g, Ref, "v1", []Artifact{bad}, "attach", "keenan"); err == nil {
		t.Fatal("a traversal path was accepted")
	}
	if err := WriteReleasePointers(g, Ref, "v1", []Artifact{art}, "attach", "keenan"); err != nil {
		t.Fatal(err)
	}
	list, err := ListReleaseArtifacts(g, "v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "apt/Packages" {
		t.Fatalf("written artifact = %+v", list)
	}
}

func TestLoadArtifactsAtIgnoresMalformedPaths(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	putReleasePointer(t, g, "releases/v1/a\\b", 10)
	putReleasePointer(t, g, "releases/v1/vole.deb", 20)
	byTag, err := LoadArtifactsAt(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(byTag["v1"]) != 1 || byTag["v1"][0].Name != "vole.deb" {
		t.Fatalf("LoadArtifactsAt = %+v, want only the valid path", byTag)
	}
}

func ExampleValidArtifactPath() {
	for _, p := range []string{"vole.deb", "apt/Packages", "yum/repodata/repomd.xml"} {
		fmt.Println(ValidArtifactPath(p) == nil)
	}
	// Output:
	// true
	// true
	// true
}

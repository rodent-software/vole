package artifactpath

import (
	"strings"
	"testing"
)

func TestValidAcceptsReleaseAndRunPaths(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"paca-linux-amd64",
		"apt/InRelease",
		"yum/repodata/repomd.xml",
		"nested/" + strings.Repeat("a", MaxSegment),
		"a/b/c/d/e",
		".hidden/file.tar.gz",
	} {
		if err := Valid(path); err != nil {
			t.Errorf("Valid(%q) = %v", path, err)
		}
	}
}

func TestValidRejectsUnsafeAndOversizedPaths(t *testing.T) {
	t.Parallel()
	deep := strings.Repeat("a/", MaxDepth) + "last"
	cases := []struct {
		name string
		path string
		want string
	}{
		{"empty", "", "needs a path"},
		{"too long", strings.Repeat("a", MaxPath+1), "limit"},
		{"backslash", `dir\file`, "backslash"},
		{"nul", "dir/\x00file", "control"},
		{"newline", "dir/\nfile", "control"},
		{"tab", "dir/\tfile", "control"},
		{"leading slash", "/file", "empty segment"},
		{"trailing slash", "dir/", "empty segment"},
		{"double slash", "dir//file", "empty segment"},
		{"dot segment", "dir/./file", "must not contain"},
		{"dotdot segment", "dir/../file", "must not contain"},
		{"too deep", deep, "segments"},
		{"long segment", strings.Repeat("a", MaxSegment+1), "segment"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Valid(tc.path)
			if err == nil {
				t.Fatalf("Valid(%q) accepted an invalid path", tc.path)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Valid(%q) error = %v, want %q", tc.path, err, tc.want)
			}
		})
	}
	if err := Valid(deep); err == nil {
		t.Fatalf("path with %d segments should exceed MaxDepth %d", strings.Count(deep, "/")+1, MaxDepth)
	}
}

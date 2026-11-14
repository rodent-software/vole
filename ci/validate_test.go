package ci

import "testing"

func TestValidRefOnlyAcceptsBranchesTagsAndCombinedResults(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{
		"refs/heads/main",
		"refs/heads/feature/one",
		"refs/heads/contrib/alice/patch",
		"refs/tags/v1.0.0",
		"refs/vole/candidates/01M5JR2JK29KKMAA1T9MDNTR01/main-abc",
		"refs/vole/candidates/contrib/alice/01M5JR2JK29KKMAA1T9MDNTR01/main-abc",
	} {
		if !ValidRef(ok) {
			t.Fatalf("ValidRef(%q) = false", ok)
		}
	}
	for _, bad := range []string{
		"",
		"main",
		"HEAD",
		"refs/remotes/origin/main",
		"refs/heads/",
		"refs/heads/../etc",
		"refs/heads/a/../../b",
		"refs/heads//empty",
		"refs/heads/a..b",
		"refs/heads/a b",
		"refs/heads/a:b",
		"refs/heads/a?b",
		"refs/heads/a*b",
		"refs/heads/a[b",
		"refs/heads/a\\b",
		"refs/heads/a\x00b",
		"refs/heads/a\nb",
		"refs/heads/a.lock",
		"refs/heads/a.",
		"refs/tags/a@{1}",
		"refs/vole/acl",
		"refs/vole/candidates/",
		"refs/vole/candidates/../main",
	} {
		if ValidRef(bad) {
			t.Fatalf("ValidRef(%q) = true", bad)
		}
	}
}

func TestValidObjectID(t *testing.T) {
	t.Parallel()
	sha1 := "0123456789abcdef0123456789abcdef01234567"
	sha256 := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if !ValidObjectID(sha1) || !ValidObjectID(sha256) {
		t.Fatal("a real object id was refused")
	}
	for _, bad := range []string{"", "abc", sha1[:39], sha1 + "0", "XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX",
		"0123456789ABCDEF0123456789abcdef01234567"} {
		if ValidObjectID(bad) {
			t.Fatalf("ValidObjectID(%q) = true", bad)
		}
	}
}

func TestValidateArtifactPath(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"dist/*", "dist/*.tar.gz", "build/app", "a/b/c.txt", "dist", "build"} {
		if err := ValidateArtifactPath(ok); err != nil {
			t.Fatalf("ValidateArtifactPath(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", ".", "/etc/passwd", "../secret", "a/../../b", "dist/", "**/*.go", "a[b",
	} {
		if err := ValidateArtifactPath(bad); err == nil {
			t.Fatalf("ValidateArtifactPath(%q) = nil", bad)
		}
	}
}

func TestValidatePagesPath(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"site", "dist/", "public/site"} {
		if err := ValidatePagesPath(ok); err != nil {
			t.Fatalf("ValidatePagesPath(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/srv/site", "../site", "a/../../b", "site/*", "site:name", "site\x00"} {
		if err := ValidatePagesPath(bad); err == nil {
			t.Fatalf("ValidatePagesPath(%q) = nil", bad)
		}
	}
}

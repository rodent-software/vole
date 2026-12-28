package client

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/git"
)

// ResolveImage reads one cross-repository image definition at an exact commit
// using the instance behind remote. SSH remotes ask the server verb, which only
// reads public source repositories; a local-path remote reads the sibling bare
// repository directly, which is useful for offline checks and tests.
func ResolveImage(gitDir, remote, repoName, imagePath, ref string) (string, error) {
	if remote == "" {
		remote = "origin"
	}
	if _, err := ci.ValidateImageSource(repoName, imagePath, ref); err != nil {
		return "", err
	}
	target, err := RemoteURL(gitDir, remote)
	if err != nil {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %w", repoName, imagePath, ref, err)
	}
	if host, port, _, err := ParseSSHRemote(target); err == nil {
		command := "vole-workflow-image " + quoteSSHArg(repoName+".git") + " " +
			quoteSSHArg(imagePath) + " " + quoteSSHArg(ref)
		content, err := RunSSH(host, port, command)
		if err != nil {
			return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %w", repoName, imagePath, ref, err)
		}
		return content, nil
	}
	localPath := target
	if strings.HasPrefix(target, "file://") {
		u, err := url.Parse(target)
		if err != nil {
			return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %w", repoName, imagePath, ref, err)
		}
		localPath = filepath.FromSlash(normalizeFileURLPath(u.Path, runtime.GOOS))
	} else if strings.Contains(target, "://") {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: remote %q is not an SSH or local repository", repoName, imagePath, ref, target)
	}
	if !filepath.IsAbs(localPath) {
		base := filepath.Dir(gitDir)
		localPath = filepath.Join(base, localPath)
	}
	baseDir := filepath.Dir(localPath)
	candidates := []string{
		filepath.Join(baseDir, repoName+".git"),
		filepath.Join(baseDir, repoName),
	}
	if strings.TrimSuffix(filepath.Base(strings.TrimSuffix(localPath, string(filepath.Separator))), ".git") == repoName {
		candidates = append([]string{localPath}, candidates...)
	}
	sibling := candidates[0]
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			sibling = candidate
			break
		}
	}
	g := git.Open(sibling)
	resolved, err := g.RevParseFull(ref)
	if err != nil || resolved != ref {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: commit %s does not exist in repository %q", repoName, imagePath, ref, ref, repoName)
	}
	kind, err := g.ObjectType(ref + ":" + imagePath)
	if err != nil || kind == "" {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %s does not exist in repository %q at %s", repoName, imagePath, ref, imagePath, repoName, ref)
	}
	if kind != "blob" {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %s is not a file in repository %q at %s", repoName, imagePath, ref, imagePath, repoName, ref)
	}
	size, err := g.BlobSize(ref + ":" + imagePath)
	if err != nil {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %s cannot be read from repository %q at %s: %w", repoName, imagePath, ref, imagePath, repoName, ref, err)
	}
	if size > ci.MaxImageFileBytes {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %s is %d bytes, limit %d", repoName, imagePath, ref, imagePath, size, ci.MaxImageFileBytes)
	}
	data, err := g.BlobAt(ref, imagePath)
	if err != nil {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %s cannot be read from repository %q at %s", repoName, imagePath, ref, imagePath, repoName, ref)
	}
	if len(data) > ci.MaxImageFileBytes {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %s is %d bytes, limit %d", repoName, imagePath, ref, imagePath, len(data), ci.MaxImageFileBytes)
	}
	return string(data), nil
}

// normalizeFileURLPath turns a file URL path into a host filesystem path. On
// Windows a drive URL is file:///C:/repos/factory.git, whose URL path is
// /C:/repos/factory.git; the leading slash has to be removed so filepath.IsAbs
// recognizes the drive path instead of treating it as a relative path.
func normalizeFileURLPath(p, goos string) string {
	if goos == "windows" && len(p) >= 3 && p[0] == '/' && windowsDrivePath(p[1:]) {
		return p[1:]
	}
	return p
}

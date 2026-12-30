package client

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/git"
)

// ResolveImage reads one cross-repository image definition using the instance
// behind remote, accepting a commit or a branch/tag ref. It keeps the bytes-only
// form for callers that do not need the resolved commit; queue paths use
// ResolveImagePin.
func ResolveImage(gitDir, remote, repoName, imagePath, ref string) (string, error) {
	res, err := ResolveImagePin(gitDir, remote, repoName, imagePath, ref)
	return res.Content, err
}

// ResolveImagePin reads one cross-repository image definition and reports the
// exact commit it was read from. A mutable branch/tag ref is resolved once by the
// instance or local sibling repository.
func ResolveImagePin(gitDir, remote, repoName, imagePath, ref string) (ci.ImageResolution, error) {
	if remote == "" {
		remote = "origin"
	}
	if _, err := ci.ValidateImageSource(repoName, imagePath, ref); err != nil {
		return ci.ImageResolution{}, err
	}
	parsed, err := ci.ParsePinRef(ref)
	if err != nil {
		return ci.ImageResolution{}, err
	}
	target, err := RemoteURL(gitDir, remote)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %w", repoName, imagePath, ref, err)
	}
	if host, port, _, err := ParseSSHRemote(target); err == nil {
		if parsed.IsCommit() {
			command := "vole-workflow-image " + quoteSSHArg(repoName+".git") + " " +
				quoteSSHArg(imagePath) + " " + quoteSSHArg(ref)
			content, err := RunSSH(host, port, command)
			if err != nil {
				return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %w", repoName, imagePath, ref, err)
			}
			return ci.ImageResolution{Content: content, Commit: ref}, nil
		}
		command := "vole-workflow-image-pinned " + quoteSSHArg(repoName+".git") + " " +
			quoteSSHArg(imagePath) + " " + quoteSSHArg(ref)
		out, err := RunSSH(host, port, command)
		if err != nil {
			return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %w", repoName, imagePath, ref, err)
		}
		var res ci.ImageResolution
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: the instance answered with an unreadable resolution: %w", repoName, imagePath, ref, err)
		}
		if err := ci.ValidatePinnedImageRef(res.Commit); err != nil {
			return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: the instance returned an invalid commit: %w", repoName, imagePath, ref, err)
		}
		return res, nil
	}
	localPath := target
	if strings.HasPrefix(target, "file://") {
		u, err := url.Parse(target)
		if err != nil {
			return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %w", repoName, imagePath, ref, err)
		}
		localPath = filepath.FromSlash(normalizeFileURLPath(u.Path, runtime.GOOS))
	} else if strings.Contains(target, "://") {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: remote %q is not an SSH or local repository", repoName, imagePath, ref, target)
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
	commit, err := ci.ResolvePinRef(g, ref)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %v in repository %q", repoName, imagePath, ref, err, repoName)
	}
	kind, err := g.ObjectType(commit + ":" + imagePath)
	if err != nil || kind == "" {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %s does not exist in repository %q at %s", repoName, imagePath, ref, imagePath, repoName, commit)
	}
	if kind != "blob" {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %s is not a file in repository %q at %s", repoName, imagePath, ref, imagePath, repoName, commit)
	}
	size, err := g.BlobSize(commit + ":" + imagePath)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %s cannot be read from repository %q at %s: %w", repoName, imagePath, ref, imagePath, repoName, commit, err)
	}
	if size > ci.MaxImageFileBytes {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %s is %d bytes, limit %d", repoName, imagePath, ref, imagePath, size, ci.MaxImageFileBytes)
	}
	data, err := g.BlobAt(commit, imagePath)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %s cannot be read from repository %q at %s", repoName, imagePath, ref, imagePath, repoName, commit)
	}
	if len(data) > ci.MaxImageFileBytes {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %s is %d bytes, limit %d", repoName, imagePath, ref, imagePath, len(data), ci.MaxImageFileBytes)
	}
	return ci.ImageResolution{Content: string(data), Commit: commit}, nil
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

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

// ResolveLibrary reads a public library repository's pinned .vole/ tree using
// the instance behind remote. SSH remotes ask the server verb, which only reads
// public source repositories; a local-path remote reads the sibling bare
// repository directly, which is useful for offline checks and tests.
func ResolveLibrary(gitDir, remote, repoName, commit string) ([]ci.LibraryFile, error) {
	if remote == "" {
		remote = "origin"
	}
	if err := ci.ValidateJobDefinitionRepo(repoName); err != nil {
		return nil, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, commit, err)
	}
	if err := ci.ValidateImageRef(commit); err != nil {
		return nil, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, commit, err)
	}
	target, err := RemoteURL(gitDir, remote)
	if err != nil {
		return nil, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, commit, err)
	}
	if host, port, _, err := ParseSSHRemote(target); err == nil {
		command := jobDefinitionLibraryCommand(repoName, commit)
		out, err := RunSSH(host, port, command)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, commit, err)
		}
		var files []ci.LibraryFile
		if err := json.Unmarshal([]byte(out), &files); err != nil {
			return nil, fmt.Errorf("cannot resolve library %s@%s: the instance answered with an unreadable library: %w", repoName, commit, err)
		}
		if _, err := ci.ValidateLibraryFiles(files); err != nil {
			return nil, fmt.Errorf("cannot resolve library %s@%s: invalid library: %w", repoName, commit, err)
		}
		return files, nil
	}
	localPath := target
	if strings.HasPrefix(target, "file://") {
		u, err := url.Parse(target)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, commit, err)
		}
		localPath = filepath.FromSlash(normalizeFileURLPath(u.Path, runtime.GOOS))
	} else if strings.Contains(target, "://") {
		return nil, fmt.Errorf("cannot resolve library %s@%s: remote %q is not an SSH or local repository", repoName, commit, target)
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
	resolved, err := g.RevParseFull(commit)
	if err != nil || resolved != commit {
		return nil, fmt.Errorf("cannot resolve library %s@%s: commit %s does not exist in repository %q", repoName, commit, commit, repoName)
	}
	files, err := ci.ReadLibraryTree(g, commit)
	if err != nil {
		return nil, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, commit, err)
	}
	if _, err := ci.ValidateLibraryFiles(files); err != nil {
		return nil, fmt.Errorf("cannot resolve library %s@%s: invalid library: %w", repoName, commit, err)
	}
	return files, nil
}

// jobDefinitionLibraryCommand builds the SSH verb that resolves a pinned library.
// New clients keep sending the pre-rename verb so they still work against an
// older instance; the current server accepts both spellings.
func jobDefinitionLibraryCommand(repoName, commit string) string {
	return "vole-workflow-library " + quoteSSHArg(repoName+".git") + " " + quoteSSHArg(commit)
}

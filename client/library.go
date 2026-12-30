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
// the instance behind remote. It keeps the files-only form for callers that do
// not need the resolved commit; queue paths use ResolveLibraryPin.
func ResolveLibrary(gitDir, remote, repoName, commit string) ([]ci.LibraryFile, error) {
	res, err := ResolveLibraryPin(gitDir, remote, repoName, commit)
	return res.Files, err
}

// ResolveLibraryPin reads a public library repository's .vole/ tree and reports
// the exact commit it was read from. A mutable branch/tag ref is resolved once by
// the instance or local sibling repository.
func ResolveLibraryPin(gitDir, remote, repoName, ref string) (ci.LibraryResolution, error) {
	if remote == "" {
		remote = "origin"
	}
	if err := ci.ValidateJobDefinitionRepo(repoName); err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, ref, err)
	}
	parsed, err := ci.ParsePinRef(ref)
	if err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, ref, err)
	}
	target, err := RemoteURL(gitDir, remote)
	if err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, ref, err)
	}
	if host, port, _, err := ParseSSHRemote(target); err == nil {
		if parsed.IsCommit() {
			command := jobDefinitionLibraryCommand(repoName, ref)
			out, err := RunSSH(host, port, command)
			if err != nil {
				return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, ref, err)
			}
			var files []ci.LibraryFile
			if err := json.Unmarshal([]byte(out), &files); err != nil {
				return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: the instance answered with an unreadable library: %w", repoName, ref, err)
			}
			if _, err := ci.ValidateLibraryFiles(files); err != nil {
				return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: invalid library: %w", repoName, ref, err)
			}
			return ci.LibraryResolution{Files: files, Commit: ref}, nil
		}
		command := "vole-workflow-library-pinned " + quoteSSHArg(repoName+".git") + " " + quoteSSHArg(ref)
		out, err := RunSSH(host, port, command)
		if err != nil {
			return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, ref, err)
		}
		var res ci.LibraryResolution
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: the instance answered with an unreadable library: %w", repoName, ref, err)
		}
		if err := ci.ValidatePinnedImageRef(res.Commit); err != nil {
			return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: the instance returned an invalid commit: %w", repoName, ref, err)
		}
		if _, err := ci.ValidateLibraryFiles(res.Files); err != nil {
			return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: invalid library: %w", repoName, ref, err)
		}
		return res, nil
	}
	localPath := target
	if strings.HasPrefix(target, "file://") {
		u, err := url.Parse(target)
		if err != nil {
			return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, ref, err)
		}
		localPath = filepath.FromSlash(normalizeFileURLPath(u.Path, runtime.GOOS))
	} else if strings.Contains(target, "://") {
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: remote %q is not an SSH or local repository", repoName, ref, target)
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
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w in repository %q", repoName, ref, err, repoName)
	}
	files, err := ci.ReadLibraryTree(g, commit)
	if err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %w", repoName, commit, err)
	}
	if _, err := ci.ValidateLibraryFiles(files); err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: invalid library: %w", repoName, commit, err)
	}
	return ci.LibraryResolution{Files: files, Commit: commit}, nil
}

// jobDefinitionLibraryCommand builds the SSH verb that resolves a pinned library.
// New clients keep sending the pre-rename verb so they still work against an
// older instance; the current server accepts both spellings.
func jobDefinitionLibraryCommand(repoName, commit string) string {
	return "vole-workflow-library " + quoteSSHArg(repoName+".git") + " " + quoteSSHArg(commit)
}

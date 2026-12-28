// Package client implements the client side of talking to a Vole instance.
//
// It owns the parts of the CLI that are not about parsing arguments or printing:
// the clone's metadata branch, the SSH verbs that read the roster and ask who a
// key belongs to, the object-transfer protocol, and publishing a site snapshot.
// Tools that extend Vole can use this package instead of shelling out to the
// vole binary.
package client

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// CurrentGitDir is the clone the command is working in.
func CurrentGitDir() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return "", fmt.Errorf("not inside a git repository")
	}
	return strings.TrimSpace(string(out)), nil
}

// GitDirOf asks a checkout where its git directory is, so a caller can commit
// into it without changing directory.
func GitDirOf(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return "", fmt.Errorf("%s is not a git checkout", dir)
	}
	return strings.TrimSpace(string(out)), nil
}

// GitOut runs one git command in dir and returns its stdout.
func GitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

// IsRemoteURL reports whether a remote argument is a location rather than a name.
func IsRemoteURL(s string) bool {
	return strings.Contains(s, "://") || strings.HasPrefix(s, "git@") || windowsDrivePath(s)
}

// HasRemote reports whether the clone has a remote with this name.
func HasRemote(gitDir, name string) bool {
	cmd := exec.Command("git", "config", "--get", "remote."+name+".url")
	cmd.Dir = gitDir
	return cmd.Run() == nil
}

// RemoteURL reads the URL a metadata push would go to. A URL is a remote in its
// own right, which is what lets a CI runner or a fresh repository push without
// configuring a named remote.
func RemoteURL(gitDir, remote string) (string, error) {
	if IsRemoteURL(remote) {
		return remote, nil
	}
	out, err := GitOut(gitDir, "remote", "get-url", remote)
	if err != nil {
		return "", fmt.Errorf("no remote named %q; pass --remote or add one", remote)
	}
	u := strings.TrimSpace(out)
	if u == "" {
		return "", fmt.Errorf("remote %q has no URL", remote)
	}
	return u, nil
}

// LSRemote asks a URL or a remote name where a ref points, or "" when it is gone.
// A clone is a cache — after an unpublish the local branch survives — so callers
// that need the live state ask the server rather than the checkout.
func LSRemote(gitDir, remote, ref string) (string, error) {
	cmd := exec.Command("git", "ls-remote", "--quiet", remote, ref)
	cmd.Dir = gitDir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ask %s about %s: %w: %s", remote, ref, err, strings.TrimSpace(stderr.String()))
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == ref {
			return f[0], nil
		}
	}
	return "", nil
}

// DefaultAuthor prefers an explicit vole.author, then git's user.name, then
// $USER. Vole usernames are lowercase ASCII, so the result is normalised to that.
func DefaultAuthor(gitDir string) string {
	for _, key := range []string{"vole.author", "user.name"} {
		out, err := GitOut(gitDir, "config", "--get", key)
		if err == nil {
			if s := SanitizeAuthor(out); s != "" {
				return s
			}
		}
	}
	return SanitizeAuthor(os.Getenv("USER"))
}

// SanitizeAuthor turns a person's name from git config into the shape of a Vole
// account name.
func SanitizeAuthor(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

// RepoURL builds the SSH URL for one repository from an instance base URL, so an
// upload lands where the job's push would. The base is the instance's address,
// which need not name a repository itself.
//
// The user is kept. It used to be dropped because Vole's own SSH listener
// authenticates the key and ignores the name the client asked for, so `ssh://host`
// and `ssh://git@host` were the same thing. Behind sshd they are not: the name
// selects the operating-system account, and a job checkout without it asks for an
// account that cannot exist.
func RepoURL(remote, repo string) (string, error) {
	u, err := url.Parse(remote)
	if err != nil {
		return "", err
	}
	if u.Scheme != "ssh" || u.Host == "" {
		return "", fmt.Errorf("%q is not an ssh URL (expected ssh://user@host:port)", remote)
	}
	user := ""
	if u.User != nil {
		// The name only: a password has no meaning over SSH and must not be copied
		// into a URL this builds.
		user = u.User.Username() + "@"
	}
	return fmt.Sprintf("%s://%s%s/%s.git", u.Scheme, user, u.Host, repo), nil
}

// RepoNameFromPath is the repository a remote path names: /demo.git -> demo.
func RepoNameFromPath(path string) string {
	name := strings.TrimSuffix(strings.TrimPrefix(path, "/"), ".git")
	if i := strings.IndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	return name
}

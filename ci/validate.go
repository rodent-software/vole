package ci

// Validation shared by the push-time workflow checks and the runner.
//
// The server validates a workflow when it is pushed, and then sends the runner a
// job. The runner is the party that acts on that job, and the channel is the trust
// boundary, so it re-checks the fields it is about to build from rather than
// trusting that the two sides agree. Sharing the checks is what stops the two
// copies from drifting apart.

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"rodent.software/vole/internal/artifactpath"
)

// MaxSecretBytes is the most one secret may hold. It is the kernel's
// MAX_ARG_STRLEN — 32 pages — which is the limit on a single string in a process's
// environment. The limit is stated for the whole NAME=value pair, so a longer name
// leaves less room for the value.
const MaxSecretBytes = 32 * 4096

// ValidateSecretName reports why name cannot be a secret. A secret's name is also
// the variable a step reads it as, so it follows an environment variable's rule
// with the case made explicit: one spelling, so a workflow that declares
// deploy_key does not silently never match DEPLOY_KEY.
func ValidateSecretName(name string) error {
	switch {
	case name == "":
		return errors.New("a secret needs a name")
	case len(name) > 64:
		return fmt.Errorf("%q is %d bytes; a secret name is at most 64", name, len(name))
	case !secretNameRE.MatchString(name):
		return fmt.Errorf("%q is not a secret name (upper-case letters, digits and _, starting with a letter)", name)
	}
	return nil
}

// ReservedEnvName reports whether the runner sets a variable with this name
// itself. A secret cannot replace one: the value would be sourced after the
// runner's own, and the step would see a CI flag or a home directory the runner
// never chose.
func ReservedEnvName(name string) bool { return reservedEnv[name] }

// ValidObjectID reports whether s is a git object id: 40 hexadecimal characters in
// a SHA-1 repository, 64 in a SHA-256 one.
func ValidObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ValidRef reports whether ref is a full branch or tag name. The runner only ever
// checks out these two namespaces, and every component is a plain path segment:
// no empty or dot components, no characters git refuses, no control characters.
func ValidRef(ref string) bool {
	var name string
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		name = strings.TrimPrefix(ref, "refs/heads/")
	case strings.HasPrefix(ref, "refs/tags/"):
		name = strings.TrimPrefix(ref, "refs/tags/")
	case strings.HasPrefix(ref, "refs/vole/candidates/"):
		// A combined result is a server-published commit a runner is asked to
		// build before it lands. It is not a branch or a tag, but it is a ref the
		// server owns and the runner must fetch by id.
		name = strings.TrimPrefix(ref, "refs/vole/candidates/")
	default:
		return false
	}
	return ValidRefName(name)
}

// ValidRefName reports whether name is a valid branch or tag name without the
// namespace prefix. It is deliberately stricter than "git will take it": a name
// that a workflow, a lease and a record can all agree on is short and plain.
func ValidRefName(name string) bool {
	if name == "" || len(name) > 255 {
		return false
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock") {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "//") ||
		strings.Contains(name, "@{") || strings.Contains(name, "\\") {
		return false
	}
	for _, r := range name {
		switch r {
		case ' ', '~', '^', ':', '?', '*', '[', '\x7f':
			return false
		}
		if r < 0x20 {
			return false
		}
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// ValidEnvName reports whether name is a variable name an environment entry may
// use. Values, not names, are what an image or a workflow spends; the name has to
// be one a shell and a guest both accept.
func ValidEnvName(name string) bool { return envNameRE.MatchString(name) }

// ValidateArtifactPath reports why p is not a usable artifact declaration. A
// declaration is relative to the checkout, may name a file, a directory, or a
// glob, and cannot climb out of the tree; the runner expands it, so this is the
// check that decides what it is allowed to expand.
func ValidateArtifactPath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("path is required (a glob relative to the checkout, e.g. dist/*)")
	case len(p) > MaxArtifactPathBytes:
		return fmt.Errorf("path is %d bytes, limit %d", len(p), MaxArtifactPathBytes)
	case p == ".":
		return fmt.Errorf("%q is the checkout root; name the directory that holds the outputs", p)
	case strings.HasPrefix(p, "/") || filepath.IsAbs(p):
		return fmt.Errorf("%q must be relative to the checkout", p)
	case strings.Contains("/"+p+"/", "/../") || p == "..":
		return fmt.Errorf("%q climbs out of the checkout", p)
	case strings.HasSuffix(p, "/"):
		return fmt.Errorf("%q has a trailing slash; write the directory as %s", p, strings.TrimSuffix(p, "/"))
	case strings.Contains(p, "**"):
		return fmt.Errorf("%q uses **, which does not mean what it does elsewhere; use %s*",
			p, strings.SplitN(p, "**", 2)[0])
	}
	if _, err := path.Match(p, "probe"); err != nil {
		return fmt.Errorf("%q is not a glob", p)
	}
	return nil
}

// ValidateArtifactName checks a named artifact set's name. The name is an
// identifier shared by producer and consumer workflows, so it uses the same small
// lowercase rule as labels and image names.
func ValidateArtifactName(name string) error {
	if name == "" {
		return fmt.Errorf("name is required")
	}
	if !artifactNameRE.MatchString(name) {
		return fmt.Errorf("%q is not an artifact name (1-64 characters: lowercase letters, digits, '.', '_' and '-', starting with a letter or digit)", name)
	}
	return nil
}

// ValidateArtifactNameValid reports whether name can be an artifact name.
func ValidArtifactName(name string) bool { return artifactNameRE.MatchString(name) }

// ValidateJobID checks a job identifier, shared by needs, inputs and workflow-run
// triggers.
func ValidateJobID(id string) error {
	if !jobIDRE.MatchString(id) {
		return fmt.Errorf("%q is not a job name (1-32 characters: lowercase letters, digits, - and _, starting with a letter)", id)
	}
	return nil
}

// ValidateInputPath checks where a job materializes an input artifact. The path is
// relative to the checkout, cannot climb out, and names a destination rather than
// a glob.
func ValidateInputPath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("path is required (a destination relative to the checkout, e.g. dist)")
	case strings.ContainsAny(p, "*?["):
		return fmt.Errorf("%q is a glob; an input path is one destination", p)
	}
	if err := artifactpath.Valid(p); err != nil {
		return err
	}
	return nil
}

// ValidatePagesPath reports why p is not a usable site directory. A site is one
// directory inside the checkout: no glob, no absolute path, no climb out.
func ValidatePagesPath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("a directory is required, e.g. site/ or dist")
	case len(p) > MaxArtifactPathBytes:
		return fmt.Errorf("path is %d bytes, limit %d", len(p), MaxArtifactPathBytes)
	case strings.HasPrefix(p, "/") || filepath.IsAbs(p):
		return fmt.Errorf("%q must be relative to the checkout", p)
	case strings.Contains("/"+p+"/", "/../") || p == "..":
		return fmt.Errorf("%q climbs out of the checkout", p)
	case strings.ContainsAny(p, "*?["):
		return fmt.Errorf("%q is a glob; a site is one directory, not a set of them", p)
	case strings.ContainsAny(p, "\x00\r\n:"):
		return fmt.Errorf("%q contains a character the runtime cannot take", p)
	}
	return nil
}

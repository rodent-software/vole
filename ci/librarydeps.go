package ci

// Library dependency declarations.
//
// A consumer repository declares which library repositories may propose pin
// updates in it, and which exact files those updates may touch, in
// .vole/dependencies.yaml on its base branch:
//
//	version: 1
//	libraries:
//	  - repo: lemming
//	    paths:
//	      - .vole/workflows/agent.yaml
//
// The declaration is ordinary repository content, so reviewing and landing a
// change to it is the explicit grant and revoking it is removing the entry. The
// server reads it from the consumer's default branch, never from the proposed
// branch, so an unmerged change cannot add its own permission.

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// DependenciesPath is the consumer-side declaration file.
	DependenciesPath = ".vole/dependencies.yaml"
	// MaxDependencyLibraries bounds one declaration file. Two repositories with
	// dozens of related libraries are possible; hundreds are a policy dump.
	MaxDependencyLibraries = 32
	// MaxDependencyPaths bounds all paths across a declaration file. The listed
	// files are individual pins, not a directory allowlist.
	MaxDependencyPaths = 64
)

// LibraryDependency is one library and the exact consumer paths it may update.
type LibraryDependency struct {
	Repo  string
	Paths []string
}

// Dependencies is a validated .vole/dependencies.yaml document.
type Dependencies struct {
	Version   int
	Libraries []LibraryDependency
}

// Allows reports whether the declaration grants library access to path.
func (d *Dependencies) Allows(library, path string) bool {
	if d == nil {
		return false
	}
	for _, dep := range d.Libraries {
		if dep.Repo != library {
			continue
		}
		for _, p := range dep.Paths {
			if p == path {
				return true
			}
		}
	}
	return false
}

// PathsFor returns the declared paths for one library, sorted and de-duplicated.
func (d *Dependencies) PathsFor(library string) []string {
	if d == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, dep := range d.Libraries {
		if dep.Repo != library {
			continue
		}
		for _, p := range dep.Paths {
			if seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

type rawLibraryDependencies struct {
	Version    int
	VersionSet bool
	Libraries  []rawLibraryDependency
}

type rawLibraryDependency struct {
	Repo  string
	Paths []string
}

func (d *rawLibraryDependency) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("each library entry must be a mapping with repo and paths")
	}
	seen := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		if seen[key] {
			return fmt.Errorf("field %s is specified more than once", key)
		}
		seen[key] = true
		value := node.Content[i+1]
		switch key {
		case "repo":
			if err := value.Decode(&d.Repo); err != nil {
				return fmt.Errorf("repo: %w", err)
			}
		case "paths":
			if err := value.Decode(&d.Paths); err != nil {
				return fmt.Errorf("paths: %w", err)
			}
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	if !seen["repo"] {
		return fmt.Errorf("repo is required")
	}
	if !seen["paths"] {
		return fmt.Errorf("paths is required")
	}
	return nil
}

func (d *rawLibraryDependencies) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expects a mapping with version and libraries")
	}
	seen := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		if seen[key] {
			return fmt.Errorf("field %s is specified more than once", key)
		}
		seen[key] = true
		value := node.Content[i+1]
		switch key {
		case "version":
			if err := value.Decode(&d.Version); err != nil {
				return fmt.Errorf("version: %w", err)
			}
		case "libraries":
			if err := value.Decode(&d.Libraries); err != nil {
				return fmt.Errorf("libraries: %w", err)
			}
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	if !seen["version"] {
		return fmt.Errorf("version is required (currently 1)")
	}
	if !seen["libraries"] {
		return fmt.Errorf("libraries is required")
	}
	return nil
}

// ParseDependencies validates one consumer declaration. Problems carry the file
// name so a push, queue, or command refusal says where to fix it.
func ParseDependencies(file, content string) (*Dependencies, []string) {
	bad := func(format string, args ...any) []string {
		return []string{fmt.Sprintf("%s: %s", file, fmt.Sprintf(format, args...))}
	}
	if len(content) > MaxFileBytes {
		return nil, bad("file is %d bytes, limit %d", len(content), MaxFileBytes)
	}
	var raw rawLibraryDependencies
	dec := yaml.NewDecoder(strings.NewReader(content))
	if err := dec.Decode(&raw); err != nil {
		if err.Error() == "EOF" {
			return nil, bad("file is empty")
		}
		return nil, bad("%s", tidyYAMLError(err))
	}
	if raw.Version != 1 {
		return nil, bad("version %d is not supported; use version 1", raw.Version)
	}
	if len(raw.Libraries) > MaxDependencyLibraries {
		return nil, bad("%d libraries exceeds limit %d", len(raw.Libraries), MaxDependencyLibraries)
	}
	out := &Dependencies{Version: raw.Version}
	seenRepos := map[string]bool{}
	totalPaths := 0
	for i, lib := range raw.Libraries {
		repo := strings.TrimSpace(lib.Repo)
		if err := ValidateJobDefinitionRepo(repo); err != nil {
			return nil, bad("libraries[%d].repo: %v", i, err)
		}
		if seenRepos[repo] {
			return nil, bad("library %q is listed more than once", repo)
		}
		seenRepos[repo] = true
		if len(lib.Paths) == 0 {
			return nil, bad("library %q must declare at least one path", repo)
		}
		dep := LibraryDependency{Repo: repo}
		seenForLibrary := map[string]bool{}
		for _, p := range lib.Paths {
			p = strings.TrimSpace(p)
			if err := ValidateLibraryPath(p); err != nil {
				return nil, bad("library %q path: %v", repo, err)
			}
			if seenForLibrary[p] {
				continue
			}
			seenForLibrary[p] = true
			totalPaths++
			if totalPaths > MaxDependencyPaths {
				return nil, bad("more than %d declared paths", MaxDependencyPaths)
			}
			dep.Paths = append(dep.Paths, p)
		}
		out.Libraries = append(out.Libraries, dep)
	}
	return out, nil
}

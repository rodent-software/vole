package ci

// Moving shared job definition pins in a consumer file.
//
// v1 updates only uses: pins of the form
// <library>/.vole/jobs/<file>.yaml@<40-char-sha> in a declared consumer path.
// The server validates the rest of the consumer tree with ValidateTree after the
// textual update, so a malformed workflow or definition still cannot be proposed.
// Cross-repository image pins and YAML-structural rewrites are deliberately a
// follow-up: a narrow replacement is easy to review and cannot alter any field
// other than the pinned commit.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

func pinBoundaryByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '.' || c == '_' || c == '-' || c == '/'
}

// UpdateLibraryJobPins replaces every <library>/.vole/jobs/<file>.yaml@<sha> pin
// in content with the same path at newRef. It returns the updated bytes, the
// definition paths it saw, the old commits it replaced, and whether any byte
// changed. A file with no such pin is refused rather than silently unchanged.
func UpdateLibraryJobPins(library, newRef string, content []byte) (updated []byte, paths []string, oldRefs []string, changed bool, err error) {
	if err := ValidateJobDefinitionRepo(library); err != nil {
		return nil, nil, nil, false, err
	}
	if err := ValidateImageRef(newRef); err != nil {
		return nil, nil, nil, false, err
	}
	pattern := regexp.MustCompile(regexp.QuoteMeta(library) +
		`/(\.vole/jobs/[A-Za-z0-9][A-Za-z0-9._-]*\.ya?ml)@([0-9a-f]{40})`)
	matches := pattern.FindAllSubmatchIndex(content, -1)
	pathSet := map[string]bool{}
	refSet := map[string]bool{}
	var out strings.Builder
	out.Grow(len(content))
	last := 0
	for _, m := range matches {
		// Do not match inside a longer repository/path token such as
		// otherlemming/... or a pin path followed by more identifier bytes.
		if m[0] > 0 && pinBoundaryByte(content[m[0]-1]) {
			continue
		}
		if m[1] < len(content) && pinBoundaryByte(content[m[1]]) {
			continue
		}
		pinPath := string(content[m[2]:m[3]])
		oldRef := string(content[m[4]:m[5]])
		if err := ValidateJobDefinitionPath(pinPath); err != nil {
			return nil, nil, nil, false, err
		}
		pathSet[pinPath] = true
		refSet[oldRef] = true
		if oldRef != newRef {
			changed = true
		}
		out.Write(content[last:m[0]])
		out.WriteString(library)
		out.WriteByte('/')
		out.WriteString(pinPath)
		out.WriteByte('@')
		out.WriteString(newRef)
		last = m[1]
	}
	if len(pathSet) == 0 {
		return nil, nil, nil, false, fmt.Errorf("no %s/.vole/jobs pin was found in the file", library)
	}
	out.Write(content[last:])
	for p := range pathSet {
		paths = append(paths, p)
	}
	for r := range refSet {
		oldRefs = append(oldRefs, r)
	}
	sort.Strings(paths)
	sort.Strings(oldRefs)
	return []byte(out.String()), paths, oldRefs, changed, nil
}

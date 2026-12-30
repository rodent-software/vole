package ci

// Moving shared job definition pins in a consumer file.
//
// v1 updates only uses: pins of the form
// <library>/.vole/jobs/<file>.yaml@<40-char-sha> in jobs.<id>.uses scalar
// values of a declared consumer path. Comments, run scripts, with: values and
// every other YAML field are left byte-for-byte alone. The server validates the
// rest of the consumer tree with ValidateTree after the update, so a malformed
// workflow or definition still cannot be proposed. Cross-repository image pins
// and YAML-structural rewrites of other fields are deliberately a follow-up: a
// narrow replacement is easy to review and cannot alter anything other than the
// pinned commit.
//
// The YAML is parsed only to locate the uses scalars, and the original bytes
// are spliced at those scalar positions so unrelated formatting and comments in
// the file survive unchanged.

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

func pinBoundaryByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '.' || c == '_' || c == '-' || c == '/'
}

func libraryPinPattern(library string) *regexp.Regexp {
	// The definition filename rule matches ValidateJobDefinitionPath: any
	// non-empty portable name ending in .yaml or .yml, including names that
	// begin with '_', '-' or '.'.
	return regexp.MustCompile(regexp.QuoteMeta(library) +
		`/(\.vole/jobs/[A-Za-z0-9._-]+\.ya?ml)@([0-9a-f]{40})`)
}

// UpdateLibraryJobPins replaces every <library>/.vole/jobs/<file>.yaml@<sha> pin
// in the jobs.<id>.uses fields of content with the same path at newRef. It
// returns the updated bytes, the definition paths it saw, the old commits it
// replaced, and whether any byte changed. A file with no such pin is refused
// rather than silently unchanged.
func UpdateLibraryJobPins(library, newRef string, content []byte) (updated []byte, paths []string, oldRefs []string, changed bool, err error) {
	if err := ValidateJobDefinitionRepo(library); err != nil {
		return nil, nil, nil, false, err
	}
	if err := ValidateImageRef(newRef); err != nil {
		return nil, nil, nil, false, err
	}
	var root yaml.Node
	if uerr := yaml.Unmarshal(content, &root); uerr != nil {
		return nil, nil, nil, false, fmt.Errorf("cannot parse YAML: %s", tidyYAMLError(uerr))
	}
	pattern := libraryPinPattern(library)
	pathSet := map[string]bool{}
	refSet := map[string]bool{}
	type replacement struct {
		start, end int
		text       string
	}
	var reps []replacement
	if len(root.Content) > 0 {
		doc := root.Content[0]
		if doc != nil && doc.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(doc.Content); i += 2 {
				if doc.Content[i].Value != "jobs" {
					continue
				}
				jobs := doc.Content[i+1]
				if jobs == nil || jobs.Kind != yaml.MappingNode {
					continue
				}
				for j := 0; j+1 < len(jobs.Content); j += 2 {
					job := jobs.Content[j+1]
					if job == nil || job.Kind != yaml.MappingNode {
						continue
					}
					for k := 0; k+1 < len(job.Content); k += 2 {
						if job.Content[k].Value != "uses" {
							continue
						}
						uses := job.Content[k+1]
						if uses == nil {
							continue
						}
						if uses.Kind == yaml.AliasNode {
							if uses.Alias != nil && uses.Alias.Kind == yaml.ScalarNode && pattern.MatchString(uses.Alias.Value) {
								return nil, nil, nil, false, fmt.Errorf("a uses pin is written as a YAML alias; write it literally so it can be updated safely")
							}
							continue
						}
						if uses.Kind != yaml.ScalarNode {
							continue
						}
						newValue, matched, scalarChanged, rerr := replacePinsInScalar(pattern, library, newRef, uses.Value, pathSet, refSet)
						if rerr != nil {
							return nil, nil, nil, false, rerr
						}
						if !matched || !scalarChanged {
							continue
						}
						start, end, style, serr := yamlScalarSpan(content, uses)
						if serr != nil {
							return nil, nil, nil, false, serr
						}
						text, rerr := renderYAMLScalar(newValue, style)
						if rerr != nil {
							return nil, nil, nil, false, rerr
						}
						reps = append(reps, replacement{start: start, end: end, text: text})
						changed = true
					}
				}
			}
		}
	}
	if len(pathSet) == 0 {
		return nil, nil, nil, false, fmt.Errorf("no %s/.vole/jobs pin was found in a jobs uses field", library)
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].start < reps[j].start })
	var out bytes.Buffer
	out.Grow(len(content))
	last := 0
	for _, r := range reps {
		if r.start < last || r.end < r.start || r.end > len(content) {
			return nil, nil, nil, false, fmt.Errorf("overlapping or out-of-range YAML replacements")
		}
		out.Write(content[last:r.start])
		out.WriteString(r.text)
		last = r.end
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
	return out.Bytes(), paths, oldRefs, changed, nil
}

func replacePinsInScalar(pattern *regexp.Regexp, library, newRef, value string, pathSet, refSet map[string]bool) (string, bool, bool, error) {
	matches := pattern.FindAllStringSubmatchIndex(value, -1)
	matched := false
	changed := false
	var out strings.Builder
	out.Grow(len(value))
	last := 0
	for _, m := range matches {
		// Do not match inside a longer repository/path token such as
		// otherlemming/... or a pin path followed by more identifier bytes.
		if m[0] > 0 && pinBoundaryByte(value[m[0]-1]) {
			continue
		}
		if m[1] < len(value) && pinBoundaryByte(value[m[1]]) {
			continue
		}
		pinPath := value[m[2]:m[3]]
		oldRef := value[m[4]:m[5]]
		if err := ValidateJobDefinitionPath(pinPath); err != nil {
			return "", false, false, err
		}
		matched = true
		pathSet[pinPath] = true
		refSet[oldRef] = true
		if oldRef != newRef {
			changed = true
		}
		out.WriteString(value[last:m[0]])
		out.WriteString(library)
		out.WriteByte('/')
		out.WriteString(pinPath)
		out.WriteByte('@')
		out.WriteString(newRef)
		last = m[1]
	}
	if !matched {
		return value, false, false, nil
	}
	out.WriteString(value[last:])
	return out.String(), true, changed, nil
}

// yamlScalarSpan locates the source bytes of a scalar node so only that value
// is replaced. Tags and anchors can precede the value on the same line, so the
// value or its opening quote is found from the node position within the line.
func yamlScalarSpan(content []byte, node *yaml.Node) (start, end int, style yaml.Style, err error) {
	lineStart, lineEnd, ok := yamlLineBounds(content, node.Line)
	if !ok {
		return 0, 0, 0, fmt.Errorf("cannot locate YAML scalar at line %d column %d", node.Line, node.Column)
	}
	pos, ok := yamlLineColumnOffset(content, lineStart, lineEnd, node.Column)
	if !ok {
		return 0, 0, 0, fmt.Errorf("cannot locate YAML scalar at line %d column %d", node.Line, node.Column)
	}
	line := content[pos:lineEnd]
	style = node.Style
	switch {
	case style&yaml.DoubleQuotedStyle != 0:
		i := bytes.IndexByte(line, '"')
		if i < 0 {
			return 0, 0, 0, fmt.Errorf("cannot locate the quoted uses pin at line %d", node.Line)
		}
		q := pos + i
		j := q + 1
		for j < lineEnd {
			if content[j] == '\\' {
				j += 2
				continue
			}
			if content[j] == '"' {
				return q, j + 1, style, nil
			}
			j++
		}
		return 0, 0, 0, fmt.Errorf("unterminated double-quoted uses pin at line %d", node.Line)

	case style&yaml.SingleQuotedStyle != 0:
		i := bytes.IndexByte(line, '\'')
		if i < 0 {
			return 0, 0, 0, fmt.Errorf("cannot locate the quoted uses pin at line %d", node.Line)
		}
		q := pos + i
		j := q + 1
		for j < lineEnd {
			if content[j] == '\'' {
				if j+1 < lineEnd && content[j+1] == '\'' {
					j += 2
					continue
				}
				return q, j + 1, style, nil
			}
			j++
		}
		return 0, 0, 0, fmt.Errorf("unterminated single-quoted uses pin at line %d", node.Line)

	case style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return 0, 0, 0, fmt.Errorf("a uses pin written as a block scalar is not supported; write it as a plain or quoted scalar")

	default:
		old := []byte(node.Value)
		i := bytes.Index(line, old)
		if i < 0 {
			return 0, 0, 0, fmt.Errorf("cannot locate the YAML uses scalar at line %d", node.Line)
		}
		return pos + i, pos + i + len(old), style, nil
	}
}

func renderYAMLScalar(value string, style yaml.Style) (string, error) {
	switch {
	case style&yaml.DoubleQuotedStyle != 0:
		return `"` + value + `"`, nil
	case style&yaml.SingleQuotedStyle != 0:
		return "'" + value + "'", nil
	case style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return "", fmt.Errorf("a uses pin written as a block scalar is not supported; write it as a plain or quoted scalar")
	default:
		return value, nil
	}
}

func yamlLineBounds(content []byte, line int) (start, end int, ok bool) {
	if line < 1 {
		return 0, 0, false
	}
	start = 0
	for l := 1; l < line; l++ {
		i := bytes.IndexByte(content[start:], '\n')
		if i < 0 {
			return 0, 0, false
		}
		start += i + 1
	}
	if start > len(content) {
		return 0, 0, false
	}
	end = len(content)
	if i := bytes.IndexByte(content[start:], '\n'); i >= 0 {
		end = start + i
	}
	return start, end, true
}

func yamlLineColumnOffset(content []byte, lineStart, lineEnd, col int) (int, bool) {
	if col < 1 {
		return 0, false
	}
	line := content[lineStart:lineEnd]
	seen := 1
	for i, r := range string(line) {
		if seen == col {
			return lineStart + i, true
		}
		// i is the byte offset of rune r; advance seen once per rune.
		_ = r
		seen++
	}
	if seen == col {
		return lineEnd, true
	}
	return 0, false
}

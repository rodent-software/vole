// Package artifactpath is the path rule shared by release attachments and run
// outputs. Both are slash-separated paths relative to a root: a flat file is one
// segment, and a package layout is a small tree.
//
// The rule is one place because the pointer writer, the metadata validator, the
// runner's artifact report, and the download routes must agree. A path that one
// layer accepts and another refuses is a release that cannot be published, or a
// link that cannot be served.
package artifactpath

import (
	"fmt"
	"strings"
)

const (
	// MaxSegment is the old flat-name bound. A segment is a filename.
	MaxSegment = 200
	// MaxDepth keeps a pathological tree from turning one release into thousands
	// of metadata paths.
	MaxDepth = 32
	// MaxPath bounds the whole slash-separated path.
	MaxPath = 1024
)

// Valid checks one artifact path. Empty segments, '.' and '..', backslashes, NUL,
// and control characters are refused. A leading or trailing slash is an empty
// segment, so it is refused the same way.
func Valid(path string) error {
	if path == "" {
		return fmt.Errorf("an artifact needs a path")
	}
	if len(path) > MaxPath {
		return fmt.Errorf("artifact path is %d bytes, limit %d", len(path), MaxPath)
	}
	if strings.ContainsAny(path, "\\\x00\n\r\t") {
		return fmt.Errorf("artifact path %q contains a backslash or control character", path)
	}
	segments := strings.Split(path, "/")
	if len(segments) > MaxDepth {
		return fmt.Errorf("artifact path has %d segments, limit %d", len(segments), MaxDepth)
	}
	for _, segment := range segments {
		switch {
		case segment == "":
			return fmt.Errorf("artifact path %q has an empty segment", path)
		case segment == "." || segment == "..":
			return fmt.Errorf("artifact path %q must not contain %q", path, segment)
		case len(segment) > MaxSegment:
			return fmt.Errorf("artifact path segment is %d bytes, limit %d", len(segment), MaxSegment)
		}
	}
	return nil
}

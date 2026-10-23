package gitx

// Archive streams a tar of a revision. A release tarball is generated this way
// rather than stored: `git archive` output is a pure function of the revision
// (entry mtimes come from the commit), so caching it would be an optimisation
// that cannot serve stale bytes, and skipping the store means a tarball cannot
// drift from the tag it claims to be. Measured at 54 ms tar / 221 ms tar.gz for
// a real repository — see docs/spikes/archive-streaming.

import (
	"bytes"
	"fmt"
	"io"
	"strings"
)

// Archive writes `git archive --format=<format> <rev>` to w. prefix, when set,
// is prepended to every path so extraction creates one directory instead of
// scattering the tree into the current one.
//
// The caller owns the response: bytes are written as git produces them, so a
// failure part-way is a truncated download, not an error this can report.
func (r *Repo) Archive(w io.Writer, rev, format, prefix string) error {
	args := []string{"archive", "--format=" + format}
	if prefix != "" {
		args = append(args, "--prefix="+prefix)
	}
	args = append(args, rev)
	cmd := r.command(args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	cmd.Stdout = w
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("archive %s: %w: %s", rev, err, strings.TrimSpace(errb.String()))
	}
	return nil
}

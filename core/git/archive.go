package git

// Archive streams a tar of a revision. A release tarball is generated this way
// rather than stored: `git archive` output is a pure function of the revision
// (entry mtimes come from the commit), so caching it would be an optimisation
// that cannot serve stale bytes, and skipping the store means a tarball cannot
// drift from the tag it claims to be. Measured at 54 ms tar / 221 ms tar.gz for
// a real repository.
//
// A bare repository has no filter.lfs.smudge configured — and should not, since
// that would make serving a tarball depend on the git-lfs binary and on the
// server fetching from itself. So `git archive` copies LFS pointer files
// verbatim. ArchiveResolvingLFS rewrites the tar stream and replaces each
// pointer with the bytes its object names, which is what a game project's source
// archive has to contain to be worth downloading.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strings"

	"rodent.software/vole/core/lfs"
)

// archiveArgs builds the git invocation. The filter.lfs overrides make the
// output the committed bytes no matter what the host has installed: git archive
// runs smudge filters, and a machine with `git lfs install` in a global config
// would make the server fetch from itself (or fail) while building an archive.
// Vole owns LFS, so the driver is neutralized and pointers are handled here.
func archiveArgs(format, rev, prefix string) []string {
	args := []string{
		"-c", "filter.lfs.process=",
		"-c", "filter.lfs.smudge=cat",
		"-c", "filter.lfs.clean=cat",
		"-c", "filter.lfs.required=false",
		"archive", "--format=" + format,
	}
	if prefix != "" {
		args = append(args, "--prefix="+prefix)
	}
	return append(args, rev)
}

// LFSResolver returns the stored bytes for the pointer's object. The caller
// closes the reader. Returning an error aborts the archive: a tarball that
// silently kept a pointer would be the surprise this exists to remove.
type LFSResolver func(oid string, size int64) (io.ReadCloser, error)

// Archive writes `git archive --format=<format> <rev>` to w. prefix, when set,
// is prepended to every path so extraction creates one directory instead of
// scattering the tree into the current one.
//
// The caller owns the response: bytes are written as git produces them, so a
// failure part-way is a truncated download, not an error this can report.
func (r *Repo) Archive(w io.Writer, rev, format, prefix string) error {
	args := archiveArgs(format, rev, prefix)
	cmd := r.command(args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	cmd.Stdout = w
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("archive %s: %w: %s", rev, err, strings.TrimSpace(errb.String()))
	}
	return nil
}

// ArchiveResolvingLFS is Archive with LFS pointer files replaced by the objects
// they name. resolve is called only for a regular file whose committed bytes
// parse as a pointer; nil resolve is exactly Archive, which keeps callers that
// have no store working.
//
// Only tar and tar.gz are supported, because the rewrite needs an uncompressed
// stream to read and a compression step it controls. That is every format a
// release tarball uses.
func (r *Repo) ArchiveResolvingLFS(w io.Writer, rev, format, prefix string, resolve LFSResolver) error {
	if resolve == nil {
		return r.Archive(w, rev, format, prefix)
	}
	if format != "tar" && format != "tar.gz" {
		return fmt.Errorf("archive %s: cannot resolve LFS objects in format %q", rev, format)
	}

	// Always ask git for plain tar: gzip is applied here so the pointer rewrite
	// can see the entries. The gzip header carries no name or time, so the bytes
	// stay a function of the tag.
	args := archiveArgs("tar", rev, prefix)
	cmd := r.command(args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("archive %s: %w", rev, err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("archive %s: %w", rev, err)
	}

	var dst io.Writer = w
	var gz *gzip.Writer
	if format == "tar.gz" {
		gz = gzip.NewWriter(w)
		dst = gz
	}
	tw := tar.NewWriter(dst)
	rewriteErr := copyArchive(tw, tar.NewReader(stdout), resolve)
	closeErr := tw.Close()
	if gz != nil {
		if err := gz.Close(); closeErr == nil {
			closeErr = err
		}
	}
	// A failed write means the archive is incomplete; stop git rather than let it
	// keep producing bytes nobody will read.
	if rewriteErr != nil || closeErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if rewriteErr != nil {
			return rewriteErr
		}
		return closeErr
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("archive %s: %w: %s", rev, err, strings.TrimSpace(errb.String()))
	}
	return nil
}

// copyArchive replays every entry into tw, substituting a pointer's object for
// the pointer itself. The head of each regular file is buffered only up to the
// pointer cap; everything larger streams through, so a 2 GiB asset still costs
// one buffer.
func copyArchive(tw *tar.Writer, tr *tar.Reader, resolve LFSResolver) error {
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		// git's tar carries a global pax header with the commit id. It is not a
		// file and rewriteArchive would reject it, so drop it; the tree is intact.
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			if err := tw.WriteHeader(hdr); err != nil {
				return fmt.Errorf("write archive entry %s: %w", hdr.Name, err)
			}
			continue
		}

		head := make([]byte, min(hdr.Size, lfs.MaxPointerBytes))
		if _, err := io.ReadFull(tr, head); err != nil {
			return fmt.Errorf("read archive entry %s: %w", hdr.Name, err)
		}
		pointer, isPointer := lfs.ParsePointer(head)
		// A pointer is small by definition. A larger file that merely begins with
		// the version line is a real file and must not be replaced.
		if !isPointer || hdr.Size > lfs.MaxPointerBytes {
			if err := tw.WriteHeader(hdr); err != nil {
				return fmt.Errorf("write archive entry %s: %w", hdr.Name, err)
			}
			if _, err := tw.Write(head); err != nil {
				return fmt.Errorf("write archive entry %s: %w", hdr.Name, err)
			}
			if _, err := io.Copy(tw, tr); err != nil {
				return fmt.Errorf("write archive entry %s: %w", hdr.Name, err)
			}
			continue
		}

		obj, err := resolve(pointer.OID, pointer.Size)
		if err != nil {
			return fmt.Errorf("archive entry %s: LFS object %s: %w", hdr.Name, pointer.OID, err)
		}
		hdr.Size = pointer.Size
		writeErr := tw.WriteHeader(hdr)
		if writeErr == nil {
			written, copyErr := io.CopyN(tw, obj, pointer.Size)
			if copyErr != nil {
				writeErr = copyErr
			} else if written != pointer.Size {
				writeErr = io.ErrUnexpectedEOF
			}
		}
		obj.Close()
		if writeErr != nil {
			return fmt.Errorf("write archive entry %s: %w", hdr.Name, writeErr)
		}
	}
}

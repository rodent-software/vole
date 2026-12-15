package main

import (
	"fmt"

	"rodent.software/vole/client"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// uploadAttachments uploads files to the repository's LFS store over the same
// SSH transfer channel `vole release attach` uses. The pointer is published
// later, in the metadata commit that adds the issue, comment, or change; the
// object therefore always exists before anything on the vole branch names it.
func uploadAttachments(c *client.Branch, paths []string) ([]metadata.Attachment, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	files, err := collectAttachFiles(paths)
	if err != nil {
		return nil, err
	}
	remoteURL, err := client.RemoteURL(c.Repo.Dir, c.Remote)
	if err != nil {
		return nil, err
	}
	tx, err := client.DialTransfer(remoteURL, "upload")
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	arts := make([]metadata.Attachment, 0, len(files))
	for _, file := range files {
		pointer, err := tx.Upload(file.source)
		if err != nil {
			return nil, fmt.Errorf("upload %s: %w", file.source, err)
		}
		fmt.Printf("uploaded %s  %s  %s\n", file.target, format.Bytes(pointer.Size), format.OID(pointer.OID))
		arts = append(arts, metadata.Attachment{Name: file.target, OID: pointer.OID, Size: pointer.Size})
	}
	return arts, nil
}

// mergeAttachments replaces entries with the same name and appends the rest.
func mergeAttachments(current, added []metadata.Attachment) []metadata.Attachment {
	out := append([]metadata.Attachment(nil), current...)
	index := make(map[string]int, len(out))
	for i, a := range out {
		index[a.Name] = i
	}
	for _, a := range added {
		if i, ok := index[a.Name]; ok {
			out[i] = a
			continue
		}
		index[a.Name] = len(out)
		out = append(out, a)
	}
	return out
}

// printAttachments writes the attachment list in `issue show` / `change show`.
func printAttachments(list []metadata.Attachment) {
	for _, a := range list {
		fmt.Printf("attachment: %s (%s)\n", a.Name, format.Bytes(a.Size))
	}
}

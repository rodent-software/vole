// Package storage measures the instance's data directory and the filesystem it
// lives on. It is deliberately read-only: the status page reports what is there,
// and the sweep decisions stay in forge.GC.
package storage

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Category is one slice of the data directory's disk use. Bytes counts allocated
// blocks, not apparent file size, so a sparse file does not claim space it does
// not use. A hard link is charged once, to the first name the walk sees.
type Category struct {
	Name  string
	Bytes int64
	Files int
}

// Disk is the filesystem behind the data directory. Available is what an
// unprivileged process can still write, which is the number an operator cares
// about; Used is the whole filesystem's usage, not just Vole's.
type Disk struct {
	Total     int64
	Used      int64
	Available int64
}

// Stats is one snapshot. DiskErr is set when the operating system cannot report
// filesystem capacity; the directory walk can still succeed on its own.
type Stats struct {
	DataDir    string
	Bytes      int64
	Files      int
	Categories []Category
	Disk       Disk
	DiskErr    string
	Measured   time.Time
}

// Measure walks root, deduplicates hard links, and asks the filesystem for its
// free space.
func Measure(root string) (Stats, error) {
	st := Stats{DataDir: root, Measured: time.Now().UTC()}
	if disk, err := diskUsage(root); err != nil {
		st.DiskErr = err.Error()
	} else {
		st.Disk = disk
	}

	// Every category is allocated a slot up front so the template can render a
	// stable order even when an instance has never used one of them.
	order := []string{"Repositories", "LFS objects", "Databases", "Queue", "ACME", "Other"}
	cats := make(map[string]*Category, len(order))
	for _, name := range order {
		cats[name] = &Category{Name: name}
	}
	seen := map[fileKey]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		key, linked := fileKeyFor(info)
		if linked {
			if seen[key] {
				return nil
			}
			seen[key] = true
		}
		n := info.Size()
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Blocks > 0 {
			// Blocks is in 512-byte units, regardless of the filesystem's block
			// size. It is the allocation the file actually costs.
			n = st.Blocks * 512
		}
		name := category(path, root)
		cats[name].Bytes += n
		cats[name].Files++
		st.Bytes += n
		st.Files++
		return nil
	})
	if err != nil {
		return st, err
	}
	for _, name := range order {
		st.Categories = append(st.Categories, *cats[name])
	}
	return st, nil
}

type fileKey struct {
	dev uint64
	ino uint64
}

func fileKeyFor(info fs.FileInfo) (fileKey, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileKey{}, false
	}
	return fileKey{dev: uint64(st.Dev), ino: st.Ino}, true
}

func category(path, root string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "Other"
	}
	rel = filepath.ToSlash(rel)
	top := rel
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		top = rel[:i]
	}
	switch top {
	case "repos":
		return "Repositories"
	case "lfs":
		return "LFS objects"
	case "queue":
		return "Queue"
	case "acme":
		return "ACME"
	}
	// SQLite keeps its main file and WAL/SHM siblings at the top of data_dir.
	if strings.HasSuffix(top, ".db") || strings.HasSuffix(top, ".db-wal") || strings.HasSuffix(top, ".db-shm") {
		return "Databases"
	}
	return "Other"
}

func diskUsage(root string) (Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err != nil {
		return Disk{}, err
	}
	// Bsize is int64 on Linux and uint32 on Darwin, so it is converted here
	// rather than used directly; this file is built for both when a release
	// produces a macOS binary.
	blockSize := int64(st.Bsize)
	total := int64(st.Blocks) * blockSize
	free := int64(st.Bfree) * blockSize
	available := int64(st.Bavail) * blockSize
	return Disk{Total: total, Used: total - free, Available: available}, nil
}

//go:build windows

package storage

import (
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileKey identifies a file by the volume it lives on and the index the
// filesystem gave it, which is how a hard link is measured once per inode rather
// than once per name. Windows reports both through an open handle rather than
// os.FileInfo, so the file is opened here; one that cannot be opened is counted
// under every name it has, which over-reports disk use rather than losing bytes.
func fileKeyFor(path string, _ fs.FileInfo) (fileKey, bool) {
	f, err := os.Open(path)
	if err != nil {
		return fileKey{}, false
	}
	defer f.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return fileKey{}, false
	}
	return fileKey{
		dev: uint64(info.VolumeSerialNumber),
		ino: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
	}, true
}

var (
	kernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	procGetCompressedFileSizeW = kernel32.NewProc("GetCompressedFileSizeW")
)

// allocatedBytes is the space the file actually costs. GetCompressedFileSize is
// how Windows answers that question: it reports the clusters allocated to the
// file, so a sparse or compressed file does not claim its apparent size. When the
// call fails, the apparent size is the answer that cannot under-report.
func allocatedBytes(path string, info fs.FileInfo) int64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return info.Size()
	}
	var high uint32
	low, _, callErr := procGetCompressedFileSizeW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&high)),
	)
	// The API signals failure with INVALID_FILE_SIZE, so a real 0xFFFFFFFF-byte
	// result is distinguished by a zero last-error, not by the value.
	if uint32(low) == 0xffffffff && callErr != nil && callErr != windows.ERROR_SUCCESS {
		return info.Size()
	}
	if n := int64(high)<<32 | int64(uint32(low)); n > 0 {
		return n
	}
	return info.Size()
}

// diskUsage is the capacity of the volume holding root. Available is what this
// account can still write, which is the number an operator cares about; Used is
// the whole volume's usage, not just Vole's.
func diskUsage(root string) (Disk, error) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return Disk{}, err
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &available, &total, &free); err != nil {
		return Disk{}, err
	}
	return Disk{
		Total:     int64(total),
		Used:      int64(total - free),
		Available: int64(available),
	}, nil
}

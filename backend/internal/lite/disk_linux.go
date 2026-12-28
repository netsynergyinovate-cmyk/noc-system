//go:build linux

package lite

import (
	"fmt"
	"syscall"
)

// StatDisk membaca pemakaian filesystem path lewat statfs (Linux/VPS).
// FreeBytes memakai Bavail (yang benar-benar bisa dipakai pengguna
// biasa), UsedBytes = total - bebas termasuk cadangan root, sama seperti
// angka "terpakai" df.
func StatDisk(path string) (*Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return nil, fmt.Errorf("statfs %s gagal", path)
	}
	bs := uint64(st.Bsize)
	total := st.Blocks * bs
	free := st.Bavail * bs
	used := total - st.Bfree*bs
	d := &Disk{Path: path, TotalBytes: total, UsedBytes: used, FreeBytes: free}
	if total > 0 {
		d.UsedPercent = float64(used) / float64(total) * 100
	}
	return d, nil
}

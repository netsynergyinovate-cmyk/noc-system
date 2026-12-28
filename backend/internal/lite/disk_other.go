//go:build !linux

package lite

import "errors"

// StatDisk di luar Linux tidak didukung; BACKUP Lite berjalan di VPS Linux.
func StatDisk(path string) (*Disk, error) {
	return nil, errors.New("statfs hanya didukung di Linux")
}

//go:build linux

package attachment

import (
	"io/fs"
	"syscall"
)

func fileLinkCount(info fs.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(stat.Nlink)
	}
	return 0
}

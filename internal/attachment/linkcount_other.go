//go:build !linux

package attachment

import "io/fs"

func fileLinkCount(_ fs.FileInfo) uint64 { return 1 }

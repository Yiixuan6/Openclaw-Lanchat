//go:build windows

package memory

import "os"

// Windows test builds still reject symlinks and non-regular files. Production
// runs on Linux, where linkcount_unix.go also rejects hard links.
func fileLinkCount(os.FileInfo) uint64 { return 1 }

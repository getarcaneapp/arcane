//go:build linux || darwin || freebsd

package host

import "golang.org/x/sys/unix"

// filesystemID identifies the filesystem holding path; false when it cannot be read or the filesystem reports none.
func filesystemID(path string) ([2]int32, bool) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return [2]int32{}, false
	}
	return stat.Fsid.Val, stat.Fsid.Val != [2]int32{}
}

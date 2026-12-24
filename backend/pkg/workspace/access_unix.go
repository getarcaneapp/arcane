//go:build unix

package workspace

import "golang.org/x/sys/unix"

func checkDirectoryWritable(dir string) error {
	return unix.Access(dir, unix.W_OK|unix.X_OK)
}

//go:build unix

package workspace

import "golang.org/x/sys/unix"

func CheckWritable(target string) error {
	return unix.Access(target, unix.W_OK|unix.X_OK)
}

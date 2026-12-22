//go:build !(linux || darwin || freebsd)

package host

func filesystemID(string) ([2]int32, bool) {
	return [2]int32{}, false
}

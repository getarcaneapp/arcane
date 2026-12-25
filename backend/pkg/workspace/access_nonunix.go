//go:build !unix

package workspace

func checkDirectoryWritable(string) error {
	return nil
}

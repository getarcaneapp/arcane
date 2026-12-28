//go:build !unix

package workspace

func CheckWritable(string) error {
	return nil
}

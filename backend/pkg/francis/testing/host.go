package testing

import (
	"path/filepath"
	stdtesting "testing"

	"getarcane.dev/arcane/v3/pkg/francis"
)

func New(t stdtesting.TB) *francis.Runtime {
	t.Helper()
	runtime, err := francis.New(francis.Config{DatabaseURL: "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "actors.db"))})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

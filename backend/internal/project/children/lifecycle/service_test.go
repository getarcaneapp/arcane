package lifecycle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestValidateScriptPath_RejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	err := ValidateScriptPath(t.Context(), dir, "../escape.sh")
	require.Error(t, err)
}

func TestValidateScriptPath_PermissionDeniedProceeds(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root; directory permissions are not enforced")
	}
	dir := t.TempDir()
	scripts := filepath.Join(dir, "scripts")
	require.NoError(t, os.MkdirAll(scripts, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(scripts, "pre-deploy.sh"), []byte("#!/bin/sh\necho hi\n"), 0o644))
	require.NoError(t, os.Chmod(scripts, 0o000))
	t.Cleanup(func() { require.NoError(t, os.Chmod(scripts, 0o755)) })

	// The runner container may read the script even though Arcane's uid cannot (#3373).
	err := ValidateScriptPath(t.Context(), dir, "scripts/pre-deploy.sh")
	require.NoError(t, err)
}

func TestValidateScriptPath_RejectsSymlink(t *testing.T) {
	if _, err := os.Stat("/tmp"); err != nil {
		t.Skip("symlink test requires unix-like FS")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "real.sh")
	require.NoError(t, os.WriteFile(target, []byte("echo"), 0o644))
	link := filepath.Join(dir, "link.sh")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink in test env: %v", err)
	}
	err := ValidateScriptPath(t.Context(), dir, "link.sh")
	require.Error(t, err)
}

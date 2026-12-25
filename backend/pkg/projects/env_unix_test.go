//go:build unix

package projects

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"kit.getarcane.app/fs"
)

func TestReadProjectEnvState_TreatsPermissionLockedEnvAsUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits are ignored when running as root")
	}

	projectDir := t.TempDir()
	envPath := filepath.Join(projectDir, EffectiveEnvFileName)
	require.NoError(t, os.WriteFile(envPath, []byte("FOO=locked\n"), fs.FilePerm))
	require.NoError(t, os.Chmod(envPath, 0o000))
	t.Cleanup(func() { _ = os.Chmod(envPath, 0o644) })

	state, err := ReadProjectEnvState(t.Context(), projectDir)
	require.NoError(t, err)
	assert.True(t, state.EffectiveUnreadable)
	assert.False(t, state.HasEffective)
	assert.Empty(t, state.EffectiveContent)

	require.NoError(t, os.Chmod(envPath, 0o644))
	content, err := os.ReadFile(envPath)
	require.NoError(t, err)
	assert.Equal(t, "FOO=locked\n", string(content))
}

func TestWithTransientValidationEnvFile_LeavesEnvDirectoryUntouched(t *testing.T) {
	projectDir := t.TempDir()
	envDir := filepath.Join(projectDir, EffectiveEnvFileName)
	require.NoError(t, os.Mkdir(envDir, fs.DirPerm))
	nested := filepath.Join(envDir, "keep")
	require.NoError(t, os.WriteFile(nested, []byte("x"), fs.FilePerm))

	content := "FOO=bar\n"
	runErr := errors.New("validation failed")
	called := false
	err := WithTransientValidationEnvFile(t.Context(), projectDir, &content, func() error {
		called = true
		return runErr
	})
	require.ErrorIs(t, err, runErr)
	assert.True(t, called)

	info, err := os.Stat(envDir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	_, err = os.Stat(nested)
	require.NoError(t, err)
}

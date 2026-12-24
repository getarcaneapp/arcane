package swarm

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestValidateStackName(t *testing.T) {
	require.NoError(t, ValidateStackName("stack-1"))
	require.Error(t, ValidateStackName("Stack-1"))
	require.Error(t, ValidateStackName("../stack"))
}

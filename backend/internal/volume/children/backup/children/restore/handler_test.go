package restore

import (
	"context"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	"getarcane.dev/types/v3"
)

func TestUploadAndRestoreReturnsNotFoundForUnknownSession(t *testing.T) {
	h := &Handler{service: &Service{}, uploadService: uploadInternal.NewUploadService(nil)}

	ctx := context.WithValue(t.Context(), types.CurrentUserContextKey{}, &types.Actor{ID: "u-1"})

	_, err := h.UploadAndRestore(ctx, &UploadAndRestoreInput{
		EnvironmentID: "0",
		VolumeName:    "vol-1",
		Body:          types.RestoreVolumeUploadRequest{UploadID: "missing"},
	})

	require.Error(t, err)

	var statusErr huma.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusNotFound, statusErr.GetStatus())
}

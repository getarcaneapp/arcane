package version

import (
	"context"
	"strings"

	"getarcane.dev/types/v3"
)

type (
	VersionHandler struct {
		versionService *VersionService
	}

	GetVersionInput struct {
		Current string `query:"current" doc:"Current version to compare against"`
	}

	GetVersionOutput struct {
		Body types.VersionCheck
	}

	GetAppVersionInput struct {
		ReleaseNotes bool `query:"releaseNotes" default:"true" doc:"Include release notes"`
	}

	GetAppVersionOutput struct {
		Body types.VersionInfo
	}
)

func (h *VersionHandler) GetVersion(ctx context.Context, input *GetVersionInput) (*GetVersionOutput, error) {
	current := strings.TrimSpace(input.Current)
	check, _ := h.versionService.GetVersionInformation(ctx, current)

	return &GetVersionOutput{
		Body: *check,
	}, nil
}

func (h *VersionHandler) GetAppVersion(ctx context.Context, input *GetAppVersionInput) (*GetAppVersionOutput, error) {
	return &GetAppVersionOutput{
		Body: *h.versionService.GetAppVersionInfo(ctx, input.ReleaseNotes),
	}, nil
}

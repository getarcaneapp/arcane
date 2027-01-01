package deployment

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"

	"kit.getarcane.app/acfs"
	buildapi "kit.getarcane.app/builds/api"
	kitfs "kit.getarcane.app/fs"
	"kit.getarcane.app/updater/refs"

	buildInternal "getarcane.dev/arcane/v3/internal/build"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	Builder interface {
		BuildImage(ctx context.Context, environmentID string, req types.BuildRequest, progressWriter io.Writer, serviceName string, user *types.Actor) (*buildapi.BuildResult, error)
		BuildSettings() buildapi.BuildSettings
		RebuildFromSource(ctx context.Context, imageRef string, options buildInternal.SourceRebuildOptions) (bool, error)
	}

	Params struct {
		ImageService       *imageInternal.ImageService
		ImageUpdateService *imageupdateInternal.ImageUpdateService
		DockerService      *dockerInternal.DockerClientService
		BuildService       Builder
	}

	Service struct {
		imageUpdates  *imageupdateInternal.ImageUpdateService
		imageService  *imageInternal.ImageService
		dockerService *dockerInternal.DockerClientService
		buildService  Builder
	}
)

func New(p Params) *Service {
	return &Service{ //exhaustruct:enforce
		imageUpdates:  p.ImageUpdateService,
		imageService:  p.ImageService,
		dockerService: p.DockerService,
		buildService:  p.BuildService,
	}
}

func (s *Service) NamespaceDependents(ctx context.Context, compProj *composeTypes.Project, services []string) (running, stopped []string) {
	if len(services) == 0 {
		return nil, nil
	}
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return projects.NamespaceDependents(compProj, services, nil), nil
	}
	summaries, err := projects.ComposePs(ctx, types.ComposePsOptions{
		Project:    compProj,
		DockerHost: dockerHost,
		All:        true,
	})
	summaries = slices.DeleteFunc(summaries, func(summary api.ContainerSummary) bool {
		return summary.Labels[api.OneoffLabel] == "True"
	})
	deps := projects.NamespaceDependents(compProj, services, projects.PodmanComposeServices(summaries))
	if len(deps) == 0 {
		return nil, nil
	}
	if err != nil {
		slog.WarnContext(ctx, "failed to list namespace dependent containers; recreating all dependents", "project", compProj.Name, "dependents", deps, "error", err)
		return deps, nil
	}
	for _, name := range deps {
		switch {
		case slices.ContainsFunc(summaries, func(summary api.ContainerSummary) bool {
			return summary.Service == name && summary.State == "running"
		}):
			running = append(running, name)
		case slices.ContainsFunc(summaries, func(summary api.ContainerSummary) bool {
			return summary.Service == name
		}):
			stopped = append(stopped, name)
		}
	}
	return running, stopped
}

// RebuildSourceServices rebuilds the selected build and pull_policy never services whose Git source has moved on.
func (s *Service) RebuildSourceServices(ctx context.Context, compProj *composeTypes.Project, services []string, progress io.Writer, user *types.Actor) error {
	selected := projects.NormalizeBuildSelections(services)
	for _, name := range slices.Sorted(maps.Keys(compProj.Services)) {
		svc := compProj.Services[name]
		if (svc.Build == nil && projects.NormalizePullPolicy(svc.PullPolicy) != composeTypes.PullPolicyNever) || svc.Image == "" || !projects.ServiceSelected(selected, name) {
			continue
		}
		if _, err := s.buildService.RebuildFromSource(ctx, svc.Image, buildInternal.SourceRebuildOptions{
			Progress:     progress,
			User:         cmp.Or(user, &types.SystemUser),
			RecordSource: s.imageUpdates.RecordSourceUpdate,
		}); err != nil {
			return fmt.Errorf("rebuild service %s from source: %w", name, err)
		}
	}
	return nil
}

func (s *Service) ImageOperations(user *types.Actor, credentials []types.ContainerRegistryCredential, pinnedImages map[string]string) types.ComposeImageOperations {
	return types.ComposeImageOperations{
		Inspect: s.imageService.InspectLocalImage,
		Pull: func(ctx context.Context, ref string, progress io.Writer) error {
			pinned := pinnedImages[refs.NormalizeImageUpdateRef(ref)]
			if refs.IsImageIDLikeReference(pinned) {
				return s.imageService.RequireLocalImage(ctx, ref, pinned)
			}
			if handled, err := s.buildService.RebuildFromSource(ctx, ref, buildInternal.SourceRebuildOptions{
				Progress:     progress,
				User:         cmp.Or(user, &types.SystemUser),
				RecordSource: s.imageUpdates.RecordSourceUpdate,
			}); handled || err != nil {
				return err
			}
			if pullErr := s.imageService.Pull(ctx, imageInternal.PullRequest{
				Ref:         cmp.Or(pinned, ref),
				Tag:         ref,
				Progress:    progress,
				User:        *cmp.Or(user, &types.SystemUser),
				Credentials: credentials,
			}); pullErr != nil {
				return &projects.RegistryPullError{Err: pullErr}
			}
			return nil
		},
		Build: func(ctx context.Context, request types.BuildRequest, progress io.Writer, service string) error {
			_, err := s.buildService.BuildImage(ctx, types.LocalDockerEnvironmentID, request, progress, service, user)
			return err
		},
		BuildProvider: s.buildService.BuildSettings().BuildProvider,
	}
}

// PrepareProjectBindDirectories creates missing bind sources as Arcane's user, not root (#4132).
func PrepareProjectBindDirectories(projectPath string) projects.PrepareProjectFunc {
	return func(ctx context.Context, project *composeTypes.Project) error {
		for _, serviceName := range slices.Sorted(maps.Keys(project.Services)) {
			for _, volume := range project.Services[serviceName].Volumes {
				if volume.Type != composeTypes.VolumeTypeBind || volume.Source == "" || !filepath.IsAbs(volume.Source) {
					continue
				}
				if volume.Bind != nil && !bool(volume.Bind.CreateHostPath) {
					continue
				}
				logicalPath, err := acfs.Root{Path: projectPath}.LogicalPath(volume.Source)
				if err == nil && logicalPath != "/" {
					exists, existsErr := acfs.Root{Path: projectPath}.Exists(ctx, logicalPath)
					switch {
					case exists || errors.Is(existsErr, acfs.ErrOutsideRoot) || errors.Is(existsErr, fs.ErrPermission):
					case existsErr != nil:
						err = existsErr
					default:
						if err = (acfs.Root{Path: projectPath}).MkdirAll(ctx, logicalPath, kitfs.DirPerm); err == nil {
							slog.InfoContext(ctx, "created missing bind directory for project deployment", "projectPath", projectPath, "source", volume.Source)
						}
					}
				}
				if err != nil && !errors.Is(err, acfs.ErrOutsideRoot) {
					return fmt.Errorf("bind source %s for service %s: %w", volume.Source, serviceName, err)
				}
			}
		}
		return nil
	}
}

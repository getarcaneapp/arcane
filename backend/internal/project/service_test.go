package project

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/opencontainers/go-digest"

	mobyAuthConfig "github.com/moby/moby/api/pkg/authconfig"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobyVolume "github.com/moby/moby/api/types/volume"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	buildapi "kit.getarcane.app/builds/api"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater"
	"kit.getarcane.app/updater/labels"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/project/children/bundle"
	"getarcane.dev/arcane/v3/internal/project/children/deployment"
	projectdetails "getarcane.dev/arcane/v3/internal/project/children/details"
	"getarcane.dev/arcane/v3/internal/project/children/listing"
	projectsync "getarcane.dev/arcane/v3/internal/project/children/sync"
	"getarcane.dev/arcane/v3/internal/project/children/tags"
	"getarcane.dev/arcane/v3/internal/project/children/update"
	"getarcane.dev/arcane/v3/internal/project/children/workspace"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/iconcatalog"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

type (
	hostEditDB struct {
		database.DBTX

		edit func()
	}

	testBuildBuilder struct {
		err       error
		sourceRef string
	}

	fakeProjectVolumeRenameMigration struct {
		applyErr       error
		commitErr      error
		rollbackErr    error
		applyCalled    bool
		commitCalled   bool
		rollbackCalled bool
	}

	serviceTagTransport struct {
		tags  []string
		calls int
	}

	rejectedRevisions struct {
		database.DBTX
		beforeInsert func()
	}
)

var _ builder = testBuildBuilder{}

func newUnreachableDockerService(t *testing.T) *dockerInternal.DockerClientService {
	t.Helper()

	cli, err := mobyClient.New(mobyClient.WithHost("tcp://127.0.0.1:1"), mobyClient.WithAPIVersion("1.41"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })
	return newSettingsDockerService(t, cli)
}

func (b testBuildBuilder) BuildImage(_ context.Context, _ string, _ types.BuildRequest, _ io.Writer, _ string, _ *types.Actor) (*buildapi.BuildResult, error) {
	if b.err != nil {
		return nil, b.err
	}
	return &buildapi.BuildResult{Provider: "local"}, nil
}

func (testBuildBuilder) BuildSettings() buildapi.BuildSettings {
	return buildapi.BuildSettings{}
}

func (b testBuildBuilder) RebuildFromSource(ctx context.Context, ref string, options buildInternal.SourceRebuildOptions) (bool, error) {
	if ref != b.sourceRef {
		return false, nil
	}
	options.RecordSource(ctx, ref, mobyClient.ImageInspectResult{
		InspectResponse: mobyImage.InspectResponse{ID: "sha256:rebuilt", RepoTags: []string{ref}},
	}, buildInternal.SourceCheck{Tracked: true, Current: "abc123", Latest: "abc123"})
	return true, nil
}

func loadTestConfig(t testing.TB) *config.Config {
	t.Helper()
	cfg, err := config.Load()
	require.NoError(t, err)
	return cfg
}

func setupProjectTestDB(t *testing.T) *database.DB {
	t.Helper()
	crypto.InitEncryption(crypto.Config{Environment: "test", EncryptionKey: "compose-revision-encryption-test-key"})
	return databaseTesting.New(t)
}

func TestProjectService_GetProjectWorkspace_ListsRequestedFolder(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupProjectDestroyTestService(t)

	projectPath := filepath.Join(projectsDir, "demo-workspace")
	require.NoError(t, os.MkdirAll(filepath.Join(projectPath, "config", "nested"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(projectPath, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services: {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "config", "app.yaml"), []byte("value: true\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "notes.txt"), []byte("notes\n"), 0o644))
	require.NoError(t, os.Symlink("config", filepath.Join(projectPath, "link")))
	project := &database.Project{
		ID:      "project-workspace-folder",
		Name:    "demo-workspace",
		DirName: new("demo-workspace"),
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	relativePaths := func(folder *types.Workspace) []string {
		paths := make([]string, 0, len(folder.Files))
		for _, file := range folder.Files {
			paths = append(paths, file.RelativePath)
		}
		return paths
	}
	root, err := svc.GetProjectWorkspace(ctx, project.ID, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"config", "link", "notes.txt"}, relativePaths(root))
	folder, err := svc.GetProjectWorkspace(ctx, project.ID, "config/")
	require.NoError(t, err)
	assert.Equal(t, []string{"config/nested", "config/app.yaml"}, relativePaths(folder))

	for _, tt := range []struct {
		wantErr error
		path    string
	}{
		{path: "../escape", wantErr: common.ErrProjectWorkspaceForbidden},
		{path: "compose.yaml", wantErr: common.ErrProjectWorkspaceForbidden},
		{path: "link", wantErr: common.ErrProjectWorkspaceForbidden},
		{path: "link/nested", wantErr: common.ErrProjectWorkspaceForbidden},
		{path: "notes.txt", wantErr: common.ErrProjectWorkspaceBadRequest},
		{path: "missing", wantErr: common.ErrProjectWorkspaceNotFound},
		{path: ".git", wantErr: common.ErrProjectWorkspaceNotFound},
	} {
		_, err = svc.GetProjectWorkspace(ctx, project.ID, tt.path)
		require.ErrorIs(t, err, tt.wantErr, tt.path)
	}
}

func TestValidateWorkspaceChangesAgainstGitOps(t *testing.T) {
	owned := map[string]struct{}{"compose.yaml": {}, "conf/app.conf": {}}

	err := workspace.ValidateWorkspaceChangesAgainstGitOps([]types.WorkspaceFileChange{
		{Operation: types.FileOpUpdateFile, RelativePath: "conf/app.conf"},
	}, owned)
	require.ErrorIs(t, err, common.ErrProjectWorkspaceForbidden)
	require.ErrorContains(t, err, "conf/app.conf")

	// Deleting a folder that still holds a sync-owned file is rejected too.
	err = workspace.ValidateWorkspaceChangesAgainstGitOps([]types.WorkspaceFileChange{
		{Operation: types.FileOpDelete, RelativePath: "conf", Recursive: true},
	}, owned)
	require.ErrorIs(t, err, common.ErrProjectWorkspaceForbidden)

	err = workspace.ValidateWorkspaceChangesAgainstGitOps([]types.WorkspaceFileChange{
		{Operation: types.FileOpCreateFile, RelativePath: "app.env"},
	}, owned)
	require.NoError(t, err)
}

func newSettingsServiceForTest(t *testing.T, ctx context.Context, db *database.DB) (*settingsInternal.SettingsService, error) {
	t.Helper()
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	svc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	}
	return svc, err
}

func newTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
	t.Helper()

	cli, err := mobyClient.New(
		mobyClient.WithHost(dockerHostFromProjectRuntimeServerURL(t, server.URL)),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })
	return cli
}

func decodeRegistryAuth(t *testing.T, encoded string) mobyRegistry.AuthConfig {
	t.Helper()
	cfg, err := mobyAuthConfig.Decode(encoded)
	require.NoError(t, err)
	return *cfg
}

func newImagePullServerWithObserver(t *testing.T, inspectByRef map[string]mobyImage.InspectResponse, onPull func(fullRef, authHeader string), containers ...mobyContainer.Summary) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, containers)
		case strings.HasSuffix(r.URL.Path, "/images/create"):
			fullRef := strings.TrimSpace(r.URL.Query().Get("fromImage"))
			tag := strings.TrimSpace(r.URL.Query().Get("tag"))
			if fullRef != "" && tag != "" {
				lastSlash := strings.LastIndex(fullRef, "/")
				lastColon := strings.LastIndex(fullRef, ":")
				if lastColon <= lastSlash {
					fullRef += ":" + tag
				}
			}
			if onPull != nil {
				onPull(fullRef, strings.TrimSpace(r.Header.Get("X-Registry-Auth")))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]string{"status": "Pulled", "id": fullRef})
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			path := r.URL.Path
			imagePathIndex := strings.Index(path, "/images/")
			if !assert.NotEqual(t, -1, imagePathIndex) {
				return
			}
			encodedRef := strings.TrimSuffix(path[imagePathIndex+len("/images/"):], "/json")
			imageRef, err := url.PathUnescape(encodedRef)
			if !assert.NoError(t, err) {
				return
			}
			inspect, ok := inspectByRef[imageRef]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, inspect)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestProjectService_BackfillProjectImageRefs_RetriesOnlyMissingMetadata(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	validPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(validPath, "compose.yaml"), []byte(`services:
  app:
    build: .
    image: local-app:latest
`), 0o644))
	invalidPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(invalidPath, "compose.yaml"), []byte("services: [\n"), 0o644))
	regularPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(regularPath, "compose.yaml"), []byte(`services:
  app:
    image: nginx:latest
`), 0o644))

	valid := &database.Project{ID: "backfill-valid", Name: "valid", Path: validPath}
	invalid := &database.Project{ID: "backfill-invalid", Name: "invalid", Path: invalidPath}
	regular := &database.Project{ID: "backfill-regular", Name: "regular", Path: regularPath}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, valid))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, invalid))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, regular))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	count, err := svc.BackfillProjectImageRefs(ctx)
	require.NoError(t, err)
	require.Equal(t, 3, count)

	savedValid, err := db.GetProject(t.Context(), valid.ID)
	require.NoError(t, err)
	require.NotNil(t, savedValid.BuildImageRefsJSON)
	assert.Equal(t, []string{"local-app:latest"}, imageref.ParseImageRefsJSON(*savedValid.BuildImageRefsJSON))

	savedInvalid, err := db.GetProject(t.Context(), invalid.ID)
	require.NoError(t, err)
	assert.Nil(t, savedInvalid.BuildImageRefsJSON)

	savedRegular, err := db.GetProject(t.Context(), regular.ID)
	require.NoError(t, err)
	require.NotNil(t, savedRegular.BuildImageRefsJSON)
	assert.Equal(t, "[]", *savedRegular.BuildImageRefsJSON)

	require.NoError(t, os.Remove(filepath.Join(validPath, "compose.yaml")))
	require.NoError(t, os.Remove(filepath.Join(regularPath, "compose.yaml")))
	count, err = svc.BackfillProjectImageRefs(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	savedValid, err = db.GetProject(t.Context(), valid.ID)
	require.NoError(t, err)
	require.NotNil(t, savedValid.BuildImageRefsJSON)
	assert.Equal(t, []string{"local-app:latest"}, imageref.ParseImageRefsJSON(*savedValid.BuildImageRefsJSON))
	savedRegular, err = db.GetProject(t.Context(), regular.ID)
	require.NoError(t, err)
	require.NotNil(t, savedRegular.BuildImageRefsJSON)
	assert.Equal(t, "[]", *savedRegular.BuildImageRefsJSON)
}

func setupProjectDestroyTestService(t *testing.T) (*ProjectService, *database.DB, string) {
	t.Helper()

	ctx := t.Context()
	db := setupProjectTestDB(t)
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsDir := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	eventService := eventInternal.NewEventService(db, loadTestConfig(t), nil)
	return NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	}), db, projectsDir
}

func TestProjectService_DestroyProject_RefusesRemovingSharedProjectsRoot(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupProjectDestroyTestService(t)
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")

	require.NoError(t, os.WriteFile(filepath.Join(projectsDir, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o644))
	siblingDir := filepath.Join(projectsDir, "other-project")
	require.NoError(t, os.MkdirAll(siblingDir, 0o755))
	siblingFile := filepath.Join(siblingDir, "keep.txt")
	require.NoError(t, os.WriteFile(siblingFile, []byte("do not wipe\n"), 0o644))

	project := &database.Project{
		ID:      "project-destroy-root",
		Name:    "projects-root",
		DirName: new("projects-root"),
		Path:    projectsDir,
		Status:  ProjectStatusRunning,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	err := svc.DestroyProject(ctx, project.ID, types.ProjectDestroyOptions{
		RemoveFiles:   true,
		RemoveVolumes: true,
	}, types.Actor{})
	require.ErrorIs(t, err, common.ErrValidation)
	assert.Contains(t, err.Error(), "is the projects directory")
	assert.NotContains(t, err.Error(), "restore")

	assert.DirExists(t, projectsDir)
	assert.FileExists(t, siblingFile)

	stored, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	assert.Equal(t, ProjectStatusRunning, stored.Status)
}

func TestProjectService_RefusesMovingDirectoryWithNestedProject(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupProjectDestroyTestService(t)
	parent := database.Project{
		ID:     "parent",
		Name:   "parent",
		Path:   filepath.Join(projectsDir, "parent"),
		Status: ProjectStatusStopped,
	}
	child := database.Project{
		ID:   "child",
		Name: "child",
		Path: filepath.Join(parent.Path, "child"),
	}
	require.NoError(t, os.MkdirAll(child.Path, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(parent.Path, "compose.yaml"), []byte("services: {}\n"), 0o644))
	compose := filepath.Join(child.Path, "compose.yaml")
	require.NoError(t, os.WriteFile(compose, []byte("services: {}\n"), 0o644))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &parent))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &child))

	_, err := svc.UpdateProject(ctx, parent.ID, types.ProjectEdit{Name: new("renamed")}, types.Actor{})
	assert.ErrorIs(t, err, common.ErrValidation)
	err = svc.DestroyProject(ctx, parent.ID, types.ProjectDestroyOptions{KeepContainers: true}, types.Actor{})
	assert.ErrorIs(t, err, common.ErrValidation)
	assert.FileExists(t, compose)
	stored, err := db.GetProject(t.Context(), parent.ID)
	require.NoError(t, err)
	assert.Equal(t, parent.Path, stored.Path)
}

func TestProjectService_DestroyProject_PreservesFilesWhenRequested(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupProjectDestroyTestService(t)

	projectPath := filepath.Join(projectsDir, "demo-preserve")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	projectDataPath := filepath.Join(projectPath, "project-data.txt")
	require.NoError(t, os.WriteFile(projectDataPath, []byte("preserve on destroy\n"), 0o644))

	dirName := "demo-preserve"
	project := &database.Project{
		ID:      "project-destroy-preserve-files",
		Name:    "demo-preserve",
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	svc.dockerService = newSettingsDockerService(t, newTestDockerClient(t, configureProjectRuntimeDocker(t, nil)))
	require.NoError(t, svc.DestroyProject(ctx, project.ID, types.ProjectDestroyOptions{}, types.Actor{}))

	assert.DirNotExists(t, projectPath)
	assert.FileNotExists(t, projectDataPath)

	entries, err := os.ReadDir(projectsDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	trashName := entries[0].Name()
	require.True(t, strings.HasPrefix(trashName, ".arcane-trash-demo-preserve-"), "trash dir name: %s", trashName)
	assert.FileExists(t, filepath.Join(projectsDir, trashName, "project-data.txt"))
}

func TestProjectService_DestroyProject_RefusesUnloadableProjectSharingComposeName(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupProjectDestroyTestService(t)
	svc.dockerService = newSettingsDockerService(t, newTestDockerClient(t, configureProjectRuntimeDocker(t, []mobyContainer.Summary{
		{
			ID:    "other-container",
			Names: []string{"/shared-web-1"},
			State: mobyContainer.StateRunning,
			Labels: map[string]string{
				api.ProjectLabel:    "shared",
				api.ServiceLabel:    "web",
				api.WorkingDirLabel: "/srv/other/shared",
			},
		},
	})))

	projectPath := filepath.Join(projectsDir, "shared")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services: [\n"), 0o644))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-destroy-shared-name",
		Name:    "shared",
		DirName: new("shared"),
		Path:    projectPath,
		Status:  ProjectStatusRunning,
	}))

	err := svc.DestroyProject(ctx, "project-destroy-shared-name", types.ProjectDestroyOptions{RemoveFiles: true}, types.Actor{})
	require.ErrorIs(t, err, common.ErrConflict)
	assert.Contains(t, err.Error(), "/srv/other/shared")

	_, err = db.GetProject(t.Context(), "project-destroy-shared-name")
	require.NoError(t, err)
	assert.DirExists(t, projectPath)
}

func TestProjectService_DestroyProject_KeepsRowWhenDownFails(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupProjectDestroyTestService(t)
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")

	projectPath := createComposeProjectDir(t, projectsDir, "destroy-down-fails")
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-destroy-down-fails",
		Name:    "destroy-down-fails",
		DirName: new("destroy-down-fails"),
		Path:    projectPath,
		Status:  ProjectStatusRunning,
	}))

	require.Error(t, svc.DestroyProject(ctx, "project-destroy-down-fails", types.ProjectDestroyOptions{
		RemoveFiles:   true,
		RemoveVolumes: true,
	}, types.Actor{}))

	stored, err := db.GetProject(t.Context(), "project-destroy-down-fails")
	require.NoError(t, err)
	assert.Equal(t, ProjectStatusRunning, stored.Status)
	assert.DirExists(t, projectPath)
}

func TestProjectService_GetProjectByComposeName(t *testing.T) {
	ctx := t.Context()

	t.Run("invalidates stale normalized cache entries after deletion", func(t *testing.T) {
		db := setupProjectTestDB(t)
		svc := NewProjectService(ProjectServiceParams{
			DB:           db,
			EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
			ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
				DB: db,
			}),
			DockerService: newUnreachableDockerService(t),
			BuildService:  testBuildBuilder{},
			Config:        loadTestConfig(t),
			KVService:     kvInternal.NewKVService(db),
		})

		original := &database.Project{
			ID:   "p3",
			Name: "My Project!",
			Path: "/tmp/my-project",
		}
		require.NoError(t, insertProject(t.Context(), db.Queries, nil, original))

		found, err := svc.GetProjectByComposeName(ctx, "myproject")
		require.NoError(t, err)
		assert.Equal(t, original.ID, found.ID)

		cachedProjectID, cached := svc.composeNames.projectID("myproject").Get()
		require.True(t, cached)
		assert.Equal(t, original.ID, cachedProjectID)

		require.NoError(t, db.DeleteProject(ctx, original.ID))

		replacement := &database.Project{
			ID:   "p4",
			Name: "My Project!",
			Path: "/tmp/my-project-recreated",
		}
		require.NoError(t, insertProject(t.Context(), db.Queries, nil, replacement))

		found, err = svc.GetProjectByComposeName(ctx, "myproject")
		require.NoError(t, err)
		assert.Equal(t, replacement.ID, found.ID)

		cachedProjectID, cached = svc.composeNames.projectID("myproject").Get()
		require.True(t, cached)
		assert.Equal(t, replacement.ID, cachedProjectID)
	})

	t.Run("invalidates stale normalized cache entries after rename", func(t *testing.T) {
		db := setupProjectTestDB(t)
		svc := NewProjectService(ProjectServiceParams{
			DB:           db,
			EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
			ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
				DB: db,
			}),
			DockerService: newUnreachableDockerService(t),
			BuildService:  testBuildBuilder{},
			Config:        loadTestConfig(t),
			KVService:     kvInternal.NewKVService(db),
		})

		original := &database.Project{
			ID:   "p5",
			Name: "My App!",
			Path: "/tmp/my-app",
		}
		require.NoError(t, insertProject(t.Context(), db.Queries, nil, original))

		found, err := svc.GetProjectByComposeName(ctx, "myapp")
		require.NoError(t, err)
		assert.Equal(t, original.ID, found.ID)

		cachedProjectID, cached := svc.composeNames.projectID("myapp").Get()
		require.True(t, cached)
		assert.Equal(t, original.ID, cachedProjectID)

		require.NoError(t, db.RestoreProjectName(ctx, database.RestoreProjectNameParams{
			Name: "New Service",
			Path: "/tmp/new-service",
			ID:   original.ID,
		}))

		_, err = svc.GetProjectByComposeName(ctx, "myapp")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "project not found")

		_, cached = svc.composeNames.projectID("myapp").Get()
		assert.False(t, cached)
	})
}

func TestProjectService_PullProjectImages_UpdatesCurrentImageRecordAfterPull(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	sourceRef := "registry.example.com/team/tracked:latest"
	imageRef := "registry.example.com/team/app:1.2.3"
	repository := "registry.example.com/team/app"
	imageID := "sha256:team-app"
	imageDigest := digest.FromString("team-app-digest").String()
	buildRepository := "arcane.local/demo-builder/service"

	server := newImagePullServerWithObserver(t, map[string]mobyImage.InspectResponse{
		sourceRef: {ID: "sha256:rebuilt", RepoTags: []string{sourceRef}},
		imageRef: {
			ID:          imageID,
			RepoTags:    []string{imageRef},
			RepoDigests: []string{repository + "@" + imageDigest},
		},
	}, func(ref, _ string) {
		assert.Equal(t, imageRef, ref)
	}, mobyContainer.Summary{
		ID: "old-container", ImageID: "sha256:unrecorded", Image: sourceRef, State: mobyContainer.StateRunning,
		Labels: map[string]string{"com.docker.compose.project": "compose-pull", "com.docker.compose.service": "worker"},
	})

	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	imageUpdateService := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventService,
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		DockerService:   dockerService,
	})
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB:                 db,
		DockerService:      dockerService,
		RegistryService:    newProjectTestRegistryService(db, dockerService, settingsService),
		ImageUpdateService: imageUpdateService,
		EventService:       eventService,
		SettingsService:    settingsService,
	})
	svc := NewProjectService(ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService:             imageService,
		DockerService:            dockerService,
		BuildService:             testBuildBuilder{sourceRef: sourceRef},
		ImageUpdateService:       imageUpdateService,
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
	})

	projectPath := createComposeProjectDir(t, projectsDir, "compose-pull")
	composeContent := fmt.Sprintf("services:\n  app:\n    image: %s\n  tracked:\n    image: %s\n  worker:\n    image: %s\n  builder:\n    build: .\n", imageRef, sourceRef, sourceRef)
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte(composeContent), 0o644))

	dirName := "compose-pull"
	projectRecord := &database.Project{
		ID:      "project-pull",
		Name:    "compose-pull",
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, projectRecord))

	now := time.Now().UTC().Add(-time.Hour)
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:old-full",
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now,
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:old-short",
		Repository:     "team/app",
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now.Add(time.Minute),
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:build-only",
		Repository:     buildRepository,
		Tag:            "latest",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "latest",
		CheckTime:      now.Add(2 * time.Minute),
	}))

	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID: "sha256:old-source", Repository: "registry.example.com/team/tracked", Tag: "latest",
		UpdateType: imageupdateInternal.UpdateTypeSource, HasUpdate: true, CheckTime: now,
		CurrentVersion: "def456", LatestVersion: new("abc123"),
	}))

	preview := database.ImageUpdate{
		ID: "project::project-pull::tracked", ProjectID: projectRecord.ID, ServiceName: "tracked",
		PolicyKey: imageref.UpdatePolicyKey(sourceRef, nil), UpdateType: imageupdateInternal.UpdateTypeSource,
		HasUpdate: true, CheckTime: now, CurrentVersion: "def456", LatestVersion: new("abc123"),
	}
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(preview)))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID: "project::project-pull::worker", ProjectID: projectRecord.ID, ServiceName: "worker",
		PolicyKey: preview.PolicyKey, UpdateType: imageupdateInternal.UpdateTypeSource,
		HasUpdate: true, CheckTime: now, CurrentVersion: "def456", LatestVersion: new("abc123"),
	}))
	require.NoError(t, svc.PullProjectImages(ctx, projectRecord.ID, io.Discard, types.SystemUser, nil))

	byRef, err := imageService.GetUpdateInfoByImageRefs(ctx, []string{sourceRef})
	require.NoError(t, err)
	require.Contains(t, byRef, sourceRef)
	assert.Equal(t, imageupdateInternal.UpdateTypeSource, byRef[sourceRef].UpdateType)
	assert.Equal(t, "abc123", byRef[sourceRef].CurrentVersion)
	assert.Equal(t, "abc123", byRef[sourceRef].LatestVersion)
	assert.False(t, byRef[sourceRef].HasUpdate)
	oldSource, err := db.GetImageUpdate(ctx, "sha256:old-source")
	require.NoError(t, err)
	assert.True(t, oldSource.HasUpdate)
	rebuilt, err := db.GetImageUpdate(ctx, "sha256:rebuilt")
	require.NoError(t, err)
	assert.False(t, rebuilt.HasUpdate)

	services := []composeTypes.ServiceConfig{{Name: "tracked", Image: sourceRef}}
	previews := svc.details.ServiceUpdateRecords(ctx, []string{projectRecord.ID})
	require.Len(t, previews, 2)
	for _, record := range previews {
		assert.Equal(t, record.ServiceName == "worker", record.HasUpdate)
		if record.ServiceName == "tracked" {
			assert.Equal(t, "abc123", record.CurrentVersion)
		}
	}
	worker := []composeTypes.ServiceConfig{{Name: "worker", Image: sourceRef}}
	assert.True(t, BuildConfiguredUpdateInfo(projectRecord.ID, worker, byRef, previews).HasUpdate)
	assert.False(t, BuildConfiguredUpdateInfo(projectRecord.ID, services, byRef, previews).HasUpdate)
	running := map[string]*types.ImageUpdateInfo{"tracked": oldSource.UpdateInfo()}
	assert.True(t, BuildConfiguredUpdateInfo(projectRecord.ID, services, byRef, previews, running).HasUpdate)

	// Pulling for one container must not mark other containers' old-image records up to date (#2453).
	fullRecord, err := db.GetImageUpdate(t.Context(), "sha256:old-full")
	require.NoError(t, err)
	assert.True(t, fullRecord.HasUpdate)

	shortRecord, err := db.GetImageUpdate(t.Context(), "sha256:old-short")
	require.NoError(t, err)
	assert.True(t, shortRecord.HasUpdate)

	buildRecord, err := db.GetImageUpdate(t.Context(), "sha256:build-only")
	require.NoError(t, err)
	assert.True(t, buildRecord.HasUpdate)

	currentRecord, err := db.GetImageUpdate(t.Context(), imageID)
	require.NoError(t, err)
	assert.False(t, currentRecord.HasUpdate)
	assert.Equal(t, repository, currentRecord.Repository)
	assert.Equal(t, "1.2.3", currentRecord.Tag)
	assert.Equal(t, imageDigest, kit.FromPtr(currentRecord.CurrentDigest))
	assert.Equal(t, imageDigest, kit.FromPtr(currentRecord.LatestDigest))
}

func TestProjectService_RedeployProject_RespectsPullPolicy(t *testing.T) {
	repository := "registry.example.com/team/app"
	imageID := "sha256:team-app-redeploy"
	imageDigest := digest.FromString("team-app-redeploy-digest").String()

	tests := []struct {
		options           *types.ProjectDeployOptions
		name              string
		imageTag          string
		composePullPolicy string
		defaultPullPolicy string
		wantPullCount     int
	}{
		{
			name:              "explicit missing still pulls the latest tag",
			imageTag:          "latest",
			defaultPullPolicy: "missing",
			options:           &types.ProjectDeployOptions{PullPolicy: "missing"},
			wantPullCount:     1,
		},
		{
			name:              "explicit never skips the latest tag",
			imageTag:          "latest",
			defaultPullPolicy: "missing",
			options:           &types.ProjectDeployOptions{PullPolicy: "never"},
			wantPullCount:     0,
		},
		{
			name:              "explicit missing skips pull when image exists locally",
			defaultPullPolicy: "always",
			options:           &types.ProjectDeployOptions{PullPolicy: "missing"},
			wantPullCount:     0,
		},
		{
			name:              "compose missing skips pull when request omits pullPolicy",
			composePullPolicy: "missing",
			defaultPullPolicy: "missing",
			options:           nil,
			wantPullCount:     0,
		},
		{
			name:              "default never skips pull when request omits pullPolicy",
			defaultPullPolicy: "never",
			options:           nil,
			wantPullCount:     0,
		},
		{
			name:              "unset compose and request pullPolicy pulls once by default",
			defaultPullPolicy: "missing",
			options:           nil,
			wantPullCount:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupProjectTestDB(t)
			imageRef := repository + ":" + cmp.Or(tt.imageTag, "1.2.3")

			projectsDir := t.TempDir()
			t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

			settingsService, err := newSettingsServiceForTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))
			require.NoError(t, settingsService.UpdateSetting(ctx, "defaultDeployPullPolicy", tt.defaultPullPolicy))

			pullCount := 0
			server := newImagePullServerWithObserver(t, map[string]mobyImage.InspectResponse{
				imageRef: {
					ID:          imageID,
					RepoTags:    []string{imageRef},
					RepoDigests: []string{repository + "@" + imageDigest},
				},
			}, func(_, _ string) {
				pullCount++
			})

			dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
			eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
			imageUpdateService := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
				DB:              db,
				EventService:    eventService,
				ActivityService: activityInternal.NewActivityService(db, settingsService),
				DockerService:   dockerService,
			})
			imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
				DB:                 db,
				DockerService:      dockerService,
				RegistryService:    newProjectTestRegistryService(db, dockerService, settingsService),
				ImageUpdateService: imageUpdateService,
				EventService:       eventService,
				SettingsService:    settingsService,
			})
			svc := NewProjectService(ProjectServiceParams{
				DB:                       db,
				SettingsService:          settingsService,
				EventService:             eventService,
				ImageService:             imageService,
				DockerService:            dockerService,
				BuildService:             testBuildBuilder{},
				Config:                   loadTestConfig(t),
				KVService:                kvInternal.NewKVService(db),
				ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
				LifecycleService:         NewLifecycleService(LifecycleServiceParams{DB: db, SettingsService: settingsService}),
			})
			svc.composeCoordinator = projects.NewCoordinator(types.ComposeCommands{
				Up: func(_ context.Context, _ types.ComposeUpOptions) error {
					return nil
				},
			})

			projectPath := createComposeProjectDir(t, projectsDir, "compose-redeploy")
			composeContent := fmt.Sprintf("services:\n  app:\n    image: %s\n", imageRef)
			if tt.composePullPolicy != "" {
				composeContent += fmt.Sprintf("    pull_policy: %s\n", tt.composePullPolicy)
			}
			require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte(composeContent), 0o644))

			dirName := "compose-redeploy"
			projectRecord := &database.Project{
				ID:              "project-redeploy",
				GitOpsManagedBy: new("sync-redeploy"),
				Name:            "compose-redeploy",
				DirName:         &dirName,
				Path:            projectPath,
				Status:          ProjectStatusRunning,
			}
			require.NoError(t, insertProject(t.Context(), db.Queries, nil, projectRecord))

			syncRecord := GitOpsSync{
				ID:             "sync-redeploy",
				EnvironmentID:  "0",
				RepositoryID:   "repo-1",
				ProjectID:      &projectRecord.ID,
				ComposePath:    "compose.yaml",
				RedeployPolicy: types.GitOpsRedeployPolicyAlways,
			}
			require.NoError(t, db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{ID: "repo-1"}))
			_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "0"})
			require.NoError(t, environmentErr)
			require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams(syncRecord.GitOpsSync)))
			var reports []types.NotificationDispatchDeployment
			svc.Deployments.Subscribe(func(report types.NotificationDispatchDeployment) { reports = append(reports, report) })
			require.NoError(t, svc.RedeployProject(ctx, RedeployRequest{ProjectID: projectRecord.ID, Actor: types.Actor{ID: "user"}, Options: tt.options}))
			require.Len(t, reports, 1)
			assert.Equal(t, "Manual", reports[0].Source)
			assert.Empty(t, reports[0].Failure)
			storedSync, err := db.GetGitOpsSync(ctx, syncRecord.ID)
			require.NoError(t, err)
			loadedSync, err := LoadGitOpsSync(storedSync)
			require.NoError(t, err)
			loadedSync.Project = projectRecord
			require.NotNil(t, loadedSync.DeployedServices)
			assert.Equal(t, imageRef, loadedSync.DeployedServices.Services["app"].Image)
			changes, known := svc.GitOpsRuntimeDrift(ctx, loadedSync)
			assert.True(t, known)
			assert.Equal(t, []string{"app: missing service"}, changes)
			assert.Equal(t, tt.wantPullCount, pullCount)
		})
	}
}

func TestProjectService_ComposePullSelectedServices_ReconcilesOnlyOnSuccess(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	privateImageRef := "registry.example.com/team/app:9.9.9"
	privateRepository := "registry.example.com/team/app"
	privateImageID := "sha256:team-app-compose"
	privateImageDigest := digest.FromString("team-app-compose-digest").String()
	publicImageRef := "docker.io/library/nginx:1.27"
	publicRepository := "docker.io/library/nginx"
	publicImageID := "sha256:nginx-compose"
	publicImageDigest := digest.FromString("nginx-compose-digest").String()

	pullsByRef := map[string]int{}
	authHeadersByRef := map[string]string{}
	server := newImagePullServerWithObserver(t, map[string]mobyImage.InspectResponse{
		privateImageRef: {
			ID:          privateImageID,
			RepoTags:    []string{privateImageRef},
			RepoDigests: []string{privateRepository + "@" + privateImageDigest},
		},
		publicImageRef: {
			ID:          publicImageID,
			RepoTags:    []string{publicImageRef},
			RepoDigests: []string{publicRepository + "@" + publicImageDigest},
		},
	}, func(fullRef, authHeader string) {
		pullsByRef[fullRef]++
		authHeadersByRef[fullRef] = authHeader
	})

	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	imageUpdateService := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventService,
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		DockerService:   dockerService,
	})
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB:                 db,
		DockerService:      dockerService,
		RegistryService:    newProjectTestRegistryService(db, dockerService, settingsService),
		ImageUpdateService: imageUpdateService,
		EventService:       eventService,
		SettingsService:    settingsService,
	})
	svc := NewProjectService(ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService:             imageService,
		DockerService:            dockerService,
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
	})

	projectDef := &composeTypes.Project{
		Name: "compose-selected",
		Services: composeTypes.Services{
			"app": {
				Name:  "app",
				Image: privateImageRef,
			},
			"app-copy": {
				Name:  "app-copy",
				Image: privateImageRef,
			},
			"sidecar": {
				Name:  "sidecar",
				Image: publicImageRef,
			},
			"builder": {
				Name:  "builder",
				Build: &composeTypes.BuildConfig{Context: "."},
			},
		},
	}

	now := time.Now().UTC().Add(-time.Hour)
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:selected-old",
		Repository:     privateRepository,
		Tag:            "9.9.9",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "9.9.9",
		CheckTime:      now,
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:sidecar-old",
		Repository:     publicRepository,
		Tag:            "1.27",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "1.27",
		CheckTime:      now,
	}))

	credentials := []types.ContainerRegistryCredential{{
		URL:      "https://registry.example.com",
		Username: "arcane-user",
		Token:    "arcane-token",
		Enabled:  true,
	}}

	svc.composeCoordinator = projects.NewCoordinator(types.ComposeCommands{
		Stop: func(context.Context, types.ComposeTarget) error {
			return nil
		},
		Up: func(context.Context, types.ComposeUpOptions) error {
			return nil
		},
	})
	require.NoError(t, svc.composeCoordinator.UpdateServices(ctx, types.ComposeServiceUpdate{
		Project:  projectDef,
		Services: []string{"app", "app-copy", "sidecar", "builder"},
		Images:   svc.deployment.ImageOperations(nil, credentials, nil),
	}))
	assert.Equal(t, 1, pullsByRef[privateImageRef], "duplicate service refs should only be pulled once")
	assert.Equal(t, 1, pullsByRef[publicImageRef], "selected public image should still be pulled")
	assert.Len(t, pullsByRef, 2, "build-backed services should not trigger image pulls")

	privateAuth := decodeRegistryAuth(t, authHeadersByRef[privateImageRef])
	assert.Equal(t, "arcane-user", privateAuth.Username)
	assert.Equal(t, "arcane-token", privateAuth.Password)
	assert.Equal(t, "registry.example.com", privateAuth.ServerAddress)
	assert.Empty(t, authHeadersByRef[publicImageRef], "public image pull should not receive unrelated registry auth")

	// sha256:selected-old may still be in use by another container (#2453).
	selectedRecord, err := db.GetImageUpdate(t.Context(), "sha256:selected-old")
	require.NoError(t, err)
	assert.True(t, selectedRecord.HasUpdate)

	sidecarRecord, err := db.GetImageUpdate(t.Context(), "sha256:sidecar-old")
	require.NoError(t, err)
	assert.True(t, sidecarRecord.HasUpdate)

	privateCurrentRecord, err := db.GetImageUpdate(t.Context(), privateImageID)
	require.NoError(t, err)
	assert.False(t, privateCurrentRecord.HasUpdate)
	assert.Equal(t, privateImageDigest, kit.FromPtr(privateCurrentRecord.LatestDigest))

	publicCurrentRecord, err := db.GetImageUpdate(t.Context(), publicImageID)
	require.NoError(t, err)
	assert.False(t, publicCurrentRecord.HasUpdate)
	assert.Equal(t, publicImageDigest, kit.FromPtr(publicCurrentRecord.LatestDigest))
}

func TestProjectService_UpdateProjectServicesHardFailsWhenPullFails(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	imageRef := "registry.example.com/team/app:9.9.9"
	failingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/images/create") {
			http.Error(w, "compose pull failed", http.StatusUnauthorized)
			return
		}
		projectRuntimeDockerHandler(nil)(w, r)
	}))
	t.Cleanup(failingServer.Close)

	dockerService := newSettingsDockerService(t, newTestDockerClient(t, failingServer))
	imageUpdateService := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		DockerService:   dockerService,
	})
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB:                 db,
		DockerService:      dockerService,
		RegistryService:    newProjectTestRegistryService(db, dockerService, settingsService),
		ImageUpdateService: imageUpdateService,
		EventService:       eventInternal.NewEventService(db, &config.Config{}, nil),
		SettingsService:    settingsService,
	})

	projectPath := createComposeProjectDir(t, projectsDir, "compose-update-pull-fail")
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(
				projectPath,
				"compose.yaml",
			),
			[]byte(
				"services:\n  app:\n    image: "+imageRef+"\n    labels:\n      com.getarcaneapp.arcane.updater.strategy: digest\n",
			),
			0o644,
		),
	)

	projectRecord := &database.Project{
		ID:      "project-update-pull-fail",
		Name:    "compose-update-pull-fail",
		DirName: new("compose-update-pull-fail"),
		Path:    projectPath,
		Status:  ProjectStatusRunning,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, projectRecord))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:selected-old",
		Repository:     "registry.example.com/team/app",
		Tag:            "9.9.9",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "9.9.9",
		CheckTime:      time.Now().UTC().Add(-time.Hour),
	}))

	originalComposeUp := composeUpProjectServices
	t.Cleanup(func() {
		composeUpProjectServices = originalComposeUp
	})
	upCalled := false
	composeUpProjectServices = func(context.Context, types.ComposeUpOptions) error {
		upCalled = true
		return errors.New("compose up should not run")
	}

	svc := NewProjectService(ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService:             imageService,
		DockerService:            dockerService,
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
	})
	err = svc.UpdateProjectServices(ctx, projectRecord.ID, ServiceUpdateOptions{
		User:         types.SystemUser,
		Services:     []string{"app"},
		DiscoverTags: true,
	})
	require.Error(t, err)
	require.ErrorContains(t, err, "pull updated service images")
	assert.False(t, upCalled, "compose up must not run after a pull failure")

	persistedProject, err := db.GetProject(t.Context(), projectRecord.ID)
	require.NoError(t, err)
	assert.Equal(t, ProjectStatusRunning, persistedProject.Status)

	persistedRecord, err := db.GetImageUpdate(t.Context(), "sha256:selected-old")
	require.NoError(t, err)
	assert.True(t, persistedRecord.HasUpdate)
}

func TestProjectService_UpdateProjectServicesForcesRecreate(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	imageRef := "registry.example.com/team/app:9.9.9"
	repository := "registry.example.com/team/app"
	imageID := "sha256:project-update-force"
	imageDigest := digest.FromString("project-update-force-digest").String()

	server := newImagePullServerWithObserver(t, map[string]mobyImage.InspectResponse{
		imageRef: {
			ID:          imageID,
			RepoTags:    []string{imageRef},
			RepoDigests: []string{repository + "@" + imageDigest},
		},
		projects.BuildLocalImageTag("project-update-force", "compose-update-force", "sidecar"): {ID: "sha256:previous-image"},
		"busybox:latest": {ID: "sha256:pending-patch"},
	}, func(fullRef, _ string) {
		assert.Equal(t, imageRef, fullRef, "namespace dependents must not be pulled")
	})

	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	imageUpdateService := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		DockerService:   dockerService,
	})
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB:                 db,
		DockerService:      dockerService,
		RegistryService:    newProjectTestRegistryService(db, dockerService, settingsService),
		ImageUpdateService: imageUpdateService,
		EventService:       eventService,
		SettingsService:    settingsService,
	})

	projectPath := createComposeProjectDir(t, projectsDir, "compose-update-force")
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(
				projectPath,
				"compose.yaml",
			),
			[]byte(
				"services:\n  app:\n    image: "+imageRef+"\n    labels:\n      com.getarcaneapp.arcane.updater.strategy: digest\n  sidecar:\n    build: ."+
					"\n    network_mode: service:app\n  dormant:\n    image: busybox:latest\n    network_mode: "+
					"service:app\n  never:\n    image: busybox:latest\n    pid: service:app\n  gated:\n    image: "+
					"busybox:latest\n    network_mode: service:app\n    profiles: [extra]\n"+
					"  consumer:\n    image: busybox:latest\n    depends_on: [arcane]\n  provider:\n    image: busybox:latest\n  arcane:\n    network_mode: service:provider\n    image: "+
					"busybox:latest\n",
			),
			0o644,
		),
	)

	composeContainer := func(service string, state mobyContainer.ContainerState) mobyContainer.Summary {
		return mobyContainer.Summary{
			ID:      service + "-container",
			ImageID: "sha256:previous-image",
			Names:   []string{"/compose-update-force-" + service + "-1"},
			State:   state,
			Labels:  map[string]string{api.ProjectLabel: "compose-update-force", api.ServiceLabel: service, api.ConfigHashLabel: service + "-hash"},
		}
	}
	currentID, _ := cgroup.CurrentContainerID()
	runtimeServer := newProjectRuntimeDockerServer(t, []mobyContainer.Summary{
		composeContainer("app", mobyContainer.StateRunning),
		composeContainer("sidecar", mobyContainer.StateRunning),
		composeContainer("dormant", mobyContainer.StateExited),
		{
			ID:    cmp.Or(currentID, "arcane-container"),
			State: mobyContainer.StateRunning,
			Labels: map[string]string{
				api.ProjectLabel:    "compose-update-force",
				api.ServiceLabel:    "arcane",
				api.ConfigHashLabel: "arcane-hash",
				labels.LabelArcane:  "true",
			},
		},
	})
	t.Setenv("DOCKER_HOST", dockerHostFromProjectRuntimeServerURL(t, runtimeServer.URL))

	projectRecord := &database.Project{
		ID:      "project-update-force",
		Name:    "compose-update-force",
		DirName: new("compose-update-force"),
		Path:    projectPath,
		Status:  ProjectStatusRunning,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, projectRecord))

	originalComposeStop := composeStopProjectServices
	originalComposeUp := composeUpProjectServices
	t.Cleanup(func() {
		composeStopProjectServices = originalComposeStop
		composeUpProjectServices = originalComposeUp
	})
	var stopped []string
	composeStopProjectServices = func(_ context.Context, target types.ComposeTarget) error {
		stopped = target.Services
		return nil
	}
	upCalled := false
	forceRecreate := false
	composeUpProjectServices = func(_ context.Context, opts types.ComposeUpOptions) error {
		assert.True(t, eventService.Correlation.ShouldSuppress("container", "replacement", "app", opts.Project.Name))
		assert.False(t, eventService.Correlation.ShouldSuppress("image", "pulled-image", "", ""))
		upCalled = true
		assert.Equal(t, []string{"app", "dormant", "sidecar"}, opts.Project.ServiceNames(), "stopped dependents stay in the model for recreation")
		forceRecreate = opts.ForceRecreate
		assert.Equal(t, []string{"app", "sidecar"}, opts.Services, "stopped dependents are not started")
		assert.False(t, opts.RemoveOrphans)
		return errors.New("compose up failed after assertion")
	}

	svc := NewProjectService(ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventService,
		ImageService:             imageService,
		DockerService:            newSettingsDockerService(t, newTestDockerClient(t, runtimeServer)),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
	})
	require.ErrorIs(t, svc.DeployProject(ctx, projectRecord.ID, types.SystemUser, &types.ProjectDeployOptions{ForceRecreate: true}), common.ErrSelfRedeployBlocked)
	require.ErrorIs(t, svc.RedeployProject(ctx, RedeployRequest{ProjectID: projectRecord.ID, Actor: types.SystemUser}), common.ErrSelfRedeployBlocked)
	for _, services := range [][]string{nil, {"arcane"}, {"provider"}, {"consumer"}} {
		require.ErrorIs(t, svc.UpdateProjectServices(ctx, projectRecord.ID, ServiceUpdateOptions{
			User:     types.SystemUser,
			Services: services,
		}), common.ErrSelfRedeployBlocked, "services %v", services)
	}
	composePath := filepath.Join(projectPath, "compose.yaml")
	original, err := os.ReadFile(composePath)
	require.NoError(t, err)
	require.ErrorIs(t, svc.UpdateProjectServiceImages(ctx, projectRecord.ID, map[string]updater.ServiceImageChange{
		"arcane": {ExpectedRef: "busybox:latest", TargetRef: "busybox:stable"},
	}, ServiceUpdateOptions{User: types.SystemUser}), common.ErrSelfRedeployBlocked)
	unchanged, err := os.ReadFile(composePath)
	require.NoError(t, err)
	require.Equal(t, original, unchanged)
	err = svc.UpdateProjectServices(ctx, projectRecord.ID, ServiceUpdateOptions{
		User:         types.SystemUser,
		Services:     []string{"app"},
		PatchTargets: map[string]string{"app-container": "compose-update-force/app"},
		PinnedImages: map[string]string{imageRef: imageID},
	})
	require.ErrorContains(t, err, "cannot recreate compose-update-force/dormant without an unapproved image change")
	assert.Empty(t, stopped)
	assert.False(t, upCalled)

	err = svc.UpdateProjectServices(ctx, projectRecord.ID, ServiceUpdateOptions{
		User:         types.SystemUser,
		Services:     []string{"app"},
		DiscoverTags: true,
	})
	require.Error(t, err)
	assert.False(t, eventService.Correlation.ShouldSuppress("container", "unrelated", "unrelated", "other-project"))
	assert.True(t, upCalled)
	assert.Equal(t, []string{"app", "sidecar"}, stopped)
	assert.True(t, forceRecreate, "service updates must force recreate after pulling the updated image")

	// The new tag also changes the Compose name to the project running Arcane.
	envPath := filepath.Join(projectPath, ".env")
	const env = "VERSION=old\n"
	require.NoError(t, os.WriteFile(envPath, []byte(env), 0o600))
	require.NoError(t, os.WriteFile(composePath, []byte("name: compose-update-${VERSION}\nservices:\n  arcane:\n    image: app:${VERSION}\n"), 0o600))
	require.ErrorIs(t, svc.UpdateProjectServiceImages(ctx, projectRecord.ID, map[string]updater.ServiceImageChange{
		"arcane": {ExpectedRef: "app:old", TargetRef: "app:force"},
	}, ServiceUpdateOptions{User: types.SystemUser}), common.ErrSelfRedeployBlocked)
	savedEnv, err := os.ReadFile(envPath)
	require.NoError(t, err)
	require.Equal(t, env, string(savedEnv))
}

func (m *fakeProjectVolumeRenameMigration) Apply(context.Context) error {
	m.applyCalled = true
	return m.applyErr
}

func (m *fakeProjectVolumeRenameMigration) Rollback(context.Context) error {
	m.rollbackCalled = true
	return m.rollbackErr
}

func (m *fakeProjectVolumeRenameMigration) Commit(context.Context) error {
	m.commitCalled = true
	return m.commitErr
}

func TestProjectService_UpdateProject_RenameFailsWhenVolumeMigrationPreparationFails(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = io.WriteString(w, "OK")
		case strings.HasSuffix(r.URL.Path, "/version"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, map[string]string{
				"ApiVersion":    "1.41",
				"MinAPIVersion": "1.24",
				"Version":       "24.0.0",
			})) {
				return
			}
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/bar_data"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, map[string]any{
				"Name": "bar_data",
			})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dockerServer.Close)
	t.Setenv("DOCKER_HOST", dockerHostFromProjectRuntimeServerURL(t, dockerServer.URL))

	dockerService := newSettingsDockerService(t, newTestDockerClient(t, dockerServer))
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            dockerService,
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
	})

	originalDirName := "Foo"
	originalPath := createComposeProjectDir(t, projectsDir, originalDirName)
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(
				originalPath,
				"compose.yaml",
			),
			[]byte(
				"services:\n  app:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data:\n    driver: local\n",
			),
			0o644,
		),
	)

	project := &database.Project{
		ID:      "proj-volume-conflict",
		Name:    "Foo",
		DirName: &originalDirName,
		Path:    originalPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{Name: new("bar")}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "target volume already exists")
	assert.DirExists(t, originalPath)
	assert.DirNotExists(t, filepath.Join(projectsDir, "bar"))

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	assert.Equal(t, "Foo", fromDB.Name)
	assert.Equal(t, originalPath, fromDB.Path)
}

func TestProjectService_UpdateProject_VolumeCopyKeepsDirectoryConsistentAndRollsBackOnCancel(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	originalDirName := "Foo"
	originalPath := createComposeProjectDir(t, projectsDir, originalDirName)
	targetPath := filepath.Join(projectsDir, "bar")
	composeYAML := "services:\n  app:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data:\n    driver: local\n"
	require.NoError(t, os.WriteFile(filepath.Join(originalPath, "compose.yaml"), []byte(composeYAML), 0o644))

	project := &database.Project{
		ID:      "proj-volume-copy-cancel",
		Name:    "Foo",
		DirName: &originalDirName,
		Path:    originalPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	updateCtx, cancelUpdate := context.WithCancel(ctx)
	defer cancelUpdate()

	var (
		mu                sync.Mutex
		existingVolumes   = map[string]mobyVolume.Volume{"foo_data": {Name: "foo_data", Driver: "local"}}
		containerSeq      atomic.Int32
		copyIntercepted   atomic.Bool
		midCopyDirIntact  atomic.Bool
		midCopyTargetFree atomic.Bool
		midCopyReadable   atomic.Bool
		midCopyPhase      atomic.Value
		svc               *ProjectService
	)
	kvService := kvInternal.NewKVService(db)

	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = io.WriteString(w, "OK")
		case strings.HasSuffix(r.URL.Path, "/version"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]string{
				"ApiVersion":    "1.41",
				"MinAPIVersion": "1.24",
				"Version":       "24.0.0",
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, []mobyContainer.Summary{})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]any{"Id": "sha256:helper"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/volumes/create"):
			var req struct {
				Name   string `json:"Name"`
				Driver string `json:"Driver"`
			}
			_ = json.UnmarshalRead(r.Body, &req)
			vol := mobyVolume.Volume{Name: req.Name, Driver: cmp.Or(req.Driver, "local")}
			mu.Lock()
			existingVolumes[req.Name] = vol
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.MarshalWrite(w, vol)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/volumes/"):
			name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			mu.Lock()
			vol, ok := existingVolumes[name]
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, vol)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/volumes/"):
			name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			mu.Lock()
			_, ok := existingVolumes[name]
			delete(existingVolumes, name)
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/create"):
			id := fmt.Sprintf("holder-%d", containerSeq.Add(1))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.MarshalWrite(w, map[string]string{"Id": id})
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/containers/"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/archive"):
			w.Header().Set("X-Docker-Container-Path-Stat", "e30=")
			w.Header().Set("Content-Type", "application/x-tar")
			_, _ = w.Write(make([]byte, 1024))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/archive"):
			copyIntercepted.Store(true)
			if _, statErr := os.Stat(filepath.Join(originalPath, "compose.yaml")); statErr == nil {
				midCopyDirIntact.Store(true)
			}
			if _, statErr := os.Stat(targetPath); errors.Is(statErr, os.ErrNotExist) {
				midCopyTargetFree.Store(true)
			}
			if details, detailsErr := svc.GetProjectDetails(ctx, project.ID, types.ProjectDetailsOptions{IncludeComposeContent: true}); detailsErr == nil && details.ComposeContent == composeYAML {
				midCopyReadable.Store(true)
			}
			if raw, ok, kvErr := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID); kvErr == nil && ok {
				var journal types.ProjectRenameJournal
				if json.Unmarshal([]byte(raw), &journal) == nil {
					midCopyPhase.Store(journal.Phase)
				}
			}
			cancelUpdate()
			w.WriteHeader(http.StatusRequestTimeout)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dockerServer.Close)
	t.Setenv("DOCKER_HOST", dockerHostFromProjectRuntimeServerURL(t, dockerServer.URL))

	dockerService := newSettingsDockerService(t, newTestDockerClient(t, dockerServer))
	svc = NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            dockerService,
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvService,
		ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
	})

	_, err = svc.UpdateProject(updateCtx, project.ID, types.ProjectEdit{Name: new("bar")}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.Error(t, err)
	assert.True(t, copyIntercepted.Load())
	assert.True(t, midCopyDirIntact.Load(), "source directory must remain in place while copying volumes")
	assert.True(t, midCopyTargetFree.Load(), "target directory must not be created while copying volumes")
	assert.True(t, midCopyReadable.Load(), "project details must remain readable while copying volumes")
	assert.Equal(t, types.ProjectRenameJournalPhaseTargetsCopied, midCopyPhase.Load())

	assert.DirExists(t, originalPath)
	assert.DirNotExists(t, targetPath)

	mu.Lock()
	_, sourceStillExists := existingVolumes["foo_data"]
	_, targetStillExists := existingVolumes["bar_data"]
	mu.Unlock()
	assert.True(t, sourceStillExists, "source volume must remain intact after cancelled rename")
	assert.False(t, targetStillExists, "target volume must be rolled back even when update context is cancelled")

	_, journalStillExists, kvErr := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, kvErr)
	assert.False(t, journalStillExists, "rename journal must be cleared even when update context is cancelled")

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	assert.Equal(t, "Foo", fromDB.Name)
	assert.Equal(t, originalPath, fromDB.Path)
}

func TestProjectService_PrepareProjectRenameVolumeMigrationForUpdate_UsesComposePreview(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			http.NotFound(w, r)
		case strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, map[string]any{
				"Name":   "nginx_data",
				"Driver": "local",
				"Labels": map[string]string{
					api.ProjectLabel: "nginx",
					api.VolumeLabel:  "data",
				},
			})) {
				return
			}
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dockerServer.Close)

	dockerService := newSettingsDockerService(t, newTestDockerClient(t, dockerServer))
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            dockerService,
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, dockerService, settingsService),
	})

	projectPath := filepath.Join(projectsDir, "nginx")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	oldCompose := "services:\n  app:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data:\n    driver: local\n"
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte(oldCompose), 0o644))

	project := &database.Project{
		ID:      "proj-preview-volume-rename",
		Name:    "nginx",
		DirName: new("nginx"),
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}

	t.Run("skips volume made explicit in pending compose", func(t *testing.T) {
		newCompose := "services:\n  app:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data:\n    name: fixed-data\n"

		migration, prepareErr := svc.prepareProjectRenameVolumeMigration(ctx, project, "web", projectsDir, projectsDir, &newCompose, nil, nil, nil)

		require.NoError(t, prepareErr)
		require.Nil(t, migration)
		bytes, readErr := os.ReadFile(filepath.Join(projectPath, "compose.yaml"))
		require.NoError(t, readErr)
		require.Equal(t, oldCompose, string(bytes))
		require.Empty(t, projectUpdatePreviewDirs(t, projectsDir))
	})

	t.Run("plans unchanged auto-managed volume from pending compose", func(t *testing.T) {
		newCompose := "services:\n  app:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data:\n    driver: local\n"

		migration, prepareErr := svc.prepareProjectRenameVolumeMigration(ctx, project, "web", projectsDir, projectsDir, &newCompose, nil, nil, nil)

		require.NoError(t, prepareErr)
		require.NotNil(t, migration)
		journalSource, ok := migration.(types.VolumeJournalSource)
		require.True(t, ok)
		journalVolumes := journalSource.JournalVolumes()
		require.Len(t, journalVolumes, 1)
		require.Equal(t, "data", journalVolumes[0].Key)
		require.Equal(t, "nginx_data", journalVolumes[0].OldName)
		require.Equal(t, "web_data", journalVolumes[0].NewName)
		require.Empty(t, projectUpdatePreviewDirs(t, projectsDir))
	})

	t.Run("plans interpolated explicit name from pending compose", func(t *testing.T) {
		newCompose := "services:\n  app:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data:\n    name: ${DATA_VOLUME:-nginx_data}\n"

		migration, prepareErr := svc.prepareProjectRenameVolumeMigration(ctx, project, "web", projectsDir, projectsDir, &newCompose, nil, nil, nil)

		require.NoError(t, prepareErr)
		require.NotNil(t, migration)
		journalSource, ok := migration.(types.VolumeJournalSource)
		require.True(t, ok)
		journalVolumes := journalSource.JournalVolumes()
		require.Len(t, journalVolumes, 1)
		require.Equal(t, "data", journalVolumes[0].Key)
		require.Equal(t, "nginx_data", journalVolumes[0].OldName)
		require.Equal(t, "web_data", journalVolumes[0].NewName)
		require.Empty(t, projectUpdatePreviewDirs(t, projectsDir))
	})
}

func TestProjectService_ApplyProjectUpdateWithRenameJournal_RollsBackVolumeMigrationWhenProjectSaveFails(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	migration := &fakeProjectVolumeRenameMigration{}

	databaseTesting.Exec(t, db, `CREATE TRIGGER reject_update BEFORE UPDATE ON projects BEGIN SELECT RAISE(ABORT, 'forced project save failure'); END`)

	originalDirName := "Foo"
	originalPath := createComposeProjectDir(t, projectsDir, originalDirName)

	project := &database.Project{
		ID:      "proj-volume-save-fail",
		Name:    "Foo",
		DirName: &originalDirName,
		Path:    originalPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	projectForUpdate := *project
	err = svc.applyProjectUpdate(ctx, &projectForUpdate, "bar", projectsync.ProjectFilesUpdate{ProjectsDirectory: projectsDir, ProjectRoot: projectsDir}, migration, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "forced project save failure")
	assert.True(t, migration.applyCalled)
	assert.False(t, migration.commitCalled)
	assert.True(t, migration.rollbackCalled)
}

func TestProjectService_ApplyProjectUpdateWithRenameJournal_SucceedsCommittedRenameWhenSourceCleanupFails(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	migration := &fakeProjectVolumeRenameMigration{
		commitErr: errors.New("source cleanup failed"),
	}

	originalDirName := "Foo"
	originalPath := createComposeProjectDir(t, projectsDir, originalDirName)

	project := &database.Project{
		ID:      "proj-volume-cleanup-fail",
		Name:    "Foo",
		DirName: &originalDirName,
		Path:    originalPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	projectForUpdate := *project
	err = svc.applyProjectUpdate(ctx, &projectForUpdate, "bar", projectsync.ProjectFilesUpdate{ProjectsDirectory: projectsDir, ProjectRoot: projectsDir}, migration, nil)
	require.NoError(t, err)
	require.True(t, migration.applyCalled)
	require.True(t, migration.commitCalled)
	require.False(t, migration.rollbackCalled)
	require.DirNotExists(t, originalPath)
	require.DirExists(t, filepath.Join(projectsDir, "bar"))

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	require.Equal(t, "bar", fromDB.Name)
	require.Equal(t, filepath.Join(projectsDir, "bar"), fromDB.Path)
}

func TestProjectService_UpdateProject_RenamesDirectoryWhenNameChanges(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newSettingsDockerService(t, newTestDockerClient(t, configureProjectRuntimeDocker(t, nil))),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newSettingsDockerService(t, newTestDockerClient(t, configureProjectRuntimeDocker(t, nil))), settingsService),
	})

	originalDirName := "Foo"
	originalPath := createComposeProjectDir(t, projectsDir, originalDirName)

	project := &database.Project{
		ID:      "proj-1",
		Name:    "Foo",
		DirName: &originalDirName,
		Path:    originalPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	updated, err := svc.UpdateProject(ctx, project.ID, types.ProjectEdit{Name: new("bar")}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.NoError(t, err)

	expectedPath := filepath.Join(projectsDir, "bar")
	assert.Equal(t, "bar", updated.Name)
	assert.Equal(t, expectedPath, updated.Path)
	require.NotNil(t, updated.DirName)
	assert.Equal(t, "bar", *updated.DirName)
	assert.DirNotExists(t, originalPath)
	assert.DirExists(t, expectedPath)

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	assert.Equal(t, "bar", fromDB.Name)
	assert.Equal(t, expectedPath, fromDB.Path)
	require.NotNil(t, fromDB.DirName)
	assert.Equal(t, "bar", *fromDB.DirName)
}

func TestProjectService_UpdateProject_RenameFailsWhenTargetDirectoryExists(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newSettingsDockerService(t, newTestDockerClient(t, configureProjectRuntimeDocker(t, nil))),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newSettingsDockerService(t, newTestDockerClient(t, configureProjectRuntimeDocker(t, nil))), settingsService),
	})

	originalDirName := "Foo"
	originalPath := createComposeProjectDir(t, projectsDir, originalDirName)

	targetPath := filepath.Join(projectsDir, "bar")
	require.NoError(t, os.MkdirAll(targetPath, 0o755))

	project := &database.Project{
		ID:      "proj-2",
		Name:    "Foo",
		DirName: &originalDirName,
		Path:    originalPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{Name: new("bar")}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "project directory already exists")
	assert.DirExists(t, originalPath)
	assert.DirExists(t, targetPath)

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	assert.Equal(t, "Foo", fromDB.Name)
	assert.Equal(t, originalPath, fromDB.Path)
	require.NotNil(t, fromDB.DirName)
	assert.Equal(t, "Foo", *fromDB.DirName)
}

func TestProjectService_UpdateProject_RenameRejectsStaleStoppedWhenRuntimeIsRunning(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	server := configureProjectRuntimeDocker(t, []mobyContainer.Summary{
		{
			ID:     "app-container",
			Names:  []string{"/foo-app-1"},
			Image:  "nginx:alpine",
			State:  mobyContainer.StateRunning,
			Status: "Up 30 seconds",
			Labels: map[string]string{
				api.ProjectLabel:    "foo",
				api.ServiceLabel:    "app",
				api.ConfigHashLabel: "app-hash",
				api.WorkingDirLabel: filepath.Join(projectsDir, "Foo"),
			},
		},
	})
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newSettingsDockerService(t, newTestDockerClient(t, server)),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newSettingsDockerService(t, newTestDockerClient(t, server)), settingsService),
	})

	originalDirName := "Foo"
	originalPath := createComposeProjectDir(t, projectsDir, originalDirName)

	project := &database.Project{
		ID:      "proj-stale-stopped-running-rename",
		Name:    "Foo",
		DirName: &originalDirName,
		Path:    originalPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{Name: new("bar")}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "project must be stopped before renaming (current status: running)")
	assert.DirExists(t, originalPath)
	assert.DirNotExists(t, filepath.Join(projectsDir, "bar"))

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	assert.Equal(t, "Foo", fromDB.Name)
	assert.Equal(t, originalPath, fromDB.Path)
	assert.Equal(t, ProjectStatusStopped, fromDB.Status)
}

func TestProjectService_RecoverStuckProjectStatuses(t *testing.T) {
	tests := []struct {
		name       string
		saved      string
		want       string
		containers []mobyContainer.Summary
	}{
		{
			name:  "deploying with running containers becomes running",
			saved: ProjectStatusDeploying,
			containers: []mobyContainer.Summary{
				{
					ID:     "app-container",
					Names:  []string{"/foo-app-1"},
					Image:  "nginx:alpine",
					State:  mobyContainer.StateRunning,
					Status: "Up 30 seconds",
					Labels: map[string]string{
						api.ProjectLabel: "foo",
						api.ServiceLabel: "app",
					},
				},
			},
			want: ProjectStatusRunning,
		},
		{
			// Compose services without a container are reported as stopped.
			name:  "restarting without containers becomes stopped",
			saved: ProjectStatusRestarting,
			want:  ProjectStatusStopped,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupProjectTestDB(t)
			ctx := t.Context()

			projectsDir := t.TempDir()
			t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

			settingsService, err := newSettingsServiceForTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

			var inventoryReads atomic.Int32
			handler := projectRuntimeDockerHandler(tt.containers)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Compose also lists containers with project filters.
				if strings.HasSuffix(r.URL.Path, "/containers/json") && r.URL.Query().Get("filters") == "" {
					inventoryReads.Add(1)
				}
				handler(w, r)
			}))
			t.Cleanup(server.Close)
			t.Setenv("DOCKER_HOST", dockerHostFromProjectRuntimeServerURL(t, server.URL))
			svc := NewProjectService(ProjectServiceParams{
				DB:              db,
				SettingsService: settingsService,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
					DB: db,
				}),
				DockerService:            newSettingsDockerService(t, newTestDockerClient(t, server)),
				BuildService:             testBuildBuilder{},
				Config:                   loadTestConfig(t),
				KVService:                kvInternal.NewKVService(db),
				ContainerRegistryService: newProjectTestRegistryService(db, newSettingsDockerService(t, newTestDockerClient(t, server)), settingsService),
			})

			dirName := "foo"
			project := &database.Project{
				ID:      "proj-stuck",
				Name:    "foo",
				DirName: &dirName,
				Path:    createComposeProjectDir(t, projectsDir, dirName),
				Status:  tt.saved,
			}
			require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

			require.NoError(t, svc.RecoverStuckProjectStatuses(ctx))
			assert.Equal(t, int32(1), inventoryReads.Load())

			fromDB, err := db.GetProject(t.Context(), project.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, fromDB.Status)
			assert.Equal(t, 1, fromDB.ServiceCount)
			assert.Equal(t, len(tt.containers), fromDB.RunningCount)
		})
	}
}

func (r rejectedRevisions) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if !strings.Contains(query, "INSERT INTO project_revisions") {
		return r.DBTX.ExecContext(ctx, query, args...)
	}
	r.beforeInsert()
	return nil, errors.New("revision rejected")
}

func TestProjectService_UpdateProject_FailedCapturePreservesHostEdit(t *testing.T) {
	ctx := t.Context()
	svc, proj, path := newProjectServiceForOverrideTest(t, "capture-conflict")
	env := filepath.Join(path, "project.env")
	require.NoError(t, os.WriteFile(env, []byte("PORT=8080\n"), 0o600))
	compose := filepath.Join(path, "compose.yaml")
	hostEdit := "services:\n  app:\n    image: nginx:1.28\n"
	svc.db = &database.DB{
		DB: svc.db.DB,
		Queries: database.New(rejectedRevisions{DBTX: svc.db.ConnPool, beforeInsert: func() {
			require.FileExists(t, filepath.Join(path, ".env"))
			require.NoError(t, os.WriteFile(compose, []byte(hostEdit), 0o600))
		}}),
	}
	_, err := svc.UpdateProject(ctx, proj.ID, types.ProjectEdit{ComposeContent: new("services: {}\n")}, types.SystemUser)
	require.ErrorContains(t, err, "revision rejected")
	require.FileNotExists(t, filepath.Join(path, ".env"))
	restoredEnv, err := os.ReadFile(env)
	require.NoError(t, err)
	require.Equal(t, "PORT=8080\n", string(restoredEnv))
	content, err := os.ReadFile(compose)
	require.NoError(t, err)
	require.Equal(t, hostEdit, string(content))
}

func TestProjectService_UpdateProject_RebuiltEnvSelectsRevisionTarget(t *testing.T) {
	ctx := t.Context()
	svc, proj, path := newProjectServiceForOverrideTest(t, "rebuilt-env")
	original := "services:\n  app:\n    image: nginx:1.27\n"
	require.NoError(t, os.WriteFile(filepath.Join(path, "alt.yaml"), []byte(original), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(path, "project.env"), []byte("COMPOSE_FILE=alt.yaml\n"), 0o600))
	updated := "services:\n  app:\n    image: nginx:1.28\n"
	details, err := svc.GetProjectDetails(ctx, proj.ID, types.ProjectDetailsOptions{IncludeComposeContent: true})
	require.NoError(t, err)
	_, err = svc.UpdateProject(ctx, proj.ID, types.ProjectEdit{ComposeContent: &updated, ExpectedComposeHash: details.ComposeHash}, types.SystemUser)
	require.ErrorIs(t, err, common.ErrConflict)
	require.FileNotExists(t, filepath.Join(path, ".env"))
	require.FileExists(t, filepath.Join(path, "project.env"))

	_, err = svc.UpdateProject(ctx, proj.ID, types.ProjectEdit{ComposeContent: &updated}, types.SystemUser)
	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(path, "alt.yaml"))
	require.NoError(t, err)
	require.Equal(t, updated, string(content))
	entries, _, err := svc.ListProjectRevisions(ctx, proj.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	previous, err := svc.GetProjectRevision(ctx, proj.ID, entries[0].ID)
	require.NoError(t, err)
	require.Equal(t, "alt.yaml", previous.ComposeFileName)
	require.Equal(t, original, previous.ComposeContent)
}

func TestProjectService_UpdateProject_EnvRetargetWithoutComposePayloadPreservesNewBase(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "retarget-omit"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))

	baseContent := "services:\n  base:\n    image: nginx:alpine\n"
	altContent := "services:\n  alt:\n    image: busybox:latest\n"
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte(baseContent), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "alt.yaml"), []byte(altContent), 0o644))

	project := &database.Project{
		ID:      "proj-retarget-omit",
		Name:    dirName,
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	// An env-only retarget switches the selection without touching either file.
	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{EnvContent: new("COMPOSE_FILE=alt.yaml\n")}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.NoError(t, err)

	altOnDisk, readErr := os.ReadFile(filepath.Join(projectPath, "alt.yaml"))
	require.NoError(t, readErr)
	assert.Equal(t, altContent, string(altOnDisk), "the newly selected base must keep its own content")

	baseOnDisk, readErr := os.ReadFile(filepath.Join(projectPath, "compose.yaml"))
	require.NoError(t, readErr)
	assert.Equal(t, baseContent, string(baseOnDisk))

	envOnDisk, readErr := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, readErr)
	assert.Contains(t, string(envOnDisk), "COMPOSE_FILE=alt.yaml")
}

func TestProjectService_CreateProject_CommitsWorkspaceAndConfigurationTogether(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()
	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	uploadIndex := 0
	manifest := types.CreateProjectWorkspaceManifest{FileChanges: []types.WorkspaceFileChange{{
		Operation: types.FileOpCreateFile, RelativePath: "config/app.txt", UploadIndex: &uploadIndex,
	}}}

	created, err := svc.CreateProject(ctx, CreateProjectOptions{
		EnvContent:     new("VALUE=one\n"),
		Uploads:        map[int][]byte{0: []byte("workspace content\n")},
		Actor:          types.Actor{ID: "u1", Username: "tester"},
		Manifest:       manifest,
		Name:           "atomic-workspace",
		ComposeContent: "services:\n  app:\n    image: nginx:alpine\n",
	})
	require.NoError(t, err)
	require.NotNil(t, created)
	require.FileExists(t, filepath.Join(created.Path, projects.DefaultComposeFileName))
	require.FileExists(t, filepath.Join(created.Path, ".env"))
	require.FileExists(t, filepath.Join(created.Path, "config", "app.txt"))
	content, err := os.ReadFile(filepath.Join(created.Path, "config", "app.txt"))
	require.NoError(t, err)
	require.Equal(t, "workspace content\n", string(content))

	compose := "services:\n  app:\n    image: nginx:alpine\n"
	user := types.Actor{ID: "u1", Username: "tester"}
	_, err = svc.CreateProject(ctx, CreateProjectOptions{
		Actor:          user,
		Name:           "Atomic-Workspace",
		ComposeContent: compose,
	})
	require.ErrorIs(t, err, common.ErrConflict)
	_, err = svc.CreateProject(ctx, CreateProjectOptions{
		Actor:          user,
		Name:           "atomic-workspace",
		ComposeContent: compose,
		ExactName:      true,
	})
	require.ErrorIs(t, err, common.ErrConflict)
	count, err := db.CountProjects(ctx, database.CountProjectsParams{})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
	entries, err := os.ReadDir(projectsDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "atomic-workspace", entries[0].Name())
}

func TestProjectService_CreateProject_ArchiveAppliesRequestedName(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()
	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	archive := func(t *testing.T, files, symlinks map[string]string) io.Reader {
		t.Helper()
		source := t.TempDir()
		for name, content := range files {
			targetPath := filepath.Join(source, name)
			require.NoError(t, os.MkdirAll(filepath.Dir(targetPath), 0o750))
			require.NoError(t, os.WriteFile(targetPath, []byte(content), 0o600))
		}
		for name, target := range symlinks {
			linkPath := filepath.Join(source, name)
			require.NoError(t, os.MkdirAll(filepath.Dir(linkPath), 0o750))
			require.NoError(t, os.Symlink(target, linkPath))
		}
		var buf strings.Builder
		require.NoError(t, projects.PackProjectDirectory(ctx, source, &buf))
		return strings.NewReader(buf.String())
	}
	user := types.Actor{ID: "u1", Username: "tester"}

	created, err := svc.CreateProject(ctx, CreateProjectOptions{
		Archive: archive(t, map[string]string{
			"config/app.yaml": "# copied\nname: app\nservices:\n  web:\n    image: nginx:alpine\n",
			"config/app.env":  "COMPOSE_PROJECT_NAME=app\nOTHER=value\n",
		}, map[string]string{
			"compose.yaml": "config/app.yaml",
			".env":         "config/app.env",
		}),
		Actor:     user,
		Name:      "app-copy",
		ExactName: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "app-copy", created.Name)
	composeLink, err := os.Readlink(filepath.Join(projectsDir, "app-copy", "compose.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "config/app.yaml", composeLink)
	compose, err := os.ReadFile(filepath.Join(projectsDir, "app-copy", "config", "app.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "# copied\nname: app-copy\nservices:\n  web:\n    image: nginx:alpine\n", string(compose))
	env, err := os.ReadFile(filepath.Join(projectsDir, "app-copy", "config", "app.env"))
	require.NoError(t, err)
	assert.Equal(t, "COMPOSE_PROJECT_NAME=app-copy\nOTHER=value\n", string(env))
	stored, err := db.GetProject(t.Context(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, "app-copy", stored.Name)

	_, err = svc.CreateProject(ctx, CreateProjectOptions{
		Archive: archive(t, map[string]string{
			"compose.yaml": "services:\n  web:\n    image: nginx:alpine\n",
			".env":         "COMPOSE_ENV_FILES=name.env\n",
			"name.env":     "COMPOSE_PROJECT_NAME=app\n",
		}, nil),
		Actor:     user,
		Name:      "unsupported-copy",
		ExactName: true,
	})
	require.ErrorIs(t, err, common.ErrValidation)
	require.ErrorContains(t, err, `Compose project name "app", which could not be changed to the requested name "unsupported-copy"`)
	require.DirNotExists(t, filepath.Join(projectsDir, "unsupported-copy"))
}

func newProjectServiceForOverrideTest(t *testing.T, dirName string) (*ProjectService, *database.Project, string) {
	t.Helper()
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))

	project := &database.Project{
		ID:      "proj-" + dirName,
		Name:    dirName,
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	return svc, project, projectPath
}

func TestProjectService_RevisionChecksOnlySelectedFilesAtWriteTime(t *testing.T) {
	ctx := t.Context()
	svc, proj, path := newProjectServiceForOverrideTest(t, "selected-files")
	require.NoError(t, os.WriteFile(filepath.Join(path, ".env"), []byte("COMPOSE_FILE=compose.yaml\n"), 0o600))
	override := filepath.Join(path, "compose.override.yaml")
	require.NoError(t, os.WriteFile(override, []byte("services: {}\n"), 0o600))
	details, err := svc.GetProjectDetails(ctx, proj.ID, types.ProjectDetailsOptions{IncludeComposeContent: true})
	require.NoError(t, err)
	require.Empty(t, details.OverrideFileName)
	require.NotEmpty(t, details.ComposeHash)
	require.NoError(t, os.WriteFile(override, []byte("# ignored\nservices: {}\n"), 0o600))
	edit := types.ProjectEdit{ComposeContent: new("services: {}\n"), ExpectedComposeHash: details.ComposeHash}
	dir := filepath.Dir(path)
	_, err = svc.checkComposeEdit(ctx, proj, dir, edit)
	require.NoError(t, err)

	// A host edit after the initial check must not become a revision or be overwritten.
	require.NoError(t, os.WriteFile(filepath.Join(path, "compose.yaml"), []byte("# external edit\n"+details.ComposeContent), 0o600))
	_, err = svc.captureRevision(ctx, revisionRequest{project: proj, directory: dir, edit: edit})
	require.ErrorIs(t, err, common.ErrConflict)
	revisions, _, err := svc.ListProjectRevisions(ctx, proj.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Empty(t, revisions)
}

func TestProjectService_UpdateProject_CreatesOverrideWithDefaultName(t *testing.T) {
	ctx := t.Context()
	svc, project, projectPath := newProjectServiceForOverrideTest(t, "override-create")

	override := "services:\n  app:\n    image: busybox:latest\n"
	_, err := svc.UpdateProject(ctx, project.ID, types.ProjectEdit{OverrideContent: new(override)}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.NoError(t, err)

	// No override on disk gets the .yaml default, matching the compose.yaml base default.
	overrideBytes, readErr := os.ReadFile(filepath.Join(projectPath, "compose.override.yaml"))
	require.NoError(t, readErr)
	assert.Equal(t, override, string(overrideBytes))

	details, err := svc.GetProjectDetails(ctx, project.ID, types.ProjectDetailsOptions{IncludeComposeContent: true})
	require.NoError(t, err)
	assert.Equal(t, "compose.override.yaml", details.OverrideFileName)
	assert.Equal(t, override, details.OverrideContent)
	require.Equal(t, 10, details.ComposeHistoryLimit)
	entries, _, err := svc.ListProjectRevisions(ctx, project.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "tester", entries[0].CreatedBy)
	require.NoError(t, insertProject(t.Context(), svc.db.Queries, nil, &database.Project{ID: "other", Name: "other", Path: t.TempDir()}))
	_, err = svc.GetProjectRevision(ctx, "other", entries[0].ID)
	require.ErrorIs(t, err, common.ErrNotFound)
	before, err := svc.GetProjectRevision(ctx, project.ID, entries[0].ID)
	require.NoError(t, err)
	require.True(t, before.RestoreSupported)
	require.Nil(t, before.OverrideContent)
	require.Equal(t, details.ComposeContent, before.ComposeContent)
	stored, err := svc.db.GetProjectRevision(ctx, database.GetProjectRevisionParams{ProjectID: project.ID, ID: entries[0].ID})
	require.NoError(t, err)
	require.NotContains(t, stored.Content, "nginx")

	require.NoError(t, svc.settingsService.UpdateSetting(ctx, "composeHistoryLimit", "1"))
	restore := types.ProjectEdit{RestoreRevisionID: before.ID, ExpectedComposeHash: details.ComposeHash, RemoveOverride: true}
	_, err = svc.UpdateProject(ctx, project.ID, restore, types.SystemUser)
	require.NoError(t, err)
	require.FileNotExists(t, filepath.Join(projectPath, "compose.override.yaml"))
	_, err = svc.UpdateProject(ctx, project.ID, restore, types.SystemUser)
	require.ErrorIs(t, err, common.ErrConflict)
	entries, _, err = svc.ListProjectRevisions(ctx, project.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "restore", entries[0].Source)
	undo, err := svc.GetProjectRevision(ctx, project.ID, entries[0].ID)
	require.NoError(t, err)
	require.Equal(t, override, kit.FromPtr(undo.OverrideContent))
	require.NoError(t, svc.settingsService.UpdateSetting(ctx, "composeHistoryLimit", "0"))
	details, err = svc.GetProjectDetails(ctx, project.ID, types.ProjectDetailsOptions{IncludeComposeContent: true})
	require.NoError(t, err)
	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{
		RestoreRevisionID:   undo.ID,
		ExpectedComposeHash: details.ComposeHash,
		OverrideContent:     undo.OverrideContent,
		EnvContent:          new("COMPOSE_FILE=compose.yaml\n"),
	}, types.SystemUser)
	require.ErrorIs(t, err, common.ErrConflict)
	require.FileNotExists(t, filepath.Join(projectPath, ".env"))
	require.FileNotExists(t, filepath.Join(projectPath, "compose.override.yaml"))

	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{RestoreRevisionID: undo.ID, ExpectedComposeHash: details.ComposeHash, OverrideContent: undo.OverrideContent}, types.SystemUser)
	require.NoError(t, err)
	require.Equal(t, override, projects.ReadComposeOverrideContent(ctx, projectPath))
	remaining, _, err := svc.ListProjectRevisions(ctx, project.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Equal(t, entries, remaining)
}

func TestProjectService_UpdateProject_MergedValidationFailureLeavesDiskUnchanged(t *testing.T) {
	ctx := t.Context()
	baseCompose := "services:\n  app:\n    image: nginx:alpine\n"
	svc, project, projectPath := newProjectServiceForOverrideTest(t, "override-invalid")

	// A malformed override fails validation and the restore leaves both files untouched.
	newCompose := "services:\n  app:\n    image: nginx:1.27\n"
	badOverride := "services:\n  app:\n    image: \"unterminated\n"
	_, err := svc.UpdateProject(ctx, project.ID, types.ProjectEdit{ComposeContent: new(newCompose), OverrideContent: new(badOverride)}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.Error(t, err)

	baseBytes, readErr := os.ReadFile(filepath.Join(projectPath, "compose.yaml"))
	require.NoError(t, readErr)
	assert.Equal(t, baseCompose, string(baseBytes))
	assert.FileNotExists(t, filepath.Join(projectPath, "compose.override.yaml"))
	databaseTesting.Exec(t, svc.db, `CREATE TRIGGER reject_update BEFORE UPDATE ON projects BEGIN SELECT RAISE(ABORT, 'write rejected'); END`)
	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{ComposeContent: &newCompose}, types.SystemUser)
	require.ErrorContains(t, err, "write rejected")
	restored, readErr := os.ReadFile(filepath.Join(projectPath, "compose.yaml"))
	require.NoError(t, readErr)
	require.Equal(t, baseCompose, string(restored))
	entries, _, err := svc.ListProjectRevisions(ctx, project.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Empty(t, entries)

	// A partial rollback left the newly created override on disk.
	override := "services:\n  app:\n    image: nginx:1.28\n"
	pending, err := svc.captureRevision(ctx, revisionRequest{
		project:   project,
		directory: filepath.Dir(projectPath),
		edit:      types.ProjectEdit{OverrideContent: &override},
		source:    "manual",
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.override.yaml"), []byte(override), 0o600))
	svc.finishRevision(ctx, pending, projectPath)
	entries, _, err = svc.ListProjectRevisions(ctx, project.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.NoError(t, os.Remove(filepath.Join(projectPath, "compose.override.yaml")))
	svc.finishRevision(ctx, pending, projectPath)
	entries, _, err = svc.ListProjectRevisions(ctx, project.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestProjectService_UpdateProject_DoesNotResolveHostEnvThroughGlobalEnvDuringComposeValidation(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)
	t.Setenv("HOST_ONLY_PATH", "/host/secret")

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "host-env-guard"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectsDir, projects.GlobalEnvFileName), []byte("DATA_NAS_FOLDER=${HOST_ONLY_PATH}\n"), 0o600))

	project := &database.Project{
		ID:      "proj-host-env-guard",
		Name:    dirName,
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	compose := `services:
  app:
    image: nginx:alpine
    volumes:
      - ${DATA_NAS_FOLDER}:/data
`

	updated, err := svc.UpdateProject(ctx, project.ID, types.ProjectEdit{ComposeContent: new(compose)}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.Contains(t, err.Error(), "invalid compose file")
}

func TestProjectService_UpdateProject_UnchangedGitEnvLeavesFilesUntouched(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "unchanged-git-env"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))

	gitContent := "# git formatting\nBASE=git\n"
	overrideContent := "# local formatting\nTOKEN='$pbkdf2-sha512$310000$XXX'\n"
	effectiveContent := gitContent + overrideContent
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte(effectiveContent), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env.git"), []byte(gitContent), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "project.env"), []byte(overrideContent), 0o600))

	project := &database.Project{
		ID:      "proj-unchanged-git-env",
		Name:    dirName,
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	updated, err := svc.UpdateProject(ctx, project.ID, types.ProjectEdit{EnvContent: &effectiveContent}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.NoError(t, err)
	require.NotNil(t, updated)

	effectiveBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, readErr)
	assert.Equal(t, effectiveContent, string(effectiveBytes))

	gitBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env.git"))
	require.NoError(t, readErr)
	assert.Equal(t, gitContent, string(gitBytes))

	overrideBytes, readErr := os.ReadFile(filepath.Join(projectPath, "project.env"))
	require.NoError(t, readErr)
	assert.Equal(t, overrideContent, string(overrideBytes))
}

func TestProjectService_UpdateProject_DeletingGitBackedKeyFallsBackToGit(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "override-delete"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte("BASE=git\nTOKEN=local\nLOCAL_ONLY=1\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env.git"), []byte("BASE=git\nTOKEN=git\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "project.env"), []byte("TOKEN=local\nLOCAL_ONLY=1\n"), 0o600))

	project := &database.Project{
		ID:      "proj-override-delete",
		Name:    "override-delete",
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	updated, err := svc.UpdateProject(ctx, project.ID, types.ProjectEdit{EnvContent: new("BASE=git\nLOCAL_ONLY=1\n")}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.NoError(t, err)
	require.NotNil(t, updated)

	overrideBytes, readErr := os.ReadFile(filepath.Join(projectPath, "project.env"))
	require.NoError(t, readErr)
	assert.Equal(t, "LOCAL_ONLY=1\n", string(overrideBytes))

	effectiveBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, readErr)
	assert.Contains(t, string(effectiveBytes), "BASE=git\n")
	assert.Contains(t, string(effectiveBytes), "TOKEN=git\n")
	assert.Contains(t, string(effectiveBytes), "LOCAL_ONLY=1\n")
	assert.NotContains(t, string(overrideBytes), "TOKEN=")
}

func TestProjectService_ApplyGitSyncProjectFiles_MigratesDirectEnvIntoProjectOverride(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "git-sync-migrate"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte("TOKEN=stale-local\nLOCAL_ONLY=1\n"), 0o600))

	project := &database.Project{
		ID:      "proj-git-sync-migrate",
		Name:    "git-sync-migrate",
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	gitEnv := "TOKEN=git\nREMOTE_ONLY=1\n"
	updated, _, err := svc.ApplyGitSyncProjectFiles(ctx, project.ID, "services:\n  app:\n    image: nginx:alpine\n", &gitEnv, nil, "", nil, types.Actor{
		ID:       "u1",
		Username: "tester",
	})
	require.NoError(t, err)
	require.NotNil(t, updated)

	gitSourceBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env.git"))
	require.NoError(t, readErr)
	assert.Equal(t, gitEnv, string(gitSourceBytes))

	overrideBytes, readErr := os.ReadFile(filepath.Join(projectPath, "project.env"))
	require.NoError(t, readErr)
	assert.Equal(t, "LOCAL_ONLY=1\n", string(overrideBytes))

	effectiveBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, readErr)
	assert.Contains(t, string(effectiveBytes), "TOKEN=git\n")
	assert.Contains(t, string(effectiveBytes), "LOCAL_ONLY=1\n")
	assert.Contains(t, string(effectiveBytes), "REMOTE_ONLY=1\n")
}

func TestProjectService_ApplyGitSyncProjectFiles_PreservesGitEnvSyntax(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "git-sync-env-syntax"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))

	project := &database.Project{
		ID:      "proj-git-sync-env-syntax",
		Name:    dirName,
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	compose := `services:
  app:
    image: nginx:alpine
    environment:
      CLOUDFLARE_CLIENT_SECRET: ${CLOUDFLARE_CLIENT_SECRET:?set in env}
`
	gitEnv := "# keep git formatting\nZ_LAST=last\nCLOUDFLARE_CLIENT_SECRET=$$pbkdf2-sha512$$310000$$XXX\nQUOTED_SECRET='$pbkdf2-sha512$310000$XXX'\nA_FIRST=first"

	for i := range 2 {
		updated, changed, applyGitSyncProjectFilesErr := svc.ApplyGitSyncProjectFiles(ctx, project.ID, compose, &gitEnv, nil, "", nil, types.Actor{
			ID:       "u1",
			Username: "tester",
		})
		require.NoError(t, applyGitSyncProjectFilesErr)
		require.NotNil(t, updated)
		assert.Equal(t, i == 0, changed)

		effectiveBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env"))
		require.NoError(t, readErr)
		assert.Equal(t, gitEnv, string(effectiveBytes))

		gitBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env.git"))
		require.NoError(t, readErr)
		assert.Equal(t, gitEnv, string(gitBytes))

		_, statErr := os.Stat(filepath.Join(projectPath, "project.env"))
		require.ErrorIs(t, statErr, os.ErrNotExist)
	}

	effectiveEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(projectPath, ".env"), nil)
	require.NoError(t, err)
	assert.Equal(t, "$pbkdf2-sha512$310000$XXX", effectiveEnv["CLOUDFLARE_CLIENT_SECRET"])
	assert.Equal(t, "$pbkdf2-sha512$310000$XXX", effectiveEnv["QUOTED_SECRET"])
}

func TestProjectService_ApplyGitSyncProjectFiles_RemovesLegacyDeletedGitMasks(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "git-sync-delete-mask"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env.git"), []byte("TOKEN=git\nSHARED=1\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "project.env"), []byte("TOKEN=\nLOCAL_ONLY=1\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte("LOCAL_ONLY=1\nSHARED=1\n"), 0o600))

	project := &database.Project{
		ID:      "proj-git-sync-delete-mask",
		Name:    "git-sync-delete-mask",
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	updated, _, err := svc.ApplyGitSyncProjectFiles(ctx, project.ID, "services:\n  app:\n    image: nginx:alpine\n", new("TOKEN=git-updated\nSHARED=1\nREMOTE_ONLY=1\n"), nil, "", nil, types.Actor{
		ID:       "u1",
		Username: "tester",
	})
	require.NoError(t, err)
	require.NotNil(t, updated)

	overrideBytes, readErr := os.ReadFile(filepath.Join(projectPath, "project.env"))
	require.NoError(t, readErr)
	assert.Equal(t, "LOCAL_ONLY=1\n", string(overrideBytes))

	effectiveBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, readErr)
	assert.Contains(t, string(effectiveBytes), "TOKEN=git-updated\n")
	assert.Contains(t, string(effectiveBytes), "LOCAL_ONLY=1\n")
	assert.Contains(t, string(effectiveBytes), "REMOTE_ONLY=1\n")
	assert.NotContains(t, string(overrideBytes), "TOKEN=")
}

func TestProjectService_ApplyGitSyncProjectFiles_RemovesGitEnvSource(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "git-sync-remove"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte("BASE=git\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env.git"), []byte("BASE=git\n"), 0o600))

	project := &database.Project{
		ID:      "proj-git-sync-remove",
		Name:    "git-sync-remove",
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	updated, _, err := svc.ApplyGitSyncProjectFiles(ctx, project.ID, "services:\n  app:\n    image: nginx:alpine\n", nil, nil, "", nil, types.Actor{
		ID:       "u1",
		Username: "tester",
	})
	require.NoError(t, err)
	require.NotNil(t, updated)

	_, statErr := os.Stat(filepath.Join(projectPath, ".env.git"))
	assert.True(t, os.IsNotExist(statErr))

	effectiveBytes, readErr := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, readErr)
	assert.Equal(t, "BASE=git\n", string(effectiveBytes))
}

func TestProjectService_ApplyGitSyncProjectFiles_WritesAndRemovesComposeOverride(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	dirName := "git-sync-override"
	projectPath := filepath.Join(projectsDir, dirName)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600))

	project := &database.Project{
		ID:      "proj-git-sync-override",
		Name:    dirName,
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	overrideContent := "services:\n  app:\n    image: busybox:latest\n"
	updated, _, err := svc.ApplyGitSyncProjectFiles(ctx, project.ID, "services:\n  app:\n    image: nginx:alpine\n", nil, new(overrideContent), "compose.override.yaml", nil, types.Actor{
		ID:       "u1",
		Username: "tester",
	})
	require.NoError(t, err)
	require.NotNil(t, updated)

	overrideBytes, readErr := os.ReadFile(filepath.Join(projectPath, "compose.override.yaml"))
	require.NoError(t, readErr)
	assert.Equal(t, overrideContent, string(overrideBytes))

	// A subsequent sync without an override removes the previously synced file.
	updated, _, err = svc.ApplyGitSyncProjectFiles(ctx, project.ID, "services:\n  app:\n    image: nginx:alpine\n", nil, nil, "", nil, types.Actor{
		ID:       "u1",
		Username: "tester",
	})
	require.NoError(t, err)
	require.NotNil(t, updated)

	_, statErr := os.Stat(filepath.Join(projectPath, "compose.override.yaml"))
	assert.True(t, os.IsNotExist(statErr))

	// A custom base name would not load the override at deploy, so the sync is refused.
	require.NoError(t, os.Rename(filepath.Join(projectPath, "compose.yaml"), filepath.Join(projectPath, "stack.yml")))
	_, _, err = svc.ApplyGitSyncProjectFiles(ctx, project.ID, "services:\n  app:\n    image: nginx:alpine\n", nil, new(overrideContent), "compose.override.yaml", nil, types.Actor{
		ID:       "u1",
		Username: "tester",
	})
	require.ErrorIs(t, err, common.ErrValidation)
	_, statErr = os.Stat(filepath.Join(projectPath, "compose.override.yaml"))
	assert.True(t, os.IsNotExist(statErr))
}

func TestProjectService_ListProjects_FiltersByUpdateStatus(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB: db,
	})
	svc := NewProjectService(ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService:             imageService,
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	updatedPath := createComposeProjectDir(t, projectsDir, "updated-demo")
	require.NoError(t, os.WriteFile(filepath.Join(updatedPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:latest\n"), 0o644))
	upToDatePath := createComposeProjectDir(t, projectsDir, "current-demo")
	require.NoError(t, os.WriteFile(filepath.Join(upToDatePath, "compose.yaml"), []byte("services:\n  app:\n    image: redis:7\n"), 0o644))
	errorPath := createComposeProjectDir(t, projectsDir, "error-demo")
	require.NoError(t, os.WriteFile(filepath.Join(errorPath, "compose.yaml"), []byte("services:\n  app:\n    image: busybox:latest\n"), 0o644))
	unknownPath := createComposeProjectDir(t, projectsDir, "unknown-demo")
	require.NoError(t, os.WriteFile(filepath.Join(unknownPath, "compose.yaml"), []byte("services:\n  app:\n    image: alpine:latest\n"), 0o644))

	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-updated",
		Name:    "updated-demo",
		DirName: new("updated-demo"),
		Path:    updatedPath,
		Status:  ProjectStatusStopped,
	}))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-current",
		Name:    "current-demo",
		DirName: new("current-demo"),
		Path:    upToDatePath,
		Status:  ProjectStatusStopped,
	}))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-error",
		Name:    "error-demo",
		DirName: new("error-demo"),
		Path:    errorPath,
		Status:  ProjectStatusStopped,
	}))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-unknown",
		Name:    "unknown-demo",
		DirName: new("unknown-demo"),
		Path:    unknownPath,
		Status:  ProjectStatusStopped,
	}))

	now := time.Now().UTC()
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:updated-image",
		Repository:     "docker.io/library/nginx",
		Tag:            "latest",
		HasUpdate:      true,
		UpdateType:     "digest",
		CurrentVersion: "latest",
		CheckTime:      now,
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:current-image",
		Repository:     "docker.io/library/redis",
		Tag:            "7",
		HasUpdate:      false,
		UpdateType:     "tag",
		CurrentVersion: "7",
		CheckTime:      now.Add(-time.Minute),
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:error-image",
		Repository:     "docker.io/library/busybox",
		Tag:            "latest",
		HasUpdate:      false,
		UpdateType:     "error",
		CurrentVersion: "latest",
		CheckTime:      now.Add(-2 * time.Minute),
		LastError:      new("registry timeout"),
	}))

	tests := []struct {
		name     string
		filter   string
		expected []string
	}{
		{name: "has update", filter: "has_update", expected: []string{"updated-demo"}},
		{name: "up to date", filter: "up_to_date", expected: []string{"current-demo"}},
		{name: "error", filter: "error", expected: []string{"error-demo"}},
		{name: "unknown", filter: "unknown", expected: []string{"unknown-demo"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, page, listProjectsErr := svc.ListProjects(ctx, pagination.QueryParams{
				Filters: map[string]string{
					"updates": tt.filter,
				},
				Limit: -1,
				Sort:  "name", Order: pagination.SortAsc,
			})
			require.NoError(t, listProjectsErr)
			require.EqualValues(t, len(tt.expected), page.TotalItems)

			names := make([]string, 0, len(items))
			for _, item := range items {
				names = append(names, item.Name)
			}
			assert.Equal(t, tt.expected, names)
		})
	}
}

func TestBuildDiscoveredComposeProjectUpdateRows_FallsBackToImageID(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB: db,
	})

	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:media-image",
		Repository:     "registry.example.test/custom/media",
		Tag:            "latest",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "latest",
		CheckTime:      time.Now().UTC(),
	}))

	containers := []mobyContainer.Summary{
		{
			ID:      "media-web",
			Image:   "nginx:latest",
			ImageID: "sha256:media-image",
			State:   "running",
			Labels: map[string]string{
				"com.docker.compose.project": "media",
				"com.docker.compose.service": "web",
			},
		},
		{
			ID:      "media-web-replica",
			Image:   "nginx:latest",
			ImageID: "sha256:media-image",
			State:   "running",
			Labels: map[string]string{
				"com.docker.compose.project": "media",
				"com.docker.compose.service": "web",
				labels.LabelUpdater:          "false",
			},
		},
		{
			ID:      "pinned-web",
			Image:   "nginx:1.25.0",
			ImageID: "sha256:media-image",
			State:   "running",
			Labels: map[string]string{
				"com.docker.compose.project": "pinned",
				"com.docker.compose.service": "web",
				labels.LabelUpdateStrategy:   "tag",
			},
		},
	}
	rows := discoveryListingForTest(t, imageService).DiscoveredUpdateRows(ctx, containers, map[string]struct{}{}, iconcatalog.DefaultCatalog)

	require.Len(t, rows, 1, "replicas count once and a tag policy never inherits the digest check")
	assert.Equal(t, "compose:media", rows[0].ID)
	assert.Equal(t, []string{"nginx:latest"}, rows[0].UpdateInfo.UpdatedImageRefs)

	// The tracked-project path resolves the same record through the runtime image ID.
	settingsService, settingsErr := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, settingsErr)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", t.TempDir()))
	service := NewProjectService(ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		ImageService:             imageService,
		DockerService:            newUnreachableDockerService(t),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
		BuildService:             testBuildBuilder{},
	})
	detail := types.Project{
		ID: "tracked",
		RuntimeServices: []types.ProjectRuntimeService{
			{
				Name:            "web",
				ContainerID:     "media-web",
				Image:           "nginx:latest",
				ImageID:         "sha256:media-image",
				ContainerLabels: containers[0].Labels,
			},
		},
	}
	info := service.enrichProjectsWithUpdateInfo(ctx, []database.Project{{ID: "tracked"}}, []types.Project{detail}, true, nil)[0].UpdateInfo
	require.True(t, info.HasUpdate)
	assert.Equal(t, []string{"nginx:latest"}, info.UpdatedImageRefs)
	detail.RuntimeServices[0].ImageID = ""
	info = service.enrichProjectsWithUpdateInfo(ctx, []database.Project{{ID: "tracked"}}, []types.Project{detail}, true, nil)[0].UpdateInfo
	require.False(t, info.HasUpdate, "a missing runtime image ID inherits nothing")
}

func TestProjectService_ListProjects_FiltersByExactName(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	projectsRoot := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	for _, name := range []string{"demo", "demo-extra"} {
		require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
			ID:      "project-" + name,
			Name:    name,
			DirName: new(name),
			Path:    createComposeProjectDir(t, projectsRoot, name),
			Status:  ProjectStatusStopped,
		}))
	}

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	for _, sort := range []string{"name", "status"} {
		items, page, listErr := svc.ListProjects(ctx, pagination.QueryParams{
			Filters: map[string]string{"name": "demo"},
			Limit:   1,
			Sort:    sort,
			Order:   pagination.SortAsc,
		})
		require.NoError(t, listErr, sort)
		require.EqualValues(t, 1, page.TotalItems, sort)
		require.Len(t, items, 1, sort)
		assert.Equal(t, "project-demo", items[0].ID, sort)
	}
}

func TestProjectService_ArchiveProject_RequiresStoppedProject(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsRoot := t.TempDir()
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	projectPath := createComposeProjectDir(t, projectsRoot, "running-demo")
	// The DB row says stopped; live Docker state is what must block the archive.
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-running",
		Name:    "running-demo",
		DirName: new("running-demo"),
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}))

	server := configureProjectRuntimeDocker(t, []mobyContainer.Summary{
		{
			ID:     "app-container",
			Names:  []string{"/running-demo-app-1"},
			Image:  "nginx:alpine",
			State:  mobyContainer.StateRunning,
			Status: "Up 30 seconds",
			Labels: map[string]string{
				api.ProjectLabel:    "running-demo",
				api.ServiceLabel:    "app",
				api.ConfigHashLabel: "app-hash",
				api.WorkingDirLabel: "/host/path/projects/running-demo",
			},
		},
	})
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newSettingsDockerService(t, newTestDockerClient(t, server)),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newSettingsDockerService(t, newTestDockerClient(t, server)), settingsService),
	})
	err = svc.ArchiveProject(ctx, "project-running", types.Actor{ID: "user-1", Username: "tester"})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrProjectMustBeStopped)

	stored, err := db.GetProject(t.Context(), "project-running")
	require.NoError(t, err)
	assert.False(t, stored.IsArchived)
	assert.Nil(t, stored.ArchivedAt)
}

func TestProjectService_ArchiveProject_LiveVerificationErrorPolicy(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsRoot := t.TempDir()
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	unreachablePath := createComposeProjectDir(t, projectsRoot, "unreachable-demo")
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-unreachable",
		Name:    "unreachable-demo",
		DirName: new("unreachable-demo"),
		Path:    unreachablePath,
		Status:  ProjectStatusStopped,
	}))

	noComposePath := filepath.Join(projectsRoot, "no-compose-demo")
	require.NoError(t, os.MkdirAll(noComposePath, 0o755))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:      "project-no-compose",
		Name:    "no-compose-demo",
		DirName: new("no-compose-demo"),
		Path:    noComposePath,
		Status:  ProjectStatusStopped,
	}))

	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	user := types.Actor{ID: "user-1", Username: "tester"}

	err = svc.ArchiveProject(ctx, "project-unreachable", user)
	require.Error(t, err)
	stored, err := db.GetProject(t.Context(), "project-unreachable")
	require.NoError(t, err)
	assert.False(t, stored.IsArchived)

	require.NoError(t, svc.ArchiveProject(ctx, "project-no-compose", user))
	archived, err := db.GetProject(t.Context(), "project-no-compose")
	require.NoError(t, err)
	assert.True(t, archived.IsArchived)
}

func TestProjectService_SyncProjectsFromFileSystem_RemovesDeletedNestedProject(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsRoot := t.TempDir()
	projectPath := createComposeProjectDir(t, projectsRoot, filepath.Join("main-project", "sub-project1"))

	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	items, err := svc.ListAllProjects(ctx)
	require.NoError(t, err)
	require.Len(t, items, 1)

	require.NoError(t, os.Remove(filepath.Join(projectPath, "compose.yaml")))
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	items, err = svc.ListAllProjects(ctx)
	require.NoError(t, err)
	assert.Empty(t, items)
}

func TestProjectService_SyncProjectsFromFileSystem_PreservesProjectsWhenDirectoryEmptyOrUnmounted(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	// An empty projects directory simulates an unmounted projects volume.
	projectsRoot := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	// Small installs get no free pass from the mass-wipe guard.
	const seeded = 3
	for i := range seeded {
		require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
			ID:     fmt.Sprintf("project-%d", i),
			Name:   fmt.Sprintf("project-%d", i),
			Path:   filepath.Join(projectsRoot, fmt.Sprintf("project-%d", i)),
			Status: ProjectStatusStopped,
		}))
	}

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	items, err := svc.ListAllProjects(ctx)
	require.NoError(t, err)
	assert.Len(t, items, seeded, "an empty/mis-mapped projects directory must not wipe existing project records")
}

func TestProjectService_SyncProjectsFromFileSystem_PreservesDBRecordsWhenDirectoryUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("test requires a non-root UID to trigger permission-denied on ReadDir")
	}

	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsRoot := t.TempDir()
	createComposeProjectDir(t, projectsRoot, "project1")

	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	before, err := svc.ListAllProjects(ctx)
	require.NoError(t, err)
	require.Len(t, before, 1)

	unreadable := t.TempDir()
	require.NoError(t, os.Chmod(unreadable, 0))
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) })

	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", unreadable))

	syncErr := svc.SyncProjectsFromFileSystem(ctx)
	require.Error(t, syncErr, "sync should propagate the permission-denied error")

	after, err := svc.ListAllProjects(ctx)
	require.NoError(t, err)
	assert.Len(t, after, 1, "DB records must not be wiped when discovery fails")
	assert.Equal(t, before[0].Path, after[0].Path)
}

func TestProjectService_SyncProjectsFromFileSystem_PreservesProjectWithAmbiguousCustomCompose(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsRoot := t.TempDir()
	projectPath := createComposeProjectDir(t, projectsRoot, "ambiguous-project")

	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	items, err := svc.ListAllProjects(ctx)
	require.NoError(t, err)
	require.Len(t, items, 1)

	// Ambiguous compose files must not delete the record: the project may still be deployable.
	require.NoError(t, os.Remove(filepath.Join(projectPath, "compose.yaml")))
	composeBody := []byte("services:\n  app:\n    image: nginx:alpine\n")
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "app.yaml"), composeBody, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "extra.yaml"), composeBody, 0o644))

	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	items, err = svc.ListAllProjects(ctx)
	require.NoError(t, err)
	assert.Len(t, items, 1, "project with ambiguous compose files must not be deleted")
	assert.Equal(t, projectPath, items[0].Path)
}

func TestProjectService_SyncProjectsFromFileSystem_AlignsNameToEffectiveComposeName(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsRoot := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	projectPath := createComposeProjectDir(t, projectsRoot, "aitools")
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte(`name: ai_tools
services:
  app:
    image: nginx:alpine
`), 0o644))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	project, err := db.GetProjectByPath(t.Context(), projectPath)
	require.NoError(t, err)
	assert.Equal(t, "ai_tools", project.Name)
	require.NotNil(t, project.DirName)
	assert.Equal(t, "aitools", *project.DirName)
	require.NotNil(t, project.ComposeProjectName)
	assert.Equal(t, "ai_tools", *project.ComposeProjectName)
}

func TestProjectService_SyncProjectsFromFileSystem_PreservesValidCustomNameWithoutExplicitComposeName(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsRoot := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	projectPath := createComposeProjectDir(t, projectsRoot, "folder-name")
	dirName := "folder-name"
	project := &database.Project{
		ID:      "proj-custom-name",
		Name:    "custom-name",
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	assert.Equal(t, "custom-name", fromDB.Name)
	require.NotNil(t, fromDB.DirName)
	assert.Equal(t, "folder-name", *fromDB.DirName)
	require.Nil(t, fromDB.ComposeProjectName)
}

func TestProjectService_SyncProjectsFromFileSystem_PreservesGitOpsProjectWithCustomComposeFilename(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsRoot := t.TempDir()
	projectDir := filepath.Join(projectsRoot, "Radarr-3")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "radarr.yaml"), []byte("services:\n  app:\n    image: lscr.io/linuxserver/radarr:latest\n"), 0o644))

	syncProjectID := "proj-custom-compose"
	syncID := "sync-custom-compose"
	gitOpsSync := &GitOpsSync{
		ID:            syncID,
		Name:          "Radarr Sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/media/radarr.yaml",
		ProjectName:   "Radarr",
		ProjectID:     &syncProjectID,
		SyncDirectory: true,
	}

	project := &database.Project{
		ID:              syncProjectID,
		Name:            "Radarr",
		DirName:         new("Radarr-3"),
		Path:            projectDir,
		Status:          ProjectStatusStopped,
		GitOpsManagedBy: &syncID,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))
	require.NoError(t, db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{ID: "repo-1"}))
	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "0"})
	require.NoError(t, environmentErr)
	require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams(gitOpsSync.GitOpsSync)))

	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	items, err := svc.ListAllProjects(ctx)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, syncProjectID, items[0].ID)
	assert.Equal(t, projectDir, items[0].Path)
	assert.Equal(t, syncID, *items[0].GitOpsManagedBy)
}

func TestProjectService_UpdateProject_RestoresExternalEnvSymlinkTargetWhenProjectSaveFails(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsRoot := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsRoot))
	projectPath := createComposeProjectDir(t, projectsRoot, "demo")
	targetPath := filepath.Join(t.TempDir(), "project.env")
	originalContent := "FOO=original\n"
	targetPerm := os.FileMode(0o640)
	require.NoError(t, os.WriteFile(targetPath, []byte(originalContent), targetPerm))
	require.NoError(t, os.Chmod(targetPath, targetPerm))

	envPath := filepath.Join(projectPath, projects.EffectiveEnvFileName)
	if symlinkErr := os.Symlink(targetPath, envPath); symlinkErr != nil {
		t.Skipf("symlink creation is unavailable: %v", symlinkErr)
	}
	originalLinkTarget, err := os.Readlink(envPath)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	dirName := "demo"
	project := &database.Project{
		ID:      "proj-external-env-symlink-rollback",
		Name:    dirName,
		DirName: &dirName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	databaseTesting.Exec(t, db, `CREATE TRIGGER reject_update BEFORE UPDATE ON projects BEGIN SELECT RAISE(ABORT, 'forced project save failure'); END`)

	updatedEnv := "FOO=updated\n"
	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{EnvContent: &updatedEnv}, types.Actor{
		ID:       "u1",
		Username: "tester",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "forced project save failure")

	targetContent, err := os.ReadFile(targetPath)
	require.NoError(t, err)
	assert.Equal(t, originalContent, string(targetContent))
	currentLinkTarget, err := os.Readlink(envPath)
	require.NoError(t, err)
	assert.Equal(t, originalLinkTarget, currentLinkTarget)
	linkInfo, err := os.Lstat(envPath)
	require.NoError(t, err)
	require.NotZero(t, linkInfo.Mode()&os.ModeSymlink)
	if runtime.GOOS != "windows" {
		targetInfo, statErr := os.Stat(targetPath)
		require.NoError(t, statErr)
		assert.Equal(t, targetPerm, targetInfo.Mode().Perm())
	}
}

func createComposeProjectDir(t *testing.T, root, name string) string {
	t.Helper()

	projectPath := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o644))

	return projectPath
}

func configureProjectRuntimeDocker(t *testing.T, containers []mobyContainer.Summary) *httptest.Server {
	t.Helper()

	server := newProjectRuntimeDockerServer(t, containers)
	t.Setenv("DOCKER_HOST", dockerHostFromProjectRuntimeServerURL(t, server.URL))
	return server
}

func projectUpdatePreviewDirs(t *testing.T, projectsDir string) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(projectsDir, ".project-update-preview-*"))
	require.NoError(t, err)
	return matches
}

func newProjectRuntimeDockerServer(t *testing.T, containers []mobyContainer.Summary) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(projectRuntimeDockerHandler(containers))
	t.Cleanup(server.Close)
	return server
}

func projectRuntimeDockerHandler(containers []mobyContainer.Summary) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = io.WriteString(w, "OK")
		case strings.HasSuffix(r.URL.Path, "/version"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]string{
				"ApiVersion":    "1.41",
				"MinAPIVersion": "1.24",
				"Version":       "24.0.0",
			})
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, containers)
		case strings.Contains(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json"):
			containerID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path[strings.LastIndex(r.URL.Path, "/containers/"):], "/containers/"), "/json")
			for _, c := range containers {
				if c.ID != containerID {
					continue
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.MarshalWrite(w, mobyContainer.InspectResponse{
					ID: c.ID,
					State: &mobyContainer.State{
						Status:  c.State,
						Running: c.State == mobyContainer.StateRunning,
					},
				})
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}
}

func dockerHostFromProjectRuntimeServerURL(t *testing.T, serverURL string) string {
	t.Helper()

	parsed, err := url.Parse(serverURL)
	require.NoError(t, err)
	return "tcp://" + parsed.Host
}

func TestResolveRemoveOrphans(t *testing.T) {
	tests := []struct {
		options       *types.ProjectDeployOptions
		name          string
		gitOpsManaged bool
		want          bool
	}{
		{name: "non-gitops, flag false", gitOpsManaged: false, options: &types.ProjectDeployOptions{RemoveOrphans: false}, want: false},
		{name: "non-gitops, flag true opts in", gitOpsManaged: false, options: &types.ProjectDeployOptions{RemoveOrphans: true}, want: true},
		{name: "gitops, flag false stays true", gitOpsManaged: true, options: &types.ProjectDeployOptions{RemoveOrphans: false}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, projects.ResolveRemoveOrphans(tt.gitOpsManaged, tt.options))
		})
	}
}

func TestProjectService_RecoverProjectRenameJournals_RelocatesTargetWhenBothPathsExist(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	oldDir := "nginx"
	newDir := "web"
	oldPath := filepath.Join(projectsDir, oldDir)
	newPath := filepath.Join(projectsDir, newDir)
	require.NoError(t, os.MkdirAll(oldPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(oldPath, "compose.yaml"), []byte("services: {}\n"), 0o600))
	require.NoError(t, os.MkdirAll(newPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(newPath, "compose.yaml"), []byte("services: {}\n"), 0o600))

	project := &database.Project{
		ID:      "proj-rename-both-paths",
		Name:    "nginx",
		DirName: &oldDir,
		Path:    oldPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	kvService := kvInternal.NewKVService(db)
	svc := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: newUnreachableDockerService(t),
		BuildService:  testBuildBuilder{},
		Config:        loadTestConfig(t),
		KVService:     kvService,
	})
	journal := types.ProjectRenameJournal{
		ProjectID:  project.ID,
		OldName:    "nginx",
		NewName:    "web",
		OldPath:    oldPath,
		NewPath:    newPath,
		OldDirName: &oldDir,
		NewDirName: newDir,
		Phase:      types.ProjectRenameJournalPhaseStarted,
	}
	payload, err := json.Marshal(journal)
	require.NoError(t, err)
	require.NoError(t, kvService.Set(ctx, types.ProjectRenameJournalKeyPrefix+project.ID, string(payload)))

	require.NoError(t, svc.RecoverProjectRenameJournals(ctx))

	_, ok, err := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok)
	require.FileExists(t, filepath.Join(oldPath, "compose.yaml"))
	require.DirNotExists(t, newPath)

	conflictPaths, err := filepath.Glob(filepath.Join(projectsDir, ".web.rename-conflict-*"))
	require.NoError(t, err)
	require.Len(t, conflictPaths, 1)
	require.FileExists(t, filepath.Join(conflictPaths[0], "compose.yaml"))

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	require.Equal(t, "nginx", fromDB.Name)
	require.Equal(t, oldPath, fromDB.Path)
	require.NotNil(t, fromDB.DirName)
	require.Equal(t, oldDir, *fromDB.DirName)

	newName := "web"
	require.NoError(t, svc.applyProjectUpdate(t.Context(), &fromDB, newName, projectsync.ProjectFilesUpdate{ProjectsDirectory: projectsDir, ProjectRoot: projectsDir}, nil, nil))
	require.Equal(t, "web", fromDB.Name)
	require.Equal(t, newPath, fromDB.Path)
	require.DirExists(t, newPath)
}

func TestProjectService_RecoverProjectRenameJournals_KeepsJournalWhenDirectoryRollbackFails(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	var targetRemoved atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "nginx_data"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			if targetRemoved.Load() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "web_data"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			targetRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	projectsDir := t.TempDir()
	oldDir := "nginx"
	newDir := "web"
	oldPath := filepath.Join(projectsDir, "missing-parent", oldDir)
	newPath := filepath.Join(projectsDir, newDir)
	require.NoError(t, os.MkdirAll(newPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(newPath, "compose.yaml"), []byte("services: {}\n"), 0o600))

	project := &database.Project{
		ID:      "proj-rename-directory-rollback-fails",
		Name:    "nginx",
		DirName: &oldDir,
		Path:    oldPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	kvService := kvInternal.NewKVService(db)
	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	svc := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: dockerService,
		BuildService:  testBuildBuilder{},
		Config:        loadTestConfig(t),
		KVService:     kvService,
	})
	journal := types.ProjectRenameJournal{
		ProjectID:  project.ID,
		OldName:    "nginx",
		NewName:    "web",
		OldPath:    oldPath,
		NewPath:    newPath,
		OldDirName: &oldDir,
		NewDirName: newDir,
		Phase:      types.ProjectRenameJournalPhaseTargetsCopied,
		Volumes: []types.VolumeJournalVolume{
			{
				Key:     "data",
				OldName: "nginx_data",
				NewName: "web_data",
			},
		},
	}
	payload, err := json.Marshal(journal)
	require.NoError(t, err)
	require.NoError(t, kvService.Set(ctx, types.ProjectRenameJournalKeyPrefix+project.ID, string(payload)))

	err = svc.RecoverProjectRenameJournals(ctx)
	require.Error(t, err)
	require.Contains(t, err.Error(), "rollback project directory rename")

	_, ok, err := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, targetRemoved.Load(), "target volume rollback should still run after directory rollback fails")
	require.FileExists(t, filepath.Join(newPath, "compose.yaml"), "failed directory rollback leaves the target path for retry")
	require.DirNotExists(t, oldPath)

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	require.Equal(t, "nginx", fromDB.Name)
	require.Equal(t, oldPath, fromDB.Path)
	require.NotNil(t, fromDB.DirName)
	require.Equal(t, oldDir, *fromDB.DirName)

	require.NoError(t, os.MkdirAll(filepath.Dir(oldPath), 0o755))
	require.NoError(t, svc.RecoverProjectRenameJournals(ctx))

	_, ok, err = kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok)
	require.FileExists(t, filepath.Join(oldPath, "compose.yaml"))
	require.DirNotExists(t, newPath)
}

func TestProjectService_RecoverProjectRenameJournals_ClearsJournalAfterDBRestoreWhenVolumeRollbackFails(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	var targetRemoveAttempts atomic.Int32
	var targetExists atomic.Bool
	var allowTargetRemove atomic.Bool
	targetExists.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			http.NotFound(w, r)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "nginx_data"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_cache"):
			if !targetExists.Load() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "web_cache"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_cache"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "nginx_cache"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/web_cache"):
			targetRemoveAttempts.Add(1)
			if allowTargetRemove.Load() {
				targetExists.Store(false)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			http.Error(w, "volume busy", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	projectsDir := t.TempDir()
	oldDir := "nginx"
	newDir := "web"
	oldPath := filepath.Join(projectsDir, oldDir)
	newPath := filepath.Join(projectsDir, newDir)
	require.NoError(t, os.MkdirAll(newPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(newPath, "compose.yaml"), []byte("services: {}\n"), 0o600))

	project := &database.Project{
		ID:      "proj-rename-rollback-volume-fail",
		Name:    "web",
		DirName: &newDir,
		Path:    newPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	kvService := kvInternal.NewKVService(db)
	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	svc := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: dockerService,
		BuildService:  testBuildBuilder{},
		Config:        loadTestConfig(t),
		KVService:     kvService,
	})
	journal := types.ProjectRenameJournal{
		ProjectID:  project.ID,
		OldName:    "nginx",
		NewName:    "web",
		OldPath:    oldPath,
		NewPath:    newPath,
		OldDirName: &oldDir,
		NewDirName: newDir,
		Phase:      types.ProjectRenameJournalPhaseProjectStateCommitted,
		Volumes: []types.VolumeJournalVolume{
			{
				Key:     "data",
				OldName: "nginx_data",
				NewName: "web_data",
			},
			{
				Key:     "cache",
				OldName: "nginx_cache",
				NewName: "web_cache",
			},
		},
	}
	payload, err := json.Marshal(journal)
	require.NoError(t, err)
	require.NoError(t, kvService.Set(ctx, types.ProjectRenameJournalKeyPrefix+project.ID, string(payload)))

	err = svc.RecoverProjectRenameJournals(ctx)
	require.Error(t, err)
	require.ErrorContains(t, err, "remove rollback target volume web_cache")

	require.Positive(t, targetRemoveAttempts.Load())
	_, ok, err := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok, "project-state journal should clear after database rollback succeeds")
	_, ok, err = kvService.Get(ctx, types.ProjectRenameRollbackCleanupKeyPrefix+project.ID)
	require.NoError(t, err)
	require.True(t, ok, "target cleanup should keep retry state when removal fails")
	require.FileExists(t, filepath.Join(oldPath, "compose.yaml"))
	require.DirNotExists(t, newPath)

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	require.Equal(t, "nginx", fromDB.Name)
	require.Equal(t, oldPath, fromDB.Path)
	require.NotNil(t, fromDB.DirName)
	require.Equal(t, oldDir, *fromDB.DirName)

	allowTargetRemove.Store(true)
	require.NoError(t, svc.RecoverProjectRenameJournals(ctx))

	_, ok, err = kvService.Get(ctx, types.ProjectRenameRollbackCleanupKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok)
	require.False(t, targetExists.Load())
}

func TestProjectService_RecoverProjectRenameJournals_ClearsCommittedJournalAndCleansRemainingSourcesWhenSomeVolumesExternallyRemoved(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	var cacheSourceRemoved atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			http.NotFound(w, r)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			http.NotFound(w, r)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_cache"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "web_cache"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_cache"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "nginx_cache"})) {
				return
			}
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/nginx_cache"):
			cacheSourceRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	projectsDir := t.TempDir()
	oldDir := "nginx"
	newDir := "web"
	oldPath := filepath.Join(projectsDir, oldDir)
	newPath := filepath.Join(projectsDir, newDir)
	require.NoError(t, os.MkdirAll(newPath, 0o755))

	project := &database.Project{
		ID:      "proj-rename-mixed-missing-volumes",
		Name:    "web",
		DirName: &newDir,
		Path:    newPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	kvService := kvInternal.NewKVService(db)
	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	svc := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: dockerService,
		BuildService:  testBuildBuilder{},
		Config:        loadTestConfig(t),
		KVService:     kvService,
	})
	journal := types.ProjectRenameJournal{
		ProjectID:  project.ID,
		OldName:    "nginx",
		NewName:    "web",
		OldPath:    oldPath,
		NewPath:    newPath,
		OldDirName: &oldDir,
		NewDirName: newDir,
		Phase:      types.ProjectRenameJournalPhaseProjectStateCommitted,
		Volumes: []types.VolumeJournalVolume{
			{
				Key:     "data",
				OldName: "nginx_data",
				NewName: "web_data",
			},
			{
				Key:     "cache",
				OldName: "nginx_cache",
				NewName: "web_cache",
			},
		},
	}
	payload, err := json.Marshal(journal)
	require.NoError(t, err)
	require.NoError(t, kvService.Set(ctx, types.ProjectRenameJournalKeyPrefix+project.ID, string(payload)))

	err = svc.RecoverProjectRenameJournals(ctx)
	require.NoError(t, err)

	_, ok, err := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok)
	require.True(t, cacheSourceRemoved.Load(), "source volume should still be cleaned up when the target exists")
	require.DirExists(t, newPath)
	require.DirNotExists(t, oldPath)

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	require.Equal(t, "web", fromDB.Name)
	require.Equal(t, newPath, fromDB.Path)
}

func TestProjectService_RecoverProjectRenameJournals_RollsBackSourceCleanupPendingWhenTargetMissing(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	var dataSourceRemoved atomic.Bool
	var dataTargetRemoved atomic.Bool
	var cacheTargetRemoved atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			http.NotFound(w, r)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "nginx_data"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_cache"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "web_cache"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_cache"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "nginx_cache"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			dataSourceRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			dataTargetRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/web_cache"):
			cacheTargetRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	projectsDir := t.TempDir()
	oldDir := "nginx"
	newDir := "web"
	oldPath := filepath.Join(projectsDir, oldDir)
	newPath := filepath.Join(projectsDir, newDir)
	require.NoError(t, os.MkdirAll(newPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(newPath, "compose.yaml"), []byte("services: {}\n"), 0o600))

	project := &database.Project{
		ID:      "proj-rename-source-cleanup-target-missing",
		Name:    "web",
		DirName: &newDir,
		Path:    newPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	kvService := kvInternal.NewKVService(db)
	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	svc := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: dockerService,
		BuildService:  testBuildBuilder{},
		Config:        loadTestConfig(t),
		KVService:     kvService,
	})
	journal := types.ProjectRenameJournal{
		ProjectID:  project.ID,
		OldName:    "nginx",
		NewName:    "web",
		OldPath:    oldPath,
		NewPath:    newPath,
		OldDirName: &oldDir,
		NewDirName: newDir,
		Phase:      types.ProjectRenameJournalPhaseSourceCleanupPending,
		Volumes: []types.VolumeJournalVolume{
			{
				Key:     "data",
				OldName: "nginx_data",
				NewName: "web_data",
			},
			{
				Key:     "cache",
				OldName: "nginx_cache",
				NewName: "web_cache",
			},
		},
	}
	payload, err := json.Marshal(journal)
	require.NoError(t, err)
	require.NoError(t, kvService.Set(ctx, types.ProjectRenameJournalKeyPrefix+project.ID, string(payload)))

	err = svc.RecoverProjectRenameJournals(ctx)
	require.NoError(t, err)

	_, ok, err := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok)
	_, ok, err = kvService.Get(ctx, types.ProjectRenameRollbackCleanupKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok)
	require.False(t, dataSourceRemoved.Load(), "source volume is the remaining data copy and must not be removed")
	require.False(t, dataTargetRemoved.Load(), "missing target should not be removed")
	require.True(t, cacheTargetRemoved.Load(), "safe target volume should still be cleaned during rollback")
	require.FileExists(t, filepath.Join(oldPath, "compose.yaml"))
	require.DirNotExists(t, newPath)

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	require.Equal(t, "nginx", fromDB.Name)
	require.Equal(t, oldPath, fromDB.Path)
	require.NotNil(t, fromDB.DirName)
	require.Equal(t, oldDir, *fromDB.DirName)
}

func TestProjectService_RecoverProjectRenameJournals_ClearsJournalWhenRollbackSourceInspectFails(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	var targetRemoved atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			http.Error(w, "temporary docker error", http.StatusInternalServerError)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			targetRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	projectsDir := t.TempDir()
	oldDir := "nginx"
	newDir := "web"
	oldPath := filepath.Join(projectsDir, oldDir)
	newPath := filepath.Join(projectsDir, newDir)
	require.NoError(t, os.MkdirAll(oldPath, 0o755))

	project := &database.Project{
		ID:      "proj-rename-source-inspect-preserve",
		Name:    "nginx",
		DirName: &oldDir,
		Path:    oldPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	kvService := kvInternal.NewKVService(db)
	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	svc := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: dockerService,
		BuildService:  testBuildBuilder{},
		Config:        loadTestConfig(t),
		KVService:     kvService,
	})
	journal := types.ProjectRenameJournal{
		ProjectID:  project.ID,
		OldName:    "nginx",
		NewName:    "web",
		OldPath:    oldPath,
		NewPath:    newPath,
		OldDirName: &oldDir,
		NewDirName: newDir,
		Phase:      types.ProjectRenameJournalPhaseTargetsCopied,
		Volumes: []types.VolumeJournalVolume{
			{
				Key:     "data",
				OldName: "nginx_data",
				NewName: "web_data",
			},
		},
	}
	payload, err := json.Marshal(journal)
	require.NoError(t, err)
	require.NoError(t, kvService.Set(ctx, types.ProjectRenameJournalKeyPrefix+project.ID, string(payload)))

	require.NoError(t, svc.RecoverProjectRenameJournals(ctx))

	_, ok, err := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok, "inspect uncertainty should not permanently block future renames")
	require.False(t, targetRemoved.Load(), "target volume must not be deleted when source inspection is uncertain")
	require.DirExists(t, oldPath)
	require.DirNotExists(t, newPath)

	fromDB, err := db.GetProject(t.Context(), project.ID)
	require.NoError(t, err)
	require.Equal(t, "nginx", fromDB.Name)
	require.Equal(t, oldPath, fromDB.Path)
}

func TestProjectService_RecoverProjectRenameJournals_ClearsJournalWhenTargetPreservedAndDirectoryRolledBack(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx := t.Context()

	var targetRemoved atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyVolume.Volume{Name: "web_data"})) {
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes/nginx_data"):
			http.NotFound(w, r)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/web_data"):
			targetRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	projectsDir := t.TempDir()
	oldDir := "nginx"
	newDir := "web"
	oldPath := filepath.Join(projectsDir, oldDir)
	newPath := filepath.Join(projectsDir, newDir)
	require.NoError(t, os.MkdirAll(newPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(newPath, "compose.yaml"), []byte("services: {}\n"), 0o600))

	project := &database.Project{
		ID:      "proj-rename-preserved-target-retry",
		Name:    "nginx",
		DirName: &oldDir,
		Path:    oldPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	kvService := kvInternal.NewKVService(db)
	dockerService := newSettingsDockerService(t, newTestDockerClient(t, server))
	svc := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: dockerService,
		BuildService:  testBuildBuilder{},
		Config:        loadTestConfig(t),
		KVService:     kvService,
	})
	journal := types.ProjectRenameJournal{
		ProjectID:  project.ID,
		OldName:    "nginx",
		NewName:    "web",
		OldPath:    oldPath,
		NewPath:    newPath,
		OldDirName: &oldDir,
		NewDirName: newDir,
		Phase:      types.ProjectRenameJournalPhaseTargetsCopied,
		Volumes: []types.VolumeJournalVolume{
			{
				Key:     "data",
				OldName: "nginx_data",
				NewName: "web_data",
			},
		},
	}
	payload, err := json.Marshal(journal)
	require.NoError(t, err)
	require.NoError(t, kvService.Set(ctx, types.ProjectRenameJournalKeyPrefix+project.ID, string(payload)))

	err = svc.RecoverProjectRenameJournals(ctx)
	require.NoError(t, err)

	_, ok, err := kvService.Get(ctx, types.ProjectRenameJournalKeyPrefix+project.ID)
	require.NoError(t, err)
	require.False(t, ok, "preserved target data should not leave the project permanently blocked")
	require.False(t, targetRemoved.Load(), "target volume may be the only complete copy and must stay when source restore fails")
	require.FileExists(t, filepath.Join(oldPath, "compose.yaml"))
	require.DirNotExists(t, newPath)
}

func TestPrepareProjectServiceImages(t *testing.T) {
	source := []byte(
		"\ufeff# operator configuration\r\n\r\nservices:\r\n  web:\r\n    image: \"app:${VERSION}\"   # keep this comment\r\n " +
			"   environment:\r\n      VERSION: ${VERSION}\r\n\r\n  worker:\r\n    image: 'app:1.2.0'  \r\n  tagged:\r\n    " +
			"image: !!str app:1.2.0\r\n  escaped:\r\n    image: \"app\\u003a1.2.0\"\r\n  untouched:\r\n    image: app:1.2.0 " +
			"# stays\r\n\r\r  plain:\r\n    image: app:1.2.0\r\n  qualified:\r\n    image: docker.io/library/app:1.2.0\r\n  " +
			"omitted:\r\n    image: registry.example.com:5000/team/app",
	)
	expected := "\ufeff# operator configuration\r\n\r\nservices:\r\n  web:\r\n    image: \"app:${VERSION}\"   # keep this comment\r\n    " +
		"environment:\r\n      VERSION: ${VERSION}\r\n\r\n  worker:\r\n    image: 'app:1.3.0'  \r\n  " +
		"tagged:\r\n    image: !!str app:1.3.0\r\n  escaped:\r\n    image: \"app:1.3.0\"\r\n  untouched:\r\n    image: " +
		"app:1.2.0 # stays\r\n\r\r  plain:\r\n    image: app:1.3.0\r\n  qualified:\r\n    image: docker.io/library/app:1.3.0\r\n  " +
		"omitted:\r\n    image: registry.example.com:5000/team/app:1.3.0"
	effective := &composeTypes.Project{
		Environment: composeTypes.Mapping{"VERSION": "1.2.0"},
		Services: composeTypes.Services{
			"web": {
				Image: "app:1.2.0",
			},
			"worker": {
				Image: "app:1.2.0",
			},
			"tagged": {
				Image: "app:1.2.0",
			},
			"escaped": {
				Image: "app:1.2.0",
			},
			"untouched": {
				Image: "app:1.2.0",
			},
			"plain": {
				Image: "app:1.2.0",
			},
			"qualified": {
				Image: "docker.io/library/app:1.2.0",
			},
			"omitted": {
				Image: "registry.example.com:5000/team/app",
			},
		},
	}
	edits, err := update.PrepareProjectServiceImages(source, effective, map[string]updater.ServiceImageChange{
		"web":       {ExpectedRef: "docker.io/library/app:1.2.0", TargetRef: "app:1.3.0"},
		"worker":    {ExpectedRef: "app:1.2.0", TargetRef: "docker.io/library/app:1.3.0"},
		"tagged":    {ExpectedRef: "app:1.2.0", TargetRef: "app:1.3.0"},
		"escaped":   {ExpectedRef: "app:1.2.0", TargetRef: "app:1.3.0"},
		"plain":     {ExpectedRef: "app:1.2.0", TargetRef: "app:1.3.0"},
		"qualified": {ExpectedRef: "app:1.2.0", TargetRef: "app:1.3.0"},
		"omitted":   {ExpectedRef: "registry.example.com:5000/team/app", TargetRef: "registry.example.com:5000/team/app:1.3.0"},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"escaped", "omitted", "plain", "qualified", "tagged", "web", "worker"}, edits.Services)
	require.Equal(t, expected, string(edits.Compose))
	require.Equal(t, map[string]string{"VERSION": "1.3.0"}, edits.Env)
	require.Empty(t, edits.Followers)
	require.Equal(t, "app:1.2.0", effective.Services["web"].Image)
}

func TestPrepareProjectServiceImagesRejectsUnsupportedSource(t *testing.T) {
	for _, tt := range []struct{ name, source, expected string }{
		{name: "stale effective image", source: "services:\n  web:\n    image: app:1.2.0\n", expected: "app:1.1.0"},
		{name: "stale source image", source: "services:\n  web:\n    image: app:1.1.0\n", expected: "app:1.2.0"},
		{name: "included source", source: "include: other.yaml\nservices:\n  web:\n    image: app:1.2.0\n", expected: "app:1.2.0"},
		{name: "extended service", source: "services:\n  web:\n    image: app:1.2.0\n    extends: base\n", expected: "app:1.2.0"},
		{name: "image alias", source: "x-image: &image app:1.2.0\nservices:\n  web:\n    image: *image\n", expected: "app:1.2.0"},
		{name: "multiple documents", source: "services:\n  web:\n    image: app:1.2.0\n---\nservices: {}\n", expected: "app:1.2.0"},
		{name: "literal block image", source: "services:\n  web:\n    image: |\n      app:1.2.0\n", expected: "app:1.2.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			effective := &composeTypes.Project{Services: composeTypes.Services{"web": {Image: "app:1.2.0"}}}
			edits, err := update.PrepareProjectServiceImages([]byte(tt.source), effective, map[string]updater.ServiceImageChange{"web": {ExpectedRef: tt.expected, TargetRef: "app:1.3.0"}})
			require.Error(t, err)
			require.Nil(t, edits.Compose)
		})
	}
}

func TestPersistProjectServiceImages(t *testing.T) {
	for _, name := range []string{"success", "concurrent edit", "symlink", "cancellation"} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "compose.yaml")
			original := []byte("services: {}\n")
			updated := []byte("services: {web: {image: app:1.3.0}}\n")
			require.NoError(t, os.WriteFile(path, original, 0o600))
			ctx := t.Context()
			switch name {
			case "concurrent edit":
				require.NoError(t, os.WriteFile(path, []byte("# operator edit\n"), 0o600))
			case "symlink":
				require.NoError(t, os.Rename(path, filepath.Join(directory, "actual.yaml")))
				require.NoError(t, os.Symlink("actual.yaml", path))
			case "cancellation":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := update.PersistProjectServiceImages(ctx, directory, "/compose.yaml", original, updated)
			content, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			if name == "success" {
				require.NoError(t, err)
				require.Equal(t, updated, content)
				return
			}
			require.Error(t, err)
			require.NotEqual(t, updated, content)
		})
	}
}

func TestUpdateProjectServiceImagesPersistsBeforeDeploymentAndRetries(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	directory := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", directory)
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", directory))
	projectPath := createComposeProjectDir(t, directory, "image-tags")
	source := "# keep\n\nservices:\n  app:\n    image: app:${VERSION}\n\n  worker:\n    image: app:${VERSION}\n"
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte(source), 0o600))
	require.NoError(t, os.Chmod(filepath.Join(projectPath, "compose.yaml"), 0o600))
	projects.SetRuntimeGlobalEnv([]types.EnvVariable{{Key: "DB_PASSWORD", Value: "secret", NoInject: true, InMemory: true}}, nil)
	t.Cleanup(func() { projects.SetRuntimeGlobalEnv(nil, nil) })
	const password = "PASSWORD=${DB_PASSWORD:?required}\n"
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte(password+"VERSION=1.2.0\n"), 0o600))
	proj := &database.Project{ID: "image-tags", Name: "image-tags", Path: projectPath, Status: ProjectStatusRunning}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, proj))
	deploymentError := errors.New("deployment failed after source persistence")
	originalComposeStop := composeStopProjectServices
	originalComposeUp := composeUpProjectServices
	t.Cleanup(func() {
		composeStopProjectServices = originalComposeStop
		composeUpProjectServices = originalComposeUp
	})
	var deployed []*composeTypes.Project
	var scopes [][]string
	composeStopProjectServices = func(context.Context, types.ComposeTarget) error {
		return nil
	}
	composeUpProjectServices = func(_ context.Context, opts types.ComposeUpOptions) error {
		deployed = append(deployed, opts.Project)
		scopes = append(scopes, opts.Services)
		return deploymentError
	}
	pullDocker := newSettingsDockerService(t, newTestDockerClient(t, newImagePullServerWithObserver(t, nil, nil)))
	service := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB:              db,
			DockerService:   pullDocker,
			RegistryService: newProjectTestRegistryService(db, pullDocker, settingsService),
			ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
				DB:              db,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				ActivityService: activityInternal.NewActivityService(db, settingsService),
				DockerService:   pullDocker,
			}),
			EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
			SettingsService: settingsService,
		}),
		DockerService:            pullDocker,
		BuildService:             testBuildBuilder{},
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	changes := map[string]updater.ServiceImageChange{"app": {ExpectedRef: "app:1.2.0", TargetRef: "app:1.3.0"}}
	for range 2 {
		updateProjectServiceImagesErr := service.UpdateProjectServiceImages(ctx, proj.ID, changes, ServiceUpdateOptions{User: types.SystemUser})
		require.ErrorIs(t, updateProjectServiceImagesErr, deploymentError)
		content, readComposeErr := os.ReadFile(filepath.Join(projectPath, "compose.yaml"))
		require.NoError(t, readComposeErr)
		require.Equal(t, source, string(content))
		mode, statComposeErr := os.Stat(filepath.Join(projectPath, "compose.yaml"))
		require.NoError(t, statComposeErr)
		require.Equal(t, os.FileMode(0o600), mode.Mode().Perm())
	}
	require.Equal(t, [][]string{{"app", "worker"}, {"app", "worker"}}, scopes)
	for _, selected := range deployed {
		require.Equal(t, "app:1.3.0", selected.Services["app"].Image)
		require.Equal(t, "app:1.3.0", selected.Services["worker"].Image)
	}
	env, err := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, err)
	require.Equal(t, password+"VERSION=1.3.0\n", string(env))
	entries, _, err := service.ListProjectRevisions(ctx, proj.ID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Empty(t, entries, "changing only .env must not snapshot Compose")
}

func TestUpdateProjectServiceImagesRejectsOverrideBeforeWriting(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	directory := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", directory)
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", directory))
	projectPath := createComposeProjectDir(t, directory, "image-overrides")
	original := []byte("services:\n  app:\n    image: app:1.0.0\n")
	override := []byte("services:\n  app:\n    image: app:1.2.0\n")
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), original, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.override.yaml"), override, 0o600))
	proj := &database.Project{ID: "image-overrides", Name: "image-overrides", Path: projectPath}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, proj))
	service := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	err = service.UpdateProjectServiceImages(
		ctx,
		proj.ID,
		map[string]updater.ServiceImageChange{"app": {ExpectedRef: "app:1.2.0", TargetRef: "app:1.3.0"}},
		ServiceUpdateOptions{User: types.SystemUser},
	)
	require.ErrorContains(t, err, "overrides")
	content, err := os.ReadFile(filepath.Join(projectPath, "compose.yaml"))
	require.NoError(t, err)
	require.Equal(t, original, content)
	content, err = os.ReadFile(filepath.Join(projectPath, "compose.override.yaml"))
	require.NoError(t, err)
	require.Equal(t, override, content)
}

func TestDiscoveredProjectTagUpdatesRemainScoped(t *testing.T) {
	db := setupProjectTestDB(t)
	target := "3.2.0"
	tagLabels := map[string]string{labels.LabelUpdateStrategy: "tag"}
	require.NoError(
		t,
		db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
			ID: "container::first",
			PolicyKey: imageref.UpdatePolicyKey(
				"example:3.1.0",
				tagLabels,
			),
			ContainerID:   "first",
			ImageID:       "shared",
			Repository:    "docker.io/library/example",
			Tag:           "3.1.0",
			HasUpdate:     true,
			UpdateType:    "tag",
			LatestVersion: &target,
			CheckTime:     time.Now(),
		}),
	)
	containers := []mobyContainer.Summary{
		{
			ID:      "first-replica",
			Image:   "example:3.1.0",
			ImageID: "shared",
			Labels: map[string]string{
				labels.LabelUpdateStrategy:   "tag",
				"com.docker.compose.project": "first-project",
				"com.docker.compose.service": "web",
			},
		},
		{
			ID:      "first",
			Image:   "example:3.1.0",
			ImageID: "shared",
			Labels: map[string]string{
				labels.LabelUpdateStrategy:   "tag",
				"com.docker.compose.project": "first-project",
				"com.docker.compose.service": "web",
			},
		},
		{ID: "second", Image: "example:3.1.0", ImageID: "shared", Labels: map[string]string{"com.docker.compose.project": "second-project", "com.docker.compose.service": "web"}},
	}
	imageSvc := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB: db,
	})
	rows := discoveryListingForTest(t, imageSvc).DiscoveredUpdateRows(t.Context(), containers, nil, "")
	require.Len(t, rows, 1)
	require.Equal(t, "first-project", rows[0].Name)
	require.True(t, rows[0].UpdateInfo.HasUpdate)
	require.Equal(t, target, rows[0].UpdateInfo.UpdateInfoByRef["example:3.1.0"].LatestVersion)
	settingsService, err := newSettingsServiceForTest(t, t.Context(), db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "projectsDirectory", t.TempDir()))
	service := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
		BuildService:             testBuildBuilder{},
	})
	detail := types.Project{ID: "tracked", RuntimeServices: []types.ProjectRuntimeService{{ContainerID: "first", Image: "example:3.1.0", ContainerLabels: tagLabels}}}
	info := service.enrichProjectsWithUpdateInfo(t.Context(), []database.Project{{ID: "tracked"}}, []types.Project{detail}, true, nil)[0].UpdateInfo
	require.True(t, info.HasUpdate)
	require.Equal(t, target, info.UpdateInfoByRef["example:3.1.0"].LatestVersion)
	delete(containers[1].Labels, labels.LabelUpdateStrategy)
	rows = discoveryListingForTest(t, imageSvc).DiscoveredUpdateRows(t.Context(), containers, nil, "")
	require.Empty(t, rows, "removing the strategy label falls back to digest checks")
	detail.RuntimeServices[0].ContainerLabels = containers[1].Labels
	info = service.enrichProjectsWithUpdateInfo(t.Context(), []database.Project{{ID: "tracked"}}, []types.Project{detail}, true, nil)[0].UpdateInfo
	require.False(t, info.HasUpdate, "an undeclared strategy no longer inherits a tag record")
	// Turning off automatic installation keeps the check current (#3532).
	containers[1].Labels = map[string]string{labels.LabelUpdateStrategy: "tag", labels.LabelUpdater: "off", "com.docker.compose.project": "first-project", "com.docker.compose.service": "web"}
	rows = discoveryListingForTest(t, imageSvc).DiscoveredUpdateRows(t.Context(), containers, nil, "")
	require.Len(t, rows, 1, "updater=false containers keep their check results")
	for _, policy := range []map[string]string{
		{
			labels.LabelUpdateStrategy: "digest",
		},
		{
			labels.LabelUpdateStrategy:   "tag",
			labels.LabelUpdateConstraint: "3.1.x",
		},
		{
			labels.LabelUpdateStrategy:   "tag",
			labels.LabelUpdateTagPattern: ".*",
		},
		{
			labels.LabelUpdateStrategy: "tag",
			imageref.UpdateCheckLabel:  "off",
		},
	} {
		current := map[string]string{"com.docker.compose.project": "first-project", "com.docker.compose.service": "web"}
		maps.Copy(current, policy)
		containers[1].Labels = current
		rows = discoveryListingForTest(t, imageSvc).DiscoveredUpdateRows(t.Context(), containers, nil, "")
		require.Empty(t, rows, "stale records must not mark discovered projects updated")
		detail.RuntimeServices[0].ContainerLabels = current
		info = service.enrichProjectsWithUpdateInfo(t.Context(), []database.Project{{ID: "tracked"}}, []types.Project{detail}, true, nil)[0].UpdateInfo
		require.False(t, info.HasUpdate, "runtime fallback must not apply a stale policy")
	}
}

func TestCountProjectsWithPendingTagUpdatesUsesRuntimeContainers(t *testing.T) {
	db := setupProjectTestDB(t)
	settingsService, err := newSettingsServiceForTest(t, t.Context(), db)
	require.NoError(t, err)
	projectRecords := []database.Project{
		{ID: "first", Name: "first", Path: "first", ImageRefsJSON: `["example:3.1.0"]`},
		{ID: "second", Name: "second", Path: "second", ImageRefsJSON: `["example:3.1.0"]`},
	}
	for _, record := range projectRecords {
		require.NoError(t, insertProject(t.Context(), db.Queries, nil, &record))
	}
	require.NoError(
		t,
		db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
			ID: "container::first-container",
			PolicyKey: imageref.UpdatePolicyKey(
				"example:3.1.0",
				map[string]string{
					labels.LabelUpdateStrategy: "tag",
				},
			),
			ContainerID: "first-container",
			ImageID:     "shared",
			HasUpdate:   true,
			UpdateType:  "tag",
		}),
	)
	service := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	containers := []mobyContainer.Summary{
		{
			ID:      "first-container",
			Image:   "example:3.1.0",
			ImageID: "shared",
			Labels: map[string]string{
				labels.LabelUpdateStrategy:   "tag",
				"com.docker.compose.project": "first",
				"com.docker.compose.service": "web",
			},
		},
		{ID: "second-container", Image: "example:3.1.0", ImageID: "shared", Labels: map[string]string{"com.docker.compose.project": "second", "com.docker.compose.service": "web"}},
	}
	allProjects, err := service.ListAllProjects(t.Context())
	require.NoError(t, err)
	count := service.CountProjectsWithPendingUpdates(t.Context(), containers, allProjects)
	require.Equal(t, 1, count)
	containers[0].Labels[selfcontainer.HiddenResourceLabel] = "true"
	count = service.CountProjectsWithPendingUpdates(t.Context(), containers, allProjects)
	require.Zero(t, count)

	// A digest check under another local tag of the image marks the project once, however many replicas share it.
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{ID: "third", Name: "third", Path: "third", ImageRefsJSON: `["app:latest"]`}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{ID: "moving-image", Repository: "docker.io/library/app", Tag: "stable", HasUpdate: true, UpdateType: "digest"}))
	containers = append(containers,
		mobyContainer.Summary{ID: "third-one", Image: "app:latest", ImageID: "moving-image", Labels: map[string]string{"com.docker.compose.project": "third", "com.docker.compose.service": "web"}},
		mobyContainer.Summary{
			ID:      "third-two",
			Image:   "app:latest",
			ImageID: "moving-image",
			Labels: map[string]string{
				"com.docker.compose.project": "third",
				"com.docker.compose.service": "web",
				labels.LabelUpdater:          "false",
			},
		},
	)
	allProjects, err = service.ListAllProjects(t.Context())
	require.NoError(t, err)
	count = service.CountProjectsWithPendingUpdates(t.Context(), containers, allProjects)
	require.Equal(t, 1, count)
	containers[2].Labels[imageref.UpdateCheckLabel] = "false"
	containers[3].Labels[imageref.UpdateCheckLabel] = "false"
	count = service.CountProjectsWithPendingUpdates(t.Context(), containers, allProjects)
	require.Zero(t, count, "disabling update checks on every replica suppresses the project")
}

func (s *serviceTagTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	// The /v2/ version check precedes every listing and is not a tag call.
	if request.URL.Path == "/v2/" {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: request}, nil
	}
	s.calls++
	payload, err := json.Marshal(map[string]any{"name": "library/app", "tags": s.tags})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(payload))), Request: request}, nil
}

func TestProjectServiceManualUpdateDiscoversTags(t *testing.T) {
	for _, tt := range []struct {
		name          string
		wantRef       string
		strategy      string
		tags          []string
		wantCalls     int
		wantChanged   bool
		skipDiscovery bool
		omitLabels    bool
	}{
		{name: "new tag", tags: []string{"1.2.0", "1.3.0", "2.0.0"}, wantRef: "app:1.3.0", wantChanged: true, wantCalls: 1},
		{name: "same tag digest fallback", tags: []string{"1.2.0", "2.0.0"}, wantRef: "app:1.2.0", wantCalls: 1},
		{name: "planned dependency does not discover tags", tags: []string{"1.2.0", "1.3.0"}, wantRef: "app:1.2.0", skipDiscovery: true},
		{name: "unlabeled digest default", tags: []string{"1.2.0", "1.3.0", "2.0.0"}, wantRef: "app:1.2.0", omitLabels: true},
		{name: "explicit digest optout", tags: []string{"1.2.0", "1.3.0"}, wantRef: "app:1.2.0", strategy: "digest"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupProjectTestDB(t)
			directory := t.TempDir()
			t.Setenv("ARCANE_PROJECTS_DIRECTORY", directory)
			settingsService, err := newSettingsServiceForTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", directory))
			path := createComposeProjectDir(t, directory, "manual-tag")
			source := "services:\n  app:\n    image: app:1.2.0\n    labels:\n      com.getarcaneapp.arcane.updater.strategy: " +
				"tag\n      com.getarcaneapp.arcane.updater.constraint: 1.x\n  selected-digest:\n    image: " +
				"busybox:latest\n  unselected:\n    image: busybox:latest\n"
			if tt.omitLabels {
				source = strings.Replace(source, "    labels:\n      com.getarcaneapp.arcane.updater.strategy: tag\n      com.getarcaneapp.arcane.updater.constraint: 1.x\n", "", 1)
			} else if tt.strategy != "" {
				source = strings.Replace(source, "strategy: tag", "strategy: "+tt.strategy, 1)
				source = strings.Replace(source, "      com.getarcaneapp.arcane.updater.constraint: 1.x\n", "", 1)
			}

			require.NoError(t, os.WriteFile(filepath.Join(path, "compose.yaml"), []byte(source), 0o600))
			proj := &database.Project{ID: "manual-tag", Name: "manual-tag", Path: path, Status: ProjectStatusRunning}
			require.NoError(t, insertProject(t.Context(), db.Queries, nil, proj))
			deploymentError := errors.New("deployment reached")
			originalComposeStop := composeStopProjectServices
			originalComposeUp := composeUpProjectServices
			t.Cleanup(func() {
				composeStopProjectServices = originalComposeStop
				composeUpProjectServices = originalComposeUp
			})
			var deployed []*composeTypes.Project
			var scopes [][]string
			composeStopProjectServices = func(context.Context, types.ComposeTarget) error {
				return nil
			}
			composeUpProjectServices = func(_ context.Context, opts types.ComposeUpOptions) error {
				deployed = append(deployed, opts.Project)
				scopes = append(scopes, opts.Services)
				return deploymentError
			}
			pullDocker := newSettingsDockerService(t, newTestDockerClient(t, newImagePullServerWithObserver(t, nil, nil)))
			transport := &serviceTagTransport{tags: tt.tags}
			registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
				DB:              db,
				KVService:       kvInternal.NewKVService(db),
				SettingsService: settingsService,
				HTTPClient:      &http.Client{Transport: transport},
			})
			service := NewProjectService(ProjectServiceParams{
				DB:              db,
				SettingsService: settingsService,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
					DB:              db,
					DockerService:   pullDocker,
					RegistryService: newProjectTestRegistryService(db, pullDocker, settingsService),
					ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
						DB:              db,
						EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
						ActivityService: activityInternal.NewActivityService(db, settingsService),
						DockerService:   pullDocker,
					}),
					EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
					SettingsService: settingsService,
				}),
				DockerService:            pullDocker,
				BuildService:             testBuildBuilder{},
				ContainerRegistryService: registryService,
				KVService:                kvInternal.NewKVService(db),
			})
			err = service.UpdateProjectServices(ctx, proj.ID, ServiceUpdateOptions{
				User:         types.SystemUser,
				Services:     []string{"app", "selected-digest"},
				DiscoverTags: !tt.skipDiscovery,
			})
			require.ErrorIs(t, err, deploymentError)
			require.Equal(t, tt.wantCalls, transport.calls)
			require.Len(t, deployed, 1)
			require.ElementsMatch(t, []string{"app", "selected-digest"}, deployed[0].ServiceNames())
			require.Equal(t, tt.wantRef, deployed[0].Services["app"].Image)
			require.Equal(t, "busybox:latest", deployed[0].Services["selected-digest"].Image)
			content, err := os.ReadFile(filepath.Join(path, "compose.yaml"))
			require.NoError(t, err)
			if tt.wantChanged {
				require.Equal(t, strings.Replace(source, "image: app:1.2.0", "image: "+tt.wantRef, 1), string(content))
			} else {
				require.Equal(t, source, string(content))
			}
		})
	}
}

func TestProjectServiceTagUpdatesGitOpsSyncModes(t *testing.T) {
	for _, tt := range []struct {
		name        string
		mode        string
		wantAllowed bool
	}{
		{name: "bidirectional allows tag updates and publishes file change", mode: types.GitOpsSyncModeBidirectional, wantAllowed: true},
		{name: "deploy refuses tag updates", mode: types.GitOpsSyncModeDeploy, wantAllowed: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupProjectTestDB(t)
			directory := t.TempDir()
			t.Setenv("ARCANE_PROJECTS_DIRECTORY", directory)
			settingsService, err := newSettingsServiceForTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", directory))
			path := createComposeProjectDir(t, directory, "gitops-tag-"+tt.mode)
			source := "services:\n  app:\n    image: app:1.2.0\n    labels:\n      com.getarcaneapp.arcane.updater.strategy: tag\n      com.getarcaneapp.arcane.updater.constraint: 1.x\n"
			require.NoError(t, os.WriteFile(filepath.Join(path, "compose.yaml"), []byte(source), 0o600))
			syncID := "sync-" + tt.mode
			proj := &database.Project{
				ID:              "proj-" + tt.mode,
				Name:            "gitops-tag-" + tt.mode,
				Path:            path,
				Status:          ProjectStatusRunning,
				GitOpsManagedBy: &syncID,
			}
			require.NoError(t, insertProject(t.Context(), db.Queries, nil, proj))
			require.NoError(t, db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{ID: "repo-1"}))
			_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "0"})
			require.NoError(t, environmentErr)
			require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams{
				ID:            syncID,
				Name:          "gitops-" + tt.mode,
				EnvironmentID: "0",
				RepositoryID:  "repo-1",
				Branch:        "main",
				ComposePath:   "compose.yaml",
				TargetType:    "project",
				ProjectName:   proj.Name,
				ProjectID:     &proj.ID,
				Mode:          tt.mode,
			}))

			deploymentError := errors.New("deployment reached")
			originalComposeStop := composeStopProjectServices
			originalComposeUp := composeUpProjectServices
			t.Cleanup(func() {
				composeStopProjectServices = originalComposeStop
				composeUpProjectServices = originalComposeUp
			})
			composeStopProjectServices = func(context.Context, types.ComposeTarget) error {
				return nil
			}
			composeUpProjectServices = func(context.Context, types.ComposeUpOptions) error {
				return deploymentError
			}
			pullDocker := newSettingsDockerService(t, newTestDockerClient(t, newImagePullServerWithObserver(t, nil, nil)))
			transport := &serviceTagTransport{tags: []string{"1.2.0", "1.3.0", "2.0.0"}}
			registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
				DB:              db,
				KVService:       kvInternal.NewKVService(db),
				SettingsService: settingsService,
				HTTPClient:      &http.Client{Transport: transport},
			})
			service := NewProjectService(ProjectServiceParams{
				DB:              db,
				SettingsService: settingsService,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
					DB:              db,
					DockerService:   pullDocker,
					RegistryService: newProjectTestRegistryService(db, pullDocker, settingsService),
					ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
						DB:              db,
						EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
						ActivityService: activityInternal.NewActivityService(db, settingsService),
						DockerService:   pullDocker,
					}),
					EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
					SettingsService: settingsService,
				}),
				DockerService:            pullDocker,
				BuildService:             testBuildBuilder{},
				ContainerRegistryService: registryService,
				KVService:                kvInternal.NewKVService(db),
			})
			var published []string
			service.FilesChanged.Subscribe(func(projectID string) {
				published = append(published, projectID)
			})

			err = service.UpdateProjectServices(ctx, proj.ID, ServiceUpdateOptions{
				User:         types.SystemUser,
				Services:     []string{"app"},
				DiscoverTags: true,
			})
			content, readErr := os.ReadFile(filepath.Join(path, "compose.yaml"))
			require.NoError(t, readErr)
			if tt.wantAllowed {
				require.ErrorIs(t, err, deploymentError)
				require.Equal(t, strings.Replace(source, "image: app:1.2.0", "image: app:1.3.0", 1), string(content))
				entries, _, listErr := service.ListProjectRevisions(ctx, proj.ID, pagination.QueryParams{})
				require.NoError(t, listErr)
				require.Len(t, entries, 1)
				require.Equal(t, "image_update", entries[0].Source)
				previous, revisionErr := service.GetProjectRevision(ctx, proj.ID, entries[0].ID)
				require.NoError(t, revisionErr)
				require.Equal(t, source, previous.ComposeContent)
				require.Equal(t, []string{proj.ID}, published)
			} else {
				require.ErrorContains(t, err, "source repository")
				require.Equal(t, source, string(content))
				require.Empty(t, published)
				_, saveErr := service.SaveProjectServiceImages(ctx, proj.ID, map[string]updater.ServiceImageChange{
					"app": {ExpectedRef: "app:1.2.0", TargetRef: "app:1.3.0"},
				})
				require.ErrorContains(t, saveErr, "source repository")
				require.Empty(t, published)
			}
		})
	}
}

func TestProjectServiceManualUpdateRejectsUnsafeTagPolicies(t *testing.T) {
	for _, tt := range []struct {
		change func(*composeTypes.ServiceConfig)
		name   string
	}{
		{name: "invalid constraint", change: func(s *composeTypes.ServiceConfig) { s.Labels[labels.LabelUpdateConstraint] = "not semver" }},
		{name: "local build", change: func(s *composeTypes.ServiceConfig) { s.Build = &composeTypes.BuildConfig{Context: "."} }},
		{name: "digest pin", change: func(s *composeTypes.ServiceConfig) { s.Image = "app@sha256:" + strings.Repeat("a", 64) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			serviceConfig := composeTypes.ServiceConfig{Image: "app:1.2.0", Labels: composeTypes.Labels{labels.LabelUpdateStrategy: "tag"}}
			tt.change(&serviceConfig)
			service := NewProjectService(ProjectServiceParams{
				DockerService: newUnreachableDockerService(t),
				BuildService:  testBuildBuilder{},
			})
			changes, err := service.updates.ImageChanges(t.Context(), &composeTypes.Project{Services: composeTypes.Services{"app": serviceConfig}}, nil, false)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "registry service unavailable")
			require.Nil(t, changes)
		})
	}
	local := composeTypes.ServiceConfig{Name: "app", Image: "app:1.2.0", Build: &composeTypes.BuildConfig{Context: "."}}
	emptyService := NewProjectService(ProjectServiceParams{
		DockerService: newUnreachableDockerService(t),
		BuildService:  testBuildBuilder{},
	})
	changes, err := emptyService.updates.ImageChanges(t.Context(), &composeTypes.Project{Services: composeTypes.Services{"app": local}}, nil, false)
	require.NoError(t, err)
	require.Empty(t, changes, "automatic inference must preserve local-build handling")
}

func TestStoppedProjectTagPolicyNeverInheritsSharedDigestCheck(t *testing.T) {
	db := setupProjectTestDB(t)
	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)
	settingsService, err := newSettingsServiceForTest(t, t.Context(), db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "projectsDirectory", projectsDir))
	projectPath := createComposeProjectDir(t, projectsDir, "tag-stopped")
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(
				projectPath,
				"compose.yaml",
			),
			[]byte(
				"x-arcane:\n  hidden: true\nservices:\n  app:\n    image: nginx:3.1.0\n    labels:\n      "+
					"com.getarcaneapp.arcane.updater.strategy: tag\n      com.getarcaneapp.arcane.updater.constraint: 3.x\n",
			),
			0o644,
		),
	)
	projectRecord := &database.Project{ID: "tag-stopped", Name: "tag-stopped", DirName: new("tag-stopped"), Path: projectPath, Status: ProjectStatusStopped, ImageRefsJSON: `["nginx:3.1.0"]`}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, projectRecord))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:         "shared-digest",
		Repository: "docker.io/library/nginx",
		Tag:        "3.1.0",
		UpdateType: "digest",
		CheckTime:  time.Now(),
	}))
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB: db,
	})
	service := NewProjectService(ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService:             imageService,
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})
	detail, err := service.GetProjectDetails(t.Context(), projectRecord.ID, types.AllProjectDetails())
	require.NoError(t, err)
	require.Equal(t, "unknown", detail.UpdateInfo.Status)
	require.Nil(t, detail.UpdateInfo.ServiceUpdates["app"].UpdateInfo)
	list := []types.Project{{ID: projectRecord.ID}}
	list = service.enrichProjectsWithUpdateInfo(t.Context(), []database.Project{*projectRecord}, list, true, nil)
	require.Equal(t, "unknown", list[0].UpdateInfo.Status)
	require.Nil(t, list[0].UpdateInfo.ServiceUpdates["app"].UpdateInfo)
	target := "3.2.0"
	policy := map[string]string{labels.LabelUpdateStrategy: "tag", labels.LabelUpdateConstraint: "3.x"}
	require.NoError(
		t,
		db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
			ID:          "project::tag-stopped::app",
			ProjectID:   projectRecord.ID,
			ServiceName: "app",
			PolicyKey: imageref.UpdatePolicyKey(
				"nginx:3.1.0",
				policy,
			),
			HasUpdate:     true,
			UpdateType:    "tag",
			LatestVersion: &target,
			CheckTime:     time.Now(),
		}),
	)
	detail, err = service.GetProjectDetails(t.Context(), projectRecord.ID, types.AllProjectDetails())
	require.NoError(t, err)
	require.Equal(t, "has_update", detail.UpdateInfo.Status)
	require.Equal(t, target, detail.UpdateInfo.ServiceUpdates["app"].UpdateInfo.LatestVersion)
	list = service.enrichProjectsWithUpdateInfo(t.Context(), []database.Project{*projectRecord}, list, true, nil)
	require.Equal(t, "has_update", list[0].UpdateInfo.Status)
	count := service.CountProjectsWithPendingUpdates(t.Context(), []mobyContainer.Summary{}, []database.Project{*projectRecord})
	require.Zero(t, count, "hidden configured services must not contribute to the dashboard badge")
}

func TestConfiguredProjectUsesScheduledRuntimeChecks(t *testing.T) {
	for _, tt := range []struct {
		name                                           string
		sourceRef, sourceConstraint, runtimeConstraint string
		wantUpdate                                     bool
	}{
		{name: "scheduled automatic check", sourceRef: "example:3.1.0", wantUpdate: true},
		{name: "source image changed", sourceRef: "example:3.0.0"},
		{name: "source policy changed", sourceRef: "example:3.1.0", sourceConstraint: "3.1.x"},
		{name: "runtime policy changed", sourceRef: "example:3.1.0", runtimeConstraint: "3.1.x"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupProjectTestDB(t)
			directory := t.TempDir()
			t.Setenv("ARCANE_PROJECTS_DIRECTORY", directory)
			settingsService, err := newSettingsServiceForTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", directory))
			path := createComposeProjectDir(t, directory, "scheduled-project")
			source := "services:\n  web:\n    image: " + tt.sourceRef + "\n    labels:\n      com.getarcaneapp.arcane.updater.strategy: auto\n"
			if tt.sourceConstraint != "" {
				source += "      com.getarcaneapp.arcane.updater.constraint: " + tt.sourceConstraint + "\n"
			}
			require.NoError(t, os.WriteFile(filepath.Join(path, "compose.yaml"), []byte(source), 0o600))
			proj := database.Project{ID: "scheduled-project", Name: "scheduled-project", Path: path}
			require.NoError(t, insertProject(t.Context(), db.Queries, nil, &proj))
			target := "3.2.0"
			require.NoError(
				t,
				db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
					ID:          "container::scheduled",
					ContainerID: "scheduled-container",
					ImageID:     "shared",
					PolicyKey: imageref.UpdatePolicyKey(
						"example:3.1.0",
						map[string]string{
							labels.LabelUpdateStrategy: "auto",
						},
					),
					Repository:    "docker.io/library/example",
					Tag:           "3.1.0",
					LatestVersion: &target,
					HasUpdate:     true,
					UpdateType:    "tag",
					CheckTime:     time.Now(),
				}),
			)
			runtimeLabels := map[string]string{
				"com.docker.compose.project": "scheduled-project",
				"com.docker.compose.service": "web",
				api.WorkingDirLabel:          path,
				labels.LabelUpdateStrategy:   "auto",
			}
			runtimeLabels[labels.LabelUpdateConstraint] = cmp.Or(tt.runtimeConstraint, runtimeLabels[labels.LabelUpdateConstraint])
			runtimeServices := []types.ProjectRuntimeService{{Name: "web", ContainerID: "scheduled-container", Image: "example:3.1.0", ContainerLabels: runtimeLabels}}
			service := NewProjectService(ProjectServiceParams{
				DB:              db,
				SettingsService: settingsService,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
					DB: db,
				}),
				DockerService: newSettingsDockerService(t, newTestDockerClient(t, configureProjectRuntimeDocker(t, []mobyContainer.Summary{
					{ID: "scheduled-container", Names: []string{"/scheduled-project-web-1"}, Image: "example:3.1.0", State: mobyContainer.StateRunning, Labels: runtimeLabels},
				}))),
				BuildService: testBuildBuilder{},
				KVService:    kvInternal.NewKVService(db),
			})
			detail, err := service.GetProjectDetails(ctx, proj.ID, types.AllProjectDetails())
			require.NoError(t, err)
			info := detail.UpdateInfo
			require.Equal(t, tt.wantUpdate, info.HasUpdate)
			list := []types.Project{{ID: proj.ID, RuntimeServices: runtimeServices}}
			list = service.enrichProjectsWithUpdateInfo(ctx, []database.Project{proj}, list, true, nil)
			require.Equal(t, tt.wantUpdate, list[0].UpdateInfo.HasUpdate)
			for _, summary := range []*types.ProjectUpdateInfo{info, list[0].UpdateInfo} {
				if tt.wantUpdate {
					require.Equal(t, target, summary.ServiceUpdates["web"].UpdateInfo.LatestVersion)
				} else {
					require.Nil(t, summary.ServiceUpdates["web"].UpdateInfo)
					require.Equal(t, "unknown", summary.Status)
				}
			}
		})
	}
}

func TestConfiguredProjectAggregatesReplicaAndPreviewChecks(t *testing.T) {
	configs := []composeTypes.ServiceConfig{{Name: "web", Image: "example:3.1.0"}}
	runtimeServices := []types.ProjectRuntimeService{
		{Name: "web", ContainerID: "one", Image: "example:3.1.0"},
		{Name: "web", ContainerID: "two", Image: "docker.io/library/example:3.1.0"},
		{Name: "other", ContainerID: "unrelated", Image: "example:3.1.0"},
	}
	scoped := map[string]*types.ImageUpdateInfo{
		"one":       {HasUpdate: false, LatestVersion: "3.1.0", UpdateType: "tag"},
		"two":       {HasUpdate: true, LatestVersion: "3.2.0", UpdateType: "tag"},
		"unrelated": {HasUpdate: true, LatestVersion: "4.0.0", UpdateType: "tag"},
	}
	runtimeUpdates := projectdetails.ConfiguredRuntimeServiceUpdateInfo(configs, runtimeServices, scoped)
	require.Len(t, runtimeUpdates, 1)
	require.True(t, runtimeUpdates["web"].HasUpdate)
	require.Empty(t, runtimeUpdates["web"].LatestVersion, "conflicting replica targets must not choose an arbitrary version")
	previewTarget := "3.3.0"
	records := []database.ImageUpdate{
		{
			ProjectID:   "project",
			ServiceName: "web",
			PolicyKey: imageref.UpdatePolicyKey(
				"example:3.1.0",
				nil,
			),
			HasUpdate:     true,
			LatestVersion: &previewTarget,
			UpdateType:    "tag",
		},
	}
	summary := BuildConfiguredUpdateInfo("project", configs, nil, records, runtimeUpdates)
	require.True(t, summary.HasUpdate)
	require.Empty(t, summary.ServiceUpdates["web"].UpdateInfo.LatestVersion)
	require.Empty(t, summary.UpdateInfoByRef["example:3.1.0"].LatestVersion)
	require.Equal(t, "3.2.0", scoped["two"].LatestVersion, "aggregation must not modify shared checks")

	// A configured check reporting no update does not hide a pending replica.
	records[0].HasUpdate = false
	records[0].LatestVersion = nil
	summary = BuildConfiguredUpdateInfo("project", configs, nil, records, runtimeUpdates)
	require.True(t, summary.HasUpdate)
	require.True(t, summary.ServiceUpdates["web"].UpdateInfo.HasUpdate)
	require.Equal(t, "3.2.0", scoped["two"].LatestVersion)

	// A runtime check at least as recent supersedes a stale preview; a newer preview still wins.
	previewTime := time.Now().Add(-time.Hour)
	records[0].HasUpdate = true
	records[0].LatestVersion = &previewTarget
	records[0].CheckTime = previewTime
	current := map[string]*types.ImageUpdateInfo{"web": {HasUpdate: false, UpdateType: "digest", CheckTime: previewTime.Add(time.Minute)}}
	byRef := map[string]*types.ImageUpdateInfo{"example:3.1.0": current["web"]}
	summary = BuildConfiguredUpdateInfo("project", configs, byRef, records, current)
	require.False(t, summary.HasUpdate)
	require.False(t, summary.ServiceUpdates["web"].UpdateInfo.HasUpdate)
	require.Equal(t, "up_to_date", summary.Status)

	current["web"].CheckTime = previewTime.Add(-time.Minute)
	summary = BuildConfiguredUpdateInfo("project", configs, byRef, records, current)
	require.True(t, summary.HasUpdate)
	require.True(t, summary.ServiceUpdates["web"].UpdateInfo.HasUpdate)
}

func TestPrepareProjectBindDirectories(t *testing.T) {
	t.Parallel()

	newProject := func(volumes ...composeTypes.ServiceVolumeConfig) *composeTypes.Project {
		return &composeTypes.Project{Services: composeTypes.Services{
			"app": {Name: "app", Volumes: volumes},
		}}
	}
	bind := func(source string) composeTypes.ServiceVolumeConfig {
		return composeTypes.ServiceVolumeConfig{Type: composeTypes.VolumeTypeBind, Source: source, Target: "/t", Bind: &composeTypes.ServiceVolumeBind{CreateHostPath: true}}
	}

	t.Run("creates missing nested directories only", func(t *testing.T) {
		t.Parallel()
		projectPath := t.TempDir()
		outside := t.TempDir()
		existingFile := filepath.Join(projectPath, "Caddyfile")
		require.NoError(t, os.WriteFile(existingFile, []byte("x"), 0o600))
		existingDir := filepath.Join(projectPath, "data")
		require.NoError(t, os.Mkdir(existingDir, 0o700))

		noCreate := composeTypes.ServiceVolumeConfig{
			Type:   composeTypes.VolumeTypeBind,
			Source: filepath.Join(projectPath, "manual"),
			Target: "/t",
			Bind:   &composeTypes.ServiceVolumeBind{CreateHostPath: false},
		}
		project := newProject(
			bind(filepath.Join(projectPath, "caddy", "conf")),
			composeTypes.ServiceVolumeConfig{Type: composeTypes.VolumeTypeBind, Source: filepath.Join(projectPath, "plain"), Target: "/p"},
			bind(existingFile),
			bind(existingDir),
			bind(projectPath),
			bind(filepath.Join(outside, "elsewhere")),
			noCreate,
			composeTypes.ServiceVolumeConfig{Type: composeTypes.VolumeTypeVolume, Source: "named", Target: "/v"},
		)

		require.NoError(t, deployment.PrepareProjectBindDirectories(projectPath)(t.Context(), project))

		assert.DirExists(t, filepath.Join(projectPath, "caddy", "conf"))
		assert.DirExists(t, filepath.Join(projectPath, "plain"), "long syntax without bind block is auto-created like the daemon would")
		assert.FileExists(t, existingFile)
		info, err := os.Stat(existingDir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "existing directory permissions preserved")
		assert.DirNotExists(t, filepath.Join(outside, "elsewhere"))
		assert.DirNotExists(t, filepath.Join(projectPath, "manual"), "create_host_path: false is respected")
		assert.DirNotExists(t, filepath.Join(projectPath, "named"))
	})

	t.Run("skips sources reached through symlinks escaping the project", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		projectPath := filepath.Join(parent, "project")
		require.NoError(t, os.Mkdir(projectPath, 0o755))
		outside := filepath.Join(parent, "appdata")
		existingExternal := filepath.Join(outside, "jellyfin", "data")
		require.NoError(t, os.MkdirAll(existingExternal, 0o700))
		require.NoError(t, os.Symlink(outside, filepath.Join(projectPath, "abs")))
		require.NoError(t, os.Symlink(filepath.Join("..", "appdata"), filepath.Join(projectPath, "rel")))

		project := newProject(
			bind(filepath.Join(projectPath, "abs", "jellyfin", "data")),
			bind(filepath.Join(projectPath, "abs", "missing")),
			bind(filepath.Join(projectPath, "rel", "jellyfin", "data")),
			bind(filepath.Join(projectPath, "rel", "other")),
			bind(filepath.Join(projectPath, "local", "conf")),
		)

		require.NoError(t, deployment.PrepareProjectBindDirectories(projectPath)(t.Context(), project))

		info, err := os.Stat(existingExternal)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "external directory permissions preserved")
		assert.DirNotExists(t, filepath.Join(outside, "missing"))
		assert.DirNotExists(t, filepath.Join(outside, "other"))
		assert.DirExists(t, filepath.Join(projectPath, "local", "conf"))
	})

	t.Run("reports symlink loops and canceled contexts", func(t *testing.T) {
		t.Parallel()
		projectPath := t.TempDir()
		require.NoError(t, os.Symlink("loop", filepath.Join(projectPath, "loop")))

		err := deployment.PrepareProjectBindDirectories(projectPath)(t.Context(), newProject(bind(filepath.Join(projectPath, "loop", "conf"))))
		require.ErrorIs(t, err, acfs.ErrSymlinkLoop)
		assert.Contains(t, err.Error(), "service app")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err = deployment.PrepareProjectBindDirectories(projectPath)(ctx, newProject(bind(filepath.Join(projectPath, "conf"))))
		require.ErrorIs(t, err, context.Canceled)
		assert.DirNotExists(t, filepath.Join(projectPath, "conf"))
	})
}

func newEnvDirectoryProject(t *testing.T, id string) (*ProjectService, *database.Project, string, context.Context) {
	t.Helper()

	db := setupProjectTestDB(t)
	ctx := t.Context()

	projectsDir := t.TempDir()
	t.Setenv("ARCANE_PROJECTS_DIRECTORY", projectsDir)

	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	})

	projectPath := createComposeProjectDir(t, projectsDir, id)
	envDir := filepath.Join(projectPath, ".env")
	require.NoError(t, os.Mkdir(envDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(envDir, "keep"), []byte("x"), 0o644))

	project := &database.Project{
		ID:      "proj-" + id,
		Name:    id,
		DirName: new(id),
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	return svc, project, envDir, ctx
}

func assertEnvDirectoryIntact(t *testing.T, envDir string) {
	t.Helper()
	info, err := os.Stat(envDir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	assert.FileExists(t, filepath.Join(envDir, "keep"))
}

func (d hostEditDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if strings.Contains(query, "GetGitOpsSyncEnv") {
		d.edit()
	}
	return d.DBTX.QueryRowContext(ctx, query, args...)
}

func TestProjectService_EnvDirectory_EnvSaveFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix permission semantics")
	}
	svc, project, envDir, ctx := newEnvDirectoryProject(t, "env-dir-save")

	_, err := svc.UpdateProject(ctx, project.ID, types.ProjectEdit{EnvContent: new("FOO=bar\n")}, types.Actor{ID: "u1", Username: "tester"})
	require.ErrorContains(t, err, ".env is a directory")
	assertEnvDirectoryIntact(t, envDir)

	// The Git compose-path lookup runs after backup, before environment validation.
	require.NoError(t, svc.db.SaveGitRepository(ctx, database.SaveGitRepositoryParams{ID: "repo-1"}))
	_, environmentErr := svc.db.CreateEnvironment(ctx, database.CreateEnvironmentParams{ID: "0"})
	require.NoError(t, environmentErr)
	require.NoError(t, svc.db.CreateGitOpsSync(ctx, database.CreateGitOpsSyncParams{ID: "sync", EnvironmentID: "0", RepositoryID: "repo-1"}))
	_, linkErr := svc.db.LinkProjectToGitOps(ctx, database.LinkProjectToGitOpsParams{SyncID: new("sync"), ID: project.ID})
	require.NoError(t, linkErr)
	compose := filepath.Join(project.Path, "compose.yaml")
	hostEdit := "services:\n  app:\n    image: nginx:1.28\n"
	svc.db.Queries = database.New(hostEditDB{DBTX: svc.db.ConnPool, edit: func() {
		require.NoError(t, os.WriteFile(compose, []byte(hostEdit), 0o600))
	}})
	_, err = svc.UpdateProject(ctx, project.ID, types.ProjectEdit{ComposeContent: new("services: {}\n"), EnvContent: new("FOO=bar\n")}, types.SystemUser)
	require.ErrorContains(t, err, ".env is a directory")
	content, err := os.ReadFile(compose)
	require.NoError(t, err)
	require.Equal(t, hostEdit, string(content))
}

func TestProjectTags_ReconcilePreservesUIAndComposeOwnershipIsReadOnly(t *testing.T) {
	db := setupProjectTestDB(t)
	service := NewProjectService(ProjectServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService: newUnreachableDockerService(t),
		BuildService:  testBuildBuilder{},
		KVService:     kvInternal.NewKVService(db),
	})
	ctx := t.Context()
	projectModel := database.Project{
		ID:              "project-tags",
		Name:            "tagged",
		Path:            "/tmp/tagged",
		Status:          ProjectStatusStopped,
		IsArchived:      true,
		GitOpsManagedBy: new("gitops-1"),
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &projectModel))

	projectTags, err := service.UpdateProjectTag(ctx, projectModel.ID, ProjectTagUpdate{
		Name:     " Database ",
		Color:    types.ProjectTagColorPurple,
		Attached: true,
	}, types.Actor{})
	require.NoError(t, err)
	require.Equal(t, []types.ProjectTag{{Name: "database", Color: types.ProjectTagColorPurple, Sources: []types.ProjectTagSource{types.ProjectTagSourceUI}}}, projectTags)

	require.NoError(t, service.reconcileComposeProjectTags(ctx, projectModel.ID, []types.ProjectTagOption{
		{Name: "DATABASE", Color: types.ProjectTagColorBlue},
		{Name: "maintenance-window", Color: types.ProjectTagColorOrange},
	}))
	projectTags, err = service.GetProjectTags(ctx, projectModel.ID)
	require.NoError(t, err)
	require.Equal(t, []types.ProjectTag{
		{Name: "database", Color: types.ProjectTagColorBlue, Sources: []types.ProjectTagSource{types.ProjectTagSourceUI, types.ProjectTagSourceCompose}},
		{Name: "maintenance-window", Color: types.ProjectTagColorOrange, Sources: []types.ProjectTagSource{types.ProjectTagSourceCompose}},
	}, projectTags)

	_, err = service.UpdateProjectTag(ctx, projectModel.ID, ProjectTagUpdate{
		Name: "database",
	}, types.Actor{})
	require.ErrorIs(t, err, tags.ErrComposeTagReadOnly)
	_, err = service.UpdateProjectTag(ctx, projectModel.ID, ProjectTagUpdate{
		Name:     "maintenance-window",
		Color:    types.ProjectTagColorBlue,
		Attached: true,
	}, types.Actor{})
	require.ErrorIs(t, err, tags.ErrComposeTagReadOnly)

	require.NoError(t, service.reconcileComposeProjectTags(ctx, projectModel.ID, nil))
	projectTags, err = service.UpdateProjectTag(ctx, projectModel.ID, ProjectTagUpdate{
		Name: "database",
	}, types.Actor{})
	require.NoError(t, err)
	require.Empty(t, projectTags)
}

func newLifecycleTestService(t *testing.T, db *database.DB) (*LifecycleService, *settingsInternal.SettingsService) {
	t.Helper()
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	events := eventInternal.NewEventService(db, &config.Config{}, nil)
	return NewLifecycleService(LifecycleServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    events,
	}), settingsService
}

func TestParseLifecycleExtraMountsText_Valid(t *testing.T) {
	raw := "/host/age.key:/age.key:ro\n/host/data:/data"
	got, err := ParseExtraMountsText(&raw)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "/host/age.key", got[0].Source)
	assert.Equal(t, "/age.key", got[0].Target)
	assert.True(t, got[0].Readonly)
	assert.Equal(t, "/host/data", got[1].Source)
	assert.Equal(t, "/data", got[1].Target)
	assert.False(t, got[1].Readonly)
}

func TestRunPreDeploy_PathTraversalRejected(t *testing.T) {
	db := setupProjectTestDB(t)
	svc, settingsService := newLifecycleTestService(t, db)
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "lifecycleEnabled", "true"))

	syncID := "sync-1"
	project := &database.Project{
		ID:              "proj-1",
		Name:            "demo",
		Path:            t.TempDir(),
		GitOpsManagedBy: &syncID,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, project))

	scriptPath := "../etc/passwd"
	runnerImage := "alpine:latest"
	gitOpsSync := &GitOpsSync{
		ID:                   syncID,
		Name:                 "demo-sync",
		EnvironmentID:        "0",
		RepositoryID:         "repo-1",
		Branch:               "main",
		ComposePath:          "docker-compose.yaml",
		TargetType:           "project",
		ProjectName:          "demo",
		ProjectID:            &project.ID,
		PreDeployScriptPath:  &scriptPath,
		PreDeployRunnerImage: &runnerImage,
	}
	require.NoError(t, db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{ID: "repo-1"}))
	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "0"})
	require.NoError(t, environmentErr)
	require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams(gitOpsSync.GitOpsSync)))

	err := svc.runPreDeploy(t.Context(), project, types.Actor{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "script path")
}

func discoveryListingForTest(t *testing.T, imageService *imageInternal.ImageService) *listing.Service {
	service := NewProjectService(ProjectServiceParams{
		ImageService:  imageService,
		DockerService: newUnreachableDockerService(t),
		BuildService:  testBuildBuilder{},
	})
	return service.listing
}

func projectScopeContext(t *testing.T, target string, bodies map[string]any) (context.Context, *sync.Map) {
	t.Helper()
	var queries sync.Map
	return httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, target, http.NoBody),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")[0]
			queries.Store(id, r.URL.Query())
			body, ok := bodies[id]
			if !ok {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"detail":"environment offline"}`))
				return
			}
			_ = json.MarshalWrite(w, body)
		}),
		Resolve: func(_ context.Context, id string) (types.EnvironmentRef, error) {
			return types.EnvironmentRef{ID: id, Name: "Env " + id}, nil
		},
	}), &queries
}

func TestAggregateProjectsMergesEnvironments(t *testing.T) {
	bodies := map[string]any{
		"a": types.Paginated[types.Project]{Success: true, Data: []types.Project{
			{ID: "a1", Name: "web", ServiceCount: 2},
			{ID: "a2", Name: "db", ServiceCount: 1},
		}, Pagination: types.PaginationResponse{TotalItems: 2, GrandTotalItems: 3}},
		"b": types.Paginated[types.Project]{Success: true, Data: []types.Project{
			{ID: "b1", Name: "cache", ServiceCount: 3},
		}, Pagination: types.PaginationResponse{TotalItems: 1}},
	}
	rowLabels := func(items []types.Project) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.EnvironmentID+"/"+item.Name)
		}
		return out
	}
	svc := &ProjectService{}

	t.Run("sorts by name across environments and pages", func(t *testing.T) {
		ctx, queries := projectScopeContext(t, "/api/agents/a,b,c/projects?start=0&limit=2&sort=name&order=asc", bodies)
		body, err := svc.AggregateProjects(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "name", Order: pagination.SortAsc}, Params: pagination.Params{Limit: 2}})
		require.NoError(t, err)

		assert.True(t, body.Success)
		assert.Equal(t, []string{"b/cache", "a/db"}, rowLabels(body.Data))
		assert.Equal(t, "Env b", body.Data[0].EnvironmentName)
		assert.Equal(t, int64(3), body.Pagination.TotalItems)
		assert.Equal(t, int64(4), body.Pagination.GrandTotalItems)
		assert.Equal(t, int64(2), body.Pagination.TotalPages)
		require.Len(t, body.FailedEnvironments, 1)
		assert.Equal(t, "c", body.FailedEnvironments[0].Environment.ID)
		assert.Equal(t, "environment offline", body.FailedEnvironments[0].Message)
		for _, id := range []string{"a", "b"} {
			query, ok := queries.Load(id)
			require.True(t, ok)
			assert.Equal(t, "0", query.(url.Values).Get("start"))
			assert.Equal(t, "-1", query.(url.Values).Get("limit"))
		}
	})

	t.Run("sorts by environment", func(t *testing.T) {
		ctx, queries := projectScopeContext(t, "/api/agents/a,b,c/projects?sort=environment&order=desc", bodies)
		body, err := svc.AggregateProjects(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "environment", Order: pagination.SortDesc}, Params: pagination.Params{Limit: -1}})
		require.NoError(t, err)
		assert.Equal(t, []string{"b/cache", "a/web", "a/db"}, rowLabels(body.Data))
		query, _ := queries.Load("a")
		assert.Empty(t, query.(url.Values).Get("sort"))
	})
}

func newProjectTestRegistryService(db *database.DB, dockerService *dockerInternal.DockerClientService, settingsService *settingsInternal.SettingsService) *registryInternal.ContainerRegistryService {
	return registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(ctx context.Context) (registryInternal.RegistryDaemonClient, error) {
			return dockerService.GetClient(ctx)
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: settingsService,
	})
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	db := setupProjectTestDB(t)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}

func newMultiRootProjectService(t *testing.T, extras []types.ProjectsDirectoryEntry) (*ProjectService, *database.DB, string) {
	t.Helper()
	db := setupProjectTestDB(t)
	settingsService, err := newSettingsServiceForTest(t, t.Context(), db)
	require.NoError(t, err)
	primary := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "projectsDirectory", primary))
	extrasJSON, err := json.Marshal(extras)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "projectsDirectories", string(extrasJSON)))
	return NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ImageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB: db,
		}),
		DockerService:            newUnreachableDockerService(t),
		BuildService:             testBuildBuilder{},
		Config:                   loadTestConfig(t),
		KVService:                kvInternal.NewKVService(db),
		ContainerRegistryService: newProjectTestRegistryService(db, newUnreachableDockerService(t), settingsService),
	}), db, primary
}

func TestProjectService_MultipleProjectsDirectories_SyncAndList(t *testing.T) {
	ctx := t.Context()
	extra, disabled := t.TempDir(), t.TempDir()
	svc, db, primary := newMultiRootProjectService(t, []types.ProjectsDirectoryEntry{
		{Path: extra, Enabled: true},
		{Path: disabled, Enabled: false},
	})
	primaryProject := createComposeProjectDir(t, primary, "alpha")
	extraProject := createComposeProjectDir(t, extra, filepath.Join("group", "beta"))
	disabledProject := createComposeProjectDir(t, disabled, "gamma")
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:     "gamma",
		Name:   "gamma",
		Path:   disabledProject,
		Status: ProjectStatusStopped,
	}))

	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	items, _, err := svc.ListProjects(ctx, pagination.QueryParams{
		Sort:  "path",
		Order: pagination.SortAsc,
		Limit: -1,
	})
	require.NoError(t, err)
	got := make(map[string]types.Project, len(items))
	for _, item := range items {
		got[item.Path] = item
	}
	require.Len(t, got, 2)
	assert.NotContains(t, got, disabledProject)

	tests := []struct {
		path         string
		relativePath string
		root         string
	}{
		{path: primaryProject, relativePath: "alpha", root: primary},
		{path: extraProject, relativePath: "group/beta", root: extra},
	}
	for _, tt := range tests {
		require.Contains(t, got, tt.path)
		assert.Equal(t, tt.relativePath, got[tt.path].RelativePath)
		assert.Equal(t, tt.root, got[tt.path].ProjectsRoot)
	}
	assert.DirExists(t, disabledProject)
}

func TestProjectService_MultipleProjectsDirectories_SyncKeepsUnavailableRootRecords(t *testing.T) {
	ctx := t.Context()
	missing := filepath.Join(t.TempDir(), "unmounted")
	svc, db, _ := newMultiRootProjectService(t, []types.ProjectsDirectoryEntry{{Path: missing, Enabled: true}})
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
		ID:     "offline",
		Name:   "offline",
		Path:   filepath.Join(missing, "offline"),
		Status: ProjectStatusStopped,
	}))

	require.NoError(t, svc.SyncProjectsFromFileSystem(ctx))

	count, err := db.CountProjects(ctx, database.CountProjectsParams{Names: database.IDs{"offline"}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
	assert.DirNotExists(t, missing)
}

func TestProjectService_EnsureProjectPathUnderRoot_MultipleRoots(t *testing.T) {
	extra, disabled, outside := t.TempDir(), t.TempDir(), t.TempDir()
	svc, db, _ := newMultiRootProjectService(t, []types.ProjectsDirectoryEntry{
		{Path: extra, Enabled: true},
		{Path: disabled, Enabled: false},
	})

	tests := []struct {
		wantErr error
		name    string
		path    string
	}{
		{name: "extra root", path: filepath.Join(extra, "nested", "app")},
		{name: "disabled root", path: filepath.Join(disabled, "app")},
		{name: "outside every root", path: filepath.Join(outside, "app"), wantErr: common.ErrValidation},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proj := &database.Project{
				ID:      fmt.Sprintf("root-%d", i),
				Name:    "app",
				DirName: new("app"),
				Path:    tt.path,
				Status:  ProjectStatusStopped,
			}
			require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{
				ID:     proj.ID,
				Name:   fmt.Sprintf("app-%d", i),
				Path:   tt.path,
				Status: ProjectStatusStopped,
			}))

			err := svc.EnsureProjectPathUnderRoot(t.Context(), proj)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, "project is outside the configured projects directories")
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.path, proj.Path)

			stored, err := db.GetProject(t.Context(), proj.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.path, stored.Path)
		})
	}
}

func TestProjectService_CreateProject_ChoosesProjectsDirectory(t *testing.T) {
	extra, disabled := t.TempDir(), t.TempDir()
	svc, _, primary := newMultiRootProjectService(t, []types.ProjectsDirectoryEntry{
		{Path: extra, Enabled: true},
		{Path: disabled, Enabled: false},
	})
	compose := "services:\n  app:\n    image: nginx:alpine\n"

	tests := []struct {
		wantErr   error
		name      string
		directory string
		wantRoot  string
	}{
		{name: "primary-default", wantRoot: primary},
		{name: "extra-root", directory: extra, wantRoot: extra},
		{name: "extra-root-unclean", directory: extra + "/./", wantRoot: extra},
		{name: "disabled-root", directory: disabled, wantErr: common.ErrValidation},
		{name: "unknown-root", directory: filepath.Join(primary, "elsewhere"), wantErr: common.ErrValidation},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			created, err := svc.CreateProject(t.Context(), CreateProjectOptions{
				Actor:          types.Actor{ID: "u1", Username: "tester"},
				Name:           tt.name,
				ComposeContent: compose,
				Directory:      tt.directory,
			})
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.DirNotExists(t, filepath.Join(disabled, tt.name))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(tt.wantRoot, tt.name), created.Path)
			assert.FileExists(t, filepath.Join(created.Path, projects.DefaultComposeFileName))
			assert.Equal(t, tt.name, svc.GetProjectRelativePath(t.Context(), created.Path))
		})
	}
}

func TestProjectService_RenameStaysInProjectsDirectory(t *testing.T) {
	extra := t.TempDir()
	svc, db, primary := newMultiRootProjectService(t, []types.ProjectsDirectoryEntry{{Path: extra, Enabled: true}})
	projectPath := createComposeProjectDir(t, extra, "nginx")
	proj := &database.Project{
		Name:    "nginx",
		DirName: new("nginx"),
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, proj))

	projectRoot, err := svc.ProjectRootDirectory(t.Context(), proj.Path)
	require.NoError(t, err)
	require.Equal(t, extra, projectRoot)
	require.NoError(t, svc.applyProjectUpdate(t.Context(), proj, "web", projectsync.ProjectFilesUpdate{ProjectsDirectory: primary, ProjectRoot: projectRoot}, nil, nil))

	assert.Equal(t, filepath.Join(extra, "web"), proj.Path)
	assert.DirExists(t, filepath.Join(extra, "web"))
	assert.DirNotExists(t, filepath.Join(primary, "web"))
	stored, err := db.GetProject(t.Context(), proj.ID)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(extra, "web"), stored.Path)
}

func TestProjectService_ProjectFoldersIncludeFollowedLinkTargets(t *testing.T) {
	data := t.TempDir()
	projectsDirectory := filepath.Join(data, "projects")
	compose := []byte("services: {}\n")
	for _, folder := range []string{"projects/plain", "projects/group", "stacks/shop", "stacks/app", "shared-env"} {
		require.NoError(t, os.MkdirAll(filepath.Join(data, folder), 0o755))
	}
	for _, file := range []string{"compose.yaml", "projects/plain/compose.yaml", "stacks/shop/compose.yaml", "stacks/app/compose.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(data, file), compose, 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(data, "shared-env", "global.env"), []byte("A=1\n"), 0o644))
	links := map[string]string{
		"projects/shop":      "../stacks/shop",
		"projects/group/app": "../../stacks/app",
		"projects/shared":    "../shared-env",
		"projects/arcane":    "..",
	}
	for link, target := range links {
		require.NoError(t, os.Symlink(target, filepath.Join(data, link)))
	}
	resolve := func(folder string) string {
		resolved, err := filepath.EvalSymlinks(filepath.Join(data, folder))
		require.NoError(t, err)
		return resolved
	}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     setupProjectTestDB(t),
		Config: &config.Config{},
		Env: settingsInternal.Env{
			"projectsDirectory":     projectsDirectory,
			"followProjectSymlinks": "true",
			"projectScanMaxDepth":   "3",
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	folders, err := (&ProjectService{settingsService: settingsService}).ProjectFolders(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{projectsDirectory, resolve(""), resolve("stacks/app"), resolve("stacks/shop")}, folders)
}

func TestProjectBundleRoundTripsSharedExternalVolume(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	ctx := t.Context()
	db := setupProjectTestDB(t)
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	projectsDir := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	sourceLabels := map[string]string{"backup.schedule": "nightly", "owner": "ops"}
	var exported atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_ = json.MarshalWrite(w, []mobyContainer.Summary{})
		case strings.HasSuffix(r.URL.Path, "/volumes/shared-data") && !exported.Load():
			_ = json.MarshalWrite(w, mobyVolume.Volume{Name: "shared-data", Driver: "local", Labels: sourceLabels})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	uploads := uploadInternal.NewUploadService(settingsService)
	svc := NewProjectService(ProjectServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		DockerService:   newSettingsDockerService(t, newTestDockerClient(t, server)),
		BuildService:    testBuildBuilder{},
		Uploads:         uploads,
		Config:          loadTestConfig(t),
		KVService:       kvInternal.NewKVService(db),
	})
	projectPath := createComposeProjectDir(t, projectsDir, "demo")
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte(
		"services:\n  app:\n    image: nginx:alpine\n    volumes:\n      - first:/first\n      - second:/second\n"+
			"volumes:\n  first:\n    external: true\n    name: shared-data\n  second:\n    external: true\n    name: shared-data\n",
	), 0o644))
	require.NoError(t, insertProject(t.Context(), db.Queries, nil, &database.Project{ID: "proj-demo", Name: "demo", DirName: new("demo"), Path: projectPath, Status: ProjectStatusStopped}))
	var data strings.Builder
	gzipWriter := gzip.NewWriter(&data)
	tarWriter := tar.NewWriter(gzipWriter)
	require.NoError(t, tarWriter.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: "./", Mode: 0o755}))
	require.NoError(t, tarWriter.Close())
	require.NoError(t, gzipWriter.Close())

	var (
		exports  []string
		restored []string
		targets  []types.ComposeVolumeTarget
	)
	module := New(ModuleParams{
		Service: svc,
		Backups: BackupDependencies{
			Repository:  backupInternal.NewVolumeRepository(backupInternal.VolumeRepositoryDependencies{Docker: svc.dockerService, BackupVolumeName: "arcane-backups"}),
			LockVolumes: func(context.Context, []string) (func(), error) { return func() {}, nil },
		},
		Transfer: TransferDependencies{
			ArchiveVolumes: func(ctx context.Context, parts []mobyMount.Mount, add func(context.Context, mobyMount.Mount, int64, io.Reader) error) error {
				for _, part := range parts {
					exports = append(exports, part.Source)
					if addErr := add(ctx, part, int64(data.Len()), strings.NewReader(data.String())); addErr != nil {
						return addErr
					}
				}
				return nil
			},
			RestoreVolume: func(ctx context.Context, name string, request types.RestoreVolumeUploadRequest, _ types.Actor) error {
				restored = append(restored, name)
				targets = append(targets, *request.ComposeVolume)
				return uploads.DeleteSession(ctx, types.UploadKindVolumeBackup, request.UploadID)
			},
		},
	})

	options, err := module.bundles.Options(ctx, "proj-demo")
	require.NoError(t, err)
	require.Len(t, options.Volumes, 2)
	assert.True(t, options.Volumes[0].Included)
	assert.False(t, options.Running)

	session, err := module.bundles.Export(ctx, bundle.ExportOptions{
		ProjectID: "proj-demo",
		Request:   types.ExportProjectArchive{Volumes: []string{"first", "second"}},
	})
	require.NoError(t, err)
	file, _, cleanup, err := uploads.Consume(ctx, types.UploadKindProjectArchive, session.ID)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	content, err := io.ReadAll(file)
	require.NoError(t, err)
	var visited []string
	manifest, _, err := projects.ReadProjectBundle(strings.NewReader(string(content)), func(_ types.ProjectManifest, name string, _ int64, _ io.Reader) error {
		visited = append(visited, name)
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"shared-data"}, exports)
	assert.Equal(t, []string{projects.ProjectBundleProject, "volumes/first.tar.gz"}, visited)
	require.Len(t, manifest.Volumes, 2)
	for _, volume := range manifest.Volumes {
		assert.Equal(t, "volumes/first.tar.gz", volume.Archive, volume.Key)
		assert.Equal(t, sourceLabels, volume.DockerLabels, volume.Key)
	}

	exported.Store(true)
	uploaded, err := uploads.IngestSession(ctx, types.UploadKindProjectArchive, "demo.arcane.tar.gz", int64(len(content)), strings.NewReader(string(content)))
	require.NoError(t, err)
	_, err = module.bundles.Import(ctx, bundle.ImportOptions{
		Request: types.ImportProjectArchive{UploadID: uploaded.ID, Name: "copy"},
	})
	require.ErrorIs(t, err, common.ErrForbidden)

	uploaded, err = uploads.IngestSession(ctx, types.UploadKindProjectArchive, "demo.arcane.tar.gz", int64(len(content)), strings.NewReader(string(content)))
	require.NoError(t, err)
	projectID, err := module.bundles.Import(ctx, bundle.ImportOptions{
		Request:        types.ImportProjectArchive{UploadID: uploaded.ID, Name: "copy"},
		RestoreVolumes: true,
	})
	require.NoError(t, err)
	imported, err := svc.GetProjectFromDatabaseByID(ctx, projectID)
	require.NoError(t, err)
	assert.Equal(t, "copy", imported.Name)
	assert.Equal(t, []string{"shared-data"}, restored)
	assert.Equal(t, []types.ComposeVolumeTarget{{Labels: sourceLabels, Project: "copy", Key: "first", External: true}}, targets)
}

// Regression for #5454: a scan result kept reading the map it handed to the cache while other requests wrote to it.
func TestComposeNameCacheReplaceCopiesCallerMap(t *testing.T) {
	scanned := map[string]string{"app": "p-app"}
	cache := composeNameCache{byName: map[string]string{}}

	cache.replace(scanned)
	cache.put("other", "p-other")
	cache.invalidate("app")

	assert.Equal(t, map[string]string{"app": "p-app"}, scanned)
}

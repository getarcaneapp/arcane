package projects

import (
	"os"
	"path/filepath"
	"testing"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/require"

	updaterlabels "kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/types/v3"
)

func TestParseArcaneComposeMetadata_TagNamesColorsInterpolationAndIncludes(t *testing.T) {
	tempDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, ".env"), []byte("PROJECT_KIND=Database\nPROJECT_COLOR=Purple\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "compose.yaml"), []byte(`include:
  - included.yaml
x-arcane:
  tags:
    - name: ${PROJECT_KIND}
      color: ${PROJECT_COLOR}
services:
  app:
    image: nginx:alpine
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "included.yaml"), []byte(`x-arcane:
  tags:
    - name: maintenance-window
      color: orange
    - name: DATABASE
      color: red
    - name: invalid-color
      color: chartreuse
    - name: missing-color
services: {}
`), 0o600))

	meta, err := ParseArcaneComposeMetadata(t.Context(), filepath.Join(tempDir, "compose.yaml"), tempDir, false)
	require.NoError(t, err)
	require.Equal(t, []types.ProjectTagOption{
		{Name: "database", Color: types.ProjectTagColorPurple},
		{Name: "maintenance-window", Color: types.ProjectTagColorOrange},
	}, meta.ProjectTags)
}

func TestParseArcaneComposeMetadata_LoadsGlobalEnvForNestedProjects(t *testing.T) {
	projectsRoot := t.TempDir()
	projectDir := filepath.Join(projectsRoot, "group", "demo")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))

	require.NoError(t, os.WriteFile(
		filepath.Join(projectsRoot, GlobalEnvFileName),
		[]byte("ICON_CDN_URL=https://cdn.jsdelivr.net/gh/selfhst/icons@main\n"),
		0o600,
	))

	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "compose.yaml"), []byte(`include:
  - metadata.yaml
services:
  watchtower:
    image: nickfedor/watchtower:latest
`), 0o600))

	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "metadata.yaml"), []byte(`x-watchtower-icon-light: &watchtower-icon "${ICON_CDN_URL:+${ICON_CDN_URL}/svg/watchtower.svg}"
x-arcane:
  icon-light: *watchtower-icon
  icon-dark: *watchtower-icon
`), 0o600))

	meta, err := ParseArcaneComposeMetadata(t.Context(), filepath.Join(projectDir, "compose.yaml"), projectsRoot, false)
	require.NoError(t, err)
	require.Equal(t, "https://cdn.jsdelivr.net/gh/selfhst/icons@main/svg/watchtower.svg", meta.ProjectIcon.Light)
	require.Equal(t, "https://cdn.jsdelivr.net/gh/selfhst/icons@main/svg/watchtower.svg", meta.ProjectIcon.Dark)
}

func TestUpdaterMetadataLabels(t *testing.T) {
	const content = `x-arcane:
  icon: alpine
  updater:
    enabled: true
    strategy: tag
    constraint: "3.x"
    tag-pattern: 'v?(?P<version>\d+\.\d+\.\d+)'
services:
  inherited:
    image: alpine:3.20.0
  overridden:
    image: alpine:3.20.0
    x-arcane:
      updater:
        constraint: "=3.20.1"
        enabled: false
  explicit:
    image: alpine:3.20.0
    x-arcane:
      updater:
        constraint: "=3.20.1"
    labels:
      com.getarcaneapp.arcane.updater.strategy: digest
      com.getarcaneapp.arcane.updater.constraint: ""
      custom: keep
`
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	disk, err := LoadComposeProject(t.Context(), LoadOptions{
		ComposeFile:       path,
		ProjectName:       "metadata",
		ProjectsDirectory: dir,
	})
	require.NoError(t, err)
	memory, err := LoadComposeProjectFromContent(t.Context(), types.ComposeContentOptions{ComposeContent: content, WorkingDir: dir, ProjectName: "metadata"})
	require.NoError(t, err)
	for _, project := range []*composeTypes.Project{disk, memory} {
		inherited := project.Services["inherited"].Labels
		require.Equal(t, "tag", inherited[updaterlabels.LabelUpdateStrategy])
		require.Equal(t, "3.x", inherited[updaterlabels.LabelUpdateConstraint])
		require.Equal(t, "true", inherited[updaterlabels.LabelUpdater])
		overridden := project.Services["overridden"].Labels
		require.Equal(t, "=3.20.1", overridden[updaterlabels.LabelUpdateConstraint])
		require.Equal(t, "false", overridden[updaterlabels.LabelUpdater])
		require.Equal(t, inherited[updaterlabels.LabelUpdateTagPattern], overridden[updaterlabels.LabelUpdateTagPattern])
		explicit := project.Services["explicit"].Labels
		require.Equal(t, "digest", explicit[updaterlabels.LabelUpdateStrategy])
		require.Empty(t, explicit[updaterlabels.LabelUpdateConstraint])
		require.Equal(t, "keep", explicit["custom"])
	}
	source, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, content, string(source), "loading must not rewrite source into labels")
}

func TestUpdaterMetadataValidation(t *testing.T) {
	for _, config := range []string{
		"updater: {enabled: maybe}",
		"updater: {unknown: true}",
	} {
		t.Run(config, func(t *testing.T) {
			_, err := LoadComposeProjectFromContent(
				t.Context(),
				types.ComposeContentOptions{
					ComposeContent: "services:\n  app:\n    image: alpine:3.20.0\nx-arcane:\n  " + config + "\n",
					WorkingDir:     t.TempDir(),
					ProjectName:    "metadata",
				},
			)
			require.Error(t, err)
			require.Contains(t, err.Error(), "updater")
		})
	}
}

func TestUpdaterDelayMetadataLabels(t *testing.T) {
	const content = `x-arcane:
  updater:
    delay: 72
services:
  inherited:
    image: alpine:3.20.0
  immediate:
    image: alpine:3.20.0
    x-arcane:
      updater:
        delay: 0
  quoted:
    image: alpine:3.20.0
    x-arcane:
      updater:
        delay: "12"
`
	project, err := LoadComposeProjectFromContent(
		t.Context(),
		types.ComposeContentOptions{
			ComposeContent: content,
			WorkingDir:     t.TempDir(),
			ProjectName:    "metadata",
		},
	)
	require.NoError(t, err)
	require.Equal(t, "72", project.Services["inherited"].Labels[imageref.UpdateDelayLabel])
	require.Equal(t, "0", project.Services["immediate"].Labels[imageref.UpdateDelayLabel])
	require.Equal(t, "12", project.Services["quoted"].Labels[imageref.UpdateDelayLabel])
}

func TestUpdaterMetadataInterpolationAndIncludes(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("UPDATE_RANGE=3.20.x\nUPDATE_ENABLED=false\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(`include:
  - included.yaml
x-arcane:
  updater:
    strategy: tag
    constraint: "${UPDATE_RANGE}"
    enabled: "${UPDATE_ENABLED}"
services:
  main:
    image: alpine:3.20.0
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "included.yaml"), []byte(`services:
  child:
    image: alpine:3.20.0
    x-arcane:
      updater:
        enabled: true
        constraint: "=3.20.1"
`), 0o600))
	project, err := LoadComposeProject(t.Context(), LoadOptions{
		ComposeFile:       filepath.Join(dir, "compose.yaml"),
		ProjectName:       "metadata",
		ProjectsDirectory: dir,
	})
	require.NoError(t, err)
	require.Equal(t, "3.20.x", project.Services["main"].Labels[updaterlabels.LabelUpdateConstraint])
	require.Equal(t, "false", project.Services["main"].Labels[updaterlabels.LabelUpdater])
	require.Equal(t, "tag", project.Services["child"].Labels[updaterlabels.LabelUpdateStrategy])
	require.Equal(t, "=3.20.1", project.Services["child"].Labels[updaterlabels.LabelUpdateConstraint])
	require.Equal(t, "true", project.Services["child"].Labels[updaterlabels.LabelUpdater])
}

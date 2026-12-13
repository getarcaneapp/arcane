package projects

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	composeloader "github.com/compose-spec/compose-go/v2/loader"
	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/samber/mo"

	"kit.getarcane.app/acfs"
	"kit.getarcane.app/fs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/paths"
)

// Previous built-in templates; unedited on-disk copies are upgraded to the current defaults.
const (
	retiredDefaultComposeTemplate = `services:
  nginx:
    image: nginx:alpine
    container_name: nginx_service
    env_file:
      - .env
    ports:
      - "8080:80"
    volumes:
      - nginx_data:/usr/share/nginx/html
    restart: unless-stopped

volumes:
  nginx_data:
    driver: local
`
	retiredDefaultEnvTemplate = `# Environment Variables
# These variables will be available to your project services
# Format: VARIABLE_NAME=value

# Web Server Configuration
NGINX_HOST=localhost
NGINX_PORT=80

# Database Configuration
POSTGRES_DB=myapp
POSTGRES_USER=myuser
POSTGRES_PASSWORD=mypassword
POSTGRES_PORT=5432

# Example Additional Variables
# API_KEY=your_api_key_here
# SECRET_KEY=your_secret_key_here
# DEBUG=false
`
	retiredEnvFileComposeTemplate = `services:
  nginx:
    image: nginx:alpine
    container_name: nginx_service
    env_file:
      - .env
    ports:
      - "${NGINX_HOST_PORT:-8080}:80"
    volumes:
      - nginx_data:/usr/share/nginx/html
    restart: unless-stopped

volumes:
  nginx_data:
    driver: local
`
	retiredEnvFileEnvTemplate = `# Project variables
# These values are interpolated into compose.yaml and passed to services via env_file.
# Example syntax in compose.yaml:
#   ports:
#     - "${NGINX_HOST_PORT:-8080}:80"

# Host port that serves the nginx container
NGINX_HOST_PORT=8080
`
)

var (
	slugInvalidCharsPattern = regexp.MustCompile(`[^a-z0-9\-_]+`)
	slugDashRunPattern      = regexp.MustCompile(`-+`)
)

func ReadFolderComposeTemplate(ctx context.Context, baseDir, folder string) (string, *string, string, bool, error) {
	folderPath := filepath.Join(baseDir, folder)
	composePath, err := DetectComposeFile(ctx, "", folderPath)
	if err != nil {
		if errors.Is(err, common.ErrComposeFileNotFound) {
			return "", nil, "", false, nil
		}
		return "", nil, "", false, fmt.Errorf("detect compose file: %w", err)
	}

	b, err := acfs.Host{}.ReadFile(ctx, composePath)
	if err != nil {
		return "", nil, "", false, fmt.Errorf("read compose %s: %w", composePath, err)
	}

	var envPtr *string
	for _, envName := range []string{".env.example", ".env"} {
		if eb, rerr := (acfs.Host{}).ReadFile(ctx, filepath.Join(folderPath, envName)); rerr == nil {
			envPtr = new(string(eb))
			break
		}
	}

	desc := "Imported from " + composePath
	return string(b), envPtr, desc, true, nil
}

func Slugify(in string) string {
	in = strings.TrimSpace(strings.ToLower(in))
	if in == "" {
		return ""
	}
	in = strings.ReplaceAll(in, " ", "-")
	in = slugInvalidCharsPattern.ReplaceAllString(in, "-")
	in = slugDashRunPattern.ReplaceAllString(in, "-")
	return strings.Trim(in, "-")
}

func EnsureTemplateDir(ctx context.Context, templatesDir, base string) (dir, composePath, envPath string, err error) {
	baseDir, derr := paths.GetTemplatesDirectory(ctx, templatesDir)
	if derr != nil {
		return "", "", "", fmt.Errorf("ensure templates dir: %w", derr)
	}
	dir = filepath.Join(baseDir, base)
	dirLogical, err := acfs.Root{Path: baseDir}.LogicalPath(dir)
	if err != nil {
		return "", "", "", fmt.Errorf("template directory is outside the templates root: %w", err)
	}
	if mkdirAllErr := (acfs.Root{Path: baseDir}).MkdirAll(ctx, dirLogical, fs.DirPerm); mkdirAllErr != nil {
		return "", "", "", fmt.Errorf("failed to create template directory: %w", mkdirAllErr)
	}
	composePath = filepath.Join(dir, "compose.yaml")
	envPath = filepath.Join(dir, ".env.example")
	return dir, composePath, envPath, nil
}

func WriteTemplateFiles(ctx context.Context, composePath, envPath, composeContent, envContent string) (*string, error) {
	if err := WriteTemplateFile(ctx, composePath, composeContent); err != nil {
		return nil, err
	}

	envTrim := strings.TrimSpace(envContent)
	if envTrim == "" {
		return nil, nil
	}

	if err := WriteTemplateFile(ctx, envPath, envContent); err != nil {
		return nil, err
	}
	return &envContent, nil
}

func EnsureDefaultTemplates(ctx context.Context, configuredTemplatesDir string) error {
	templatesDir, err := paths.GetTemplatesDirectory(ctx, configuredTemplatesDir)
	if err != nil {
		return fmt.Errorf("get templates directory: %w", err)
	}

	defaults := []struct {
		path, name, content string
		retired             []string
	}{
		{
			path:    "/.compose.template",
			name:    "compose",
			content: getDefaultComposeTemplate(),
			retired: []string{retiredDefaultComposeTemplate, retiredEnvFileComposeTemplate},
		},
		{
			path:    "/.swarm-stack.template",
			name:    "swarm stack",
			content: DefaultSwarmStackTemplate(),
		},
		{
			path:    "/.swarm-stack.env.template",
			name:    "swarm stack env",
			content: DefaultSwarmStackEnvTemplate(),
		},
		{
			path:    "/.env.template",
			name:    "env",
			content: getDefaultEnvTemplate(),
			retired: []string{retiredDefaultEnvTemplate, retiredEnvFileEnvTemplate},
		},
	}
	for _, tmpl := range defaults {
		exists, existsErr := acfs.Root{Path: templatesDir}.Exists(ctx, tmpl.path)
		if existsErr != nil {
			return fmt.Errorf("write default %s template: %w", tmpl.name, existsErr)
		}
		if exists {
			if len(tmpl.retired) == 0 {
				continue
			}
			current, readFileErr := acfs.Root{Path: templatesDir}.ReadFile(ctx, tmpl.path)
			if readFileErr != nil {
				return fmt.Errorf("read default %s template: %w", tmpl.name, readFileErr)
			}
			if !slices.Contains(tmpl.retired, string(current)) {
				continue
			}
		}
		if writeErr := (acfs.Root{Path: templatesDir}).Write(ctx, tmpl.path, []byte(tmpl.content), acfs.WriteOptions{Mode: fs.FilePerm}); writeErr != nil {
			return fmt.Errorf("write default %s template: %w", tmpl.name, writeErr)
		}
	}

	return nil
}

func getDefaultComposeTemplate() string {
	return `services:
  nginx:
    image: nginx:alpine
    container_name: nginx_service
    ports:
      - "${NGINX_HOST_PORT:-8080}:80"
    volumes:
      - nginx_data:/usr/share/nginx/html
    restart: unless-stopped

volumes:
  nginx_data:
    driver: local
`
}

func DefaultSwarmStackTemplate() string {
	return `services:
  web:
    image: ${STACK_WEB_IMAGE:-nginx}:${STACK_WEB_TAG:-alpine}
    ports:
      - target: 80
        published: ${STACK_WEB_PUBLISHED_PORT:-8080}
        protocol: tcp
        mode: ingress
    deploy:
      mode: replicated
      replicas: ${STACK_WEB_REPLICAS:-2}
      update_config:
        parallelism: ${STACK_UPDATE_PARALLELISM:-1}
        delay: ${STACK_UPDATE_DELAY:-10s}
        order: start-first
      rollback_config:
        parallelism: ${STACK_ROLLBACK_PARALLELISM:-1}
        delay: ${STACK_ROLLBACK_DELAY:-5s}
        order: stop-first
      restart_policy:
        condition: on-failure
        delay: ${STACK_RESTART_DELAY:-5s}
    networks:
      - web

networks:
  web:
    driver: overlay
    name: ${STACK_OVERLAY_NETWORK:-web}
`
}

func DefaultSwarmStackEnvTemplate() string {
	return `# Docker Swarm stack variables
# These values are interpolated into the stack file before deployment.
# Example syntax in compose.yaml:
#   image: ${STACK_WEB_IMAGE:-nginx}:${STACK_WEB_TAG:-alpine}
#   replicas: ${STACK_WEB_REPLICAS:-2}

# Service image
STACK_WEB_IMAGE=nginx
STACK_WEB_TAG=alpine

# Published ingress port for the web service
STACK_WEB_PUBLISHED_PORT=8080

# Replica count for deploy.mode=replicated
STACK_WEB_REPLICAS=2

# Actual Docker overlay network name created for the stack
STACK_OVERLAY_NETWORK=web

# Rolling update behavior
STACK_UPDATE_PARALLELISM=1
STACK_UPDATE_DELAY=10s

# Rollback behavior
STACK_ROLLBACK_PARALLELISM=1
STACK_ROLLBACK_DELAY=5s

# Restart policy
STACK_RESTART_DELAY=5s
`
}

func getDefaultEnvTemplate() string {
	return `# Project variables
# These values are interpolated into compose.yaml.
# Example syntax in compose.yaml:
#   ports:
#     - "${NGINX_HOST_PORT:-8080}:80"

# Host port that serves the nginx container
NGINX_HOST_PORT=8080
`
}

func ParseComposeServices(ctx context.Context, composeContent string) []string {
	if composeContent == "" {
		return nil
	}

	tmpDir, err := acfs.Host{}.MkdirTemp(ctx, os.TempDir(), "arcane-compose-parse-*")
	if err != nil {
		slog.WarnContext(ctx, "Failed to create temp dir for compose parsing", "error", err)
		return nil
	}
	defer func() { _ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), tmpDir) }()

	// Create a dummy .env file to prevent env file errors
	envPath := filepath.Join(tmpDir, ".env")
	if writeFileWithPermErr := WriteFileWithPerm(ctx, envPath, "", fs.FilePerm); writeFileWithPermErr != nil {
		slog.WarnContext(ctx, "Failed to create dummy env file", "error", writeFileWithPermErr)
	}

	configDetails := composeTypes.ConfigDetails{
		ConfigFiles: []composeTypes.ConfigFile{
			{
				Content: []byte(composeContent),
			},
		},
		WorkingDir:  tmpDir,
		Environment: composeTypes.Mapping{},
	}

	project, err := composeloader.LoadWithContext(ctx, configDetails, composeloader.WithSkipValidation)
	if err != nil {
		slog.WarnContext(ctx, "Failed to parse compose services", "error", err)
		return nil
	}

	serviceNames := make([]string, 0, len(project.Services))
	for _, service := range project.Services {
		serviceNames = append(serviceNames, service.Name)
	}

	return serviceNames
}

func ResolveTemplateIconURL(ctx context.Context, composeContent, envContent string) *string {
	if strings.TrimSpace(composeContent) == "" {
		return nil
	}

	tmpDir, err := acfs.Host{}.MkdirTemp(ctx, os.TempDir(), "arcane-template-icon-*")
	if err != nil {
		slog.WarnContext(ctx, "failed to create temp dir for template icon parsing", "error", err)
		return nil
	}
	defer func() { _ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), tmpDir) }()

	envPath := filepath.Join(tmpDir, ".env")
	if writeFileWithPermErr := WriteFileWithPerm(ctx, envPath, envContent, fs.FilePerm); writeFileWithPermErr != nil {
		slog.WarnContext(ctx, "failed to create temp env file for template icon parsing", "error", writeFileWithPermErr)
	}

	envMap := make(composeTypes.Mapping)
	for _, variable := range ParseEnvContent(envContent) {
		if key := strings.TrimSpace(variable.Key); key != "" {
			envMap[key] = variable.Value
		}
	}
	envMap["PWD"] = tmpDir

	configDetails := composeTypes.ConfigDetails{
		ConfigFiles: []composeTypes.ConfigFile{
			{
				Content: []byte(composeContent),
			},
		},
		WorkingDir:  tmpDir,
		Environment: envMap,
	}

	project, err := composeloader.LoadWithContext(ctx, configDetails, composeloader.WithSkipValidation, func(opts *composeloader.Options) {
		opts.SkipConsistencyCheck = true
	})
	if err != nil {
		slog.WarnContext(ctx, "failed to parse compose for template icon metadata", "error", err)
		return nil
	}

	if project == nil {
		return nil
	}

	icon, _, _, _ := parseArcaneBlock(ctx, project.Extensions[arcaneBlockKey])
	return mo.EmptyableToOption(strings.TrimSpace(icon.Icon)).ToPointer()
}

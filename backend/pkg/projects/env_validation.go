package projects

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/compose-spec/compose-go/v2/consts"

	"kit.getarcane.app/acfs"

	"getarcane.dev/types/v3"
)

func BuildGlobalValidationEnvironment(ctx context.Context, projectsDirectory, projectPath string) (EnvMap, error) {
	fullEnvMap := make(EnvMap)
	if absWorkdir, absErr := filepath.Abs(projectPath); absErr == nil {
		fullEnvMap["PWD"] = absWorkdir
	} else {
		fullEnvMap["PWD"] = projectPath
	}

	mergeRuntimeGlobalEnv(ctx, fullEnvMap, nil)
	globalEnvPath := filepath.Join(projectsDirectory, GlobalEnvFileName)
	globalEnv, err := ParseValidationEnvFile(ctx, globalEnvPath, fullEnvMap)
	if err != nil {
		return nil, fmt.Errorf("parse global env file: %w", err)
	}
	maps.Copy(fullEnvMap, globalEnv)
	return fullEnvMap, nil
}

func BuildValidationEnvironment(ctx context.Context, projectsDirectory, projectPath string, effectiveEnvContent *string) (EnvMap, error) {
	fullEnvMap, err := BuildGlobalValidationEnvironment(ctx, projectsDirectory, projectPath)
	if err != nil {
		return nil, err
	}

	// Mirror LoadEnvironment's COMPOSE_DISABLE_ENV_FILE / COMPOSE_ENV_FILES
	// handling so the validation env matches the runtime env exactly.
	if !parseComposeBool(fullEnvMap, consts.ComposeDisableDefaultEnvFile) {
		if effectiveEnvContent != nil {
			projectEnv, parseValidationEnvContentErr := ParseProjectEnvContent(*effectiveEnvContent, fullEnvMap)
			if parseValidationEnvContentErr != nil {
				return nil, fmt.Errorf("parse provided env content: %w", parseValidationEnvContentErr)
			}
			maps.Copy(fullEnvMap, projectEnv)
		} else {
			projectEnv, parseValidationEnvFileErr := ParseValidationEnvFile(ctx, filepath.Join(projectPath, ".env"), fullEnvMap)
			if parseValidationEnvFileErr != nil {
				return nil, fmt.Errorf("parse project env file: %w", parseValidationEnvFileErr)
			}
			maps.Copy(fullEnvMap, projectEnv)
		}
	}

	mergeComposeEnvFiles(ctx, projectPath, fullEnvMap, ParseValidationEnvFile, nil)

	return fullEnvMap, nil
}

func ParseValidationEnvFile(ctx context.Context, path string, contextEnv EnvMap) (EnvMap, error) {
	info, err := acfs.Host{}.Stat(ctx, path, acfs.StatOptions{FollowFinal: true})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat file: %w", err)
	}
	if info.IsDirectory {
		return nil, nil
	}

	content, err := acfs.Host{}.ReadFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}

	return ParseProjectEnvContent(string(content), contextEnv)
}

func ParseEnvContent(content string) []types.EnvVariable {
	if content == "" {
		return nil
	}

	var vars []types.EnvVariable
	scanner := bufio.NewScanner(strings.NewReader(content))

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		rawKey, rawValue, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key := strings.TrimSpace(rawKey)
		value := strings.TrimSpace(rawValue)

		if len(value) >= 2 {
			if strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
				value = strings.ReplaceAll(value[1:len(value)-1], `\"`, `"`)
			} else if strings.HasPrefix(value, `'`) && strings.HasSuffix(value, `'`) {
				value = strings.ReplaceAll(value[1:len(value)-1], `\'`, `'`)
			}
		}

		if key != "" {
			vars = append(vars, types.EnvVariable{
				Key:   key,
				Value: value,
			})
		}
	}

	return vars
}

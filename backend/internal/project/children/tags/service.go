package tags

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type TagUpdate struct {
	Name     string
	Color    types.ProjectTagColor
	Attached bool
}

var ErrComposeTagReadOnly = errors.New("tag is defined in Compose and can only be changed through x-arcane metadata")

func NormalizeUpdate(name string, color types.ProjectTagColor, attached bool) (string, types.ProjectTagColor, error) {
	normalized, err := projects.NormalizeProjectTag(name)
	if err != nil {
		return "", "", err
	}
	if !attached {
		return normalized, types.ProjectTagColorGray, nil
	}
	normalizedColor, err := projects.NormalizeProjectTagColor(color)
	if err != nil {
		return "", "", err
	}
	return normalized, normalizedColor, nil
}

func ApplyUpdate(ctx context.Context, tx *database.Queries, projectID string, update TagUpdate) error {
	composeCount, err := tx.CountProjectTags(ctx, database.CountProjectTagsParams{ProjectID: projectID, Source: string(types.ProjectTagSourceCompose), Name: &update.Name})
	if err != nil {
		return fmt.Errorf("check Compose tag source: %w", err)
	}
	if composeCount > 0 {
		return ErrComposeTagReadOnly
	}

	if !update.Attached {
		if detachErr := tx.DeleteProjectTags(ctx, database.DeleteProjectTagsParams{ProjectID: projectID, Source: string(types.ProjectTagSourceUI), Name: &update.Name}); detachErr != nil {
			return fmt.Errorf("detach UI project tag: %w", detachErr)
		}
		return nil
	}

	existing, err := tx.CountProjectTags(ctx, database.CountProjectTagsParams{ProjectID: projectID, Source: string(types.ProjectTagSourceUI), Name: &update.Name})
	if err != nil {
		return fmt.Errorf("check UI tag source: %w", err)
	}
	if existing > 0 {
		return nil
	}
	count, err := tx.CountProjectTags(ctx, database.CountProjectTagsParams{ProjectID: projectID, Source: string(types.ProjectTagSourceUI)})
	if err != nil {
		return fmt.Errorf("count UI project tags: %w", err)
	}
	if count >= projects.ProjectTagsPerSourceLimit {
		return fmt.Errorf("a project cannot have more than %d UI tags", projects.ProjectTagsPerSourceLimit)
	}
	// One color per tag name across projects; the normalized color only seeds new names.
	storedColor, err := tx.GetProjectTagColor(ctx, update.Name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("resolve project tag color: %w", err)
	}
	if attachErr := tx.CreateProjectTag(ctx, database.CreateProjectTagParams{
		ProjectID: projectID,
		Name:      update.Name,
		Source:    string(types.ProjectTagSourceUI),
		Color:     cmp.Or(storedColor, string(update.Color)),
	}); attachErr != nil {
		return fmt.Errorf("attach UI project tag: %w", attachErr)
	}
	return nil
}

func ReplaceCompose(ctx context.Context, tx *database.Queries, projectID string, normalized []types.ProjectTagOption) error {
	if err := tx.DeleteProjectTags(ctx, database.DeleteProjectTagsParams{ProjectID: projectID, Source: string(types.ProjectTagSourceCompose)}); err != nil {
		return fmt.Errorf("clear Compose project tags: %w", err)
	}
	if len(normalized) == 0 {
		return nil
	}
	rows := make([]database.CreateProjectTagParams, 0, len(normalized))
	for _, tag := range normalized {
		rows = append(rows, database.CreateProjectTagParams{
			ProjectID: projectID,
			Name:      tag.Name,
			Source:    string(types.ProjectTagSourceCompose),
			Color:     string(tag.Color),
		})
	}
	if err := tx.InsertRows(ctx, (*database.Queries).CreateProjectTag, rows); err != nil {
		return fmt.Errorf("replace Compose project tags: %w", err)
	}
	return nil
}

func AttachInitial(ctx context.Context, tx *database.Queries, projectID string, uiTags []string, colors map[string]types.ProjectTagColor) error {
	if len(uiTags) == 0 {
		return nil
	}
	rows := make([]database.CreateProjectTagParams, 0, len(uiTags))
	for _, tag := range uiTags {
		color, err := tx.GetProjectTagColor(ctx, tag)
		if errors.Is(err, sql.ErrNoRows) {
			normalized, colorErr := projects.NormalizeProjectTagColor(colors[tag])
			if colorErr != nil {
				return colorErr
			}
			color, err = string(normalized), nil
		}
		if err != nil {
			return fmt.Errorf("resolve project tag color: %w", err)
		}
		rows = append(rows, database.CreateProjectTagParams{
			ProjectID: projectID,
			Name:      tag,
			Source:    string(types.ProjectTagSourceUI),
			Color:     color,
		})
	}
	if err := tx.InsertRows(ctx, (*database.Queries).CreateProjectTag, rows); err != nil {
		return fmt.Errorf("attach initial project tags: %w", err)
	}
	return nil
}

func Group(rows []database.ProjectTag) map[string][]types.ProjectTag {
	result := make(map[string][]types.ProjectTag)
	for _, row := range rows {
		tags := result[row.ProjectID]
		if len(tags) == 0 || tags[len(tags)-1].Name != row.Name {
			result[row.ProjectID] = append(tags, types.ProjectTag{
				Name:    row.Name,
				Color:   types.ProjectTagColor(row.Color),
				Sources: []types.ProjectTagSource{types.ProjectTagSource(row.Source)},
			})
			continue
		}
		tags[len(tags)-1] = types.ProjectTag{ //exhaustruct:enforce
			Name:    tags[len(tags)-1].Name,
			Color:   tags[len(tags)-1].Color,
			Sources: append(tags[len(tags)-1].Sources, types.ProjectTagSource(row.Source)),
		}
	}
	for projectID := range result {
		slices.SortStableFunc(result[projectID], func(a, b types.ProjectTag) int {
			return strings.Compare(a.Name, b.Name)
		})
		for index := range result[projectID] {
			slices.SortStableFunc(result[projectID][index].Sources, func(a, b types.ProjectTagSource) int {
				return cmp.Compare(kit.Ternary(a == types.ProjectTagSourceUI, 0, 1), kit.Ternary(b == types.ProjectTagSourceUI, 0, 1))
			})
		}
	}
	return result
}

func NormalizeProjectTagColors(colors map[string]types.ProjectTagColor) (map[string]types.ProjectTagColor, error) {
	result := make(map[string]types.ProjectTagColor, len(colors))
	for name, color := range colors {
		normalizedName, err := projects.NormalizeProjectTag(name)
		if err != nil {
			return nil, err
		}
		normalizedColor, err := projects.NormalizeProjectTagColor(color)
		if err != nil {
			return nil, err
		}
		result[normalizedName] = normalizedColor
	}
	return result, nil
}

func NormalizeComposeProjectTags(tags []types.ProjectTagOption) ([]types.ProjectTagOption, error) {
	result := make([]types.ProjectTagOption, 0, min(len(tags), projects.ProjectTagsPerSourceLimit))
	seen := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		name, err := projects.NormalizeProjectTag(tag.Name)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(tag.Color)) == "" {
			return nil, errors.New("compose tag color is required")
		}
		color, err := projects.NormalizeProjectTagColor(tag.Color)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[name]; exists {
			continue
		}
		if len(result) >= projects.ProjectTagsPerSourceLimit {
			return nil, fmt.Errorf("a project cannot have more than %d compose tags", projects.ProjectTagsPerSourceLimit)
		}
		seen[name] = struct{}{}
		result = append(result, types.ProjectTagOption{Name: name, Color: color})
	}
	return result, nil
}

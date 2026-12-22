package environment

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
)

type (
	Scope struct {
		EnvironmentIDs  []string
		AllEnvironments bool
	}

	ScopeTable[T any] struct {
		Table       string
		OwnerColumn string
	}

	ScopeChange struct {
		Submitted  map[string]bool
		Current    []Environment
		Desired    Scope
		CurrentAll bool
	}
)

func IDs(environments []Environment) []string {
	ids := make([]string, 0, len(environments))
	for _, env := range environments {
		ids = append(ids, env.ID)
	}
	return ids
}

func ContainsID(environments []Environment, envID string) bool {
	return slices.ContainsFunc(environments, func(env Environment) bool {
		return env.ID == envID
	})
}

func (t ScopeTable[T]) List(ctx context.Context, db *database.DB, order string) ([]T, error) {
	var records []T
	if err := db.WithContext(ctx).Preload("Environments").Order(order).Find(&records).Error; err != nil {
		return nil, fmt.Errorf("failed to list %s: %w", t.Table, err)
	}
	return records, nil
}

func (t ScopeTable[T]) Load(ctx context.Context, db *database.DB, id string, notFoundErr error) (T, error) {
	var record T
	err := db.WithContext(ctx).Preload("Environments").First(&record, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record, notFoundErr
	}
	if err != nil {
		return record, fmt.Errorf("failed to load %s: %w", t.Table, err)
	}
	return record, nil
}

func (t ScopeTable[T]) Replace(tx *gorm.DB, ownerID string, envIDs []string) error {
	if err := tx.Table(t.Table).Where(t.OwnerColumn+" = ?", ownerID).Delete(map[string]any{}).Error; err != nil {
		return fmt.Errorf("failed to clear %s scope: %w", t.Table, err)
	}
	if len(envIDs) == 0 {
		return nil
	}
	rows := make([]map[string]any, 0, len(envIDs))
	for _, envID := range envIDs {
		rows = append(rows, map[string]any{
			t.OwnerColumn:    ownerID,
			"environment_id": envID,
		})
	}
	if err := tx.Table(t.Table).Create(rows).Error; err != nil {
		return fmt.Errorf("failed to set %s scope: %w", t.Table, err)
	}
	return nil
}

func (t ScopeTable[T]) Delete(ctx context.Context, db *database.DB, id string, notFoundErr error) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Delete(new(T), "id = ?", id)
		if result.Error != nil {
			return fmt.Errorf("failed to delete %s: %w", t.Table, result.Error)
		}
		if result.RowsAffected == 0 {
			return notFoundErr
		}
		return t.Replace(tx, id, nil)
	})
}

func NormalizeScope(ctx context.Context, db *database.DB, scope Scope) ([]string, error) {
	if scope.AllEnvironments {
		return nil, nil
	}

	unique := kit.Unique(kit.TrimNonEmpty(scope.EnvironmentIDs))
	if len(unique) == 0 {
		return nil, common.Classify(
			common.ErrGlobalVariableScopeRequired,
			errors.New(
				"at least one environment is required when a variable is not scoped to all environments",
			),
		)
	}

	var count int64
	if err := db.WithContext(ctx).Model(&Environment{}).Where("id IN ?", unique).Count(&count).Error; err != nil {
		return nil, fmt.Errorf("failed to update global variables: %w", err)
	}
	if count != int64(len(unique)) {
		return nil, common.Classify(
			common.ErrGlobalVariableUnknownEnvironment,
			errors.New("failed to update global variables: one or more environments do not exist"),
		)
	}
	return unique, nil
}

func ResolveScope(ctx context.Context, db *database.DB, change ScopeChange) ([]string, bool, error) {
	envIDs := IDs(change.Current)
	if !change.Submitted["allEnvironments"] && !change.Submitted["environmentIds"] {
		return envIDs, change.CurrentAll, nil
	}

	normalized, err := NormalizeScope(ctx, db, Scope{
		AllEnvironments: kit.Ternary(change.Submitted["allEnvironments"], change.Desired.AllEnvironments, change.CurrentAll),
		EnvironmentIDs:  kit.Ternary(change.Submitted["environmentIds"], change.Desired.EnvironmentIDs, envIDs),
	})
	if err != nil {
		return nil, false, err
	}
	return normalized, len(normalized) == 0, nil
}

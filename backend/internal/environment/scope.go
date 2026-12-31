package environment

import (
	"context"
	"errors"
	"fmt"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
)

type (
	Scope struct {
		EnvironmentIDs  []string
		AllEnvironments bool
	}

	ScopeChange struct {
		Submitted map[string]bool
		Current   Scope
		Desired   Scope
	}
)

func NormalizeScope(ctx context.Context, db *database.Queries, scope Scope) (Scope, error) {
	if scope.AllEnvironments {
		return Scope{AllEnvironments: true}, nil
	}

	unique := kit.Unique(kit.TrimNonEmpty(scope.EnvironmentIDs))
	if len(unique) == 0 {
		return Scope{}, common.Classify(
			common.ErrGlobalVariableScopeRequired,
			errors.New(
				"at least one agent is required when a variable is not scoped to all agents",
			),
		)
	}

	found, err := db.FindEnvironmentIDs(ctx, unique)
	if err != nil {
		return Scope{}, fmt.Errorf("failed to check agents: %w", err)
	}
	if len(found) != len(unique) {
		return Scope{}, common.Classify(
			common.ErrGlobalVariableUnknownEnvironment,
			errors.New("failed to update global variables: one or more agents do not exist"),
		)
	}
	return Scope{EnvironmentIDs: unique}, nil
}

func ResolveScope(ctx context.Context, db *database.Queries, change ScopeChange) (Scope, error) {
	if !change.Submitted["allEnvironments"] && !change.Submitted["environmentIds"] {
		return change.Current, nil
	}

	return NormalizeScope(ctx, db, Scope{
		AllEnvironments: kit.Ternary(change.Submitted["allEnvironments"], change.Desired.AllEnvironments, change.Current.AllEnvironments),
		EnvironmentIDs:  kit.Ternary(change.Submitted["environmentIds"], change.Desired.EnvironmentIDs, change.Current.EnvironmentIDs),
	})
}

package user_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func setupAuthServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&settingsInternal.SettingVariable{},
		&userInternal.User{},
		&userInternal.UserBackdrop{},
		&sessionInternal.UserSession{},
		&roleInternal.Role{},
		&roleInternal.UserRoleAssignment{},
		&groupInternal.GroupMember{},
		&groupInternal.GroupRoleAssignment{},
		&roleInternal.ApiKeyPermission{},
		&roleInternal.OidcRoleMapping{},
	))
	// Production migrations define username as UNIQUE. AutoMigrate cannot infer
	// that SQL-only constraint from the model, so mirror it in the test schema.
	require.NoError(t, db.Exec("CREATE UNIQUE INDEX idx_users_username_unique ON users(username)").Error)
	// environments and api_keys live in packages that import this one; the
	// in-package tests only need the tables to exist.
	require.NoError(
		t,
		db.Exec("CREATE TABLE IF NOT EXISTS environments (id text PRIMARY KEY, created_at datetime, updated_at dateti"+
			"me, name text, api_url text, status text, enabled numeric, hidden numeric, last_see"+
			"n datetime, last_agent_transport text, access_token text, api_key_id text, parent_environment_id text"+
			", swarm_node_id text)").Error,
	)
	require.NoError(
		t,
		db.Exec("CREATE TABLE IF NOT EXISTS api_keys (id text PRIMARY KEY, created_at datetime, updated_at datetime, "+
			"name text, description text, key_hash text, key_prefix text, kind text, user_id text, environment_id"+
			" text, managed_by text, expires_at datetime, last_used_at datetime)").Error,
	)
	testDB := &database.DB{DB: db}
	t.Cleanup(func() { require.NoError(t, testDB.Close()) })
	return testDB
}

func setupUserAndRoleServices(t *testing.T) (*userInternal.UserService, *roleInternal.RoleService) {
	t.Helper()
	db := setupAuthServiceTestDB(t)
	localRole := roleInternal.NewRoleService(db)
	t.Cleanup(localRole.Stop)
	require.NoError(t, localRole.EnsureBuiltInRoles(t.Context()))
	userRecord := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          localRole,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userRecord.Stop)
	return userRecord, localRole
}

func createTestUser(t *testing.T, svc *userInternal.UserService, id, username string) *userInternal.User {
	t.Helper()
	created, err := svc.CreateUser(t.Context(), &userInternal.User{
		ID:       id,
		Username: username,
	})
	require.NoError(t, err)
	return created
}

func grantGlobalAdmin(t *testing.T, roleSvc *roleInternal.RoleService, userID string) {
	t.Helper()
	require.NoError(t, roleSvc.ReplaceUserAssignments(t.Context(), userID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin, EnvironmentID: nil},
	}))
}

func TestDeleteUserRejectsDeletingOnlyAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)

	err := userSvc.DeleteUser(ctx, admin.ID, nil)
	require.ErrorIs(t, err, userInternal.ErrCannotRemoveLastAdmin)

	stillThere, err := userSvc.GetUserByID(ctx, admin.ID)
	require.NoError(t, err)
	require.Equal(t, admin.ID, stillThere.ID)
}

func TestSetPasswordUpdatesHashAndClearsPasswordChangeRequirement(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	oldHash, err := userSvc.HashPassword(t.Context(), "old-password")
	require.NoError(t, err)
	localUser, err := userSvc.CreateUser(ctx, &userInternal.User{
		ID:                     "password-user",
		Username:               "password-user",
		PasswordHash:           oldHash,
		RequiresPasswordChange: true,
	})
	require.NoError(t, err)

	_, err = userSvc.SetPassword(ctx, localUser, "new-password")
	require.NoError(t, err)

	updated, err := userSvc.GetUserByID(ctx, localUser.ID)
	require.NoError(t, err)
	require.NoError(t, userSvc.ValidatePassword(t.Context(), updated.PasswordHash, "new-password"))
	require.Error(t, userSvc.ValidatePassword(t.Context(), updated.PasswordHash, "old-password"))
	require.False(t, updated.RequiresPasswordChange)
}

func TestDeleteUserAllowsDeletingNonAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	nonAdmin := createTestUser(t, userSvc, "user-1", "user")

	err := userSvc.DeleteUser(ctx, nonAdmin.ID, nil)
	require.NoError(t, err)

	_, err = userSvc.GetUserByID(ctx, nonAdmin.ID)
	require.ErrorIs(t, err, common.ErrUserNotFound)
}

func TestDeleteUserAllowsDeletingAdminWhenAnotherAdminExists(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	adminToDelete := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, adminToDelete.ID)
	backup := createTestUser(t, userSvc, "admin-2", "backup")
	grantGlobalAdmin(t, roleSvc, backup.ID)

	err := userSvc.DeleteUser(ctx, adminToDelete.ID, nil)
	require.NoError(t, err)

	_, err = userSvc.GetUserByID(ctx, adminToDelete.ID)
	require.ErrorIs(t, err, common.ErrUserNotFound)
}

func TestListUsersPaginatedBatchesAccessQueries(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	require.NoError(t, db.AutoMigrate(&groupInternal.Group{}))
	roles := roleInternal.NewRoleService(db)
	t.Cleanup(roles.Stop)
	require.NoError(t, roles.EnsureBuiltInRoles(t.Context()))
	svc := userInternal.NewUserService(userInternal.UserServiceParams{DB: db, RoleService: roles})
	t.Cleanup(svc.Stop)
	scoped, roleErr := roles.CreateRole(t.Context(), "Container list", nil, []string{authz.PermContainersList})
	require.NoError(t, roleErr)
	for i := range 50 {
		id := fmt.Sprintf("user-%02d", i)
		createTestUser(t, svc, id, id)
		assignment := roleInternal.UserRoleAssignment{UserID: id, RoleID: authz.BuiltInRoleMonitor, Source: "manual"}
		switch id {
		case "user-02":
			assignment = roleInternal.UserRoleAssignment{UserID: id, RoleID: scoped.ID, Source: "manual", EnvironmentID: new("env-a")}
		case "user-03":
			assignment = roleInternal.UserRoleAssignment{
				UserID:        id,
				RoleID:        scoped.ID,
				Source:        "manual",
				EnvironmentID: new("env-b"),
				ResourceType:  new(authz.ResourceTypeContainer),
				ResourceID:    new("container-1"),
			}
		}
		require.NoError(t, db.Create(&assignment).Error)
	}
	group := groupInternal.Group{Name: "Admins"}
	require.NoError(t, db.Create(&group).Error)
	require.NoError(t, db.Create(&groupInternal.GroupMember{GroupID: group.ID, UserID: "user-01", Source: "manual"}).Error)
	require.NoError(t, db.Create(&groupInternal.GroupRoleAssignment{GroupID: group.ID, RoleID: authz.BuiltInRoleAdmin}).Error)

	queries := 0
	count := func(*gorm.DB) { queries++ }
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count_queries", count))
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("count_rows", count))
	list := func(limit int) int {
		queries = 0
		users, _, err := svc.ListUsersPaginated(t.Context(), pagination.QueryParams{Limit: limit, Sort: "Username", Order: "asc"})
		require.NoError(t, err)
		require.Len(t, users, limit)
		for _, u := range users {
			require.Len(t, u.RoleAssignments, 1)
			require.NotEmpty(t, u.RoleAssignments[0].RoleName)
			require.Equal(t, u.ID == "user-01", u.IsGlobalAdmin)
			if u.IsGlobalAdmin {
				require.Len(t, u.Groups, 1)
				require.Equal(t, group.Name, u.Groups[0].Name)
			} else {
				require.Empty(t, u.Groups)
			}
			switch u.ID {
			case "user-02":
				require.Equal(t, map[string][]string{"env-a": {authz.PermContainersList}}, u.PermissionsByEnv)
				require.Empty(t, u.ResourcePermissions)
			case "user-03":
				require.Empty(t, u.PermissionsByEnv)
				require.Equal(t, map[string][]types.ResourceGrant{
					"env-b": {{Type: authz.ResourceTypeContainer, ID: "container-1", Permissions: []string{authz.PermContainersList}}},
				}, u.ResourcePermissions)
			default:
				require.Len(t, u.PermissionsByEnv, 1)
				want := authz.BuiltInMonitorPermissions()
				if u.IsGlobalAdmin {
					want = authz.AllPermissions()
				}
				require.ElementsMatch(t, want, u.PermissionsByEnv["global"])
				require.Empty(t, u.ResourcePermissions)
			}
		}
		t.Logf("%d users: %d queries", limit, queries)
		return queries
	}
	cold := list(1)
	require.Equal(t, cold, list(50))
	require.Equal(t, cold-2, list(50))
}

func TestListUsersPaginatedSetsCanDeleteFromGlobalAdminCount(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	lastAdmin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, lastAdmin.ID)
	nonAdmin := createTestUser(t, userSvc, "user-1", "user")

	users, _, err := userSvc.ListUsersPaginated(ctx, pagination.QueryParams{
		Start: 0, Limit: 20,
		Sort: "Username", Order: "asc",
		Filters: map[string]string{},
	})
	require.NoError(t, err)
	require.Len(t, users, 2)

	canDeleteByID := make(map[string]bool, len(users))
	for _, userRecord := range users {
		canDeleteByID[userRecord.ID] = userRecord.CanDelete
	}

	require.False(t, canDeleteByID[lastAdmin.ID])
	require.True(t, canDeleteByID[nonAdmin.ID])

	adminDTO, err := userSvc.ToUserResponseDto(ctx, *lastAdmin)
	require.NoError(t, err)
	require.False(t, adminDTO.CanDelete)
	userDTO, err := userSvc.ToUserResponseDto(ctx, *nonAdmin)
	require.NoError(t, err)
	require.True(t, userDTO.CanDelete)

	backup := createTestUser(t, userSvc, "admin-2", "backup")
	grantGlobalAdmin(t, roleSvc, backup.ID)
	adminDTO, err = userSvc.ToUserResponseDto(ctx, *lastAdmin)
	require.NoError(t, err)
	require.True(t, adminDTO.CanDelete)
}

func TestDeleteUserRejectsDeletingOnlyCustomAllPermissionsAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	customAdmin := createTestUser(t, userSvc, "custom-admin", "custom-admin")
	customRole, err := roleSvc.CreateRole(ctx, "Custom Admin", nil, authz.AllPermissions())
	require.NoError(t, err)
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, customAdmin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: nil},
	}))

	err = userSvc.DeleteUser(ctx, customAdmin.ID, nil)
	require.ErrorIs(t, err, userInternal.ErrCannotRemoveLastAdmin)

	users, _, err := userSvc.ListUsersPaginated(ctx, pagination.QueryParams{
		Start: 0, Limit: 20,
		Sort: "Username", Order: "asc",
		Filters: map[string]string{},
	})
	require.NoError(t, err)
	require.Len(t, users, 1)
	require.False(t, users[0].CanDelete)
	require.True(t, users[0].IsGlobalAdmin)
	dto, err := userSvc.ToUserResponseDto(ctx, *customAdmin)
	require.NoError(t, err)
	require.False(t, dto.CanDelete)
}

func TestUserProfileValidationAndPersistence(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	u := createTestUser(t, userSvc, "user-1", "  fontuser  ")
	require.Equal(t, "fontuser", u.Username)
	require.Nil(t, u.FontSize, "new users default to no explicit font size")

	_, err := userSvc.CreateUser(ctx, &userInternal.User{ID: "blank-user", Username: "   "})
	require.ErrorIs(t, err, userInternal.ErrUsernameRequired)

	_, err = userSvc.CreateUser(ctx, &userInternal.User{ID: "duplicate-user", Username: "fontuser"})
	require.ErrorIs(t, err, userInternal.ErrUsernameTaken)

	u.FontSize = new(16)
	_, err = userSvc.UpdateUser(ctx, u, nil)
	require.NoError(t, err)

	reloaded, err := userSvc.GetUserByID(ctx, u.ID)
	require.NoError(t, err)
	require.NotNil(t, reloaded.FontSize)
	require.Equal(t, 16, *reloaded.FontSize)

	dto, err := userSvc.ToUserResponseDto(ctx, *reloaded)
	require.NoError(t, err)
	require.NotNil(t, dto.FontSize)
	require.Equal(t, 16, *dto.FontSize)

	reloaded.Preferences = types.UserPreferences{
		InterfaceFont: new("'Inter', 微软雅黑"),
		MonospaceFont: new("JetBrains Mono"),
		CodeFont:      new(`"Fira Code"`),
	}
	_, err = userSvc.UpdateUser(ctx, reloaded, nil)
	require.NoError(t, err)

	reloaded, err = userSvc.GetUserByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, "'Inter', 微软雅黑", kit.FromPtr(reloaded.Preferences.InterfaceFont))
	require.Equal(t, "JetBrains Mono", kit.FromPtr(reloaded.Preferences.MonospaceFont))
	require.Equal(t, `"Fira Code"`, kit.FromPtr(reloaded.Preferences.CodeFont))

	dto, err = userSvc.ToUserResponseDto(ctx, *reloaded)
	require.NoError(t, err)
	require.Equal(t, "'Inter', 微软雅黑", kit.FromPtr(dto.Preferences.InterfaceFont))
	require.Equal(t, "JetBrains Mono", kit.FromPtr(dto.Preferences.MonospaceFont))
	require.Equal(t, `"Fira Code"`, kit.FromPtr(dto.Preferences.CodeFont))

	conflictingUser := createTestUser(t, userSvc, "user-2", "another-user")
	conflictingUser.Username = u.Username
	_, err = userSvc.UpdateUser(ctx, conflictingUser, nil)
	require.ErrorIs(t, err, userInternal.ErrUsernameTaken)
}

func TestUserDtoExposesLastLogin(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	u := createTestUser(t, userSvc, "user-1", "last-login-user")

	dto, err := userSvc.ToUserResponseDto(ctx, *u)
	require.NoError(t, err)
	require.Nil(t, dto.LastLogin, "a user who has never signed in has no last login")

	loginAt := time.Date(2026, 8, 2, 15, 4, 5, 0, time.UTC)
	require.NoError(t, userSvc.TouchLastLogin(ctx, u.ID, loginAt))

	reloaded, err := userSvc.GetUserByID(ctx, u.ID)
	require.NoError(t, err)
	dto, err = userSvc.ToUserResponseDto(ctx, *reloaded)
	require.NoError(t, err)
	require.NotNil(t, dto.LastLogin)
	require.Equal(t, "2026-08-02T15:04:05Z", *dto.LastLogin)
}

func TestUpdateUserPersistsTimeFormatAndMapsToDto(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	u := createTestUser(t, userSvc, "user-1", "time-format-user")
	require.Equal(t, types.TimeFormatAuto, u.TimeFormat)

	for _, timeFormat := range []types.TimeFormat{
		types.TimeFormatAuto,
		types.TimeFormat12Hour,
		types.TimeFormat24Hour,
	} {
		t.Run(string(timeFormat), func(t *testing.T) {
			u.TimeFormat = timeFormat
			_, err := userSvc.UpdateUser(ctx, u, nil)
			require.NoError(t, err)

			reloaded, err := userSvc.GetUserByID(ctx, u.ID)
			require.NoError(t, err)
			require.Equal(t, timeFormat, reloaded.TimeFormat)

			dto, err := userSvc.ToUserResponseDto(ctx, *reloaded)
			require.NoError(t, err)
			require.Equal(t, timeFormat, dto.TimeFormat)
		})
	}
}

func TestUpdateUserNormalizesDashboardLayout(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	tooManyWidgets := make([]types.DashboardWidgetLayout, 0, 55)
	cappedWidgets := make([]types.DashboardWidgetLayout, 0, 50)
	for i := range 55 {
		tooManyWidgets = append(tooManyWidgets, types.DashboardWidgetLayout{
			ID:   fmt.Sprintf("query-%d", i),
			Type: "resourceQuery",
		})
		if i < 50 {
			cappedWidgets = append(cappedWidgets, types.DashboardWidgetLayout{
				ID:   fmt.Sprintf("query-%d", i),
				Type: "resourceQuery",
				W:    2,
				H:    2,
			})
		}
	}
	manyFilters := make(map[string]string, 25)
	for i := range 25 {
		manyFilters[fmt.Sprintf("key-%02d", i)] = "value"
	}
	cappedFilters := make(map[string]string, 20)
	for i := range 20 {
		cappedFilters[fmt.Sprintf("key-%02d", i)] = "value"
	}

	tests := []struct {
		name         string
		layout       []types.DashboardWidgetLayout
		want         []types.DashboardWidgetLayout
		generatedIDs []int
	}{
		{
			name: "legacy built-ins resolve type from id and clamp",
			layout: []types.DashboardWidgetLayout{
				{ID: "attention", X: 10, Y: -2, W: 20, H: 30},
				{ID: "unknown", W: 6, H: 4},
				{ID: "healthy", X: 11, W: 1, H: 1},
				{ID: "attention", W: 4, H: 4},
				{ID: "jobs"},
				{
					ID:     "memory",
					X:      2,
					Y:      3,
					W:      5,
					H:      6,
					Hidden: true,
				},
			},
			want: []types.DashboardWidgetLayout{
				{ID: "attention", Type: "attention", W: 12, H: 12},
				{ID: "healthy", Type: "healthy", X: 10, W: 2, H: 2},
				{ID: "jobs", Type: "jobs", W: 3, H: 3},
				{
					ID:     "memory",
					Type:   "memory",
					X:      2,
					Y:      3,
					W:      5,
					H:      6,
					Hidden: true,
				},
			},
		},
		{
			name: "multi instances kept and invalid entries dropped",
			layout: []types.DashboardWidgetLayout{
				{ID: "q1", Type: "resourceQuery", Title: "  Running  ", W: 4, H: 3},
				{ID: "q2", Type: "resourceQuery", W: 4, H: 3},
				{ID: "q1", Type: "resourceQuery", W: 4, H: 3},
				{ID: "jobs", Type: "jobs"},
				{ID: "jobs-2", Type: "jobs"},
				{ID: "jobs", Type: "jobs"},
				{ID: "w1", Type: "bogus"},
			},
			want: []types.DashboardWidgetLayout{
				{ID: "q1", Type: "resourceQuery", Title: "Running", W: 4, H: 3},
				{ID: "q2", Type: "resourceQuery", W: 4, H: 3},
				{ID: "jobs", Type: "jobs", W: 3, H: 3},
			},
		},
		{
			name: "multi widgets without id get unique ids and built-ins without id are dropped",
			layout: []types.DashboardWidgetLayout{
				{Type: "resourceQuery", W: 4, H: 3},
				{Type: "containerStats"},
				{Type: "healthy"},
				{ID: "q1", Type: "resourceQuery", W: 4, H: 3},
			},
			want: []types.DashboardWidgetLayout{
				{Type: "resourceQuery", W: 4, H: 3},
				{Type: "containerStats", W: 4, H: 5},
				{ID: "q1", Type: "resourceQuery", W: 4, H: 3},
			},
			generatedIDs: []int{0, 1},
		},
		{
			name: "title capped at 80 runes",
			layout: []types.DashboardWidgetLayout{
				{ID: "q1", Type: "resourceQuery", Title: strings.Repeat("é", 90)},
			},
			want: []types.DashboardWidgetLayout{
				{ID: "q1", Type: "resourceQuery", Title: strings.Repeat("é", 80), W: 2, H: 2},
			},
		},
		{
			name:   "layout capped at 50 widgets",
			layout: tooManyWidgets,
			want:   cappedWidgets,
		},
		{
			name: "config sanitized on multi types and dropped on built-ins",
			layout: []types.DashboardWidgetLayout{
				{
					ID:   "q1",
					Type: "resourceQuery",
					Config: &types.DashboardWidgetConfig{
						EnvironmentIDs: []string{"0", "", "env-1", "0"},
						ResourceKind:   "pods",
						Search:         strings.Repeat("s", 300),
						Filters:        manyFilters,
						Display:        "grid",
						Limit:          500,
					},
				},
				{
					ID:   "q2",
					Type: "resourceQuery",
					Config: &types.DashboardWidgetConfig{
						ResourceKind: "containers",
						Filters:      map[string]string{" ": "dropped", "status": "running"},
						Display:      "list",
					},
				},
				{
					ID: "healthy",
					Config: &types.DashboardWidgetConfig{
						ResourceKind: "containers",
					},
				},
			},
			want: []types.DashboardWidgetLayout{
				{
					ID:   "q1",
					Type: "resourceQuery",
					W:    2,
					H:    2,
					Config: &types.DashboardWidgetConfig{
						EnvironmentIDs: []string{"0", "env-1"},
						Search:         strings.Repeat("s", 256),
						Filters:        cappedFilters,
						Display:        "count",
						Limit:          50,
					},
				},
				{
					ID:   "q2",
					Type: "resourceQuery",
					W:    2,
					H:    2,
					Config: &types.DashboardWidgetConfig{
						ResourceKind: "containers",
						Filters:      map[string]string{"status": "running"},
						Display:      "list",
						Limit:        5,
					},
				},
				{ID: "healthy", Type: "healthy", W: 2, H: 2},
			},
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := createTestUser(t, userSvc, fmt.Sprintf("user-%d", i), fmt.Sprintf("dashboard-layout-user-%d", i))
			u.Preferences.DashboardLayout = &tt.layout
			_, err := userSvc.UpdateUser(ctx, u, nil)
			require.NoError(t, err)

			reloaded, err := userSvc.GetUserByID(ctx, u.ID)
			require.NoError(t, err)
			got := slices.Clone(*reloaded.Preferences.DashboardLayout)
			ids := make([]string, 0, len(tt.generatedIDs))
			for _, i := range tt.generatedIDs {
				require.NotEmpty(t, got[i].ID)
				ids = append(ids, got[i].ID)
				got[i] = types.DashboardWidgetLayout{
					Type:   got[i].Type,
					Title:  got[i].Title,
					X:      got[i].X,
					Y:      got[i].Y,
					W:      got[i].W,
					H:      got[i].H,
					Hidden: got[i].Hidden,
					Config: got[i].Config,
				}
			}
			require.Len(t, slices.Compact(slices.Sorted(slices.Values(ids))), len(ids))
			require.Equal(t, tt.want, got)
		})
	}
}

func themePalette(color string) types.ThemePalette {
	return types.ThemePalette{
		Background:               color,
		Foreground:               color,
		Card:                     color,
		CardForeground:           color,
		Popover:                  color,
		PopoverForeground:        color,
		Primary:                  color,
		PrimaryForeground:        color,
		Secondary:                color,
		SecondaryForeground:      color,
		Muted:                    color,
		MutedForeground:          color,
		Accent:                   color,
		AccentForeground:         color,
		Border:                   color,
		Input:                    color,
		Ring:                     color,
		Sidebar:                  color,
		SidebarForeground:        color,
		SidebarPrimary:           color,
		SidebarPrimaryForeground: color,
		SidebarAccent:            color,
		SidebarAccentForeground:  color,
		SidebarBorder:            color,
		SidebarRing:              color,
		Surface:                  color,
		GlassShadowColor:         color,
		SyntaxComment:            color,
		SyntaxKeyword:            color,
		SyntaxProperty:           color,
		SyntaxString:             color,
		SyntaxNumber:             color,
		SyntaxOperator:           color,
	}
}

func customTheme(id string, dark types.ThemePalette) types.CustomTheme {
	return types.CustomTheme{
		ID:    id,
		Name:  "My Theme",
		Light: themePalette("#ffffff"),
		Dark:  dark,
	}
}

func TestUpdateUserAcceptsValidCustomTheme(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	u := createTestUser(t, userSvc, "user-1", "custom-theme-user")
	themes := []types.CustomTheme{customTheme("custom-midnight", themePalette("oklch(0.2 0.05 260)"))}
	u.Preferences.CustomThemes = &themes
	_, err := userSvc.UpdateUser(ctx, u, nil)
	require.NoError(t, err)

	reloaded, err := userSvc.GetUserByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, &themes, reloaded.Preferences.CustomThemes)
}

func TestUpdateUserRejectsInvalidCustomThemes(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	u := createTestUser(t, userSvc, "user-1", "custom-theme-user")
	tooMany := make([]types.CustomTheme, 0, 21)
	for i := range 21 {
		tooMany = append(tooMany, customTheme(fmt.Sprintf("custom-theme-%d", i), themePalette("#000000")))
	}
	tests := []struct {
		name    string
		wantMsg string
		themes  []types.CustomTheme
	}{
		{
			name:    "css injection",
			themes:  []types.CustomTheme{customTheme("custom-evil", themePalette("red; } body {"))},
			wantMsg: `custom theme "custom-evil": dark token "background" is not a valid color`,
		},
		{
			name:    "named color",
			themes:  []types.CustomTheme{customTheme("custom-named", themePalette("red"))},
			wantMsg: `custom theme "custom-named": dark token "background" is not a valid color`,
		},
		{
			name:    "missing prefix",
			themes:  []types.CustomTheme{customTheme("midnight", themePalette("#000000"))},
			wantMsg: `custom theme "midnight": id must start with custom-`,
		},
		{
			name: "duplicate ids",
			themes: []types.CustomTheme{
				customTheme("custom-midnight", themePalette("#000000")),
				customTheme("custom-midnight", themePalette("#111111")),
			},
			wantMsg: `custom theme "custom-midnight": id is used more than once`,
		},
		{
			name:    "too many themes",
			themes:  tooMany,
			wantMsg: "at most 20 custom themes are allowed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u.Preferences.CustomThemes = &tt.themes
			_, err := userSvc.UpdateUser(ctx, u, nil)
			require.ErrorIs(t, err, common.ErrValidation)
			require.ErrorContains(t, err, tt.wantMsg)
		})
	}
}

func TestUpdateUserRejectsNonAdminActorEditingAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	manager := createTestUser(t, userSvc, "mgr-1", "manager")
	managerRole, err := roleSvc.CreateRole(ctx, "User Manager", nil, []string{authz.PermUsersUpdate})
	require.NoError(t, err)
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, manager.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: managerRole.ID, EnvironmentID: nil},
	}))
	managerPerms, err := roleSvc.ResolvePermissions(ctx, manager.ID)
	require.NoError(t, err)

	admin.PasswordHash = "attacker-controlled-hash"
	_, err = userSvc.UpdateUser(ctx, admin, managerPerms)
	require.ErrorIs(t, err, userInternal.ErrInsufficientPrivilege)

	reloaded, err := userSvc.GetUserByID(ctx, admin.ID)
	require.NoError(t, err)
	require.NotEqual(t, "attacker-controlled-hash", reloaded.PasswordHash)
}

func TestUpdateUserAllowsGlobalAdminActorEditingAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	other := createTestUser(t, userSvc, "admin-2", "backup")
	grantGlobalAdmin(t, roleSvc, other.ID)
	otherPerms, err := roleSvc.ResolvePermissions(ctx, other.ID)
	require.NoError(t, err)

	admin.DisplayName = new("Renamed Admin")
	actorCtx := context.WithValue(ctx, types.CurrentUserContextKey{}, other)
	_, err = userSvc.UpdateUser(actorCtx, admin, otherPerms)
	require.NoError(t, err)
}

func TestUpdateUserAllowsNonAdminActorEditingNonAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	manager := createTestUser(t, userSvc, "mgr-1", "manager")
	managerRole, err := roleSvc.CreateRole(ctx, "User Manager", nil, []string{authz.PermUsersUpdate})
	require.NoError(t, err)
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, manager.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: managerRole.ID, EnvironmentID: nil},
	}))
	managerPerms, err := roleSvc.ResolvePermissions(ctx, manager.ID)
	require.NoError(t, err)

	target := createTestUser(t, userSvc, "user-1", "plain-user")
	target.DisplayName = new("New Name")
	_, err = userSvc.UpdateUser(ctx, target, managerPerms)
	require.NoError(t, err)
}

func TestDeleteUserRejectsNonAdminActorDeletingAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	backup := createTestUser(t, userSvc, "admin-2", "backup")
	grantGlobalAdmin(t, roleSvc, backup.ID)
	manager := createTestUser(t, userSvc, "mgr-1", "manager")
	managerRole, err := roleSvc.CreateRole(ctx, "User Manager", nil, []string{authz.PermUsersDelete})
	require.NoError(t, err)
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, manager.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: managerRole.ID, EnvironmentID: nil},
	}))
	managerPerms, err := roleSvc.ResolvePermissions(ctx, manager.ID)
	require.NoError(t, err)

	// Two admins exist, so the last-admin guard would not fire — the
	// actor-vs-target privilege check is what must block this delete.
	err = userSvc.DeleteUser(ctx, admin.ID, managerPerms)
	require.ErrorIs(t, err, userInternal.ErrInsufficientPrivilege)

	stillThere, err := userSvc.GetUserByID(ctx, admin.ID)
	require.NoError(t, err)
	require.Equal(t, admin.ID, stillThere.ID)
}

func TestDeleteUserAllowsGlobalAdminActorDeletingAdmin(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	other := createTestUser(t, userSvc, "admin-2", "backup")
	grantGlobalAdmin(t, roleSvc, other.ID)
	otherPerms, err := roleSvc.ResolvePermissions(ctx, other.ID)
	require.NoError(t, err)

	actorCtx := context.WithValue(ctx, types.CurrentUserContextKey{}, other)
	require.NoError(t, userSvc.DeleteUser(actorCtx, admin.ID, otherPerms))
}

func TestCreateDefaultAdminDoesNotPromoteRenamedArcaneUser(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	admin := createTestUser(t, userSvc, "admin-1", "boss")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	imposter := createTestUser(t, userSvc, "user-2", "arcane")

	require.NoError(t, userSvc.CreateDefaultAdmin(ctx, userInternal.DefaultAdminOptions{Username: "arcane"}))

	assignments, err := roleSvc.ListUserAssignments(ctx, imposter.ID)
	require.NoError(t, err)
	require.Empty(t, assignments)
}

func TestCreateDefaultAdminRecoversArcaneUserWhenNoGlobalAdminExists(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	orphan := createTestUser(t, userSvc, "user-1", "arcane")

	require.NoError(t, userSvc.CreateDefaultAdmin(ctx, userInternal.DefaultAdminOptions{Username: "arcane"}))

	assignments, err := roleSvc.ListUserAssignments(ctx, orphan.ID)
	require.NoError(t, err)
	require.Len(t, assignments, 1)
	require.Equal(t, authz.BuiltInRoleAdmin, assignments[0].RoleID)
	require.Nil(t, assignments[0].EnvironmentID)
}

func TestCreateDefaultAdminUsesConfiguredCredentials(t *testing.T) {
	userSvc, roleSvc := setupUserAndRoleServices(t)
	ctx := t.Context()

	require.NoError(t, userSvc.CreateDefaultAdmin(ctx, userInternal.DefaultAdminOptions{
		Username:       "ops-admin",
		Password:       "Sup3r-Secret-Pass!",
		PasswordPolicy: settingsInternal.DefaultSettingsConfig().PasswordPolicy(),
	}))

	admin, err := userSvc.GetUserByUsername(ctx, "ops-admin")
	require.NoError(t, err)
	require.False(t, admin.RequiresPasswordChange)
	require.NoError(t, userSvc.ValidatePassword(ctx, admin.PasswordHash, "Sup3r-Secret-Pass!"))

	perms, err := roleSvc.ResolvePermissions(ctx, admin.ID)
	require.NoError(t, err)
	require.True(t, perms.IsGlobalAdmin())
}

func TestCreateDefaultAdminGeneratesRandomPasswordWhenUnset(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	dataDirectory := filepath.Join(t.TempDir(), "data")

	require.NoError(t, userSvc.CreateDefaultAdmin(ctx, userInternal.DefaultAdminOptions{
		Username:      "arcane",
		DataDirectory: dataDirectory,
	}))

	admin, err := userSvc.GetUserByUsername(ctx, "arcane")
	require.NoError(t, err)
	require.True(t, admin.RequiresPasswordChange)
	require.Error(t, userSvc.ValidatePassword(ctx, admin.PasswordHash, "arcane-admin"))

	generated, err := os.ReadFile(filepath.Join(dataDirectory, userInternal.InitialAdminPasswordFile))
	require.NoError(t, err)
	require.NoError(t, userSvc.ValidatePassword(ctx, admin.PasswordHash, strings.TrimSpace(string(generated))))
}

func TestCreateDefaultAdminRejectsPasswordFailingPolicy(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()

	err := userSvc.CreateDefaultAdmin(ctx, userInternal.DefaultAdminOptions{
		Username:       "ops-admin",
		Password:       "short",
		PasswordPolicy: settingsInternal.DefaultSettingsConfig().PasswordPolicy(),
	})
	require.ErrorContains(t, err, "ARCANE_DEFAULT_ADMIN_PASSWORD")

	_, err = userSvc.GetUserByUsername(ctx, "ops-admin")
	require.ErrorIs(t, err, common.ErrUserNotFound)
}

func TestUserDisplayNameNormalization(t *testing.T) {
	svc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   setupAuthServiceTestDB(t),
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	ctx := t.Context()
	created, err := svc.CreateUser(ctx, &userInternal.User{ID: "normalized", Username: " Jose\u0301 ", Email: new("jose@exa\u0301mple.com"), DisplayName: new(" Jose\u0301 ")})
	require.NoError(t, err)
	require.Equal(t, "Jose\u0301", created.Username)
	require.Equal(t, "jose@exa\u0301mple.com", *created.Email)
	require.Equal(t, "José", *created.DisplayName)
	created.DisplayName = new(" Andre\u0301 ")
	profile, err := svc.UpdateUser(ctx, created, nil)
	require.NoError(t, err)
	require.Equal(t, "André", *profile.DisplayName)
	require.Equal(t, "Jose\u0301", profile.Username)
	require.Equal(t, "jose@exa\u0301mple.com", *profile.Email)
	created.Username = " Andre\u0301 "
	created.DisplayName = nil
	updated, err := svc.UpdateUser(ctx, created, nil)
	require.NoError(t, err)
	require.Equal(t, " Andre\u0301 ", updated.Username)
	require.Nil(t, updated.DisplayName)
	reloaded, err := svc.GetUserByID(ctx, updated.ID)
	require.NoError(t, err)
	require.Equal(t, " Andre\u0301 ", reloaded.Username)
	require.Equal(t, "jose@exa\u0301mple.com", *reloaded.Email)
	_, err = svc.GetUserByUsername(ctx, " Andre\u0301 ")
	require.NoError(t, err)
	_, err = svc.CreateUser(ctx, &userInternal.User{ID: "empty", Username: " \t "})
	require.ErrorIs(t, err, userInternal.ErrUsernameRequired)
}

func TestBackdropUploadReplaceAndDelete(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()
	createTestUser(t, userSvc, "u-backdrop", "backdrop")

	backdropURL := func() string {
		u, err := userSvc.GetUser(ctx, "u-backdrop")
		require.NoError(t, err)
		dto, err := userSvc.ToUserResponseDto(ctx, *u)
		require.NoError(t, err)
		return kit.FromPtr(dto.BackdropURL)
	}
	require.Empty(t, backdropURL())

	png := append([]byte("\x89PNG\r\n\x1a\n"), "first"...)
	require.NoError(t, userSvc.UploadBackdrop(ctx, "u-backdrop", bytes.NewReader(png)))
	data, mimeType, err := userSvc.GetBackdrop(ctx, "u-backdrop")
	require.NoError(t, err)
	require.Equal(t, png, data)
	require.Equal(t, "image/png", mimeType)
	firstURL := backdropURL()
	require.True(t, strings.HasPrefix(firstURL, "/api/auth/me/backdrop?v="))

	jpeg := append([]byte("\xff\xd8\xff"), "second"...)
	require.NoError(t, userSvc.UploadBackdrop(ctx, "u-backdrop", bytes.NewReader(jpeg)))
	_, mimeType, err = userSvc.GetBackdrop(ctx, "u-backdrop")
	require.NoError(t, err)
	require.Equal(t, "image/jpeg", mimeType)
	require.NotEqual(t, firstURL, backdropURL(), "a new upload changes the cache-busting URL")

	require.NoError(t, userSvc.DeleteBackdrop(ctx, "u-backdrop"))
	_, _, err = userSvc.GetBackdrop(ctx, "u-backdrop")
	require.ErrorIs(t, err, common.ErrNotFound)
	require.Empty(t, backdropURL())
}

func TestBackdropUploadRejectsInvalidImages(t *testing.T) {
	userSvc, _ := setupUserAndRoleServices(t)
	ctx := t.Context()
	createTestUser(t, userSvc, "u-invalid", "invalid")

	err := userSvc.UploadBackdrop(ctx, "u-invalid", strings.NewReader("<svg></svg>"))
	require.ErrorIs(t, err, userInternal.ErrBackdropUnsupported)

	oversized := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, userInternal.BackdropMaxBytes)...)
	err = userSvc.UploadBackdrop(ctx, "u-invalid", bytes.NewReader(oversized))
	require.ErrorIs(t, err, userInternal.ErrBackdropTooLarge)

	_, _, err = userSvc.GetBackdrop(ctx, "u-invalid")
	require.ErrorIs(t, err, common.ErrNotFound)
}

func TestLdapManagedUserGuards(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	ctx := t.Context()
	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	settingsSvc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, settingsSvc.Stop(context.WithoutCancel(t.Context())))
	})
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		SettingsService:      settingsSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	admin := createTestUser(t, userSvc, "admin-1", "arcane")
	grantGlobalAdmin(t, roleSvc, admin.ID)
	ldapUser, err := userSvc.CreateUser(ctx, &userInternal.User{
		ID:          "ldap-1",
		Username:    "alice",
		DisplayName: new("Alice"),
		LdapID:      new("uuid-alice"),
	})
	require.NoError(t, err)
	setLdapEnabled := func(enabled bool) {
		require.NoError(t, settingsSvc.SetBoolSetting(ctx, "ldapEnabled", enabled))
	}

	setLdapEnabled(true)
	_, err = userSvc.UpdateUser(ctx, &userInternal.User{BaseModel: ldapUser.BaseModel, Username: "renamed", DisplayName: ldapUser.DisplayName}, nil)
	require.ErrorIs(t, err, userInternal.ErrLdapManaged)
	_, err = userSvc.UpdateUser(ctx, &userInternal.User{BaseModel: ldapUser.BaseModel, Username: "alice", DisplayName: new("Someone")}, nil)
	require.ErrorIs(t, err, userInternal.ErrLdapManaged)
	_, err = userSvc.UpdateUser(ctx, &userInternal.User{BaseModel: ldapUser.BaseModel, Username: "alice", DisplayName: ldapUser.DisplayName, Email: new("a@example.com")}, nil)
	require.ErrorIs(t, err, userInternal.ErrLdapManaged)
	updated, err := userSvc.UpdateUser(ctx, &userInternal.User{BaseModel: ldapUser.BaseModel, Username: "alice", DisplayName: ldapUser.DisplayName, Locale: new("de")}, nil)
	require.NoError(t, err)
	require.Equal(t, "de", kit.FromPtr(updated.Locale))
	_, err = userSvc.SetPasswordAndRevokeSessionsExcept(ctx, &userInternal.User{BaseModel: ldapUser.BaseModel}, "Sup3r-secret!", "", nil)
	require.ErrorIs(t, err, userInternal.ErrLdapManaged)
	require.ErrorIs(t, userSvc.DeleteUser(ctx, ldapUser.ID, nil), userInternal.ErrLdapUserNotDisabled)

	setLdapEnabled(false)
	_, err = userSvc.UpdateUser(ctx, &userInternal.User{BaseModel: ldapUser.BaseModel, Username: "renamed", DisplayName: ldapUser.DisplayName}, nil)
	require.NoError(t, err)

	setLdapEnabled(true)
	require.NoError(t, db.Model(&userInternal.User{}).Where("id = ?", ldapUser.ID).Update("disabled", true).Error)
	require.NoError(t, userSvc.DeleteUser(ctx, ldapUser.ID, nil))
}

func TestUpdateProfileMergesTableAndSplitPreferencesAndInvalidatesCache(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)
	roleSvc := roleInternal.NewRoleService(db)
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	settingsSvc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, settingsSvc.Stop(context.WithoutCancel(t.Context())))
	})
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		SettingsService:      settingsSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userSvc.Stop)

	u := createTestUser(t, userSvc, "prefs-user-1", "alice")

	// Prime the cache before updating.
	cached, err := userSvc.GetUser(ctx, u.ID)
	require.NoError(t, err)
	require.Nil(t, cached.Preferences.TablePreferences)

	_, err = userSvc.UpdateProfile(ctx, u.ID, userInternal.ProfileUpdate{
		Preferences: &types.UserPreferences{
			TablePreferences: new(map[string]types.TablePreferences{
				"containers": {Limit: new(25)},
			}),
			SplitPaneSizes: new(map[string]int{
				"pane-a": 240,
			}),
		},
	})
	require.NoError(t, err)

	// A second browser sends only its changed entry; existing entries must survive.
	_, err = userSvc.UpdateProfile(ctx, u.ID, userInternal.ProfileUpdate{
		Preferences: &types.UserPreferences{
			TablePreferences: new(map[string]types.TablePreferences{
				"images": {Limit: new(50)},
			}),
			SplitPaneSizes: new(map[string]int{
				"pane-b": 360,
			}),
		},
	})
	require.NoError(t, err)

	reloaded, err := userSvc.GetUser(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, map[string]types.TablePreferences{
		"containers": {Limit: new(25)},
		"images":     {Limit: new(50)},
	}, kit.FromPtr(reloaded.Preferences.TablePreferences))
	require.Equal(t, map[string]int{
		"pane-a": 240,
		"pane-b": 360,
	}, kit.FromPtr(reloaded.Preferences.SplitPaneSizes))
}

func TestUpdateProfilePrunesLegacySwarmStackTableKeysAndEnforcesByteCap(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)
	roleSvc := roleInternal.NewRoleService(db)
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	settingsSvc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, settingsSvc.Stop(context.WithoutCancel(t.Context())))
	})
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		SettingsService:      settingsSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userSvc.Stop)

	u := createTestUser(t, userSvc, "prefs-stuck-user", "bob")

	// Seed a user already at the 200-key cap due to legacy per-stack keys.
	seeded := make(map[string]types.TablePreferences, 200)
	seeded["arcane-container-table"] = types.TablePreferences{Limit: new(25)}
	for i := range 100 {
		seeded[fmt.Sprintf("arcane-swarm-stack-services-table-stack-%d", i)] = types.TablePreferences{Limit: new(20)}
	}
	for i := range 99 {
		seeded[fmt.Sprintf("arcane-swarm-stack-tasks-table-stack-%d", i)] = types.TablePreferences{Limit: new(20)}
	}
	require.NoError(t, db.Model(&userInternal.User{}).Where("id = ?", u.ID).Select("preferences").Updates(&userInternal.User{
		Preferences: types.UserPreferences{
			TablePreferences: new(seeded),
		},
	}).Error)

	// Saving the fixed swarm-stack keys succeeds and prunes stale dynamic keys from DB and patch.
	_, err = userSvc.UpdateProfile(ctx, u.ID, userInternal.ProfileUpdate{
		Preferences: &types.UserPreferences{
			TablePreferences: new(map[string]types.TablePreferences{
				"arcane-swarm-stack-services-table":     {Limit: new(50)},
				"arcane-swarm-stack-tasks-table":        {Limit: new(30)},
				"arcane-swarm-stack-services-table-old": {Limit: new(10)},
			}),
		},
	})
	require.NoError(t, err)

	reloaded, err := userSvc.GetUser(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, map[string]types.TablePreferences{
		"arcane-container-table":            {Limit: new(25)},
		"arcane-swarm-stack-services-table": {Limit: new(50)},
		"arcane-swarm-stack-tasks-table":    {Limit: new(30)},
	}, kit.FromPtr(reloaded.Preferences.TablePreferences))

	// First large payload fits under the serialized preferences byte cap.
	chunk := strings.Repeat("a", 150<<10)
	_, err = userSvc.UpdateProfile(ctx, u.ID, userInternal.ProfileUpdate{
		Preferences: &types.UserPreferences{
			TablePreferences: new(map[string]types.TablePreferences{
				"arcane-container-table": {Search: chunk},
			}),
		},
	})
	require.NoError(t, err)

	// Second payload pushes the merged preferences over the byte cap and is rejected.
	_, err = userSvc.UpdateProfile(ctx, u.ID, userInternal.ProfileUpdate{
		Preferences: &types.UserPreferences{
			TablePreferences: new(map[string]types.TablePreferences{
				"arcane-image-table": {Filters: map[string]any{"query": chunk}},
			}),
		},
	})
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "preferences", fieldErr.Field)

	afterReject, err := userSvc.GetUser(ctx, u.ID)
	require.NoError(t, err)
	require.NotContains(t, kit.FromPtr(afterReject.Preferences.TablePreferences), "arcane-image-table")
	require.Equal(t, chunk, kit.FromPtr(afterReject.Preferences.TablePreferences)["arcane-container-table"].Search)
}

func TestAttachOidcSubjectTransactional_RefusesDisabledUser(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleInternal.NewRoleService(db),
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userSvc.Stop)

	u := createTestUser(t, userSvc, "u-disabled-oidc", "alice")
	require.NoError(t, db.Model(&userInternal.User{}).Where("id = ?", u.ID).Update("disabled", true).Error)

	called := false
	got, err := userSvc.AttachOidcSubjectTransactional(ctx, u.ID, "oidc-sub-1", func(target *userInternal.User) {
		called = true
		target.DisplayName = new("Changed")
	})
	require.Nil(t, got)
	require.ErrorIs(t, err, common.ErrUserDisabled)
	require.False(t, called)

	var reloaded userInternal.User
	require.NoError(t, db.Where("id = ?", u.ID).First(&reloaded).Error)
	require.Nil(t, reloaded.OidcSubjectId)
	require.NotEqual(t, "Changed", kit.FromPtr(reloaded.DisplayName))
}

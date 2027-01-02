package user

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
	"uuid"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

const (
	maxCustomThemes                     = 20
	maxTerminalChoices                  = 1000
	maxTablePreferences                 = 200
	maxTablePreferenceKeyLen            = 128
	maxUserPreferencesBytes             = 256 << 10
	maxBoolPreferenceEntries            = 1000
	maxSplitPaneSizes                   = 100
	maxSplitPaneWidth                   = 10000
	dashboardColumns                    = 12
	maxDashboardWidgets                 = 50
	maxDashboardWidgetTitle             = 80
	maxDashboardWidgetText              = 256
	maxDashboardWidgetLimit             = 50
	maxDashboardEnvironments            = 50
	maxDashboardFilters                 = 20
	maxDashboardFilterKey               = 64
	legacySwarmStackServicesTablePrefix = "arcane-swarm-stack-services-table-"
	legacySwarmStackTasksTablePrefix    = "arcane-swarm-stack-tasks-table-"
)

var (
	dashboardWidgetSizes = map[string]struct {
		minW, minH, maxH int
		multi            bool
	}{
		"healthy":          {minW: 2, minH: 2, maxH: 4},
		"attentionCount":   {minW: 2, minH: 2, maxH: 4},
		"updates":          {minW: 2, minH: 2, maxH: 4},
		"risk":             {minW: 2, minH: 2, maxH: 4},
		"reclaimableTotal": {minW: 2, minH: 2, maxH: 4},
		"environments":     {minW: 6, minH: 3, maxH: 12},
		"attention":        {minW: 4, minH: 4, maxH: 12},
		"activity":         {minW: 4, minH: 4, maxH: 12},
		"jobs":             {minW: 3, minH: 3, maxH: 12},
		"reclaimable":      {minW: 3, minH: 3, maxH: 12},
		"memory":           {minW: 3, minH: 3, maxH: 12},
		"network":          {minW: 3, minH: 3, maxH: 12},
		"resourceQuery":    {minW: 2, minH: 2, maxH: 12, multi: true},
		"resource":         {minW: 3, minH: 2, maxH: 6, multi: true},
		"containerStats":   {minW: 4, minH: 5, maxH: 12, multi: true},
		"containerLogs":    {minW: 4, minH: 4, maxH: 12, multi: true},
		"environment":      {minW: 3, minH: 3, maxH: 6, multi: true},
		"plugin":           {minW: 3, minH: 3, maxH: 12, multi: true},
	}
	dashboardResourceKinds = []string{"containers", "projects", "images", "volumes", "networks"}
)

func CurrentUserFromContext(ctx context.Context) (*database.User, bool) {
	u, ok := ctx.Value(types.CurrentUserContextKey{}).(*database.User)
	return u, ok
}

func validateTerminalChoices(field string, choices map[string]string) error {
	if len(choices) > maxTerminalChoices {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: field,
			Err:   fmt.Errorf("at most %d saved terminal choices are allowed", maxTerminalChoices),
		})
	}
	for key, value := range choices {
		if key == "" || len(key) > 512 || value == "" || len(value) > 255 {
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: field,
				Err:   fmt.Errorf("invalid saved terminal choice %q", key),
			})
		}
	}
	return nil
}

func validateTablePreferences(tables map[string]types.TablePreferences) error {
	if len(tables) > maxTablePreferences {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: "tablePreferences",
			Err:   fmt.Errorf("at most %d saved table preferences are allowed", maxTablePreferences),
		})
	}
	for key, pref := range tables {
		if key == "" || len(key) > maxTablePreferenceKeyLen {
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: "tablePreferences",
				Err:   fmt.Errorf("invalid table preference key %q", key),
			})
		}
		if pref.ViewMode != "" && pref.ViewMode != "list" && pref.ViewMode != "grid" {
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: "tablePreferences",
				Err:   fmt.Errorf("invalid viewMode %q for table %q", pref.ViewMode, key),
			})
		}
		if pref.Sort != nil && (pref.Sort.Column == "" || (pref.Sort.Direction != "asc" && pref.Sort.Direction != "desc")) {
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: "tablePreferences",
				Err:   fmt.Errorf("invalid sort preference for table %q", key),
			})
		}
	}
	return nil
}

func isLegacySwarmStackTableKey(key string) bool {
	return strings.HasPrefix(key, legacySwarmStackServicesTablePrefix) ||
		strings.HasPrefix(key, legacySwarmStackTasksTablePrefix)
}

//nolint:gocritic // pointer distinguishes omitted patch field from empty map
func mergeTablePreferences(base, patch *map[string]types.TablePreferences) *map[string]types.TablePreferences {
	if patch == nil {
		hasLegacy := false
		for key := range kit.FromPtr(base) {
			if isLegacySwarmStackTableKey(key) {
				hasLegacy = true
				break
			}
		}
		if !hasLegacy {
			return base
		}
		patch = new(map[string]types.TablePreferences{})
	}
	merged := mergeMapPtr(base, patch)
	maps.DeleteFunc(*merged, func(key string, _ types.TablePreferences) bool {
		return isLegacySwarmStackTableKey(key)
	})
	return merged
}

//nolint:gocritic // pointer distinguishes omitted patch field from empty map
func mergeMapPtr[K comparable, V any](base, patch *map[K]V) *map[K]V {
	if patch == nil {
		return base
	}
	combined := make(map[K]V, len(kit.FromPtr(base))+len(*patch))
	maps.Copy(combined, kit.FromPtr(base))
	maps.Copy(combined, *patch)
	return &combined
}

func mergeUserPreferences(base, patch types.UserPreferences) types.UserPreferences {
	return types.UserPreferences{ //exhaustruct:enforce
		ThemeMode:                   cmp.Or(patch.ThemeMode, base.ThemeMode),
		ApplicationTheme:            cmp.Or(patch.ApplicationTheme, base.ApplicationTheme),
		AccentColor:                 cmp.Or(patch.AccentColor, base.AccentColor),
		IconCatalog:                 cmp.Or(patch.IconCatalog, base.IconCatalog),
		OledMode:                    cmp.Or(patch.OledMode, base.OledMode),
		GlassEffectsEnabled:         cmp.Or(patch.GlassEffectsEnabled, base.GlassEffectsEnabled),
		AnimationsEnabled:           cmp.Or(patch.AnimationsEnabled, base.AnimationsEnabled),
		KeyboardShortcutsEnabled:    cmp.Or(patch.KeyboardShortcutsEnabled, base.KeyboardShortcutsEnabled),
		MobileNavigationShowLabels:  cmp.Or(patch.MobileNavigationShowLabels, base.MobileNavigationShowLabels),
		DefaultLandingPage:          cmp.Or(patch.DefaultLandingPage, base.DefaultLandingPage),
		DefaultShell:                cmp.Or(patch.DefaultShell, base.DefaultShell),
		DefaultProjectEditorLayout:  cmp.Or(patch.DefaultProjectEditorLayout, base.DefaultProjectEditorLayout),
		EditorTabWidth:              cmp.Or(patch.EditorTabWidth, base.EditorTabWidth),
		ToastPosition:               cmp.Or(patch.ToastPosition, base.ToastPosition),
		EnvironmentColors:           cmp.Or(patch.EnvironmentColors, base.EnvironmentColors),
		TerminalShells:              cmp.Or(patch.TerminalShells, base.TerminalShells),
		TerminalUsers:               cmp.Or(patch.TerminalUsers, base.TerminalUsers),
		EnvironmentLabelStyle:       cmp.Or(patch.EnvironmentLabelStyle, base.EnvironmentLabelStyle),
		DashboardLayout:             cmp.Or(patch.DashboardLayout, base.DashboardLayout),
		CustomThemes:                cmp.Or(patch.CustomThemes, base.CustomThemes),
		InterfaceFont:               cmp.Or(patch.InterfaceFont, base.InterfaceFont),
		MonospaceFont:               cmp.Or(patch.MonospaceFont, base.MonospaceFont),
		CodeFont:                    cmp.Or(patch.CodeFont, base.CodeFont),
		Backdrop:                    cmp.Or(patch.Backdrop, base.Backdrop),
		BackdropDim:                 cmp.Or(patch.BackdropDim, base.BackdropDim),
		BackdropBlur:                cmp.Or(patch.BackdropBlur, base.BackdropBlur),
		TablePreferences:            mergeTablePreferences(base.TablePreferences, patch.TablePreferences),
		TableWrapText:               cmp.Or(patch.TableWrapText, base.TableWrapText),
		RowActionsStyle:             cmp.Or(patch.RowActionsStyle, base.RowActionsStyle),
		ContainerGroupsCollapsed:    cmp.Or(patch.ContainerGroupsCollapsed, base.ContainerGroupsCollapsed),
		MobileGroupsExpanded:        cmp.Or(patch.MobileGroupsExpanded, base.MobileGroupsExpanded),
		LogPreferences:              cmp.Or(patch.LogPreferences, base.LogPreferences),
		DeployOptions:               cmp.Or(patch.DeployOptions, base.DeployOptions),
		DashboardEnvironmentsView:   cmp.Or(patch.DashboardEnvironmentsView, base.DashboardEnvironmentsView),
		SidebarPinned:               cmp.Or(patch.SidebarPinned, base.SidebarPinned),
		MobileNavigationPinnedItems: cmp.Or(patch.MobileNavigationPinnedItems, base.MobileNavigationPinnedItems),
		ActivityCompletionToasts:    cmp.Or(patch.ActivityCompletionToasts, base.ActivityCompletionToasts),
		ActivityCenterLayout:        cmp.Or(patch.ActivityCenterLayout, base.ActivityCenterLayout),
		UpdateAllLayout:             cmp.Or(patch.UpdateAllLayout, base.UpdateAllLayout),
		TopologyDefaultNetworks:     cmp.Or(patch.TopologyDefaultNetworks, base.TopologyDefaultNetworks),
		SplitPaneSizes:              mergeMapPtr(base.SplitPaneSizes, patch.SplitPaneSizes),
		SidebarLayout:               cmp.Or(patch.SidebarLayout, base.SidebarLayout),
	}
}

func validateUserPreferences(prefs *types.UserPreferences) error {
	if err := validateCustomThemes(kit.FromPtr(prefs.CustomThemes)); err != nil {
		return err
	}
	if err := validateTerminalChoices("terminalShells", kit.FromPtr(prefs.TerminalShells)); err != nil {
		return err
	}
	if err := validateTerminalChoices("terminalUsers", kit.FromPtr(prefs.TerminalUsers)); err != nil {
		return err
	}
	if err := validateTablePreferences(kit.FromPtr(prefs.TablePreferences)); err != nil {
		return err
	}
	if err := validateBoolPreferenceMap("containerGroupsCollapsed", kit.FromPtr(prefs.ContainerGroupsCollapsed)); err != nil {
		return err
	}
	if err := validateBoolPreferenceMap("mobileGroupsExpanded", kit.FromPtr(prefs.MobileGroupsExpanded)); err != nil {
		return err
	}
	if err := validateBoolPreferenceMap("topologyDefaultNetworks", kit.FromPtr(prefs.TopologyDefaultNetworks)); err != nil {
		return err
	}
	if err := validateSplitPaneSizes(kit.FromPtr(prefs.SplitPaneSizes)); err != nil {
		return err
	}
	if layout := prefs.DashboardLayout; layout != nil {
		prefs.DashboardLayout = new(normalizeDashboardLayout(*layout))
	}
	encoded, err := json.Marshal(prefs)
	if err != nil {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: "preferences",
			Err:   fmt.Errorf("invalid preferences payload: %w", err),
		})
	}
	if len(encoded) > maxUserPreferencesBytes {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: "preferences",
			Err:   fmt.Errorf("preferences must be %d bytes or smaller", maxUserPreferencesBytes),
		})
	}
	return nil
}

func cloneUser(u database.User) database.User {
	return database.User{ //exhaustruct:enforce
		Preferences:              deepCopyValue(reflect.ValueOf(u.Preferences)).Interface().(database.UserPreferences),
		ID:                       u.ID,
		CreatedAt:                u.CreatedAt,
		UpdatedAt:                u.UpdatedAt,
		Roles:                    u.Roles,
		DisplayName:              u.DisplayName,
		Email:                    u.Email,
		OidcSubjectID:            u.OidcSubjectID,
		LastLogin:                u.LastLogin,
		Locale:                   u.Locale,
		FontSize:                 u.FontSize,
		OidcAccessToken:          u.OidcAccessToken,
		OidcRefreshToken:         u.OidcRefreshToken,
		OidcAccessTokenExpiresAt: u.OidcAccessTokenExpiresAt,
		BackdropHash:             u.BackdropHash,
		LdapID:                   u.LdapID,
		ScimExternalID:           u.ScimExternalID,
		ScimEmailType:            u.ScimEmailType,
		ScimGivenName:            u.ScimGivenName,
		ScimFamilyName:           u.ScimFamilyName,
		Username:                 u.Username,
		PasswordHash:             u.PasswordHash,
		TimeFormat:               u.TimeFormat,
		RequiresPasswordChange:   u.RequiresPasswordChange,
		IsServiceAccount:         u.IsServiceAccount,
		PasskeyMfaEnabled:        u.PasskeyMfaEnabled,
		HasAvatar:                u.HasAvatar,
		Disabled:                 u.Disabled,
	}
}

func deepCopyValue(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		n := reflect.New(v.Type().Elem())
		n.Elem().Set(deepCopyValue(v.Elem()))
		return n
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		m := reflect.MakeMapWithSize(v.Type(), v.Len())
		iter := v.MapRange()
		for iter.Next() {
			m.SetMapIndex(deepCopyValue(iter.Key()), deepCopyValue(iter.Value()))
		}
		return m
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		s := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := range v.Len() {
			s.Index(i).Set(deepCopyValue(v.Index(i)))
		}
		return s
	case reflect.Array:
		a := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			a.Index(i).Set(deepCopyValue(v.Index(i)))
		}
		return a
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		n := reflect.New(v.Type()).Elem()
		n.Set(deepCopyValue(v.Elem()))
		return n
	case reflect.Struct:
		n := reflect.New(v.Type()).Elem()
		n.Set(v)
		for i := range v.NumField() {
			if f := n.Field(i); f.CanSet() {
				f.Set(deepCopyValue(v.Field(i)))
			}
		}
		return n
	default:
		return v
	}
}

func validateBoolPreferenceMap(field string, values map[string]bool) error {
	if len(values) > maxBoolPreferenceEntries {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: field,
			Err:   fmt.Errorf("at most %d entries are allowed", maxBoolPreferenceEntries),
		})
	}
	for key := range values {
		if key == "" || len(key) > 256 {
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: field,
				Err:   fmt.Errorf("invalid preference key %q", key),
			})
		}
	}
	return nil
}

func validateSplitPaneSizes(sizes map[string]int) error {
	if len(sizes) > maxSplitPaneSizes {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: "splitPaneSizes",
			Err:   fmt.Errorf("at most %d saved split pane sizes are allowed", maxSplitPaneSizes),
		})
	}
	for key, size := range sizes {
		if key == "" || len(key) > 128 || size < 0 || size > maxSplitPaneWidth {
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: "splitPaneSizes",
				Err:   fmt.Errorf("invalid split pane size for %q", key),
			})
		}
	}
	return nil
}

func validateCustomThemes(themes []types.CustomTheme) error {
	if len(themes) > maxCustomThemes {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: "customThemes",
			Err:   fmt.Errorf("at most %d custom themes are allowed", maxCustomThemes),
		})
	}
	for i, theme := range themes {
		name := strings.TrimSpace(theme.Name)
		switch {
		case !strings.HasPrefix(theme.ID, "custom-") || len(theme.ID) > 48 || strings.Trim(theme.ID, "abcdefghijklmnopqrstuvwxyz0123456789-") != "":
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: "customThemes",
				Err:   fmt.Errorf("custom theme %q: id must start with custom- and use at most 48 lowercase letters, digits, or hyphens", theme.ID),
			})
		case slices.ContainsFunc(themes[:i], func(other types.CustomTheme) bool {
			return other.ID == theme.ID
		}):
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: "customThemes",
				Err:   fmt.Errorf("custom theme %q: id is used more than once", theme.ID),
			})
		case name == "" || utf8.RuneCountInString(name) > 48:
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: "customThemes",
				Err:   fmt.Errorf("custom theme %q: name must be 1 to 48 characters", theme.ID),
			})
		}
		for _, mode := range []struct {
			name    string
			palette types.ThemePalette
		}{
			{name: "light", palette: theme.Light},
			{name: "dark", palette: theme.Dark},
		} {
			values := reflect.ValueOf(mode.palette)
			for j := range values.NumField() {
				if !types.SafeThemeColor.MatchString(values.Field(j).String()) {
					return common.Classify(common.ErrValidation, &types.FieldError{
						Field: "customThemes",
						Err:   fmt.Errorf("custom theme %q: %s token %q is not a valid color", theme.ID, mode.name, values.Type().Field(j).Tag.Get("json")),
					})
				}
			}
		}
	}
	return nil
}

func normalizeDashboardLayout(layout []types.DashboardWidgetLayout) []types.DashboardWidgetLayout {
	widgets := make([]types.DashboardWidgetLayout, 0, min(len(layout), maxDashboardWidgets))
	for _, widget := range layout {
		if len(widgets) == maxDashboardWidgets {
			break
		}
		widgetType := cmp.Or(widget.Type, widget.ID)
		sizes, known := dashboardWidgetSizes[widgetType]
		id := kit.Ternary(sizes.multi, cmp.Or(widget.ID, uuid.New().String()), widget.ID)
		duplicate := slices.ContainsFunc(widgets, func(existing types.DashboardWidgetLayout) bool {
			return existing.ID == id
		})
		if !known || id == "" || duplicate || (!sizes.multi && id != widgetType) {
			continue
		}
		width := min(max(widget.W, sizes.minW), dashboardColumns)
		widgets = append(widgets, types.DashboardWidgetLayout{
			ID:     id,
			Type:   widgetType,
			Title:  truncateRunes(strings.TrimSpace(widget.Title), maxDashboardWidgetTitle),
			X:      min(max(widget.X, 0), dashboardColumns-width),
			Y:      max(widget.Y, 0),
			W:      width,
			H:      min(max(widget.H, sizes.minH), sizes.maxH),
			Hidden: widget.Hidden,
			Config: kit.Ternary(sizes.multi, sanitizeDashboardWidgetConfig(widget.Config), nil),
		})
	}
	return widgets
}

func sanitizeDashboardWidgetConfig(config *types.DashboardWidgetConfig) *types.DashboardWidgetConfig {
	if config == nil {
		return nil
	}
	environmentIDs := kit.Unique(kit.TrimNonEmpty(config.EnvironmentIDs))
	filters := make(map[string]string, min(len(config.Filters), maxDashboardFilters))
	for _, key := range slices.Sorted(maps.Keys(config.Filters)) {
		name := truncateRunes(strings.TrimSpace(key), maxDashboardFilterKey)
		if name == "" {
			continue
		}
		if len(filters) == maxDashboardFilters {
			break
		}
		filters[name] = truncateRunes(config.Filters[key], maxDashboardWidgetText)
	}
	return &types.DashboardWidgetConfig{
		EnvironmentIDs: environmentIDs[:min(len(environmentIDs), maxDashboardEnvironments)],
		ResourceKind:   kit.Ternary(slices.Contains(dashboardResourceKinds, config.ResourceKind), config.ResourceKind, ""),
		ResourceID:     truncateRunes(strings.TrimSpace(config.ResourceID), maxDashboardWidgetText),
		Search:         truncateRunes(config.Search, maxDashboardWidgetText),
		Filters:        filters,
		Display:        kit.Ternary(config.Display == "list", "list", "count"),
		Limit:          min(max(cmp.Or(config.Limit, 5), 1), maxDashboardWidgetLimit),
	}
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	return string(runes[:min(len(runes), limit)])
}

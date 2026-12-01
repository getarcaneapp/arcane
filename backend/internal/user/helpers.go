package user

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
	"uuid"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3"
)

const (
	maxCustomThemes          = 20
	maxTerminalChoices       = 1000
	maxTablePreferences      = 200
	maxBoolPreferenceEntries = 1000
	maxSplitPaneSizes        = 100
	maxSplitPaneWidth        = 10000
	dashboardColumns         = 12
	maxDashboardWidgets      = 50
	maxDashboardWidgetTitle  = 80
	maxDashboardWidgetText   = 256
	maxDashboardWidgetLimit  = 50
	maxDashboardEnvironments = 50
	maxDashboardFilters      = 20
	maxDashboardFilterKey    = 64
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
		"resourceQuery":    {minW: 2, minH: 2, maxH: 12, multi: true},
		"resource":         {minW: 3, minH: 2, maxH: 6, multi: true},
		"containerStats":   {minW: 4, minH: 5, maxH: 12, multi: true},
		"containerLogs":    {minW: 4, minH: 4, maxH: 12, multi: true},
		"environment":      {minW: 3, minH: 3, maxH: 6, multi: true},
	}
	dashboardResourceKinds = []string{"containers", "projects", "images", "volumes", "networks"}
)

func CurrentUserFromContext(ctx context.Context) (*User, bool) {
	u, ok := ctx.Value(types.CurrentUserContextKey{}).(*User)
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
		if key == "" || len(key) > 128 {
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

func mergeUserPreferences(base, patch types.UserPreferences) types.UserPreferences {
	merged := base
	dstValue := reflect.ValueOf(&merged).Elem()
	srcValue := reflect.ValueOf(patch)
	for i := range srcValue.NumField() {
		field := srcValue.Field(i)
		if field.Kind() != reflect.Pointer || field.IsNil() {
			continue
		}
		switch srcValue.Type().Field(i).Name {
		case "TablePreferences":
			combined := make(map[string]types.TablePreferences, len(kit.FromPtr(base.TablePreferences))+len(*patch.TablePreferences))
			maps.Copy(combined, kit.FromPtr(base.TablePreferences))
			maps.Copy(combined, *patch.TablePreferences)
			dstValue.Field(i).Set(reflect.ValueOf(&combined))
		case "SplitPaneSizes":
			combined := make(map[string]int, len(kit.FromPtr(base.SplitPaneSizes))+len(*patch.SplitPaneSizes))
			maps.Copy(combined, kit.FromPtr(base.SplitPaneSizes))
			maps.Copy(combined, *patch.SplitPaneSizes)
			dstValue.Field(i).Set(reflect.ValueOf(&combined))
		default:
			dstValue.Field(i).Set(field)
		}
	}
	return merged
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
	return nil
}

func cloneUser(u User) User {
	return User{ //exhaustruct:enforce
		Preferences:              deepCopyValue(reflect.ValueOf(u.Preferences)).Interface().(types.UserPreferences),
		BaseModel:                u.BaseModel,
		DisplayName:              u.DisplayName,
		Email:                    u.Email,
		OidcSubjectId:            u.OidcSubjectId,
		LastLogin:                u.LastLogin,
		Locale:                   u.Locale,
		FontSize:                 u.FontSize,
		OidcAccessToken:          u.OidcAccessToken,
		OidcRefreshToken:         u.OidcRefreshToken,
		OidcAccessTokenExpiresAt: u.OidcAccessTokenExpiresAt,
		BackdropHash:             u.BackdropHash,
		LdapID:                   u.LdapID,
		Username:                 u.Username,
		PasswordHash:             u.PasswordHash,
		TimeFormat:               u.TimeFormat,
		RequiresPasswordChange:   u.RequiresPasswordChange,
		IsServiceAccount:         u.IsServiceAccount,
		PasskeyMFAEnabled:        u.PasskeyMFAEnabled,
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

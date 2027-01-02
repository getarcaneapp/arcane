package types

type (
	TimeFormat string

	UserPreferences struct {
		ThemeMode                  *string `json:"themeMode,omitempty" enum:"light,dark,system" doc:"Light/dark mode preference"`
		ApplicationTheme           *string `json:"applicationTheme,omitempty" pattern:"^[a-z0-9-]{1,48}$" doc:"Theme preset or custom theme ID"`
		AccentColor                *string `json:"accentColor,omitempty" doc:"Primary accent color, or 'default'"`
		IconCatalog                *string `json:"iconCatalog,omitempty" enum:"selfhst,dashboard-icons" doc:"Catalog used to resolve project and container icon slugs"`
		OledMode                   *bool   `json:"oledMode,omitempty" doc:"Use true-black backgrounds in dark mode"`
		GlassEffectsEnabled        *bool   `json:"glassEffectsEnabled,omitempty" doc:"Apply blur and glass effects to UI surfaces"`
		AnimationsEnabled          *bool   `json:"animationsEnabled,omitempty" doc:"Enable decorative interface animations"`
		KeyboardShortcutsEnabled   *bool   `json:"keyboardShortcutsEnabled,omitempty" doc:"Enable keyboard shortcuts and shortcut hints"`
		MobileNavigationShowLabels *bool   `json:"mobileNavigationShowLabels,omitempty" doc:"Show text labels in mobile navigation"`
		DefaultLandingPage         *string `json:"defaultLandingPage,omitempty" doc:"Route opened after signing in"`
		DefaultShell               *string `json:"defaultShell,omitempty" maxLength:"255" doc:"Shell opened in container terminals: a path, 'auto', or empty for the environment default"`
		DefaultProjectEditorLayout *string `json:"defaultProjectEditorLayout,omitempty" enum:"auto,classic,tree" doc:"Initial layout of the project editor; auto keeps workspace detection"`
		EditorTabWidth             *int    `json:"editorTabWidth,omitempty" enum:"2,4,8" doc:"Spaces per indentation level in code editors and when formatting documents"`
		ToastPosition              *string `json:"toastPosition,omitempty" enum:"auto,top-left,top-right,top-center,bottom-left,bottom-right,bottom-center" doc:"Toast notification position"`
		// A pointer so the merge-only preferences update replaces the whole map.
		EnvironmentColors     *map[string]string       `json:"environmentColors,omitempty" doc:"Environment label color by environment ID"`
		TerminalShells        *map[string]string       `json:"terminalShells,omitempty" doc:"Shell last used in a container terminal, by environment and compose service or container name"`
		TerminalUsers         *map[string]string       `json:"terminalUsers,omitempty" doc:"User last used in a container terminal, by environment and compose service or container name"`
		EnvironmentLabelStyle *string                  `json:"environmentLabelStyle,omitempty" enum:"name,dot" doc:"How resource lists label environments"`
		DashboardLayout       *[]DashboardWidgetLayout `json:"dashboardLayout,omitempty" doc:"Dashboard widgets with their grid position, size, and visibility"`
		CustomThemes          *[]CustomTheme           `json:"customThemes,omitempty" maxItems:"20" doc:"Imported custom color themes"`
		InterfaceFont         *string                  `json:"interfaceFont,omitempty" maxLength:"128" pattern:"^[\\p{L}\\p{N} _'\",-]*$" doc:"Font family list for interface text; empty uses the default"`
		MonospaceFont         *string                  `json:"monospaceFont,omitempty" maxLength:"128" pattern:"^[\\p{L}\\p{N} _'\",-]*$" doc:"Font family list for monospace text; empty uses the default"`
		CodeFont              *string                  `json:"codeFont,omitempty" maxLength:"128" pattern:"^[\\p{L}\\p{N} _'\",-]*$" doc:"Font family list for code blocks; empty uses the default"`
		Backdrop              *string                  `json:"backdrop,omitempty" pattern:"^[a-z0-9-]{1,32}$" doc:"Background image: a preset ID, 'custom' (uploaded image), or 'none'"`
		BackdropDim           *int                     `json:"backdropDim,omitempty" minimum:"0" maximum:"80" doc:"Percent the background image is darkened in dark mode"`
		BackdropBlur          *int                     `json:"backdropBlur,omitempty" minimum:"0" maximum:"100" doc:"Percent of the maximum blur applied to the background image; 0 shows it sharp"`
		// Map fields are pointers; tablePreferences and splitPaneSizes merge entries
		// in profile updates while other map fields replace the whole map.
		TablePreferences            *map[string]TablePreferences `json:"tablePreferences,omitempty" doc:"Per-table pagination, sorting, filtering, and column visibility preferences"`
		TableWrapText               *bool                        `json:"tableWrapText,omitempty" doc:"Wrap long cell text in tables"`
		RowActionsStyle             *string                      `json:"rowActionsStyle,omitempty" enum:"floating,compact,plain,edge" doc:"How the actions of a hovered table row look"`
		ContainerGroupsCollapsed    *map[string]bool             `json:"containerGroupsCollapsed,omitempty" doc:"Collapsed state for grouped container tables"`
		MobileGroupsExpanded        *map[string]bool             `json:"mobileGroupsExpanded,omitempty" doc:"Expanded state for grouped mobile cards"`
		LogPreferences              *LogPreferences              `json:"logPreferences,omitempty" doc:"Log viewer display and streaming preferences"`
		DeployOptions               *DeployOptionsPreferences    `json:"deployOptions,omitempty" doc:"Default project deployment options"`
		DashboardEnvironmentsView   *string                      `json:"dashboardEnvironmentsView,omitempty" enum:"auto,cards,table" doc:"How the dashboard environments panel is displayed"`
		SidebarPinned               *bool                        `json:"sidebarPinned,omitempty" doc:"Keep the desktop navigation sidebar expanded"`
		MobileNavigationPinnedItems *[]string                    `json:"mobileNavigationPinnedItems,omitempty" maxItems:"20" doc:"Pinned items in the mobile navigation bar"`
		ActivityCompletionToasts    *bool                        `json:"activityCompletionToasts,omitempty" doc:"Show toast notifications when background activities finish"`
		ActivityCenterLayout        *string                      `json:"activityCenterLayout,omitempty" enum:"tray,inspector" doc:"Display layout of the activity center"`
		UpdateAllLayout             *string                      `json:"updateAllLayout,omitempty" enum:"classic,list,log" doc:"Display layout of the dialog that updates all agents"`
		TopologyDefaultNetworks     *map[string]bool             `json:"topologyDefaultNetworks,omitempty" doc:"Visibility of default networks in the network topology diagram"`
		SplitPaneSizes              *map[string]int              `json:"splitPaneSizes,omitempty" doc:"Saved pixel widths of resizable split panes"`
		SidebarLayout               *SidebarLayout               `json:"sidebarLayout,omitempty" doc:"Order and visibility of navigation sidebar sections and items"`
	}

	SidebarLayout struct {
		Sections []SidebarSectionLayout `json:"sections" maxItems:"20" doc:"Sidebar sections in display order"`
		Hidden   []string               `json:"hidden" maxItems:"100" doc:"Routes hidden from the sidebar"`
	}

	SidebarSectionLayout struct {
		ID    string   `json:"id" maxLength:"64" doc:"Sidebar section identifier"`
		Items []string `json:"items" maxItems:"100" doc:"Routes in the section, in display order"`
	}

	TablePreferences struct {
		Limit            *int            `json:"limit,omitempty" doc:"Items per page (-1 for all)"`
		Sort             *TableSort      `json:"sort,omitempty" doc:"Active column sort"`
		Custom           map[string]any  `json:"custom,omitempty" doc:"Table-specific custom settings"`
		Filters          map[string]any  `json:"filters,omitempty" doc:"Active column filters keyed by column ID"`
		MobileVisibility map[string]bool `json:"mobileVisibility,omitempty" doc:"Mobile field visibility overrides"`
		Search           string          `json:"search,omitempty" doc:"Active search query"`
		ViewMode         string          `json:"viewMode,omitempty" enum:"list,grid" doc:"Display mode"`
		HiddenColumns    []string        `json:"hiddenColumns,omitempty" doc:"Hidden column IDs"`
		ShownColumns     []string        `json:"shownColumns,omitempty" doc:"Column IDs hidden by default that the user turned on"`
	}

	TableSort struct {
		Column    string `json:"column" doc:"Column ID"`
		Direction string `json:"direction" enum:"asc,desc" doc:"Sort direction"`
	}

	LogPreferences struct {
		AutoStart        *bool  `json:"autoStart,omitempty" doc:"Automatically start streaming logs when opening the viewer"`
		ParsedJSON       *bool  `json:"parsedJson,omitempty" doc:"Parse JSON log lines into structured fields"`
		ShowStreamLabels *bool  `json:"showStreamLabels,omitempty" doc:"Show stdout/stderr or service labels on log lines"`
		ShowTimestamps   *bool  `json:"showTimestamps,omitempty" doc:"Show timestamps on log lines"`
		TailLines        string `json:"tailLines,omitempty" maxLength:"16" doc:"Number of log lines to fetch, or 'all'"`
	}

	DeployOptionsPreferences struct {
		PullPolicy             string `json:"pullPolicy,omitempty" enum:"missing,always,never" doc:"Image pull policy used when deploying projects"`
		ForceRecreate          bool   `json:"forceRecreate,omitempty" doc:"Recreate containers even if their configuration has not changed"`
		RemoveOrphans          bool   `json:"removeOrphans,omitempty" doc:"Remove containers for services not defined in the Compose file"`
		UserOverrodePullPolicy bool   `json:"userOverrodePullPolicy,omitempty" doc:"Whether the user explicitly chose a pull policy instead of inheriting the environment default"`
	}

	CustomTheme struct {
		ID          string       `json:"id" doc:"Custom theme identifier, prefixed with custom-" example:"custom-solarized"`
		Name        string       `json:"name" doc:"Display name of the custom theme" example:"Solarized"`
		Description string       `json:"description,omitempty" doc:"Optional description of the custom theme"`
		Light       ThemePalette `json:"light" doc:"Color tokens used in light mode"`
		Dark        ThemePalette `json:"dark" doc:"Color tokens used in dark mode"`
	}

	DashboardWidgetLayout struct {
		Config *DashboardWidgetConfig `json:"config,omitempty" doc:"Configuration for custom widget types"`
		ID     string                 `json:"id" required:"false" doc:"Unique dashboard widget instance identifier; assigned by the server for new custom widgets"`
		Type   string                 `json:"type,omitempty" doc:"Dashboard widget type; defaults to the identifier for built-in widgets"`
		Title  string                 `json:"title,omitempty" doc:"Optional custom widget title"`
		X      int                    `json:"x" doc:"Column where the widget starts in the 12-column dashboard grid"`
		Y      int                    `json:"y" doc:"Row where the widget starts in the dashboard grid"`
		W      int                    `json:"w" doc:"Widget width in columns"`
		H      int                    `json:"h" doc:"Widget height in rows"`
		Hidden bool                   `json:"hidden,omitempty" doc:"Whether the widget is hidden"`
	}

	DashboardWidgetConfig struct {
		Filters        map[string]string `json:"filters,omitempty" doc:"Filters applied to the resource query, keyed by filter name"`
		ResourceKind   string            `json:"resourceKind,omitempty" enum:"containers,projects,images,volumes,networks" doc:"Kind of resource the widget shows"`
		ResourceID     string            `json:"resourceId,omitempty" doc:"Identifier of a single resource shown by the widget"`
		Search         string            `json:"search,omitempty" doc:"Search text applied to the resource query"`
		Display        string            `json:"display,omitempty" enum:"count,list" doc:"How the widget presents query results"`
		EnvironmentIDs []string          `json:"environmentIds,omitempty" doc:"Environments the widget reads from; empty means all environments the user can access"`
		Limit          int               `json:"limit,omitempty" doc:"Maximum number of resources listed by the widget"`
	}

	ThemePalette struct {
		Background               string `json:"background" required:"true"`
		Foreground               string `json:"foreground" required:"true"`
		Card                     string `json:"card" required:"true"`
		CardForeground           string `json:"card-foreground" required:"true"`
		Popover                  string `json:"popover" required:"true"`
		PopoverForeground        string `json:"popover-foreground" required:"true"`
		Primary                  string `json:"primary" required:"true"`
		PrimaryForeground        string `json:"primary-foreground" required:"true"`
		Secondary                string `json:"secondary" required:"true"`
		SecondaryForeground      string `json:"secondary-foreground" required:"true"`
		Muted                    string `json:"muted" required:"true"`
		MutedForeground          string `json:"muted-foreground" required:"true"`
		Accent                   string `json:"accent" required:"true"`
		AccentForeground         string `json:"accent-foreground" required:"true"`
		Border                   string `json:"border" required:"true"`
		Input                    string `json:"input" required:"true"`
		Ring                     string `json:"ring" required:"true"`
		Sidebar                  string `json:"sidebar" required:"true"`
		SidebarForeground        string `json:"sidebar-foreground" required:"true"`
		SidebarPrimary           string `json:"sidebar-primary" required:"true"`
		SidebarPrimaryForeground string `json:"sidebar-primary-foreground" required:"true"`
		SidebarAccent            string `json:"sidebar-accent" required:"true"`
		SidebarAccentForeground  string `json:"sidebar-accent-foreground" required:"true"`
		SidebarBorder            string `json:"sidebar-border" required:"true"`
		SidebarRing              string `json:"sidebar-ring" required:"true"`
		Surface                  string `json:"surface" required:"true"`
		GlassShadowColor         string `json:"glass-shadow-color" required:"true"`
		SyntaxComment            string `json:"syntax-comment" required:"true"`
		SyntaxKeyword            string `json:"syntax-keyword" required:"true"`
		SyntaxProperty           string `json:"syntax-property" required:"true"`
		SyntaxString             string `json:"syntax-string" required:"true"`
		SyntaxNumber             string `json:"syntax-number" required:"true"`
		SyntaxOperator           string `json:"syntax-operator" required:"true"`
	}

	RoleAssignmentSummary struct {
		RoleID        string  `json:"roleId" doc:"Role ID granted by this assignment"`
		RoleName      string  `json:"roleName,omitempty" doc:"Name of the role granted by this assignment"`
		EnvironmentID *string `json:"environmentId,omitempty" doc:"Environment ID this assignment is scoped to; omit for a global assignment"`
		ResourceType  *string `json:"resourceType,omitempty" enum:"project,container,volume,network,image,gitops" doc:"Optional resource kind this assignment is scoped to"`
		ResourceID    *string `json:"resourceId,omitempty" doc:"Optional resource identifier this assignment is scoped to"`
		Source        string  `json:"source" doc:"How the assignment was created" enum:"manual,oidc,ldap"`
	}

	ResourceGrant struct {
		Type        string   `json:"type" enum:"project,container,volume,network,image,gitops" doc:"Resource kind"`
		ID          string   `json:"id" doc:"Resource identifier"`
		Permissions []string `json:"permissions" doc:"Permissions granted on this resource"`
	}

	UserGroupSummary struct {
		ID              string                  `json:"id" doc:"ID of the group"`
		Name            string                  `json:"name" doc:"Display name of the group"`
		Source          string                  `json:"source" doc:"How the membership was created" enum:"manual,oidc,ldap,scim"`
		RoleAssignments []RoleAssignmentSummary `json:"roleAssignments" readOnly:"true" doc:"Role assignments every member inherits from the group"`
	}

	User struct {
		FontSize               *int                       `json:"fontSize,omitempty" minimum:"12" maximum:"20" doc:"Preferred root UI font size in px" example:"14"`
		DisplayName            *string                    `json:"displayName,omitempty" nullable:"true" maxLength:"255" doc:"Display name of the user" example:"John Doe" unorm:"nfc" trim:"true"`
		Email                  *string                    `json:"email,omitempty" nullable:"true" doc:"Email address of the user" example:"john@example.com"`
		AvatarURL              *string                    `json:"avatarUrl,omitempty" readOnly:"true" doc:"URL to the user's custom avatar image; omitted when using the default profile picture"`
		BackdropURL            *string                    `json:"backdropUrl,omitempty" readOnly:"true" doc:"URL to the user's uploaded background image; omitted when none is uploaded"`
		OidcSubjectId          *string                    `json:"oidcSubjectId,omitempty" readOnly:"true" doc:"OIDC subject identifier for SSO users"`
		LdapID                 *string                    `json:"ldapId,omitempty" readOnly:"true" doc:"LDAP unique identifier for users synced from a directory"`
		Locale                 *string                    `json:"locale,omitempty" nullable:"true" doc:"Locale preference of the user" example:"en-US"`
		LastLogin              *string                    `json:"lastLogin,omitempty" readOnly:"true" doc:"Date and time of the user's most recent sign-in; omitted when the user has never signed in"`
		PermissionsByEnv       map[string][]string        `json:"permissionsByEnv" readOnly:"true" doc:"Permissions by environment ID; 'global' applies to all environments and organization endpoints"`
		ResourcePermissions    map[string][]ResourceGrant `json:"resourcePermissionsByEnv,omitempty" readOnly:"true" doc:"Resource-scoped permissions grouped by environment ID"`
		Preferences            UserPreferences            `json:"preferences" required:"false" doc:"Personal display and UI preferences"`
		ID                     string                     `json:"id" readOnly:"true" doc:"Unique identifier of the user" example:"550e8400-e29b-41d4-a716-446655440000"`
		Username               string                     `json:"username" required:"false" minLength:"1" maxLength:"255" pattern:"^[^@]+$" patternDescription:"No @ character" doc:"Username (no @)"`
		Password               string                     `json:"password,omitempty" writeOnly:"true" minLength:"8" doc:"Password of the user; never returned"`
		TimeFormat             TimeFormat                 `json:"timeFormat" required:"false" enum:"auto,12h,24h" doc:"Preferred time display format" example:"auto"`
		CreatedAt              string                     `json:"createdAt,omitempty" readOnly:"true" doc:"Date and time when the user was created"`
		UpdatedAt              string                     `json:"updatedAt,omitempty" readOnly:"true" doc:"Date and time when the user was last updated"`
		RoleAssignments        []RoleAssignmentSummary    `json:"roleAssignments" readOnly:"true" doc:"Role assignments held by the user"`
		Groups                 []UserGroupSummary         `json:"groups,omitempty" readOnly:"true" doc:"Groups this user belongs to"`
		IsGlobalAdmin          bool                       `json:"isGlobalAdmin" readOnly:"true" doc:"Whether the user effectively holds global administrator access"`
		CanDelete              bool                       `json:"canDelete" readOnly:"true" doc:"Whether the user can currently be deleted"`
		RequiresPasswordChange bool                       `json:"requiresPasswordChange" readOnly:"true" doc:"Whether the user must change their password"`
		Disabled               bool                       `json:"disabled" readOnly:"true" doc:"Whether the user is disabled and cannot sign in"`
	}

	Actor struct {
		Preferences UserPreferences `json:"preferences"`
		DisplayName *string         `json:"displayName,omitempty"`
		ID          string          `json:"id"`
		Username    string          `json:"username"`
	}

	ActorProvider interface{ Actor() *Actor }

	CurrentUserContextKey struct{}
)

const (
	TimeFormatAuto   TimeFormat = "auto"
	TimeFormat12Hour TimeFormat = "12h"
	TimeFormat24Hour TimeFormat = "24h"
)

var SystemUser = Actor{Username: "System"}

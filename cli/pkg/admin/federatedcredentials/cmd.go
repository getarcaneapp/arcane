package federatedcredentials

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/help"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "federated",
		Aliases:  []string{"fedcreds", "federated-credentials"},
		Synopsis: "Manage workload identity federation trust rules",
		Commands: cli.Commands{
			newListCmd(),
			newGetCmd(),
			newCreateCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
		},
	}
	return command
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List federated credentials",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of federated credentials to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit int
				start int
				all   bool
			}{
				limit: cmd.Flag[int]("limit"),
				start: cmd.Flag[int]("start"),
				all:   cmd.Flag[bool]("all"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.FederatedCredential]{
				Resource: "federated credentials",
				Endpoint: clitypes.FederatedCredentials(),
				Params:   cmdutil.ListParams{Resource: "federated-credentials", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "ISSUER", "SUBJECT", "ROLE", "ENABLED"},
				Row: func(cred types.FederatedCredential) []string {
					return []string{cred.ID, cred.Name, cred.IssuerURL, cred.SubjectMatch, cmp.Or(cred.RoleName, cred.RoleID), strconv.FormatBool(cred.Enabled)}
				},
			})
		},
	}
	return command
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get federated credential details",
		Usage:    "<credential-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.FederatedCredential]{
				Method:         http.MethodGet,
				Path:           clitypes.FederatedCredential(cmd.Args[0]),
				FailureMessage: "failed to get federated credential",
				Render: func(data types.FederatedCredential) error {
					printCredential(data)
					return nil
				},
			})
		},
	}
}

func newCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create a federated credential",
		Help: "Create a federated credential" + help.Examples + `  arcane admin federated create --name github-actions --issuer-url https://token.actions.githubusercontent.com \
    --audience arcane --subject-match "repo:myorg/*" --match-type glob --role role_deployer`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Display name (required)", Required: true},
			cli.Flag[string]{Name: "description", Usage: "Description"},
			cli.Flag[bool]{Name: "enabled", Default: true, Usage: "Enable the trust rule"},
			cli.Flag[string]{Name: "issuer-url", Usage: "Trusted external OIDC issuer URL (required)", Required: true},
			cli.Flag[[]string]{Name: "audience", Usage: "Allowed external token audience (repeatable, required)", Required: true},
			cli.Flag[string]{Name: "subject-claim", Usage: "Claim path to match against (defaults to sub)"},
			cli.Flag[string]{Name: "subject-match", Usage: "Exact subject or anchored glob pattern (required)", Required: true},
			cmdutil.Enum(cli.Flag[string]{Name: "match-type", Usage: "Subject match strategy"}, types.FederatedMatchTypeExact, types.FederatedMatchTypeGlob),
			cli.Flag[string]{Name: "role", Usage: "Role ID to map exchanged tokens to (required)", Required: true},
			cli.Flag[string]{Name: "agent", Usage: "Scope the role assignment to one agent (omit for global)"},
			cli.Flag[int]{Name: "token-ttl", Usage: "Issued token lifetime in seconds (60-3600)"},
			cli.Flag[string]{Name: "expires-at", Usage: "Credential expiration (RFC3339 format)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name         string
				description  string
				issuerURL    string
				subjectClaim string
				subjectMatch string
				matchType    string
				roleID       string
				environment  string
				expiresAt    string
				audiences    []string
				tokenTTL     int
				enabled      bool
			}{
				name:         cmd.Flag[string]("name"),
				description:  cmd.Flag[string]("description"),
				enabled:      cmd.Flag[bool]("enabled"),
				issuerURL:    cmd.Flag[string]("issuer-url"),
				audiences:    cmd.Flag[[]string]("audience"),
				subjectClaim: cmd.Flag[string]("subject-claim"),
				subjectMatch: cmd.Flag[string]("subject-match"),
				matchType:    cmd.Flag[string]("match-type"),
				roleID:       cmd.Flag[string]("role"),
				environment:  cmd.Flag[string]("agent"),
				tokenTTL:     cmd.Flag[int]("token-ttl"),
				expiresAt:    cmd.Flag[string]("expires-at"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var expiresAt *time.Time
			if opts.expiresAt != "" {
				parsed, parseErr := time.Parse(time.RFC3339, opts.expiresAt)
				if parseErr != nil {
					return fmt.Errorf("invalid --expires-at format (use RFC3339): %w", parseErr)
				}
				expiresAt = &parsed
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.FederatedCredential]{
				Method:         http.MethodPost,
				Path:           clitypes.FederatedCredentials(),
				FailureMessage: "failed to create federated credential",
				Body: types.FederatedCredential{
					Name:            opts.name,
					Enabled:         opts.enabled,
					IssuerURL:       opts.issuerURL,
					Audiences:       opts.audiences,
					SubjectClaim:    opts.subjectClaim,
					SubjectMatch:    opts.subjectMatch,
					MatchType:       opts.matchType,
					RoleID:          opts.roleID,
					Description:     kit.Ternary(cmd.Flags.IsSet("description"), &opts.description, nil),
					EnvironmentID:   kit.Ternary(cmd.Flags.IsSet("agent") && opts.environment != "", new(opts.environment), nil),
					TokenTTLSeconds: kit.Ternary(cmd.Flags.IsSet("token-ttl"), opts.tokenTTL, 0),
					ExpiresAt:       expiresAt,
				},
				Render: func(data types.FederatedCredential) error {
					output.Success("Federated credential created")
					printCredential(data)
					return nil
				},
			})
		},
	}
	return command
}

func newUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "update",
		Synopsis: "Update a federated credential",
		Usage:    "<credential-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "New display name"},
			cli.Flag[string]{Name: "description", Usage: "New description"},
			cli.Flag[bool]{Name: "enabled", Usage: "Enable the trust rule"},
			cli.Flag[string]{Name: "issuer-url", Usage: "New issuer URL"},
			cli.Flag[[]string]{Name: "audience", Usage: "Replace allowed audiences (repeatable)"},
			cli.Flag[string]{Name: "subject-claim", Usage: "New claim path to match against"},
			cli.Flag[string]{Name: "subject-match", Usage: "New subject match pattern"},
			cmdutil.Enum(cli.Flag[string]{Name: "match-type", Usage: "New match strategy"}, types.FederatedMatchTypeExact, types.FederatedMatchTypeGlob),
			cli.Flag[string]{Name: "role", Usage: "New role ID"},
			cli.Flag[string]{Name: "agent", Usage: "New agent scope"},
			cli.Flag[int]{Name: "token-ttl", Usage: "New issued token lifetime in seconds (60-3600)"},
			cli.Flag[string]{Name: "expires-at", Usage: "New credential expiration (RFC3339 format)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name         string
				description  string
				issuerURL    string
				subjectClaim string
				subjectMatch string
				matchType    string
				roleID       string
				environment  string
				expiresAt    string
				audiences    []string
				tokenTTL     int
				enabled      bool
			}{
				name:         cmd.Flag[string]("name"),
				description:  cmd.Flag[string]("description"),
				enabled:      cmd.Flag[bool]("enabled"),
				issuerURL:    cmd.Flag[string]("issuer-url"),
				audiences:    cmd.Flag[[]string]("audience"),
				subjectClaim: cmd.Flag[string]("subject-claim"),
				subjectMatch: cmd.Flag[string]("subject-match"),
				matchType:    cmd.Flag[string]("match-type"),
				roleID:       cmd.Flag[string]("role"),
				environment:  cmd.Flag[string]("agent"),
				tokenTTL:     cmd.Flag[int]("token-ttl"),
				expiresAt:    cmd.Flag[string]("expires-at"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var expiresAt *time.Time
			if opts.expiresAt != "" {
				parsed, parseErr := time.Parse(time.RFC3339, opts.expiresAt)
				if parseErr != nil {
					return fmt.Errorf("invalid --expires-at format (use RFC3339): %w", parseErr)
				}
				expiresAt = &parsed
			}

			body := map[string]any{}
			for _, field := range []struct {
				value   any
				key     string
				changed bool
			}{
				{changed: cmd.Flags.IsSet("name"), key: "name", value: opts.name},
				{changed: cmd.Flags.IsSet("description"), key: "description", value: opts.description},
				{changed: cmd.Flags.IsSet("enabled"), key: "enabled", value: opts.enabled},
				{changed: cmd.Flags.IsSet("issuer-url"), key: "issuerUrl", value: opts.issuerURL},
				{changed: cmd.Flags.IsSet("audience"), key: "audiences", value: opts.audiences},
				{changed: cmd.Flags.IsSet("subject-claim"), key: "subjectClaim", value: opts.subjectClaim},
				{changed: cmd.Flags.IsSet("subject-match"), key: "subjectMatch", value: opts.subjectMatch},
				{changed: cmd.Flags.IsSet("match-type"), key: "matchType", value: opts.matchType},
				{changed: cmd.Flags.IsSet("role"), key: "roleId", value: opts.roleID},
				{changed: cmd.Flags.IsSet("agent"), key: "environmentId", value: kit.Ternary[any](opts.environment == "", nil, opts.environment)},
				{changed: cmd.Flags.IsSet("token-ttl"), key: "tokenTtlSeconds", value: opts.tokenTTL},
				{changed: cmd.Flags.IsSet("expires-at"), key: "expiresAt", value: expiresAt},
			} {
				if field.changed {
					body[field.key] = field.value
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.FederatedCredential]{
				Method:         http.MethodPatch,
				Path:           clitypes.FederatedCredential(cmd.Args[0]),
				FailureMessage: "failed to update federated credential",
				Body:           body,
				Render: func(data types.FederatedCredential) error {
					output.Success("Federated credential updated")
					printCredential(data)
					return nil
				},
			})
		},
	}
	return command
}

func newDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a federated credential",
		Usage:    "<credential-id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete federated credential %s and its service user?", cmd.Args[0]),
				Path:           clitypes.FederatedCredential(cmd.Args[0]),
				FailureMessage: "failed to delete federated credential",
				SuccessMessage: "Federated credential deleted",
			})
		},
	}
	return command
}

func printCredential(cred types.FederatedCredential) {
	output.KeyValue("ID", cred.ID)
	output.KeyValue("Name", cred.Name)
	if kit.FromPtr(cred.Description) != "" {
		output.KeyValue("Description", *cred.Description)
	}
	output.KeyValue("Enabled", strconv.FormatBool(cred.Enabled))
	output.KeyValue("Issuer URL", cred.IssuerURL)
	output.KeyValue("Audiences", cred.Audiences)
	output.KeyValue("Subject claim", cred.SubjectClaim)
	output.KeyValue("Subject match", cred.SubjectMatch)
	output.KeyValue("Match type", cred.MatchType)
	output.KeyValue("Role", cmp.Or(cred.RoleName, cred.RoleID))
	scope := "global"
	if cred.EnvironmentID != nil {
		scope = *cred.EnvironmentID
		if cred.EnvironmentName != "" {
			scope = fmt.Sprintf("%s (%s)", cred.EnvironmentName, *cred.EnvironmentID)
		}
	}
	output.KeyValue("Scope", scope)
	output.KeyValue("Token TTL (s)", cred.TokenTTLSeconds)
	if cred.ServiceUsername != "" {
		output.KeyValue("Service user", cred.ServiceUsername)
	}
	if cred.LastUsedAt != nil {
		output.KeyValue("Last used", cred.LastUsedAt.Format("2006-01-02 15:04"))
	}
	if cred.ExpiresAt != nil {
		output.KeyValue("Expires", cred.ExpiresAt.Format("2006-01-02 15:04"))
	}
}

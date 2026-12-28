package backups

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newHistoryCmd() *cobra.Command {
	var opts struct {
		resourceType types.BackupManagementType
		managedBy    types.BackupManagementType
		search       string
		sort         string
		order        string
		limit        int
		start        int
		all          bool
	}
	cmd := &cobra.Command{
		Use:   "history",
		Short: "List the system, volume and project backups of every agent",
		Example: `  arcane-cli admin backups history --type volume
  arcane-cli admin backups history --search failed --agent 0`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{"includeTotal": {"true"}}
			for name, value := range map[string]string{
				"resourceType": string(opts.resourceType),
				"type":         string(opts.managedBy),
				"search":       opts.search,
				"sort":         opts.sort,
				"order":        opts.order,
			} {
				if value != "" {
					query.Set(name, value)
				}
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.SystemVolumeBackupHistoryEntry]{
				Resource: "backups",
				Endpoint: kit.Ternary(c.EnvID() == "0", clitypes.BackupsHistory(), clitypes.AgentBackupsHistory(c.EnvID())),
				Query:    query,
				Params: cmdutil.ListParams{
					Resource:        "backups",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: []string{"ID", "TYPE", "NAME", "STATUS", "TRIGGER", "STORED IN", "SIZE", "CREATED"},
				Row: func(entry types.SystemVolumeBackupHistoryEntry) []string {
					return []string{
						ShortID(entry.ID),
						entry.ResourceType,
						entry.ResourceName,
						entry.Status,
						entry.Trigger,
						StoredIn(entry.Destination, entry.S3DestinationName),
						kit.Ternary(entry.Size > 0, output.Bytes(entry.Size), ""),
						output.Time(entry.CreatedAt),
					}
				},
			})
		},
	}
	kinds := []types.BackupManagementType{
		types.BackupManagementTypeSystem,
		types.BackupManagementTypeVolume,
		types.BackupManagementTypeProject,
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.resourceType, "type", "", "", "Only show backups of this kind", kinds...)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.managedBy, "managed-by", "", "", "Only show backups made by this kind of policy", kinds...)
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show backups whose ID, name, status, trigger or error contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "createdAt", "resourceName", "type", "status", "trigger", "destination", "size")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of backups to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <backup-id>",
		Short:        "Show a system backup",
		Long:         "Show a system backup and why it failed, if it did. Use --agent for a backup that another agent keeps.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, backup, err := resolveSystemBackup(cmd, args[0])
			if err != nil {
				return err
			}
			return PrintBackup(cmd, backup)
		},
	}
}

func PrintBackup(cmd *cobra.Command, backup *types.SystemVolumeBackupHistoryEntry) error {
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(backup)
	}
	output.Header("Backup of %s", backup.ResourceName)
	output.KeyValue("ID", backup.ID)
	output.KeyValue("Type", backup.ResourceType)
	output.KeyValue("Status", backup.Status)
	output.KeyValue("Error", backup.Error)
	output.KeyValue("Created", backup.CreatedAt)
	output.KeyValue("Trigger", backup.Trigger)
	output.KeyValue("Stored In", StoredIn(backup.Destination, backup.S3DestinationName))
	if backup.RemoteAvailable != nil {
		output.KeyValue("Remote Copy", kit.Ternary(*backup.RemoteAvailable, "Available", "Missing"))
	}
	if backup.Size > 0 {
		output.KeyValue("Size", output.Bytes(backup.Size))
	}
	output.KeyValue("Policy", backup.PolicyID)
	return nil
}

func newStatsCmd() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Show how much space backups take",
		Long: `Show the saved size and number of backups in each storage location. The figures are updated after each
backup; --refresh reads the storage again, which can take a while for remote destinations.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.BackupStorageStats]{
				Method:         kit.Ternary(refresh, http.MethodPost, http.MethodGet),
				Path:           kit.Ternary(refresh, clitypes.AgentBackupsStatsRefresh(c.EnvID()), clitypes.AgentBackupsStats(c.EnvID())),
				FailureMessage: "failed to get backup storage stats",
				Render: func(data types.BackupStorageStats) error {
					rows := make([][]string, len(data.Repositories))
					for i, repository := range data.Repositories {
						rows[i] = []string{
							repositoryName(repository.Kind),
							StoredIn(repository.Destination, repository.S3DestinationName),
							strconv.FormatInt(repository.SnapshotCount, 10),
							output.Bytes(repository.StoredBytes),
							output.Bytes(repository.LogicalBytes),
							output.Time(repository.UpdatedAt),
						}
					}
					headers := []string{"BACKUPS OF", "STORED IN", "COUNT", "SPACE USED", "BACKED UP", "UPDATED"}
					if tableErr := cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "storage locations"}); tableErr != nil {
						return tableErr
					}
					if last := data.LastBackup; last != nil {
						output.KeyValue("Last Backup", fmt.Sprintf("%s, %s", last.ResourceName, output.Time(last.CreatedAt)))
					}
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Read every storage location again before showing the figures")
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newOptionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "options",
		Short:        "List the agents a system backup can include",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			options, err := c.DoJSON[[]types.SystemBackupOption](cmd.Context(), http.MethodGet, clitypes.BackupsOptions(), nil)
			if err != nil {
				return fmt.Errorf("failed to list agents: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(options)
			}
			rows := make([][]string, len(options))
			for i, option := range options {
				rows[i] = []string{option.ID, option.Name, kit.Ternary(option.Available, "Yes", "No")}
			}
			return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "AVAILABLE"}, rows, cmdutil.TableSummary{Resource: "agents"})
		},
	}
}

func resolveSystemBackup(cmd *cobra.Command, identifier string) (*client.Client, *types.SystemVolumeBackupHistoryEntry, error) {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return nil, nil, err
	}
	backup, _, err := systemBackupRef.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	return c, backup, err
}

func repositoryName(kind types.BackupRepositoryKind) string {
	return kit.Ternary(kind == types.BackupRepositoryKindSystem, "Arcane", "volumes and projects")
}

func resolveBackupAgents(cmd *cobra.Command, c *client.Client, identifiers []string) ([]string, error) {
	if len(identifiers) == 0 {
		return nil, nil
	}
	options, err := c.DoJSON[[]types.SystemBackupOption](cmd.Context(), http.MethodGet, clitypes.BackupsOptions(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list agents: %w", err)
	}
	ids := make([]string, len(identifiers))
	for i, identifier := range identifiers {
		matches := slices.DeleteFunc(slices.Clone(options), func(option types.SystemBackupOption) bool {
			return option.ID != identifier && option.Name != identifier
		})
		if len(matches) != 1 {
			return nil, fmt.Errorf("%s agents match %q; run `arcane-cli admin backups options` and use an ID", cmp.Or(kit.Ternary(len(matches) == 0, "no", ""), strconv.Itoa(len(matches))), identifier)
		}
		ids[i] = matches[0].ID
	}
	return ids, nil
}

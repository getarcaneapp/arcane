package backups

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"uuid"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var (
	remoteDestinationRef = cmdutil.ResourceRef[types.RemoteDestination, types.RemoteDestination]{
		Singular: "remote destination",
		Plural:   "remote destinations",
		IDHint:   "the destination ID",
		ListCmd:  "arcane-cli admin backups destinations list",
		GetPath:  func(_, identifier string) string { return clitypes.BackupsDestination(identifier) },
		SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.RemoteDestination, error) {
			destinations, err := c.DoJSON[[]types.RemoteDestination](ctx, http.MethodGet, clitypes.BackupsDestinationOptions(), nil)
			if err != nil {
				return nil, fmt.Errorf("failed to list remote destinations: %w", err)
			}
			matches := make([]types.RemoteDestination, 0)
			for _, dest := range destinations {
				if strings.EqualFold(dest.Name, identifier) {
					matches = append(matches, dest)
				}
			}
			if len(matches) == 0 {
				identifierLower := strings.ToLower(identifier)
				for _, dest := range destinations {
					if strings.Contains(strings.ToLower(dest.Name), identifierLower) {
						matches = append(matches, dest)
					}
				}
			}
			return matches, nil
		},
		Label: func(dest types.RemoteDestination) string {
			return fmt.Sprintf("%s (%s, %s)", dest.Name, dest.ID, cmp.Or(dest.Bucket, dest.Endpoint, dest.Type))
		},
		Promote: func(dest types.RemoteDestination) *types.RemoteDestination { return &dest },
	}

	systemBackupRef = HistoryRef(
		types.BackupManagementTypeSystem,
		"the ID of a system backup (with --agent <id> if another agent keeps it), "+
			"`arcane-cli volumes backups get <id>` for a volume backup, `arcane-cli projects backups get <project> <id>` for a project backup,",
		"arcane-cli admin backups history --type system",
	)
)

func ResolveRemoteDestination(cmd *cobra.Command, c *client.Client, identifier string) (*types.RemoteDestination, error) {
	if identifier == "" {
		return &types.RemoteDestination{}, nil
	}
	destination, _, err := remoteDestinationRef.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	return destination, err
}

func HistoryRef(resourceType types.BackupManagementType, idHint, listCmd string) cmdutil.ResourceRef[types.SystemVolumeBackupHistoryEntry, types.SystemVolumeBackupHistoryEntry] {
	allAgents := resourceType == types.BackupManagementTypeVolume
	return cmdutil.ResourceRef[types.SystemVolumeBackupHistoryEntry, types.SystemVolumeBackupHistoryEntry]{
		EnvironmentScoped: allAgents,
		Singular:          string(resourceType) + " backup",
		Plural:            string(resourceType) + " backups",
		IDHint:            idHint,
		ListCmd:           listCmd,
		SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.SystemVolumeBackupHistoryEntry, error) {
			history, err := c.GetJSON[[]types.SystemVolumeBackupHistoryEntry](ctx, cmdutil.AppendQuery(clitypes.AgentBackupsHistory(c.EnvID()), url.Values{
				"search":       {identifier[strings.LastIndex(identifier, "-")+1:]},
				"resourceType": {string(resourceType)},
				"limit":        {"-1"},
			}))
			if err != nil {
				return nil, err
			}
			return slices.DeleteFunc(history.Data, func(entry types.SystemVolumeBackupHistoryEntry) bool {
				return ShortID(entry.ID) != identifier && !strings.HasPrefix(entry.ID, identifier)
			}), nil
		},
		Exact: func(entry types.SystemVolumeBackupHistoryEntry, _, identifier string) bool {
			return entry.ID == identifier
		},
		Label: func(entry types.SystemVolumeBackupHistoryEntry) string {
			return fmt.Sprintf("%s of %s from %s", ShortID(entry.ID), entry.ResourceName, output.Time(entry.CreatedAt))
		},
		Promote: func(entry types.SystemVolumeBackupHistoryEntry) *types.SystemVolumeBackupHistoryEntry { return &entry },
	}
}

func ShortID(id string) string {
	if _, err := uuid.Parse(id); err == nil {
		return id[:8]
	}
	unique := id[strings.LastIndex(id, "-")+1:]
	return unique[:min(len(unique), 8)]
}

func FindPolicy(ids []string, id string) (int, error) {
	switch {
	case len(ids) == 0:
		return -1, errors.New("there are no backup policies yet")
	case id == "" && len(ids) > 1:
		return -1, fmt.Errorf("%d backup policies exist; pass the ID of one", len(ids))
	case id == "":
		return 0, nil
	}
	matches := slices.DeleteFunc(slices.Clone(ids), func(candidate string) bool {
		return !strings.HasPrefix(candidate, strings.ToLower(id))
	})
	switch len(matches) {
	case 0:
		return -1, fmt.Errorf("backup policy %q not found", id)
	case 1:
		return slices.Index(ids, matches[0]), nil
	}
	return -1, fmt.Errorf("%d backup policies start with %q; use more characters", len(matches), id)
}

func FlagsChanged(cmd *cobra.Command) bool {
	changed := false
	cmd.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) { changed = changed || flag.Changed })
	return changed
}

func StoredIn[D ~string](destination D, s3Name string) string {
	switch types.SystemBackupDestination(destination) {
	case types.SystemBackupDestinationLocalS3:
		return "local, " + cmp.Or(s3Name, "remote")
	case types.SystemBackupDestinationS3:
		return cmp.Or(s3Name, "remote")
	}
	return "local"
}

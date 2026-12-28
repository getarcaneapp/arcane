package ports

import (
	"net"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "ports",
		Aliases: []string{"port"},
		Short:   "Show which ports containers use",
	}
	cmd.AddCommand(newListCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List the ports of running containers",
		Example:      "  arcane-cli ports list --search 8080",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			query := url.Values{}
			for key, value := range map[string]string{
				"search": opts.search,
				"sort":   opts.sort,
				"order":  opts.order,
			} {
				if value != "" {
					query.Set(key, value)
				}
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.PortMapping]{
				Resource: "ports",
				Endpoint: clitypes.Ports(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "ports",
					Limit:           opts.limit,
					FallbackDefault: 50,
					Start:           opts.start,
					All:             opts.all,
				},
				Query:   query,
				Headers: []string{"HOST", "CONTAINER PORT", "PROTOCOL", "CONTAINER", "PUBLISHED"},
				Row: func(port types.PortMapping) []string {
					host := ""
					if port.IsPublished {
						host = net.JoinHostPort(port.HostIP, strconv.Itoa(port.HostPort))
					}
					return []string{
						host,
						strconv.Itoa(port.ContainerPort),
						port.Protocol,
						port.ContainerName,
						kit.Ternary(port.IsPublished, "Yes", "No"),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 50, "Number of ports to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show ports whose number, address, protocol or container contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "hostPort", "containerPort", "protocol", "containerName", "hostIp", "isPublished")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	return cmd
}

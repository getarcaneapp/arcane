package agents

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var enrollmentRef = cmdutil.ResourceRef[types.EnrollmentToken, types.EnrollmentToken]{
	Singular: "enrollment token",
	Plural:   "enrollment tokens",
	IDHint:   "the token ID",
	ListCmd:  "arcane-cli agents enrollment list",
	ListPath: func(string) string { return clitypes.EnrollmentTokens() },
	Matches: func(item types.EnrollmentToken, lower, _ string) bool {
		return strings.ToLower(item.ID) == lower || strings.ToLower(item.Name) == lower
	},
	Label:   func(item types.EnrollmentToken) string { return item.Name + " (" + item.ID + ")" },
	Promote: func(item types.EnrollmentToken) *types.EnrollmentToken { return &item },
}

func newEnrollmentCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "enrollment",
		Short: "Manage the tokens agents use to register themselves",
		Long: `Manage enrollment tokens.

An agent that starts with ARCANE_AGENT_TOKEN registers itself with the manager.
One token can register many hosts and Swarm nodes, unless you limit its uses.`,
	}
	command.AddCommand(newEnrollmentListCmd(), newEnrollmentCreateCmd(), newEnrollmentRevealCmd(), newEnrollmentDeleteCmd())
	return command
}

func newEnrollmentListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List enrollment tokens",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.EnrollmentToken]{
				Method:         http.MethodGet,
				Path:           clitypes.EnrollmentTokens(),
				FailureMessage: "failed to list enrollment tokens",
				Render: func(data []types.EnrollmentToken) error {
					rows := make([][]string, len(data))
					for i, token := range data {
						limit := "unlimited"
						if token.MaxUses != nil {
							limit = strconv.Itoa(*token.MaxUses)
						}
						rows[i] = []string{
							token.ID,
							token.Name,
							fmt.Sprintf("%d / %s", token.UseCount, limit),
							kit.FromPtr(token.EnvironmentName),
							output.Time(token.CreatedAt),
							output.Time(kit.FromPtr(token.LastUsedAt)),
						}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "USES", "AGENT", "CREATED", "LAST USED"}, rows, cmdutil.TableSummary{Resource: "enrollment tokens"})
				},
			})
		},
	}
}

func newEnrollmentCreateCmd() *cobra.Command {
	var opts struct {
		name    string
		maxUses int
	}
	command := &cobra.Command{
		Use:          "create",
		Short:        "Create an enrollment token",
		Example:      `  arcane-cli agents enrollment create --name "Production hosts" --max-uses 5`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnrollmentTokenCreated]{
				Method: http.MethodPost,
				Path:   clitypes.EnrollmentTokens(),
				Body: types.CreateEnrollmentTokenRequest{
					Name:    opts.name,
					MaxUses: kit.Ternary(cmd.Flags().Changed("max-uses"), &opts.maxUses, nil),
				},
				FailureMessage: "failed to create enrollment token",
				Render: func(data types.EnrollmentTokenCreated) error {
					output.Success("Enrollment token %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Token", data.Token)
					output.Info("Start an agent with ARCANE_AGENT_TOKEN set to this token. Anyone who has it can register an agent.")
					output.Info("Show it again with `arcane-cli agents enrollment reveal %s`", data.ID)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.name, "name", "", "Token name (required)")
	command.Flags().IntVar(&opts.maxUses, "max-uses", 0, "How many agents can register with the token, 1 to 10000 (default unlimited)")
	_ = command.MarkFlagRequired("name")
	return command
}

func newEnrollmentRevealCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "reveal <token-id|name>",
		Short:        "Print the secret value of an enrollment token",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			token, _, err := enrollmentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnrollmentTokenSecret]{
				Method:         http.MethodGet,
				Path:           clitypes.EnrollmentTokenSecret(token.ID),
				FailureMessage: "failed to read enrollment token",
				Render: func(data types.EnrollmentTokenSecret) error {
					_, printErr := fmt.Fprintln(output.Stdout(), data.Token)
					return printErr
				},
			})
		},
	}
}

func newEnrollmentDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <token-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete an enrollment token",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			token, _, err := enrollmentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete enrollment token %s? No agent can register with it again. Agents that already registered stay connected.", token.Name),
				Path:           clitypes.EnrollmentToken(token.ID),
				FailureMessage: "failed to delete enrollment token",
				SuccessMessage: fmt.Sprintf("Enrollment token %s deleted", token.Name),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

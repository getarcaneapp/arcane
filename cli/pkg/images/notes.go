package images

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newUpdatesNotesCmd() *cobra.Command {
	var opts struct {
		version string
		digest  string
	}
	cmd := &cobra.Command{
		Use:   "notes <image-id|name>",
		Short: "Show the release notes of an image update",
		Long:  "Show the release notes of the update that is available for an image, or of the installed version when it is up to date.",
		Example: `  arcane-cli images updates notes ghcr.io/getarcaneapp/manager:latest
  arcane-cli images updates notes grafana/grafana:12.0.0 --version 12.1.0`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ImageRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			imageRef := args[0]
			if !slices.Contains(resolved.RepoTags, imageRef) && len(resolved.RepoTags) > 0 {
				imageRef = resolved.RepoTags[0]
			}
			if opts.version == "" && opts.digest == "" {
				known, lookupErr := c.GetJSON[map[string]*types.ImageUpdateInfo](cmd.Context(), cmdutil.AppendQuery(clitypes.ImageUpdatesRefs(c.EnvID()), url.Values{"imageRefs": {imageRef}}))
				if lookupErr != nil {
					return fmt.Errorf("failed to look up the available update: %w", lookupErr)
				}
				if update := kit.FromPtr(known.Data[imageRef]); update.HasUpdate {
					opts.version = kit.Ternary(update.UpdateType == "tag", update.LatestVersion, "")
					opts.digest = update.LatestDigest
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageReleaseNotes]{
				Method: http.MethodGet,
				Path: cmdutil.AppendQuery(clitypes.ImageUpdatesReleaseNotes(c.EnvID()), queryValues(map[string]string{
					"imageRef": imageRef,
					"version":  opts.version,
					"digest":   opts.digest,
				})),
				FailureMessage: "failed to get release notes",
				Render: func(data types.ImageReleaseNotes) error {
					output.Header("Release Notes")
					output.KeyValue("Image", data.ImageRef)
					output.KeyValue("Version", data.Version)
					output.KeyValue("Release", data.ReleaseName)
					published, _, _ := strings.Cut(data.PublishedAt, "T")
					output.KeyValue("Published", published)
					output.KeyValue("Link", cmp.Or(data.ReleaseURL, data.SourceURL))
					switch data.Status {
					case "found":
						_, printErr := fmt.Fprintf(output.Stdout(), "\n%s\n", WithoutControlCodes(strings.TrimSpace(data.Notes)))
						return printErr
					case "link":
						output.Info("The notes are only available at the link")
					case "not_found":
						output.Info("No release was found for this version")
					case "no_source":
						output.Info("The image does not say where its source code is, so its release notes cannot be found")
					case "unavailable":
						output.Info("The release notes could not be loaded. Try again later")
					}
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.version, "version", "", "Show the notes of this version instead")
	cmd.Flags().StringVar(&opts.digest, "digest", "", "Show the notes of the version with this manifest digest instead")
	return cmd
}

func WithoutControlCodes(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, ansi.Strip(text))
}

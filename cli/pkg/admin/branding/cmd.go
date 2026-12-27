package branding

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	brandImage struct {
		name       string
		label      string
		path       string
		settingKey string
	}

	imageState struct {
		Image  string `json:"image"`
		Custom bool   `json:"custom"`
	}
)

const imageHelp = `Images:
  icon     small square mark (PNG, JPEG, WebP or SVG)
  logo     full logo with the name (PNG, JPEG, WebP or SVG)
  favicon  browser tab icon (PNG, SVG or ICO)
  app      icon of the installed web app (square PNG, at least 512x512)`

var brandImages = []brandImage{
	{
		name:       "icon",
		label:      "Icon",
		path:       clitypes.AppLogoVariant("mark"),
		settingKey: "customLogoHash",
	},
	{
		name:       "logo",
		label:      "Logo",
		path:       clitypes.AppLogoVariant("full"),
		settingKey: "customLogoFullHash",
	},
	{
		name:       "favicon",
		label:      "Favicon",
		path:       clitypes.AppFavicon(),
		settingKey: "customFaviconHash",
	},
	{
		name:       "app",
		label:      "App icon",
		path:       clitypes.AppPWA(),
		settingKey: "customPwaIconHash",
	},
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:   "branding",
		Short: "Replace the Arcane logos and icons with your own",
		Long:  "Replace the Arcane logos and icons with your own images of up to 2 MB.\n\n" + imageHelp,
	}
	command.AddCommand(newListCmd(), newGetCmd(), newSetCmd(), newRemoveCmd())
	return command
}

func newGetCmd() *cobra.Command {
	var opts struct {
		color    string
		size     int
		animated bool
		loop     bool
	}
	command := &cobra.Command{
		Use:          "get <icon|logo|favicon|app|profile> [output-file]",
		Short:        "Download the image Arcane shows now",
		Long:         "Download the image Arcane shows now, either yours or the built-in one.\n\n" + imageHelp + "\n  profile  picture of users who have none",
		Example:      "  arcane-cli admin branding get logo\n  arcane-cli admin branding get app --size 192 app.png",
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			query := url.Values{}
			if opts.color != "" {
				query.Set("color", opts.color)
			}
			if opts.animated {
				query.Set("animated", "true")
			}
			if opts.loop {
				query.Set("loop", "true")
			}
			var path string
			switch args[0] {
			case "icon":
				path = cmdutil.AppendQuery(clitypes.AppLogo(), query)
			case "logo":
				query.Set("full", "true")
				path = cmdutil.AppendQuery(clitypes.AppLogo(), query)
			case "favicon":
				path = clitypes.AppFavicon()
			case "app":
				path = clitypes.AppPWAIcon(fmt.Sprintf("icon-%dx%d.png", opts.size, opts.size))
			case "profile":
				path = clitypes.AppProfileImage()
			default:
				return fmt.Errorf("unknown image %q; use icon, logo, favicon, app or profile", args[0])
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           path,
				OutputFile:     cmd.Flags().Arg(1),
				DefaultName:    "arcane-" + args[0],
				FailureMessage: fmt.Sprintf("failed to download the %s image", args[0]),
				Label:          "Image",
			})
		},
	}
	command.Flags().StringVar(&opts.color, "color", "", "Preview the built-in icon or logo in this accent color")
	command.Flags().BoolVar(&opts.animated, "animated", false, "Download the animated icon or logo")
	command.Flags().BoolVar(&opts.loop, "loop", false, "Repeat the animation of the icon")
	command.Flags().IntVar(&opts.size, "size", 512, "Size of the app icon: 72, 96, 128, 144, 152, 192, 384 or 512")
	return command
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List the images and whether you replaced them",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			snapshot, err := c.DoJSON[types.SettingsSnapshot](cmd.Context(), http.MethodGet, clitypes.SettingsPublic("0"), nil)
			if err != nil {
				return fmt.Errorf("failed to read branding: %w", err)
			}
			result := make([]imageState, len(brandImages))
			rows := make([][]string, len(brandImages))
			for i, image := range brandImages {
				custom := slices.ContainsFunc(snapshot.Settings, func(setting types.SettingState) bool {
					return setting.Key == image.settingKey && setting.Value != ""
				})
				result[i] = imageState{Image: image.name, Custom: custom}
				rows[i] = []string{image.name, kit.Ternary(custom, "Your image", "Built-in")}
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			return cmdutil.PrintTable(cmd, []string{"IMAGE", "SOURCE"}, rows, cmdutil.TableSummary{Resource: "images"})
		},
	}
}

func findImage(name string) (brandImage, error) {
	index := slices.IndexFunc(brandImages, func(image brandImage) bool { return image.name == name })
	if index < 0 {
		return brandImage{}, fmt.Errorf("unknown image %q; use icon, logo, favicon or app", name)
	}
	return brandImages[index], nil
}

func newSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "set <icon|logo|favicon|app> <image-file>",
		Short:        "Replace an image with your own",
		Long:         "Replace an image with your own, up to 2 MB. An earlier image of yours is overwritten.\n\n" + imageHelp,
		Example:      "  arcane-cli admin branding set logo company.svg",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			image, err := findImage(args[0])
			if err != nil {
				return err
			}
			data, err := cmdutil.ReadInput(cmd, args[1], "image")
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("file", filepath.Base(args[1]))
			if err != nil {
				return fmt.Errorf("failed to prepare image: %w", err)
			}
			if _, writeErr := part.Write(data); writeErr != nil {
				return fmt.Errorf("failed to prepare image: %w", writeErr)
			}
			if closeErr := writer.Close(); closeErr != nil {
				return fmt.Errorf("failed to prepare image: %w", closeErr)
			}
			resp, err := c.RequestRaw(cmd.Context(), http.MethodPut, image.path, &body, map[string]string{"Content-Type": writer.FormDataContentType()})
			if err != nil {
				return fmt.Errorf("failed to replace the %s: %w", strings.ToLower(image.label), err)
			}
			defer func() { _ = resp.Body.Close() }()
			raw, err := cmdutil.ReadJSONBody(resp)
			if err != nil {
				return fmt.Errorf("failed to replace the %s: %w", strings.ToLower(image.label), err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				var result types.ApiResponse[types.MessageResponse]
				if decodeErr := json.Unmarshal(raw, &result); decodeErr != nil {
					return fmt.Errorf("failed to parse response: %w", decodeErr)
				}
				return cmdutil.PrintJSON(result.Data)
			}
			output.Success("%s replaced with %s", image.label, args[1])
			return nil
		},
	}
}

func newRemoveCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "remove <icon|logo|favicon|app>",
		Aliases:      []string{"rm", "delete"},
		Short:        "Remove your image and show the built-in one again",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			image, err := findImage(args[0])
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Remove your %s? The uploaded file is deleted from the server and Arcane shows its own again.", strings.ToLower(image.label)),
				Path:           image.path,
				FailureMessage: "failed to remove the " + strings.ToLower(image.label),
				SuccessMessage: image.label + " removed. Arcane shows the built-in one again.",
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Remove without confirmation")
	return command
}

package auth

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type imageUpload struct {
	Preferences    map[string]string
	File           string
	Path           string
	FailureMessage string
	SuccessMessage string
}

func newProfileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Show and change your profile and preferences",
	}
	cmd.AddCommand(newProfileGetCmd(), newProfileUpdateCmd())
	return cmd
}

func newProfileGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get",
		Short:        "Show your profile and preferences",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodGet,
				Path:           clitypes.AuthMe(),
				FailureMessage: "failed to get your profile",
				Render: func(data types.User) error {
					output.Header("Profile")
					output.KeyValue("Username", data.Username)
					output.KeyValue("Display Name", data.DisplayName)
					output.KeyValue("Email", data.Email)
					output.KeyValue("Avatar", kit.Ternary(data.AvatarURL != nil, "Uploaded", "Default"))
					output.KeyValue("Background image", kit.Ternary(data.BackdropURL != nil, "Uploaded", "None uploaded"))
					output.Header("Preferences")
					output.KeyValue("Language", data.Locale)
					output.KeyValue("Time format", string(data.TimeFormat))
					if data.FontSize != nil {
						output.KeyValue("Font size", fmt.Sprintf("%d px", *data.FontSize))
					}
					output.KeyValue("Theme mode", data.Preferences.ThemeMode)
					output.KeyValue("Theme", data.Preferences.ApplicationTheme)
					output.KeyValue("Accent color", data.Preferences.AccentColor)
					output.KeyValue("Landing page", data.Preferences.DefaultLandingPage)
					output.KeyValue("Container shell", data.Preferences.DefaultShell)
					output.KeyValue("Notification position", data.Preferences.ToastPosition)
					output.Info("Use --json to see every preference")
					return nil
				},
			})
		},
	}
}

func newProfileUpdateCmd() *cobra.Command {
	var opts struct {
		displayName string
		email       string
		locale      string
		timeFormat  types.TimeFormat
		themeMode   string
		landingPage string
		shell       string
		preferences string
		fontSize    int
	}
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Change your profile and preferences",
		Long: "Change your profile and preferences. Settings you leave out stay as they are.\n\n" +
			"--preferences takes a JSON object with the same fields as `preferences` in `arcane-cli auth profile get --json`. The other flags win over the file.",
		Example: `  arcane-cli auth profile update --display-name "Alex Doe" --time-format 24h
  echo '{"accentColor":"default","editorTabWidth":4}' | arcane-cli auth profile update --preferences -`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			preferences := map[string]any{}
			if opts.preferences != "" {
				data, err := cmdutil.ReadInput(cmd, opts.preferences, "the preferences")
				if err != nil {
					return err
				}
				var fields map[string]jsontext.Value
				if decodeErr := json.Unmarshal(data, &fields); decodeErr != nil {
					return fmt.Errorf("the preferences must be a JSON object: %w", decodeErr)
				}
				for key, value := range fields {
					preferences[key] = value
				}
			}
			for _, field := range []struct {
				flag  string
				key   string
				value string
			}{
				{flag: "theme-mode", key: "themeMode", value: opts.themeMode},
				{flag: "landing-page", key: "defaultLandingPage", value: opts.landingPage},
				{flag: "shell", key: "defaultShell", value: opts.shell},
			} {
				if cmd.Flags().Changed(field.flag) {
					preferences[field.key] = field.value
				}
			}

			body := map[string]any{}
			if len(preferences) > 0 {
				body["preferences"] = preferences
			}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "display-name", key: "displayName", value: opts.displayName},
				{flag: "email", key: "email", value: opts.email},
				{flag: "locale", key: "locale", value: kit.Ternary[any](opts.locale == "", nil, opts.locale)},
				{flag: "time-format", key: "timeFormat", value: cmp.Or(opts.timeFormat, types.TimeFormatAuto)},
				{flag: "font-size", key: "fontSize", value: kit.Ternary[any](opts.fontSize == 0, nil, opts.fontSize)},
			} {
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}
			if len(body) == 0 {
				return errors.New("nothing to change; pass at least one flag, for example --display-name")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodPatch,
				Path:           clitypes.AuthMeProfile(),
				Body:           body,
				FailureMessage: "failed to update your profile",
				Render: func(types.User) error {
					output.Success("Profile updated")
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.displayName, "display-name", "", "Display name (empty removes it)")
	cmd.Flags().StringVar(&opts.email, "email", "", "Email address (empty removes it)")
	cmd.Flags().StringVar(&opts.locale, "locale", "", "Language of the web UI, e.g. en or de (empty resets it)")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.timeFormat, "time-format", "", "", "Time format in the web UI", types.TimeFormatAuto, types.TimeFormat12Hour, types.TimeFormat24Hour)
	cmd.Flags().IntVar(&opts.fontSize, "font-size", 0, "Font size of the web UI in pixels, 12 to 20 (0 resets it)")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.themeMode, "theme-mode", "", "", "Light or dark mode in the web UI", "light", "dark", "system")
	cmd.Flags().StringVar(&opts.landingPage, "landing-page", "", "Page the web UI opens after signing in, e.g. /projects")
	cmd.Flags().StringVar(&opts.shell, "shell", "", "Shell for container terminals: a path, auto, or empty for the agent's default")
	cmd.Flags().StringVar(&opts.preferences, "preferences", "", "JSON file with preferences to change, or - for stdin")
	return cmd
}

func newAvatarCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "avatar",
		Short: "Manage your profile picture",
	}
	download := &cobra.Command{
		Use:          "download [file]",
		Short:        "Save your profile picture to a file, or - for stdout",
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			me, err := c.GetJSON[types.User](cmd.Context(), clitypes.AuthMe())
			if err != nil {
				return fmt.Errorf("failed to get user info: %w", err)
			}
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           clitypes.UserAvatar(me.Data.ID),
				OutputFile:     strings.Join(args, ""),
				DefaultName:    me.Data.Username + "-avatar",
				FailureMessage: "failed to download your profile picture",
				Mode:           0o644,
			})
		},
	}
	upload := &cobra.Command{
		Use:          "upload <file>",
		Aliases:      []string{"set"},
		Short:        "Upload a profile picture (PNG, JPEG or WebP)",
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return uploadImage(cmd, c, imageUpload{
				File:           args[0],
				Path:           clitypes.AuthMeAvatar(),
				FailureMessage: "failed to upload your profile picture",
				SuccessMessage: "Profile picture updated",
			})
		},
	}
	remove := &cobra.Command{
		Use:          "delete",
		Aliases:      []string{"rm", "remove"},
		Short:        "Go back to the default profile picture",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         "Delete your profile picture?",
				Path:           clitypes.AuthMeAvatar(),
				FailureMessage: "failed to delete your profile picture",
				SuccessMessage: "Profile picture deleted",
			})
		},
	}
	remove.Flags().BoolVarP(&force, "force", "f", false, "Force deletion without confirmation")
	cmd.AddCommand(upload, download, remove)
	return cmd
}

func newBackdropCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "backdrop",
		Short: "Manage the background image of your web UI",
	}
	download := &cobra.Command{
		Use:          "download [file]",
		Short:        "Save your background image to a file, or - for stdout",
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           clitypes.AuthMeBackdrop(),
				OutputFile:     strings.Join(args, ""),
				DefaultName:    "backdrop",
				FailureMessage: "failed to download your background image",
				Mode:           0o644,
			})
		},
	}
	upload := &cobra.Command{
		Use:          "upload <file>",
		Aliases:      []string{"set"},
		Short:        "Upload a background image and show it (PNG, JPEG or WebP, up to 10 MB)",
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return uploadImage(cmd, c, imageUpload{
				File:           args[0],
				Path:           clitypes.AuthMeBackdrop(),
				Preferences:    map[string]string{"backdrop": "custom"},
				FailureMessage: "failed to upload your background image",
				SuccessMessage: "Background image updated",
			})
		},
	}
	remove := &cobra.Command{
		Use:          "delete",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete your uploaded background image",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Delete your uploaded background image?", Force: force})
			if err != nil || !confirmed {
				return err
			}
			result, err := c.DoEnvelope[types.User](cmd.Context(), http.MethodDelete, clitypes.AuthMeBackdrop(), nil)
			if err != nil {
				return fmt.Errorf("failed to delete your background image: %w", err)
			}
			if kit.FromPtr(result.Data.Preferences.Backdrop) == "custom" {
				result, err = c.DoEnvelope[types.User](cmd.Context(), http.MethodPatch, clitypes.AuthMeProfile(), map[string]any{"preferences": map[string]string{"backdrop": "none"}})
				if err != nil {
					return fmt.Errorf("the image is deleted, but turning the background off failed: %w", err)
				}
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result.Data)
			}
			output.Success("Background image deleted")
			return nil
		},
	}
	remove.Flags().BoolVarP(&force, "force", "f", false, "Force deletion without confirmation")
	cmd.AddCommand(upload, download, remove)
	return cmd
}

func uploadImage(cmd *cobra.Command, c *client.Client, upload imageUpload) error {
	content, err := cmdutil.ReadInput(cmd, upload.File, "the image")
	if err != nil {
		return err
	}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	part, err := writer.CreateFormFile("file", filepath.Base(upload.File))
	if err != nil {
		return fmt.Errorf("%s: %w", upload.FailureMessage, err)
	}
	if _, writeErr := part.Write(content); writeErr != nil {
		return fmt.Errorf("%s: %w", upload.FailureMessage, writeErr)
	}
	if closeErr := writer.Close(); closeErr != nil {
		return fmt.Errorf("%s: %w", upload.FailureMessage, closeErr)
	}
	result, err := c.DoJSON[types.ApiResponse[types.User]](cmd.Context(), http.MethodPost, upload.Path, form.Bytes(), http.Header{"Content-Type": {writer.FormDataContentType()}})
	if err != nil {
		return fmt.Errorf("%s: %w", upload.FailureMessage, err)
	}
	if upload.Preferences != nil {
		result, err = c.DoJSON[types.ApiResponse[types.User]](cmd.Context(), http.MethodPatch, clitypes.AuthMeProfile(), map[string]any{"preferences": upload.Preferences})
		if err != nil {
			return fmt.Errorf("the image is uploaded, but showing it failed: %w", err)
		}
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result.Data)
	}
	output.Success("%s", upload.SuccessMessage)
	return nil
}

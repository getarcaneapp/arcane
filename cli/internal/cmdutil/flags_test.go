package cmdutil

import (
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/ofkm/cli"
)

func TestEnum(t *testing.T) {
	type mode string
	for _, tt := range []struct {
		name         string
		input        string
		valid        bool
		short        bool
		emptyDefault bool
	}{
		{name: "allowed", input: "json", valid: true},
		{name: "invalid", input: "xml"},
		{name: "case insensitive", input: "JSON", valid: true},
		{name: "whitespace", input: " json "},
		{name: "shorthand", input: "json", valid: true, short: true},
		{name: "optional default", input: "json", valid: true, emptyDefault: true},
		{name: "optional empty", input: "", valid: true, emptyDefault: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			allowed := []mode{"text", "json"}
			defaultValue := mode("text")
			if tt.emptyDefault {
				defaultValue = ""
			}
			flag := Enum(cli.Flag[mode]{Name: "mode", Short: "m", Default: defaultValue, Usage: "Output mode"}, allowed...)
			require.Equal(t, "Output mode (text, json)", flag.Usage)
			allowed[0] = "changed"

			flags := cli.NewFlagSet(flag)
			current, _ := flags.Value[mode]("mode")
			require.Equal(t, defaultValue, current)
			flagName := "--mode"
			if tt.short {
				flagName = "-m"
			}
			parseErr := flags.Parse([]string{flagName, tt.input})
			current, _ = flags.Value[mode]("mode")
			if tt.valid {
				require.NoError(t, parseErr)
				require.Equal(t, mode(strings.ToLower(tt.input)), current)
			} else {
				require.ErrorContains(t, parseErr, "allowed: text, json")
				require.Equal(t, defaultValue, current)
			}
		})
	}
}

func TestEnumInvalidDefault(t *testing.T) {
	for _, tt := range []struct {
		name    string
		allowed []string
	}{
		{name: "empty choices"},
		{name: "invalid default", allowed: []string{"text", "json"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.PanicsWithValue(t, `flag --mode: default invalid value "xml" (allowed: `+strings.Join(tt.allowed, ", ")+`)`, func() {
				Enum(cli.Flag[string]{Name: "mode", Default: "xml", Usage: "Output mode"}, tt.allowed...)
			})
		})
	}
}

func TestExclusiveFlags(t *testing.T) {
	for _, tt := range []struct {
		name    string
		wantErr string
		args    []string
	}{
		{name: "defaults do not conflict"},
		{name: "one boolean", args: []string{"--inuse"}},
		{name: "explicit false", args: []string{"--inuse=false", "--unused"}},
		{name: "empty string", args: []string{"--filter=", "--unused"}},
		{name: "zero integer", args: []string{"--limit=0", "--unused"}},
		{name: "empty slice", args: []string{"--labels=", "--unused"}},
		{name: "boolean conflict", args: []string{"--inuse", "--unused"}, wantErr: "flags --inuse and --unused cannot be used together"},
		{name: "string conflict", args: []string{"--filter=0", "--unused"}, wantErr: "flags --unused and --filter cannot be used together"},
		{name: "integer conflict", args: []string{"--limit=1", "--unused"}, wantErr: "flags --unused and --limit cannot be used together"},
		{name: "slice conflict", args: []string{"--labels=app", "--unused"}, wantErr: "flags --unused and --labels cannot be used together"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			flags := cli.NewFlagSet(
				cli.Flag[bool]{Name: "inuse"},
				cli.Flag[bool]{Name: "unused"},
				cli.Flag[string]{Name: "filter", Default: "default"},
				cli.Flag[int]{Name: "limit", Default: 10},
				cli.Flag[[]string]{Name: "labels"},
			)
			require.NoError(t, flags.Parse(tt.args))
			checkErr := ExclusiveFlags(&cli.Context{Ctx: t.Context(), Flags: flags}, "inuse", "unused", "filter", "limit", "labels")
			if tt.wantErr != "" {
				require.EqualError(t, checkErr, tt.wantErr)
			} else {
				require.NoError(t, checkErr)
			}
		})
	}
}

package cli

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ofkm/cli"
)

// examplesMarker separates a command's long description from its examples in
// cli.Command.Help, the same convention the Arcane CLI module uses.
const examplesMarker = "\n\nEXAMPLES\n"

// installHelp replaces each command's Help with its full help text, makes bare
// command groups print it, and records each usage block for error output.
func installHelp(path []string, commands cli.Commands, usages map[*cli.Command]string) {
	for _, def := range commands {
		cmd, ok := def.(*cli.Command)
		if !ok {
			continue
		}
		cmdPath := slices.Concat(path, []string{cmd.Name})
		installHelp(cmdPath, cmd.Commands, usages)
		long, _, _ := strings.Cut(cmd.Help, examplesMarker)
		usages[cmd] = usage(cmdPath, cmd)
		cmd.Help = cmp.Or(long, cmd.Synopsis) + "\n\n" + usages[cmd]
		if cmd.Run == nil {
			cmd.Run = func(*cli.Context) error {
				_, err := fmt.Println(cmd.Help)
				return err
			}
		}
	}
}

// usage formats everything below the description in the layout this binary has always printed.
func usage(path []string, cmd *cli.Command) string {
	var subcommands []*cli.Command
	padding := 11
	for _, def := range cmd.Commands {
		if sub, ok := def.(*cli.Command); ok {
			padding = max(padding, len(sub.Name))
			if !sub.Hidden {
				subcommands = append(subcommands, sub)
			}
		}
	}
	slices.SortFunc(subcommands, func(a, b *cli.Command) int { return cmp.Compare(a.Name, b.Name) })
	isRoot, fullName := len(path) == 1, strings.Join(path, " ")

	var b strings.Builder
	b.WriteString("Usage:\n")
	if isRoot || len(subcommands) == 0 {
		fmt.Fprintf(&b, "  %s\n", strings.Join(slices.DeleteFunc([]string{fullName, cmd.Usage, "[flags]"}, func(s string) bool { return s == "" }), " "))
	}
	if len(subcommands) > 0 {
		fmt.Fprintf(&b, "  %s [command]\n", fullName)
	}
	if len(cmd.Aliases) > 0 {
		fmt.Fprintf(&b, "\nAliases:\n  %s\n", strings.Join(slices.Concat([]string{cmd.Name}, cmd.Aliases), ", "))
	}
	if _, examples, ok := strings.Cut(cmd.Help, examplesMarker); ok {
		fmt.Fprintf(&b, "\nExamples:\n%s\n", examples)
	}
	if len(subcommands) > 0 {
		b.WriteString("\nAvailable Commands:\n")
		for _, sub := range subcommands {
			fmt.Fprintf(&b, "  %-*s %s\n", padding, sub.Name, sub.Synopsis)
		}
	}

	flags := slices.Concat(cmd.Flags, cli.Flags{cli.Flag[bool]{Name: "help", Short: "h", Usage: "help for " + cmd.Name}})
	if isRoot {
		flags = append(flags, cli.Flag[bool]{Name: "version", Short: "v", Usage: "version for " + cmd.Name})
	}
	rows := make([][2]string, len(flags))
	width := 0
	for i, def := range flags {
		rows[i] = flagRow(def)
		width = max(width, len(rows[i][0]))
	}
	slices.SortFunc(rows, func(a, b [2]string) int {
		return cmp.Compare(strings.TrimLeft(a[0], " -"), strings.TrimLeft(b[0], " -"))
	})
	b.WriteString("\nFlags:\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "%-*s   %s\n", width, row[0], row[1])
	}
	if len(subcommands) > 0 {
		fmt.Fprintf(&b, "\nUse \"%s [command] --help\" for more information about a command.\n", fullName)
	}
	return strings.TrimRight(b.String(), "\n")
}

// flagRow returns a flag's name column and description, reading cli.Flag[T] of any T.
func flagRow(def cli.FlagDef) [2]string {
	flag := reflect.ValueOf(def)
	name, description := "      --"+flag.FieldByName("Name").String(), flag.FieldByName("Usage").String()
	if short := flag.FieldByName("Short").String(); short != "" {
		name = "  -" + short + ", " + strings.TrimLeft(name, " ")
	}
	value := flag.FieldByName("Default")
	switch v := value.Interface().(type) {
	case bool:
		name += "[=true|false]"
	case string:
		name += " string"
		if v != "" {
			description += fmt.Sprintf(" (default %q)", v)
		}
	case []string:
		name += " strings"
		if len(v) > 0 {
			description += " (default [" + strings.Join(v, ",") + "])"
		}
	case time.Duration:
		name += " duration"
		if v != 0 {
			description += fmt.Sprintf(" (default %s)", v)
		}
	default:
		name += " " + value.Type().String()
		if !value.IsZero() {
			description += fmt.Sprintf(" (default %v)", v)
		}
	}
	return [2]string{name, description}
}

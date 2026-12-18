// Package help renders command help in the Arcane CLI's styled layout.
package help

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/ofkm/cli"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"getarcane.dev/cli/v3/internal/cmdutil"
)

type (
	// Page is one command's help. Command.Usage holds the argument synopsis and
	// Command.Help the long description, optionally followed by Examples.
	Page struct {
		Program string
		Path    []string
		Command *cli.Command
		// Flags are all flags the command accepts, inherited ones first.
		Flags cli.Flags
	}

	program struct {
		name, command, flag, argument, dimmed, quoted lipgloss.Style
	}

	styles struct {
		text, title, description, flagDefault, block, comment lipgloss.Style
		code, plain                                           program
	}
)

const (
	// Examples separates the long description from example lines in Command.Help.
	Examples = "\n\nEXAMPLES\n"

	minSpace = 10
	shortPad = 2
	longPad  = 4
)

var redirectPrefixes = []string{">", "<", "&>", "2>", "1>", ">>", "2>>"}

// Write renders page to w, downsampling colors to what w supports.
func Write(w io.Writer, page Page) {
	out := colorprofile.NewWriter(w, os.Environ())
	st := newStyles()
	width := terminalWidth()
	cmd := page.Command

	long, exampleText, _ := strings.Cut(cmd.Help, Examples)
	if text := cmp.Or(long, cmd.Synopsis); text != "" {
		_, _ = fmt.Fprintln(out)
		_, _ = fmt.Fprintln(out, st.text.Width(width).PaddingLeft(shortPad).Render(text))
	}

	usage := usageLine(st.code, slices.Concat([]string{page.Program}, page.Path), cmd, true)
	examples := styleExamples(st, page.Program, exampleText)
	padding := st.block.GetHorizontalPadding()
	blockWidth := lipgloss.Width(usage)
	for _, example := range examples {
		blockWidth = max(blockWidth, lipgloss.Width(example))
	}
	block := st.block.Width(min(width-padding, blockWidth+padding))
	if out.Profile <= colorprofile.Ascii {
		block = block.PaddingTop(0).PaddingBottom(0)
	}

	_, _ = fmt.Fprintln(out, st.title.Render("usage"))
	_, _ = fmt.Fprintln(out, block.Render(usage))
	if len(examples) > 0 {
		contentWidth := block.GetWidth() - block.GetHorizontalPadding()
		for i, example := range examples {
			if lipgloss.Width(example) > contentWidth {
				examples[i] = ansi.Truncate(example, contentWidth, "…")
			}
		}
		_, _ = fmt.Fprintln(out, st.title.Render("examples"))
		_, _ = fmt.Fprintln(out, block.Render(strings.Join(examples, "\n")))
	}

	commands := commandRows(st, cmd)
	flags := flagRows(st, cmd.Name, page.Flags)
	space := minSpace
	for _, row := range slices.Concat(commands, flags) {
		space = max(space, lipgloss.Width(row[0])+2)
	}
	writeGroup(out, st, space, "commands", commands)
	writeGroup(out, st, space, "flags", flags)
	_, _ = fmt.Fprintln(out)
}

func terminalWidth() int {
	width, _, err := term.GetSize(os.Stdout.Fd())
	if err != nil {
		return 120
	}
	return min(width, 120)
}

func newStyles() styles {
	var dark bool
	if term.IsTerminal(os.Stdout.Fd()) {
		dark = lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
	}
	c := lipgloss.LightDark(dark)
	base := c(lipgloss.Color("#1f2937"), lipgloss.Color("#e5e7eb"))
	title := c(lipgloss.Color("#6d28d9"), lipgloss.Color("#a78bfa"))
	muted := c(lipgloss.Color("#64748b"), lipgloss.Color("#cbd5e1"))
	codeblock := lipgloss.NewStyle().Background(c(lipgloss.Color("#f5f3ff"), lipgloss.Color("#241b35")))
	newProgram := func(style lipgloss.Style) program {
		return program{
			name:     style.Foreground(title),
			command:  style.Foreground(c(lipgloss.Color("#7c3aed"), lipgloss.Color("#c4b5fd"))),
			flag:     style.Foreground(title),
			argument: style.Foreground(base),
			dimmed:   style.Foreground(c(lipgloss.Color("#64748b"), lipgloss.Color("#94a3b8"))),
			quoted:   style.Foreground(c(lipgloss.Color("#FF577D"), lipgloss.Color("#FF7F90"))),
		}
	}
	return styles{
		text:        lipgloss.NewStyle().Foreground(base),
		title:       lipgloss.NewStyle().Bold(true).Foreground(title).Transform(strings.ToUpper).Padding(1, 0).Margin(0, 2),
		description: lipgloss.NewStyle().Foreground(base).Transform(titleFirstWord),
		flagDefault: lipgloss.NewStyle().Foreground(muted),
		block:       codeblock.Foreground(base).MarginLeft(2).Padding(1, 2),
		comment:     codeblock.Foreground(muted),
		code:        newProgram(codeblock),
		plain:       newProgram(lipgloss.NewStyle()),
	}
}

func titleFirstWord(s string) string {
	runes := []rune(s)
	start := 0
	for start < len(runes) && unicode.IsSpace(runes[start]) {
		start++
	}
	end := start
	for end < len(runes) && !unicode.IsSpace(runes[end]) {
		end++
	}
	return string(runes[:start]) + cases.Title(language.AmericanEnglish).String(string(runes[start:end])) + string(runes[end:])
}

func visibleCommands(commands cli.Commands) []*cli.Command {
	var visible []*cli.Command
	for _, def := range commands {
		if cmd, ok := def.(*cli.Command); ok && !cmd.Hidden {
			visible = append(visible, cmd)
		}
	}
	slices.SortFunc(visible, func(a, b *cli.Command) int { return cmp.Compare(a.Name, b.Name) })
	return visible
}

// usageLine styles a use line: the full invocation when complete, else the
// command as listed under its parent.
func usageLine(st program, path []string, cmd *cli.Command, complete bool) string {
	u := strings.Join(slices.Concat(path, []string{cmd.Usage}), " ")
	hasArgs := strings.Contains(u, "[args]")
	hasFlags := complete || len(cmd.Flags) > 0 || strings.Contains(u, "[flags]") || strings.Contains(u, "[--flags]")
	hasCommands := strings.Contains(u, "[command]") || len(visibleCommands(cmd.Commands)) > 0
	for _, token := range []string{"[args]", "[flags]", "[--flags]", "[command]"} {
		u = strings.ReplaceAll(u, token, "")
	}

	// Keep each bracketed group, nested or not, as a single word.
	var words []string
	var depth int
	for _, field := range strings.Fields(u) {
		if depth > 0 {
			words[len(words)-1] += " " + field
		} else {
			words = append(words, field)
		}
		depth += strings.Count(field, "[") - strings.Count(field, "]")
	}
	isBracketed := func(word string) bool { return strings.HasPrefix(word, "[") }
	pathLen := slices.IndexFunc(words, isBracketed)
	if pathLen < 0 {
		pathLen = len(words)
	}

	var line []string
	if complete {
		line = append(line, st.name.Render(words[0]))
		if pathLen > 1 {
			line = append(line, st.command.Render(" "+strings.Join(words[1:pathLen], " ")))
		}
	} else {
		line = append(line, st.command.Render(strings.Join(words[:pathLen], " ")))
	}
	if hasCommands {
		line = append(line, st.dimmed.Render(" [command]"))
	}
	if hasArgs {
		line = append(line, st.dimmed.Render(" [args]"))
	}
	for _, arg := range words[pathLen:] {
		style := st.command
		if isBracketed(arg) {
			style = st.dimmed
		}
		line = append(line, style.Render(" "+arg))
	}
	if hasFlags {
		line = append(line, st.dimmed.Render(" [--flags]"))
	}
	return lipgloss.JoinHorizontal(lipgloss.Left, line...)
}

func commandRows(st styles, cmd *cli.Command) [][2]string {
	var rows [][2]string
	for _, sub := range visibleCommands(cmd.Commands) {
		rows = append(rows, [2]string{
			usageLine(st.plain, []string{sub.Name}, sub, false),
			st.description.Render(sub.Synopsis),
		})
	}
	return rows
}

func flagRows(st styles, commandName string, defs cli.Flags) [][2]string {
	flags := map[string]cmdutil.FlagInfo{
		"help": {Name: "help", Short: "h", Usage: "help for " + commandName, Default: "false", Bool: true},
	}
	for _, def := range defs {
		// A command's own flag replaces an inherited one of the same name.
		flag := cmdutil.DescribeFlag(def)
		flags[flag.Name] = flag
	}
	names := make([]string, 0, len(flags))
	for name, flag := range flags {
		if !flag.Hidden {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	plainDescription := st.description.UnsetTransform()
	rows := make([][2]string, 0, len(names))
	for _, name := range names {
		flag := flags[name]
		key := "--" + flag.Name
		if flag.Short != "" {
			key = "-" + flag.Short + " " + key
		}
		lines := strings.Split(flag.Usage, "\n")
		for i, line := range lines {
			switch {
			case line == "":
			case i > 0:
				lines[i] = plainDescription.Render(line)
			default:
				lines[i] = st.description.Render(line)
			}
		}
		description := strings.Join(lines, "\n")
		if !slices.Contains([]string{"", "false", "0", "[]"}, flag.Default) {
			description += st.flagDefault.Render(" (" + flag.Default + ")")
		}
		rows = append(rows, [2]string{st.plain.flag.Render(key), description})
	}
	return rows
}

func writeGroup(w io.Writer, st styles, space int, name string, rows [][2]string) {
	if len(rows) == 0 {
		return
	}
	_, _ = fmt.Fprintln(w, st.title.Render(name))
	for _, row := range rows {
		_, _ = fmt.Fprintln(w, lipgloss.JoinHorizontal(
			lipgloss.Left,
			lipgloss.NewStyle().PaddingLeft(longPad).Render(row[0]),
			strings.Repeat(" ", space-lipgloss.Width(row[0])),
			row[1],
		))
	}
}

func styleExamples(st styles, programName, text string) []string {
	if text == "" {
		return nil
	}
	var styled []string
	lines := strings.Split(text, "\n")
	var indent bool
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if (i == 0 || i == len(lines)-1) && line == "" {
			continue
		}
		styled = append(styled, styleExample(st, programName, line, indent))
		indent = len(line) > 1 && (line[len(line)-1] == '\\' || line[len(line)-1] == '|')
	}
	return styled
}

// shortcut: subcommand words are styled as arguments, which is all the current
// examples need because they start with "arcane", not the program name; resolve
// words against the command tree if examples start using the real name.
func styleExample(st styles, programName, line string, indent bool) string {
	if strings.HasPrefix(line, "# ") {
		return st.comment.Render(line)
	}

	code := st.code
	var inQuotes, foundProgram, redirecting bool
	args := strings.Fields(line)
	for i, arg := range args {
		quoteStart := arg[0] == '"' || arg[0] == '\''
		quoteEnd := arg[len(arg)-1] == '"' || arg[len(arg)-1] == '\''
		isFlag := arg[0] == '-'

		prefix := code.dimmed.Render(" ")
		if i == 0 {
			prefix = ""
			if indent {
				prefix = code.dimmed.Render("  ")
			}
		}

		isRedirect := slices.ContainsFunc(redirectPrefixes, func(p string) bool { return strings.HasPrefix(arg, p) })
		name, value, hasValue := strings.Cut(arg, "=")
		switch {
		case redirecting:
			redirecting = false
			args[i] = prefix + code.dimmed.Render(arg)
		case arg == "\\" && i == len(args)-1, slices.Contains([]string{"|", "||", "-", "&", "&&"}, arg):
			args[i] = prefix + code.dimmed.Render(arg)
		case isRedirect:
			redirecting = true
			args[i] = prefix + code.dimmed.Render(arg)
		case !foundProgram && inQuotes:
			inQuotes = !quoteEnd
			args[i] = prefix + code.quoted.Render(arg)
		case !foundProgram && hasValue:
			if strings.HasPrefix(value, `"`) {
				inQuotes = true
				args[i] = prefix + code.flag.Render(name+"=") + code.quoted.Render(value)
			} else {
				args[i] = prefix + code.flag.Render(name+"=") + code.argument.Render(value)
			}
		case !foundProgram && arg == programName:
			foundProgram = true
			args[i] = prefix + code.name.Render(arg)
		case inQuotes || quoteStart:
			inQuotes = !quoteEnd
			args[i] = prefix + code.quoted.Render(arg)
		case isFlag && hasValue:
			args[i] = prefix + code.flag.Render(name+"=") + code.argument.Render(value)
		case isFlag:
			args[i] = prefix + code.flag.Render(arg)
		default:
			args[i] = prefix + code.argument.Render(arg)
		}
	}
	return strings.Join(args, "")
}

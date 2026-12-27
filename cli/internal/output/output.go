package output

import (
	"cmp"
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/mattn/go-runewidth"

	kit "kit.getarcane.app"
)

const (
	ansiReset      = "\x1b[0m"
	minColumnWidth = 12
)

var (
	arcanePurple, textPrimary, textMuted, statusOnline, statusOffline, statusWarn                  color.Color
	successStyle, warnStyle, infoStyle, headerStyle, keyStyle, valueStyle                          lipgloss.Style
	statusOnlineStyle, statusOfflineStyle, statusWarnStyle, statusMutedStyle, enabledStyle         lipgloss.Style
	tableHeader, tableCell, tableOddRow, tableEvenRow, tableBorder, tablePlainCell, tablePlainHead lipgloss.Style

	ansiRegexp = regexp.MustCompile("\x1b\\[[0-9;]*[a-zA-Z]")

	tableWhitespaceReplacer = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

	colorEnabled = true
)

func init() { setTheme(true) }

func setTheme(dark bool) {
	c := lipgloss.LightDark(dark)
	arcanePurple = c(lipgloss.Color("#6d28d9"), lipgloss.Color("#a78bfa"))
	textPrimary = c(lipgloss.Color("#1f2937"), lipgloss.Color("#e5e7eb"))
	textMuted = c(lipgloss.Color("#64748b"), lipgloss.Color("#cbd5e1"))
	statusOnline = c(lipgloss.Color("#15803d"), lipgloss.Color("#4ade80"))
	statusOffline = c(lipgloss.Color("#b91c1c"), lipgloss.Color("#f87171"))
	statusWarn = c(lipgloss.Color("#b45309"), lipgloss.Color("#fbbf24"))
	successStyle = lipgloss.NewStyle().Foreground(statusOnline)
	warnStyle = lipgloss.NewStyle().Foreground(statusWarn)
	infoStyle = lipgloss.NewStyle().Foreground(arcanePurple)
	headerStyle = infoStyle.Bold(true)
	keyStyle = lipgloss.NewStyle().Foreground(textMuted)
	valueStyle = lipgloss.NewStyle().Foreground(textPrimary)
	statusOnlineStyle, statusOfflineStyle, statusWarnStyle = successStyle, lipgloss.NewStyle().Foreground(statusOffline), warnStyle
	statusMutedStyle = keyStyle
	enabledStyle = infoStyle
	tableCell = lipgloss.NewStyle().Padding(0, 1)
	tableHeader = tableCell.Foreground(arcanePurple).Bold(true).Align(lipgloss.Left)
	tableOddRow, tableEvenRow = tableCell.Foreground(textPrimary), tableCell.Foreground(textPrimary)
	tableBorder = lipgloss.NewStyle().Foreground(arcanePurple)
	tablePlainCell, tablePlainHead = tableCell, tableCell
}

//nolint:goprintffuncname // printf-style output helper; *f rename across call sites tracked separately
func Success(format string, a ...any) {
	msg := StripControl(fmt.Sprintf(format, a...))
	defer SuspendProgress()()
	_, _ = fmt.Fprintf(humanWriter(), "\n  %s\n", renderFor(humanWriter(), successStyle, ("✓ "+msg)))
}

//nolint:goprintffuncname // printf-style output helper; *f rename across call sites tracked separately
func Warning(format string, a ...any) {
	msg := StripControl(fmt.Sprintf(format, a...))
	defer SuspendProgress()()
	_, _ = fmt.Fprintf(Stderr(), "\n  %s\n", renderFor(Stderr(), warnStyle, msg))
}

//nolint:goprintffuncname // printf-style output helper; *f rename across call sites tracked separately
func Info(format string, a ...any) {
	msg := StripControl(fmt.Sprintf(format, a...))
	defer SuspendProgress()()
	_, _ = fmt.Fprintf(humanWriter(), "\n  %s\n", renderFor(humanWriter(), infoStyle, msg))
}

//nolint:goprintffuncname // printf-style output helper; *f rename across call sites tracked separately
func Header(format string, a ...any) {
	msg := StripControl(fmt.Sprintf(format, a...))
	defer SuspendProgress()()
	_, _ = fmt.Fprintf(humanWriter(), "\n  %s\n", renderFor(humanWriter(), headerStyle, msg))
}

func KeyValue(key string, value any) {
	text := displayText(key, value)
	if text == "" {
		return
	}
	switch strings.ToLower(key) {
	case "status", "state":
		text = TintStatus(text)
	}
	defer SuspendProgress()()
	_, _ = fmt.Fprintf(humanWriter(), "  %s %s\n", renderFor(humanWriter(), keyStyle, fmt.Sprintf("%-24s", key)), renderFor(humanWriter(), valueStyle, text))
}

func Time(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Local().Format("2006-01-02 15:04:05")
}

func Duration(value time.Duration) string {
	switch {
	case value >= time.Hour:
		value = value.Round(time.Minute)
	case value >= time.Minute:
		value = value.Round(time.Second)
	case value >= time.Second:
		value = value.Round(100 * time.Millisecond)
	case value >= time.Millisecond:
		value = value.Round(time.Millisecond)
	case value > 0:
		return "<1ms"
	}
	text := value.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

func StripControl(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, ansi.Strip(text))
}

func displayText(label string, value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case bool:
		return kit.Ternary(v, "Yes", "No")
	case time.Time:
		return Time(v)
	case *time.Time:
		return Time(kit.FromPtr(v))
	case *string:
		return displayText(label, kit.FromPtr(v))
	case []string:
		return StripControl(strings.Join(v, ", "))
	case string:
		switch strings.ToUpper(label) {
		case "CREATED", "UPDATED", "MODIFIED", "REPLACED", "STARTED", "COMPLETED", "COMPLETED AT", "CHECKED", "JOINED", "BUILD TIME", "LAST LOGIN", "LAST RUN":
			if parsed, err := time.Parse(time.RFC3339, v); err == nil {
				return Time(parsed)
			}
		}
		return StripControl(v)
	default:
		return StripControl(fmt.Sprint(v))
	}
}

func Count(count int, plural string) string {
	if count != 1 {
		return fmt.Sprintf("%d %s", count, plural)
	}
	noun, rest, _ := strings.Cut(plural, " with ")
	switch {
	case strings.HasSuffix(noun, "ies"):
		noun = strings.TrimSuffix(noun, "ies") + "y"
	case strings.HasSuffix(noun, "ches"), strings.HasSuffix(noun, "sses"):
		noun = strings.TrimSuffix(noun, "es")
	default:
		noun = strings.TrimSuffix(noun, "s")
	}
	if rest != "" {
		noun += " with " + rest
	}
	return "1 " + noun
}

func Showing(shown int, total int64, label string) {
	defer SuspendProgress()()
	_, _ = fmt.Fprintf(humanWriter(), "\n  Showing: %d/%d %s\n", shown, total, label)
}

func TintStatus(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || ansiRegexp.MatchString(trimmed) || !colorsEnabled() || !IsTerminal(Stdout()) {
		return value
	}
	lower := strings.ToLower(trimmed)

	switch {
	case lower == "ok" || lower == "succeeded" || lower == "success" || lower == "online" || lower == "running" || lower == "healthy" || lower == "active" || strings.HasPrefix(lower, "up"):
		return statusOnlineStyle.Render(trimmed)
	case lower == "fail" || lower == "error" || lower == "offline" || lower == "stopped" || lower == "exited" ||
		lower == "dead" || lower == "unhealthy" || lower == "failed" || strings.HasPrefix(lower, "down"):
		return statusOfflineStyle.Render(trimmed)
	case lower == "warn" || lower == "warning" || lower == "paused" || lower == "restarting" || lower == "starting" || lower == "created" || lower == "degraded":
		return statusWarnStyle.Render(trimmed)
	default:
		return statusMutedStyle.Render(trimmed)
	}
}

func TintEnabled(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || ansiRegexp.MatchString(trimmed) || !colorsEnabled() || !IsTerminal(Stdout()) {
		return value
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case "true", "yes", "enabled", "on":
		return enabledStyle.Render(trimmed)
	case "false", "no", "disabled", "off":
		return statusMutedStyle.Render(trimmed)
	default:
		return value
	}
}

func TintYesNo(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || ansiRegexp.MatchString(trimmed) || !colorsEnabled() || !IsTerminal(Stdout()) {
		return value
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case "true", "yes", "y", "in use":
		return statusOnlineStyle.Render(trimmed)
	case "false", "no", "n":
		return statusMutedStyle.Render(trimmed)
	default:
		return value
	}
}

func TintInsecure(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || ansiRegexp.MatchString(trimmed) || !colorsEnabled() || !IsTerminal(Stdout()) {
		return value
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case "true", "yes", "y", "insecure":
		return statusWarnStyle.Render(trimmed)
	case "false", "no", "n":
		return statusMutedStyle.Render(trimmed)
	default:
		return value
	}
}

func Table(headers []string, rows [][]string) error {
	defer SuspendProgress()()
	if _, spacingErr := fmt.Fprintln(humanWriter()); spacingErr != nil {
		return fmt.Errorf("failed to print table: %w", spacingErr)
	}

	n := len(headers)
	if n == 0 {
		return nil
	}

	displayRows := make([][]string, len(rows))
	for i, row := range rows {
		displayRows[i] = make([]string, n)
		copy(displayRows[i], row)
		for col, cell := range displayRows[i] {
			displayRows[i][col] = cmp.Or(displayText(headers[col], cell), "-")
		}
	}
	rows = displayRows
	if colorsEnabled() && IsTerminal(Stdout()) {
		for _, row := range rows {
			for col, header := range headers {
				switch strings.ToUpper(strings.TrimSpace(header)) {
				case "STATUS", "STATE", "LAST STATUS":
					row[col] = TintStatus(row[col])
				case "ENABLED":
					row[col] = TintEnabled(row[col])
				case "IN USE":
					row[col] = TintYesNo(row[col])
				case "INSECURE":
					row[col] = TintInsecure(row[col])
				}
			}
		}
	}
	headers, rows = fitTableToTerminal(headers, rows)

	t := table.New().Border(lipgloss.NormalBorder()).Headers(headers...)

	if colorsEnabled() && IsTerminal(Stdout()) {
		t = t.BorderStyle(tableBorder).
			StyleFunc(func(row, col int) lipgloss.Style {
				switch {
				case row == table.HeaderRow:
					return tableHeader
				case row%2 == 0:
					return tableEvenRow
				default:
					return tableOddRow
				}
			})
	} else {
		t = t.StyleFunc(func(row, col int) lipgloss.Style {
			return kit.Ternary(row == table.HeaderRow, tablePlainHead, tablePlainCell)
		})
	}

	if len(rows) > 0 {
		t = t.Rows(rows...)
	}

	if _, tableErr := fmt.Fprintln(humanWriter(), t.String()); tableErr != nil {
		return fmt.Errorf("failed to print table: %w", tableErr)
	}
	return nil
}

func fitTableToTerminal(headers []string, rows [][]string) ([]string, [][]string) {
	if len(headers) == 0 {
		return headers, rows
	}

	columnCount := len(headers)
	displayHeaders := make([]string, columnCount)
	for i, header := range headers {
		displayHeaders[i] = strings.TrimSpace(tableWhitespaceReplacer.Replace(header))
	}

	displayRows := rows
	for _, row := range displayRows {
		for col := range columnCount {
			row[col] = strings.TrimSpace(tableWhitespaceReplacer.Replace(row[col]))
		}
	}

	fd, ok := Stdout().(fileDescriptor)
	if !ok || !term.IsTerminal(fd.Fd()) {
		return displayHeaders, displayRows
	}

	terminalWidth, _, err := term.GetSize(fd.Fd())
	if err != nil || terminalWidth <= 0 {
		return displayHeaders, displayRows
	}

	columnWidths := make([]int, columnCount)
	for i, header := range displayHeaders {
		columnWidths[i] = max(1, runewidth.StringWidth(ansiRegexp.ReplaceAllString(header, "")))
	}

	for _, row := range displayRows {
		for col := range columnCount {
			columnWidths[col] = max(columnWidths[col], runewidth.StringWidth(ansiRegexp.ReplaceAllString(row[col], "")))
		}
	}

	availableContentWidth := terminalWidth - (3*columnCount + 1)
	if availableContentWidth <= 0 {
		return displayHeaders, displayRows
	}

	fitWidths := fitColumnWidths(displayHeaders, columnWidths, availableContentWidth)
	for i, header := range displayHeaders {
		displayHeaders[i] = truncateVisible(header, fitWidths[i])
	}

	for _, row := range displayRows {
		for col := range columnCount {
			row[col] = truncateVisible(row[col], fitWidths[col])
		}
	}

	return displayHeaders, displayRows
}

func truncateVisible(value string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if runewidth.StringWidth(ansiRegexp.ReplaceAllString(value, "")) <= maxWidth {
		return value
	}

	plain := ansiRegexp.ReplaceAllString(value, "")
	truncated := "…"
	if maxWidth > 1 {
		truncated = runewidth.Truncate(plain, maxWidth, "…")
	}

	codes := ansiRegexp.FindAllString(value, -1)
	if len(codes) == 0 || !strings.HasPrefix(value, codes[0]) {
		return truncated
	}
	return codes[0] + truncated + ansiReset
}

func fitColumnWidths(headers []string, widths []int, available int) []int {
	fitted := slices.Clone(widths)

	if len(fitted) == 0 {
		return fitted
	}

	available = max(available, len(fitted))

	current := 0
	for _, width := range fitted {
		current += width
	}
	for current > available {
		idx, maxWidth := -1, minColumnWidth
		for i, width := range fitted {
			if width > maxWidth && !strings.HasSuffix(headers[i], "ID") {
				idx, maxWidth = i, width
			}
		}
		if idx < 0 {
			maxWidth = 1
			for i, width := range fitted {
				if width > maxWidth {
					idx, maxWidth = i, width
				}
			}
		}
		if idx < 0 {
			break
		}
		fitted[idx]--
		current--
	}

	return fitted
}

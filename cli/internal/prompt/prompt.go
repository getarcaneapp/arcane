package prompt

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"getarcane.dev/cli/v3/internal/output"
)

type (
	selectItem struct {
		title string
		index int
	}

	selectModel struct {
		list   list.Model
		choice int
		done   bool
	}
)

func IsInteractive() bool {
	return term.IsTerminal(os.Stdin.Fd())
}

func Select(label string, options []string) (int, error) {
	if len(options) == 0 {
		return -1, fmt.Errorf("no %s options available", label)
	}
	if !IsInteractive() {
		return -1, errors.New("interactive terminal required")
	}

	defer output.SuspendProgress()()
	items := make([]list.Item, len(options))
	titles := make([]string, len(options))
	for i, option := range options {
		titles[i] = strings.Join(strings.Fields(output.StripControl(option)), " ")
		items[i] = selectItem{index: i, title: titles[i]}
	}

	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = false
	delegate.SetSpacing(0)
	model := selectModel{list: list.New(items, delegate, 0, 0), choice: -1}
	model.list.Title = "Select " + cmp.Or(label, "an option")
	model.list.SetShowStatusBar(false)
	finalModel, err := tea.NewProgram(model, tea.WithOutput(output.Stderr())).Run()
	if err != nil {
		return -1, err
	}

	result, ok := finalModel.(selectModel)
	if !ok {
		return -1, errors.New("failed to read selection")
	}
	if result.choice < 0 {
		return -1, errors.New("selection canceled")
	}
	if result.choice >= len(options) {
		return -1, errors.New("selection out of range")
	}

	_, _ = fmt.Fprintf(output.Stderr(), "Selected %s: %s\n", cmp.Or(label, "option"), titles[result.choice])
	return result.choice, nil
}

func (i selectItem) Title() string { return i.title }

func (i selectItem) Description() string { return "" }

func (i selectItem) FilterValue() string { return i.title }

func (m selectModel) Init() tea.Cmd {
	return nil
}

func (m selectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(max(msg.Width, 20), max(min(msg.Height-2, len(m.list.Items())+6), 8))
		return m, nil
	case tea.KeyPressMsg:
		key := msg.String()
		filtering := m.list.FilterState() == list.Filtering
		switch {
		case key == "ctrl+c", !filtering && (key == "q" || key == "esc"):
			m.done = true
			return m, tea.Quit
		case !filtering && key == "enter":
			m.done = true
			selected, ok := m.list.SelectedItem().(selectItem)
			if ok {
				m.choice = selected.index
			}
			return m, tea.Quit
		}
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m selectModel) View() tea.View {
	if m.done {
		return tea.NewView("")
	}
	return tea.NewView("\n" + m.list.View())
}

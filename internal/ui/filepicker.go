package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	// filePickerRows is the number of files listed at once.
	filePickerRows = 12
	currentTag     = " current"
)

// filePicker jumps to another file of the change: typing filters the files
// by path, ↑/↓ choose and enter opens the diff of the chosen one.
type filePicker struct {
	paths   []string
	current int
	// matches are the indexes of the files matching the filter.
	matches []int
	cursor  int
	offset  int
	input   textinput.Model
	open    func(index int) tea.Cmd
}

func newFilePicker(paths []string, current int, open func(int) tea.Cmd) *filePicker {
	in := textinput.New()
	in.Prompt = "› "
	in.PromptStyle = hintKeyStyle
	in.Placeholder = "filter by path"
	in.Focus()
	p := &filePicker{paths: paths, current: current, input: in, open: open}
	p.filter()
	return p
}

// filter keeps the files whose path holds every word of the filter, the
// cursor on the current file when it matches.
func (p *filePicker) filter() {
	words := strings.Fields(strings.ToLower(p.input.Value()))
	p.matches, p.cursor, p.offset = p.matches[:0], 0, 0
	for i, path := range p.paths {
		lower := strings.ToLower(path)
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(lower, w)
		}
		if ok {
			if i == p.current {
				p.cursor = len(p.matches)
			}
			p.matches = append(p.matches, i)
		}
	}
	p.scroll()
}

func (p *filePicker) scroll() {
	p.offset = min(p.offset, p.cursor)
	p.offset = max(p.offset, p.cursor-filePickerRows+1)
}

func (p *filePicker) update(key tea.KeyMsg) (bool, tea.Cmd) {
	switch key.String() {
	case "esc":
		return true, nil
	case "enter":
		if len(p.matches) == 0 {
			return false, nil
		}
		return true, p.open(p.matches[p.cursor])
	case "up", "ctrl+p", "shift+tab":
		p.cursor = max(p.cursor-1, 0)
		p.scroll()
		return false, nil
	case "down", "ctrl+n", "tab":
		p.cursor = min(p.cursor+1, max(len(p.matches)-1, 0))
		p.scroll()
		return false, nil
	}
	before := p.input.Value()
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(key)
	if p.input.Value() != before {
		p.filter()
	}
	return false, cmd
}

func (p *filePicker) hints() string {
	return keyHints("enter", "open", "↑/↓", "choose", "type", "filter", "esc", "cancel")
}

func (p *filePicker) view(width int) string {
	pathWidth := min(max(width-16, 20), 90)
	p.input.Width = pathWidth - 4
	lines := []string{confirmTitle.Render(fmt.Sprintf("Files (%d)", len(p.paths))), "", p.input.View(), ""}
	if p.offset > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("  ↑ %d more", p.offset)))
	}
	end := min(p.offset+filePickerRows, len(p.matches))
	for row := p.offset; row < end; row++ {
		i := p.matches[row]
		mark, base := "  ", lipgloss.NewStyle()
		if row == p.cursor {
			mark, base = hintKeyStyle.Render("▶ "), base.Background(selectedBg)
		}
		tag := strings.Repeat(" ", len(currentTag))
		if i == p.current {
			tag = dimStyle.Render(currentTag)
		}
		line := mark + renderPath(p.paths[i], pathWidth-len(currentTag), base, row == p.cursor) + tag
		lines = append(lines, line)
	}
	if n := len(p.matches) - end; n > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("  ↓ %d more", n)))
	}
	if len(p.matches) == 0 {
		lines = append(lines, dimStyle.Render("  no file matches"))
	}
	return confirmBox.Render(strings.Join(lines, "\n"))
}

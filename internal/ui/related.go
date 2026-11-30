package ui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/peano88/gerardo/internal/gerrit"
)

// relatedShown is the number of related changes listed around a change.
const relatedShown = 4

// chainPosition returns the index of change number in a relation chain,
// ordered as Gerrit does: the changes stacked on it, it, then its parents.
func chainPosition(number int, related []gerrit.RelatedChangeInfo) int {
	return slices.IndexFunc(related, func(r gerrit.RelatedChangeInfo) bool { return r.Number == number })
}

// parentOf returns the change number is stacked on.
func parentOf(number int, related []gerrit.RelatedChangeInfo) (gerrit.RelatedChangeInfo, bool) {
	i := chainPosition(number, related)
	if i < 0 || i+1 >= len(related) {
		return gerrit.RelatedChangeInfo{}, false
	}
	return related[i+1], true
}

// openParents returns the open changes number is stacked on, submitted with
// it, the nearest last.
func openParents(number int, related []gerrit.RelatedChangeInfo) []gerrit.RelatedChangeInfo {
	i := chainPosition(number, related)
	if i < 0 {
		return nil
	}
	var out []gerrit.RelatedChangeInfo
	for _, r := range related[i+1:] {
		if r.Status != "NEW" {
			break
		}
		out = append([]gerrit.RelatedChangeInfo{r}, out...)
	}
	return out
}

// relationChain lists the related changes nearest to change number, its
// parents first, at most relatedShown of them.
func relationChain(number int, related []gerrit.RelatedChangeInfo, width int) string {
	cur := chainPosition(number, related)
	if cur < 0 || len(related) < 2 {
		return ""
	}
	parents := min(len(related)-1-cur, relatedShown)
	children := min(cur, relatedShown-parents)
	from, to := cur-children, cur+parents

	var b strings.Builder
	b.WriteString(headingStyle.Render(fmt.Sprintf("Relation chain (%d)", len(related))) + "\n")
	if from > 0 {
		b.WriteString("  " + dimStyle.Render(fmt.Sprintf("↑ %d more stacked on top", from)) + "\n")
	}
	for i := from; i <= to; i++ {
		b.WriteString(relatedLine(related, i, cur, width) + "\n")
	}
	if n := len(related) - 1 - to; n > 0 {
		b.WriteString("  " + dimStyle.Render(fmt.Sprintf("↓ %d more below", n)) + "\n")
	}
	return b.String()
}

func relatedLine(related []gerrit.RelatedChangeInfo, i, cur, width int) string {
	r := related[i]
	mark := "  "
	subject := r.Commit.Subject
	if i == cur {
		mark, subject = cursorStyle.Render("▸ "), titleStyle.Render(subject)+dimStyle.Render(" (this change)")
	}
	var tags []string
	switch {
	case i == cur+1:
		tags = append(tags, "parent")
	case i < cur:
		tags = append(tags, "stacked on it")
	}
	if r.Status != "NEW" {
		tags = append(tags, strings.ToLower(r.Status))
	} else if i > cur && r.Submittable != nil && !*r.Submittable {
		tags = append(tags, unresolvedSt.Render("not ready"))
	}
	if i == cur+1 && r.RevisionNumber < r.CurrentRevisionNumber {
		tags = append(tags, unresolvedSt.Render(fmt.Sprintf("based on PS%d of %d", r.RevisionNumber, r.CurrentRevisionNumber)))
	}
	line := mark + numberStyle.Render(fmt.Sprintf("%-7d", r.Number)) + " " + subject
	if len(tags) > 0 {
		line += dimStyle.Render("  · ") + strings.Join(tags, dimStyle.Render(" · "))
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(line)
}

// notSubmittable explains why the change cannot be submitted, naming the
// changes below it that are not ready when Gerrit tells.
func (s *changeScreen) notSubmittable(reason string) string {
	var blocked []string
	for _, r := range openParents(s.number, s.related) {
		if r.Submittable != nil && !*r.Submittable {
			blocked = append(blocked, fmt.Sprintf("%d (%s)", r.Number, r.Commit.Subject))
		}
	}
	switch {
	case len(blocked) > 0:
		return "submitted with the changes it is stacked on, not ready: " + strings.Join(blocked, ", ")
	case reason != "":
		return "not submittable: " + reason
	}
	return "the change is not submittable yet: check its votes and requirements"
}

// openParent shows the change this one is stacked on.
func (s *changeScreen) openParent() tea.Cmd {
	p, ok := parentOf(s.number, s.related)
	if !ok {
		s.notice = notice{text: "the change is not stacked on another one"}
		return nil
	}
	return push(newChangeScreen(s.client, p.Number))
}

// openRelated lists the relation chain to open one of its changes.
func (s *changeScreen) openRelated() {
	cur := chainPosition(s.number, s.related)
	if cur < 0 || len(s.related) < 2 {
		s.notice = notice{text: "the change has no related change"}
		return
	}
	s.dialog = &relatedMenu{related: s.related, current: cur, cursor: min(cur+1, len(s.related)-1), open: func(n int) tea.Cmd {
		return push(newChangeScreen(s.client, n))
	}}
}

// relatedMenu picks a change of a relation chain.
type relatedMenu struct {
	related []gerrit.RelatedChangeInfo
	current int
	cursor  int
	open    func(number int) tea.Cmd
}

func (m *relatedMenu) update(key tea.KeyMsg) (bool, tea.Cmd) {
	switch key.String() {
	case "esc", "q":
		return true, nil
	case "enter":
		if m.cursor == m.current {
			return true, nil
		}
		return true, m.open(m.related[m.cursor].Number)
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.related)-1)
	}
	return false, nil
}

func (m *relatedMenu) hints() string {
	return keyHints("enter", "open", "↑/↓", "choose", "esc", "cancel")
}

func (m *relatedMenu) view(width int) string {
	lines := []string{confirmTitle.Render("Relation chain"), dimStyle.Render("stacked on top first, the parents below"), ""}
	for i := range m.related {
		mark := "  "
		if i == m.cursor {
			mark = hintKeyStyle.Render("▶ ")
		}
		lines = append(lines, mark+relatedLine(m.related, i, m.current, min(width-14, 100)))
	}
	return confirmBox.Render(strings.Join(lines, "\n"))
}

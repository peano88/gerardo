package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/peano88/gerardo/internal/gerrit"
)

var (
	accent        = lipgloss.Color("12")
	selectedBg    = lipgloss.AdaptiveColor{Light: "254", Dark: "236"}
	sectionStyle  = lipgloss.NewStyle().Bold(true).Foreground(accent)
	columnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Bold(true)
	numberStyle   = lipgloss.NewStyle().Foreground(accent)
	approvedStyle = addStyle.Bold(true)
	rejectedStyle = delStyle.Bold(true)
	attention     = lipgloss.Color("3")
	attentionDot  = lipgloss.NewStyle().Foreground(attention).Render("●")
	unresolvedSt  = lipgloss.NewStyle().Foreground(attention)
)

const (
	listGutter = 3
	cellGap    = "  "
)

type dashColumns struct {
	number, subject, owner, vote, comments, updated int
	// created shows when the changes were created rather than updated.
	created bool
}

// date is the time shown in the date column for c.
func (cols dashColumns) date(c *gerrit.ChangeInfo) time.Time {
	if cols.created {
		return c.Created.Time
	}
	return c.Updated.Time
}

func newDashColumns(width int, compact bool) dashColumns {
	c := dashColumns{number: 7, owner: 24, vote: 2, comments: 3, updated: 4}
	if compact {
		c.owner = 14
	}
	fixed := listGutter + c.number + c.owner + 2*c.vote + c.comments + c.updated + 6*len(cellGap)
	c.subject = max(width-fixed, 10)
	return c
}

// changeIndexes returns the positions of the selectable items: the changes
// and the headers of folded groups.
func (d *dashboard) changeIndexes() []int {
	var idx []int
	for i, it := range d.items {
		if it.change != nil || it.folded {
			idx = append(idx, i)
		}
	}
	return idx
}

// move moves the cursor by delta changes, skipping unfolded headers.
func (d *dashboard) move(delta int) {
	idx := d.changeIndexes()
	if len(idx) == 0 {
		d.cursor = 0
		return
	}
	k := 0
	for i, v := range idx {
		if v <= d.cursor {
			k = i
		}
	}
	d.cursor = idx[min(max(k+delta, 0), len(idx)-1)]
	d.scroll()
}

// selectNumber puts the cursor on change n, or on the first change.
func (d *dashboard) selectNumber(n int) {
	idx := d.changeIndexes()
	d.cursor = 0
	if len(idx) > 0 {
		d.cursor = idx[0]
	}
	for _, i := range idx {
		if c := d.items[i].change; c != nil && c.Number == n {
			d.cursor = i
		}
	}
	d.scroll()
}

// listHeight is the number of item lines below the column header.
func (d *dashboard) listHeight() int {
	return max(d.height-1, 1)
}

// scroll keeps the cursor visible, with the header of its section when it
// is the first change of it, and the more row when it is the last.
func (d *dashboard) scroll() {
	h := d.listHeight()
	rows := len(d.items)
	if d.more {
		rows++
	}
	top, bottom := d.cursor, d.cursor
	for top > 0 && d.items[top-1].change == nil {
		top--
	}
	if d.more && bottom == len(d.items)-1 {
		bottom++
	}
	if top < d.offset {
		d.offset = top
	}
	if bottom >= d.offset+h {
		d.offset = bottom - h + 1
	}
	d.offset = min(max(d.offset, 0), max(rows-h, 0))
}

func (d *dashboard) listView(width int) string {
	cols := newDashColumns(width, d.split())
	cols.created = d.order == "created"
	lines := []string{d.columnHeader(cols)}
	if len(d.items) == 0 && !d.loading {
		lines = append(lines, strings.Repeat(" ", listGutter)+dimStyle.Render("No changes match "+d.query))
	}
	end := min(len(d.items), d.offset+d.listHeight())
	for i := d.offset; i < end; i++ {
		switch {
		case d.items[i].folded:
			lines = append(lines, foldedLine(d.items[i], width, i == d.cursor))
		case d.items[i].project:
			lines = append(lines, projectLine(d.items[i].header))
		case d.items[i].change == nil:
			lines = append(lines, sectionLine(d.items[i].header, width))
		default:
			lines = append(lines, changeLine(d.items[i].change, cols, i == d.cursor, d.needsAttention(d.items[i].change)))
		}
	}
	if d.more && end == len(d.items) && end-d.offset < d.listHeight() {
		more := "↓ more changes"
		if d.loadingMore {
			more = "loading more…"
		}
		lines = append(lines, strings.Repeat(" ", listGutter)+dimStyle.Render(more))
	}
	return lipgloss.NewStyle().Width(width).Height(d.height).Render(strings.Join(lines, "\n"))
}

func (d *dashboard) needsAttention(c *gerrit.ChangeInfo) bool {
	return d.self != nil && c.NeedsAttention(d.self.AccountID)
}

// TitleInfo shows the query, with the number of changes and of those
// waiting on the user.
func (d *dashboard) TitleInfo() string {
	info := []string{dimStyle.Render(d.query)}
	listed, hidden := d.listed()
	switch {
	case d.showHidden:
		info = append(info, unresolvedSt.Render("showing filtered changes"))
	case hidden > 0:
		info = append(info, dimStyle.Render(fmt.Sprintf("⊘ %d in %s hidden", hidden, summarize(paths.patterns, 2))))
	}
	if !d.loading {
		waiting := 0
		for i := range listed {
			if d.needsAttention(&listed[i]) {
				waiting++
			}
		}
		if waiting > 0 {
			info = append(info, attentionDot+" "+unresolvedSt.Render(fmt.Sprintf("%d waiting on you", waiting)))
		}
		count := fmt.Sprintf("%d changes", len(listed))
		if d.more {
			count = fmt.Sprintf("%d+ changes", len(listed))
		}
		info = append(info, dimStyle.Render(count))
		if d.more && (d.order != "updated" || d.reversed) {
			info = append(info, unresolvedSt.Render("sorted among those loaded"))
		}
	}
	return strings.Join(info, dimStyle.Render("  ·  "))
}

// sorted marks the title of the column the list is sorted by.
func (d *dashboard) sorted(order, title string) string {
	switch {
	case d.order != order:
		return title
	case d.reversed:
		return title + "↑"
	}
	return title + "↓"
}

// dateOrder is the order of the date column: the age of the changes when
// sorted by creation, else their last update.
func (d *dashboard) dateOrder() string {
	if d.order == "created" {
		return "created"
	}
	return "updated"
}

func (d *dashboard) dateColumn() string {
	if d.order == "created" {
		return "Age"
	}
	return "Upd"
}

func (d *dashboard) columnHeader(c dashColumns) string {
	cell := func(s string, w int, right bool) string {
		return renderCell(columnStyle, lipgloss.NewStyle(), s, w, right)
	}
	return strings.Repeat(" ", listGutter) + strings.Join([]string{
		cell(d.sorted("number", "#"), c.number, true),
		cell("Subject", c.subject, false),
		cell("Owner", c.owner, false),
		cell("CR", c.vote, false),
		cell("V", c.vote, false),
		cell("Cmt", c.comments, true),
		cell(d.sorted(d.dateOrder(), d.dateColumn()), c.updated, true),
	}, cellGap)
}

func sectionLine(title string, width int) string {
	rule := max(width-listGutter-ansi.StringWidth(title)-1, 0)
	return strings.Repeat(" ", listGutter) + sectionStyle.Render(title) + " " + dimStyle.Render(strings.Repeat("─", rule))
}

// foldedLine is the header of a folded group, which the cursor can be on.
func foldedLine(it dashItem, width int, selected bool) string {
	base := lipgloss.NewStyle()
	bar := " "
	if selected {
		base, bar = base.Background(selectedBg), "▌"
	}
	title := strings.TrimPrefix(it.header, "▾ ")
	nameStyle := sectionStyle
	if it.project {
		name, count, _ := strings.Cut(title, " · ")
		title, nameStyle = name+dimStyle.Inherit(base).Render(" · "+count), numberStyle.Bold(true)
	}
	text := lipgloss.NewStyle().Foreground(accent).Inherit(base).Render(bar) + base.Render(strings.Repeat(" ", listGutter-1)) +
		sectionStyle.Inherit(base).Render("▸ ") + nameStyle.Inherit(base).Render(title) + dimStyle.Inherit(base).Render(" folded")
	return base.Width(width).Render(text)
}

func projectLine(title string) string {
	name, count, _ := strings.Cut(title, " · ")
	return strings.Repeat(" ", listGutter+2) + numberStyle.Bold(true).Render(name) + dimStyle.Render(" · "+count)
}

func changeLine(c *gerrit.ChangeInfo, cols dashColumns, selected, attn bool) string {
	base := lipgloss.NewStyle()
	bar := " "
	if selected {
		base = base.Background(selectedBg)
		bar = "▌"
	}
	dot := " "
	if attn {
		dot = "●"
	}
	gutter := lipgloss.NewStyle().Foreground(accent).Inherit(base).Render(bar) +
		lipgloss.NewStyle().Foreground(attention).Inherit(base).Render(dot) + base.Render(" ")

	subject, subjectStyle := c.Subject, lipgloss.NewStyle()
	if c.WorkInProgress {
		subject, subjectStyle = "[WIP] "+subject, dimStyle
	}
	if selected {
		subjectStyle = subjectStyle.Bold(true)
	}
	cr, crStyle := voteCell(c.Labels["Code-Review"])
	v, vStyle := voteCell(c.Labels["Verified"])

	gap := base.Render(cellGap)
	return gutter + strings.Join([]string{
		renderCell(numberStyle, base, strconv.Itoa(c.Number), cols.number, true),
		renderCell(subjectStyle, base, subject, cols.subject, false),
		renderCell(lipgloss.NewStyle(), base, c.Owner.DisplayName(), cols.owner, false),
		renderCell(crStyle, base, cr, cols.vote, false),
		renderCell(vStyle, base, v, cols.vote, false),
		renderCell(unresolvedSt, base, unresolved(c.UnresolvedCommentCount), cols.comments, true),
		renderCell(dimStyle, base, relativeTime(cols.date(c)), cols.updated, true),
	}, gap)
}

// renderCell truncates s to w columns and pads it, on the row's background.
func renderCell(st, row lipgloss.Style, s string, w int, right bool) string {
	st = st.Inherit(row).Width(w)
	if right {
		st = st.Align(lipgloss.Right)
	}
	return st.Render(ansi.Truncate(s, w, "…"))
}

func unresolved(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// voteCell shows the decisive vote of a label: ✓ approved, ✗ rejected.
func voteCell(l gerrit.LabelInfo) (string, lipgloss.Style) {
	switch {
	case l.Rejected != nil:
		return "✗", rejectedStyle
	case l.Approved != nil:
		return "✓", approvedStyle
	case l.Disliked != nil:
		return "-1", delStyle
	case l.Recommended != nil:
		return "+1", addStyle
	default:
		return "", dimStyle
	}
}

// summarize lists the first n items, and how many others there are.
func summarize(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(items[:n], ", "), len(items)-n)
}

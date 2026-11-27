package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/peano88/gerardo/internal/gerrit"
)

// sideLine returns the line of row t on the left side of the diff, the
// parent or base one, or on the right one.
func sideLine(t rowTarget, left bool) (diffLine, int, bool) {
	var lines []diffLine
	if t.hasLine {
		lines = append(lines, t.line)
	}
	if t.hasAlt {
		lines = append(lines, t.alt)
	}
	for _, l := range lines {
		switch {
		case left && l.kind != lineAdded && l.a > 0:
			return l, l.a, true
		case !left && l.kind != lineDeleted && l.b > 0:
			return l, l.b, true
		}
	}
	return diffLine{}, 0, false
}

// lineSelection is a range of lines of one side of the diff, from a row to
// the cursor.
type lineSelection struct {
	anchor int
	left   bool
}

// selectedLines are the lines of a selection, with their text.
type selectedLines struct {
	start, end int
	left       bool
	text       map[int]string
}

// complete tells whether every line of the selection is shown.
func (l selectedLines) complete() bool {
	for n := l.start; n <= l.end; n++ {
		if _, ok := l.text[n]; !ok {
			return false
		}
	}
	return true
}

func (l selectedLines) lines() []string {
	out := make([]string, 0, l.end-l.start+1)
	for n := l.start; n <= l.end; n++ {
		out = append(out, l.text[n])
	}
	return out
}

// commentRange covers the selected lines, from the start of the first to
// the end of the last.
func (l selectedLines) commentRange() *gerrit.CommentRange {
	return &gerrit.CommentRange{StartLine: l.start, EndLine: l.end, EndCharacter: utf16Len(l.text[l.end])}
}

func (l selectedLines) where() string {
	if l.start == l.end {
		return fmt.Sprintf("line %d", l.start)
	}
	return fmt.Sprintf("lines %d–%d", l.start, l.end)
}

// startSelection starts a selection on the cursor line, on its side.
func (s *diffScreen) startSelection() {
	t := s.target()
	if !t.hasLine {
		s.notice = "move the cursor to a diff line to select lines"
		return
	}
	left := t.line.kind == lineDeleted
	if t.hasAlt && !left {
		if _, _, ok := sideLine(t, false); !ok {
			left = true
		}
	}
	s.selection = &lineSelection{anchor: s.cursor, left: left}
	s.refresh()
}

// selectedLines returns the lines from the selection anchor to the cursor,
// or the cursor line without a selection.
func (s *diffScreen) selectedLines() (selectedLines, bool) {
	from, to, left := s.cursor, s.cursor, false
	if sel := s.selection; sel != nil {
		from, to, left = min(sel.anchor, s.cursor), max(sel.anchor, s.cursor), sel.left
	} else if t := s.target(); t.hasLine {
		left = t.line.kind == lineDeleted
	}
	sel := selectedLines{left: left, text: map[int]string{}}
	for row := from; row <= to && row < len(s.rendered.targets); row++ {
		l, n, ok := sideLine(s.rendered.targets[row], left)
		if !ok {
			continue
		}
		if sel.start == 0 || n < sel.start {
			sel.start = n
		}
		sel.end = max(sel.end, n)
		sel.text[n] = l.text
	}
	return sel, sel.start > 0
}

// rangeInput returns the draft for a comment on lines, and the patch set to
// put it on: the left side is the parent of the target, or the base.
func (s *diffScreen) rangeInput(lines selectedLines) (gerrit.CommentInput, string) {
	in := gerrit.CommentInput{Path: s.path(), Line: lines.end, Range: lines.commentRange(), Unresolved: new(true)}
	if lines.left && s.rng.base == 0 {
		in.Side = gerrit.SideParent
	}
	return in, s.rng.revision(lines.left)
}

// commentLines comments on the selected lines.
func (s *diffScreen) commentLines() tea.Cmd {
	lines, ok := s.selectedLines()
	s.selection = nil
	s.refresh()
	if !ok {
		s.notice = "the selection has no line to comment on"
		return nil
	}
	in, revision := s.rangeInput(lines)
	context := []string{fmt.Sprintf("New comment on %s, %s (PS%s)", s.path(), lines.where(), revision), ""}
	for _, l := range lines.lines() {
		context = append(context, "    "+l)
	}
	return openEditor("", context, draftRequest{revision: revision, input: in})
}

// suggestEdit opens the editor with the selected lines, or the cursor line,
// in a suggestion block to rewrite.
func (s *diffScreen) suggestEdit() tea.Cmd {
	lines, ok := s.selectedLines()
	s.selection = nil
	s.refresh()
	switch {
	case !ok:
		s.notice = "move the cursor to a line of the new code to suggest an edit"
		return nil
	case lines.left:
		s.notice = "edits are suggested on the new code, the right side"
		return nil
	case !lines.complete():
		s.notice = "the selection has folded lines, zR to show them"
		return nil
	}
	in, revision := s.rangeInput(lines)
	initial := "\n\n" + suggestionBlock(strings.Join(lines.lines(), "\n"))
	context := []string{fmt.Sprintf("Suggested edit on %s, %s (PS%s)", s.path(), lines.where(), revision),
		"", "Rewrite the code in the suggestion block, and say why above it."}
	return openEditor(initial, context, draftRequest{revision: revision, input: in,
		fix: &gerrit.FixReplacementInfo{Path: in.Path, Range: in.Range}})
}

const (
	suggestionStart = "```suggestion\n"
	suggestionEnd   = "\n```"
)

func suggestionBlock(code string) string {
	return suggestionStart + code + suggestionEnd
}

// suggestedCode returns the code of the suggestion block of a message, the
// way the Gerrit web UI writes suggested edits.
func suggestedCode(message string) (before, code, after string, ok bool) {
	i := strings.Index(message, suggestionStart)
	if i < 0 {
		return message, "", "", false
	}
	rest := message[i+len(suggestionStart):]
	j := strings.Index(rest, suggestionEnd)
	if j < 0 && strings.HasSuffix(rest, "```") {
		j = len(rest) - len("```")
	}
	if j < 0 {
		return message, "", "", false
	}
	return message[:i], strings.TrimSuffix(rest[:j], "\n"), rest[min(j+len(suggestionEnd), len(rest)):], true
}

// fixSuggestions returns the fix of a suggestion block for servers that
// understand them, Gerrit 3.10 and later.
func fixSuggestions(message string, fix gerrit.FixReplacementInfo) []gerrit.FixSuggestionInfo {
	_, code, _, ok := suggestedCode(message)
	if !ok {
		return nil
	}
	fix.Replacement = code
	return []gerrit.FixSuggestionInfo{{Description: "Suggested edit", Replacements: []gerrit.FixReplacementInfo{fix}}}
}

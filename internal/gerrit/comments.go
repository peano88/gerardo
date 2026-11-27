package gerrit

import (
	"cmp"
	"slices"
)

// Comment sides.
const (
	SideRevision = "REVISION"
	SideParent   = "PARENT"
)

// CommentRange is the character range a comment applies to.
type CommentRange struct {
	StartLine      int `json:"start_line"`
	StartCharacter int `json:"start_character"`
	EndLine        int `json:"end_line"`
	EndCharacter   int `json:"end_character"`
}

// CommentInfo is an inline comment. A zero Line means a file-level comment.
type CommentInfo struct {
	ID         string        `json:"id"`
	Path       string        `json:"path"`
	Side       string        `json:"side"`
	Line       int           `json:"line"`
	Range      *CommentRange `json:"range"`
	InReplyTo  string        `json:"in_reply_to"`
	Message    string        `json:"message"`
	Updated    Timestamp     `json:"updated"`
	Author     *AccountInfo  `json:"author"`
	PatchSet   int           `json:"patch_set"`
	Unresolved bool          `json:"unresolved"`
	// ChangeMessageID is the message the comment was published with.
	ChangeMessageID string `json:"change_message_id"`
	// FixSuggestions are the edits proposed with the comment, since Gerrit 3.10.
	FixSuggestions []FixSuggestionInfo `json:"fix_suggestions"`
	Draft          bool                `json:"-"`
}

// FixSuggestionInfo is an edit proposed with a comment.
type FixSuggestionInfo struct {
	FixID        string               `json:"fix_id,omitempty"`
	Description  string               `json:"description"`
	Replacements []FixReplacementInfo `json:"replacements"`
}

// FixReplacementInfo replaces a range of a file with new content.
type FixReplacementInfo struct {
	Path        string        `json:"path"`
	Range       *CommentRange `json:"range"`
	Replacement string        `json:"replacement"`
}

// CommentInput is the payload to create or update a draft comment. A zero
// Line makes a file-level comment.
type CommentInput struct {
	ID   string `json:"id,omitempty"`
	Path string `json:"path"`
	Side string `json:"side,omitempty"`
	Line int    `json:"line,omitempty"`
	// Range is the part of the file the comment applies to, ending on Line.
	Range      *CommentRange `json:"range,omitempty"`
	InReplyTo  string        `json:"in_reply_to,omitempty"`
	Message    string        `json:"message"`
	Unresolved *bool         `json:"unresolved,omitempty"`
	// FixSuggestions are understood by Gerrit 3.10 and later.
	FixSuggestions []FixSuggestionInfo `json:"fix_suggestions,omitempty"`
}

// Special comment paths.
const (
	PatchSetLevel = "/PATCHSET_LEVEL"
	CommitMessage = "/COMMIT_MSG"
)

// MessageComments maps message IDs to the comments published with them,
// ordered by file and line. Comments from servers that do not link them to
// their message are matched on author, patch set and publication time.
func MessageComments(messages []ChangeMessageInfo, comments map[string][]CommentInfo) map[string][]CommentInfo {
	byMessage := map[string][]CommentInfo{}
	for _, list := range comments {
		for _, c := range list {
			id := c.ChangeMessageID
			if id == "" {
				id = matchMessage(messages, c)
			}
			if id != "" {
				byMessage[id] = append(byMessage[id], c)
			}
		}
	}
	for _, list := range byMessage {
		slices.SortFunc(list, func(a, b CommentInfo) int {
			return cmp.Or(cmp.Compare(pathOrder(a.Path), pathOrder(b.Path)), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line))
		})
	}
	return byMessage
}

func matchMessage(messages []ChangeMessageInfo, c CommentInfo) string {
	for _, m := range messages {
		if m.RevisionNumber == c.PatchSet && m.Date.Equal(c.Updated.Time) &&
			m.Author != nil && c.Author != nil && m.Author.AccountID == c.Author.AccountID {
			return m.ID
		}
	}
	return ""
}

// pathOrder puts patch set level comments first, then the commit message.
func pathOrder(path string) int {
	switch path {
	case PatchSetLevel:
		return 0
	case CommitMessage:
		return 1
	default:
		return 2
	}
}

// OnParent reports whether the comment is on the parent (left) side of the diff.
func (c CommentInfo) OnParent() bool {
	return c.Side == SideParent
}

// Thread is a root comment and its replies, oldest first.
type Thread struct {
	Comments []CommentInfo
	// OnBase is set on a thread of the base patch set of a diff between two
	// patch sets, shown on the left side.
	OnBase bool
}

// Left reports whether the thread is shown on the left side of the diff.
func (t Thread) Left() bool {
	return t.OnBase || t.Root().OnParent()
}

// Root returns the comment that started the thread.
func (t Thread) Root() CommentInfo {
	return t.Comments[0]
}

// Unresolved reports whether the latest comment left the thread unresolved.
func (t Thread) Unresolved() bool {
	return t.Comments[len(t.Comments)-1].Unresolved
}

// BuildThreads groups comments into threads ordered by line, then by date.
func BuildThreads(comments []CommentInfo) []Thread {
	byID := make(map[string]CommentInfo, len(comments))
	for _, c := range comments {
		byID[c.ID] = c
	}
	rootOf := func(c CommentInfo) string {
		for c.InReplyTo != "" {
			parent, ok := byID[c.InReplyTo]
			if !ok {
				break
			}
			c = parent
		}
		return c.ID
	}

	groups := map[string][]CommentInfo{}
	for _, c := range comments {
		root := rootOf(c)
		groups[root] = append(groups[root], c)
	}

	threads := make([]Thread, 0, len(groups))
	for _, group := range groups {
		slices.SortStableFunc(group, func(a, b CommentInfo) int { return a.Updated.Compare(b.Updated.Time) })
		threads = append(threads, Thread{Comments: group})
	}
	sortThreads(threads)
	return threads
}

func sortThreads(threads []Thread) {
	slices.SortFunc(threads, func(a, b Thread) int {
		return cmp.Or(cmp.Compare(a.Root().Line, b.Root().Line), a.Root().Updated.Compare(b.Root().Updated.Time))
	})
}

// ThreadsForRange returns the threads to show on path in the diff of patch
// set target against base, a patch set number or 0 for the parent. Against
// a patch set, the threads started on it are shown on the left, with their
// own lines, in place of the threads on the parent.
func ThreadsForRange(path string, base, target int, comments, ported, drafts map[string][]CommentInfo) []Thread {
	if base == 0 {
		return ThreadsForRevision(path, target, comments, ported, drafts)
	}
	var threads []Thread
	onBase := map[string]bool{}
	for _, t := range BuildThreads(slices.Concat(comments[path], drafts[path])) {
		if root := t.Root(); root.PatchSet == base && !root.OnParent() {
			t.OnBase, onBase[root.ID] = true, true
			threads = append(threads, t)
		}
	}
	for _, t := range ThreadsForRevision(path, target, comments, ported, drafts) {
		if root := t.Root(); !onBase[root.ID] && !root.OnParent() {
			threads = append(threads, t)
		}
	}
	sortThreads(threads)
	return threads
}

// ThreadsForRevision returns the threads to show on path when viewing patch
// set number: threads started on that patch set, plus unresolved threads of
// earlier patch sets ported onto it, with the user's drafts attached.
// Ported comments take precedence so that their lines match the revision.
func ThreadsForRevision(path string, number int, comments, ported, drafts map[string][]CommentInfo) []Thread {
	seen := map[string]bool{}
	portedIDs := map[string]bool{}
	var all []CommentInfo
	add := func(list []CommentInfo, isPorted bool) {
		for _, c := range list {
			if isPorted {
				portedIDs[c.ID] = true
			}
			if !seen[c.ID] {
				seen[c.ID] = true
				all = append(all, c)
			}
		}
	}
	add(ported[path], true)
	add(comments[path], false)
	add(drafts[path], false)

	var threads []Thread
	for _, t := range BuildThreads(all) {
		if root := t.Root(); root.PatchSet == number || portedIDs[root.ID] {
			threads = append(threads, t)
		}
	}
	return threads
}

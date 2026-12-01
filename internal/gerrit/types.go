package gerrit

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

const timestampLayout = "2006-01-02 15:04:05.000000000"

// Timestamp is a Gerrit REST timestamp, always expressed in UTC.
type Timestamp struct {
	time.Time
}

// MarshalJSON formats the time in the Gerrit timestamp format.
func (t Timestamp) MarshalJSON() ([]byte, error) {
	if t.IsZero() {
		return []byte("null"), nil
	}
	return []byte(`"` + t.UTC().Format(timestampLayout) + `"`), nil
}

// UnmarshalJSON parses the Gerrit timestamp format.
func (t *Timestamp) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	parsed, err := time.ParseInLocation(timestampLayout, s, time.UTC)
	if err != nil {
		return err
	}
	t.Time = parsed
	return nil
}

// AccountInfo describes a Gerrit account.
type AccountInfo struct {
	AccountID int    `json:"_account_id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Username  string `json:"username"`
}

// DisplayName returns the most human-friendly identifier available.
func (a *AccountInfo) DisplayName() string {
	switch {
	case a == nil:
		return ""
	case a.Name != "":
		return a.Name
	case a.Username != "":
		return a.Username
	default:
		return a.Email
	}
}

// ApprovalInfo is a single vote on a label.
type ApprovalInfo struct {
	AccountInfo
	Value int `json:"value"`
}

// LabelInfo summarizes the votes on a label.
type LabelInfo struct {
	Approved    *AccountInfo      `json:"approved"`
	Rejected    *AccountInfo      `json:"rejected"`
	Recommended *AccountInfo      `json:"recommended"`
	Disliked    *AccountInfo      `json:"disliked"`
	Optional    bool              `json:"optional"`
	All         []ApprovalInfo    `json:"all"`
	Values      map[string]string `json:"values"`
}

// VoteOf returns the vote of an account on the label, 0 when it has not voted.
func (l LabelInfo) VoteOf(accountID int) int {
	for _, a := range l.All {
		if a.AccountID == accountID {
			return a.Value
		}
	}
	return 0
}

// Description returns the meaning of a vote value, such as "Looks good to me".
func (l LabelInfo) Description(value int) string {
	for k, v := range l.Values {
		if n, err := ParseVote(k); err == nil && n == value {
			return v
		}
	}
	return ""
}

// ParseVote parses a Gerrit vote value such as "+2", " 0" or "-1".
func ParseVote(s string) (int, error) {
	return strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(s), "+"))
}

// ReviewInput is the payload to vote and comment on a revision.
type ReviewInput struct {
	Message string         `json:"message,omitempty"`
	Labels  map[string]int `json:"labels,omitempty"`
	Drafts  string         `json:"drafts,omitempty"`
}

// PublishAllDrafts publishes the user's drafts of every revision with a review.
const PublishAllDrafts = "PUBLISH_ALL_REVISIONS"

// CommitInfo describes the commit of a revision.
type CommitInfo struct {
	// Commit is the SHA-1, set when the commit is not keyed by it.
	Commit  string       `json:"commit"`
	Parents []CommitInfo `json:"parents"`
	Subject string       `json:"subject"`
	Message string       `json:"message"`
}

// RelatedChangeInfo is a change of the same relation chain.
type RelatedChangeInfo struct {
	Number                int        `json:"_change_number"`
	RevisionNumber        int        `json:"_revision_number"`
	CurrentRevisionNumber int        `json:"_current_revision_number"`
	Status                string     `json:"status"`
	Commit                CommitInfo `json:"commit"`
	// Submittable is sent from Gerrit 3.7.
	Submittable *bool `json:"submittable"`
}

// SubmitState tells whether the current patch set of change can be
// submitted, with the changes it is stacked on, and why not when Gerrit says.
// It needs the actions of the current revision, else it only knows about
// change itself.
func SubmitState(change *ChangeInfo) (ok bool, reason string) {
	if rev, found := change.Current(); found {
		if a, found := rev.Actions["submit"]; found {
			if a.Enabled {
				return true, ""
			}
			return false, a.Title
		}
	}
	return change.Submittable, ""
}

// HashtagsInput adds hashtags to a change and removes others.
type HashtagsInput struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// RebaseInput is the target of a rebase: a change number, optionally with
// "/patchset", a commit SHA-1 or ref, or "" for the tip of the branch.
type RebaseInput struct {
	Base string `json:"base"`
}

// ParentChange returns the open change whose patch set the current revision
// of change is based on, if any.
func ParentChange(change *ChangeInfo, related []RelatedChangeInfo) (RelatedChangeInfo, bool) {
	rev, ok := change.Current()
	if !ok || rev.Commit == nil || len(rev.Commit.Parents) == 0 {
		return RelatedChangeInfo{}, false
	}
	parent := rev.Commit.Parents[0].Commit
	for _, r := range related {
		if r.Commit.Commit == parent && r.Number != change.Number {
			return r, r.Status == "NEW"
		}
	}
	return RelatedChangeInfo{}, false
}

// FileInfo describes a file modified by a revision.
type FileInfo struct {
	Status        string `json:"status"`
	LinesInserted int    `json:"lines_inserted"`
	LinesDeleted  int    `json:"lines_deleted"`
	Binary        bool   `json:"binary"`
}

// RevisionInfo describes a patch set.
type RevisionInfo struct {
	Number   int                   `json:"_number"`
	Created  Timestamp             `json:"created"`
	Uploader *AccountInfo          `json:"uploader"`
	Commit   *CommitInfo           `json:"commit"`
	Files    map[string]FileInfo   `json:"files"`
	Actions  map[string]ActionInfo `json:"actions"`
}

// ActionInfo is an operation the user may run on a change or a revision, by
// sending Method to the REST view named after the key of the action.
type ActionInfo struct {
	Method  string `json:"method"`
	Label   string `json:"label"`
	Title   string `json:"title"`
	Enabled bool   `json:"enabled"`
}

// CherryPickInput is the target of a cherry-pick.
type CherryPickInput struct {
	Destination string `json:"destination"`
}

// ChangeMessageInfo is a top-level message posted on a change.
type ChangeMessageInfo struct {
	ID             string       `json:"id"`
	Author         *AccountInfo `json:"author"`
	Date           Timestamp    `json:"date"`
	Message        string       `json:"message"`
	RevisionNumber int          `json:"_revision_number"`
}

// ChangeInfo describes a Gerrit change.
type ChangeInfo struct {
	ID                     string                  `json:"id"`
	Number                 int                     `json:"_number"`
	Project                string                  `json:"project"`
	Branch                 string                  `json:"branch"`
	Topic                  string                  `json:"topic"`
	Hashtags               []string                `json:"hashtags"`
	Subject                string                  `json:"subject"`
	Status                 string                  `json:"status"`
	WorkInProgress         bool                    `json:"work_in_progress"`
	Submittable            bool                    `json:"submittable"`
	Owner                  AccountInfo             `json:"owner"`
	Created                Timestamp               `json:"created"`
	Updated                Timestamp               `json:"updated"`
	Insertions             int                     `json:"insertions"`
	Deletions              int                     `json:"deletions"`
	UnresolvedCommentCount int                     `json:"unresolved_comment_count"`
	Labels                 map[string]LabelInfo    `json:"labels"`
	PermittedLabels        map[string][]string     `json:"permitted_labels"`
	CurrentRevision        string                  `json:"current_revision"`
	Revisions              map[string]RevisionInfo `json:"revisions"`
	Messages               []ChangeMessageInfo     `json:"messages"`
	Actions                map[string]ActionInfo   `json:"actions"`
	// MoreChanges is set on the last change of a query page when more match.
	MoreChanges bool `json:"_more_changes"`
	// AttentionSet holds the accounts expected to act next, keyed by account ID.
	AttentionSet map[string]AttentionSetInfo `json:"attention_set"`
}

// AttentionSetInfo is an account in the attention set of a change.
type AttentionSetInfo struct {
	Account AccountInfo `json:"account"`
	Reason  string      `json:"reason"`
}

// NeedsAttention reports whether accountID is in the attention set.
func (c *ChangeInfo) NeedsAttention(accountID int) bool {
	_, ok := c.AttentionSet[strconv.Itoa(accountID)]
	return ok
}

// SortedPaths returns the paths of files in a stable order.
func SortedPaths(files map[string]FileInfo) []string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	return paths
}

// DiffFileMeta describes one side of a file diff.
type DiffFileMeta struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Lines       int    `json:"lines"`
}

// DiffContent is a chunk of a diff: common lines (AB), lines only on the
// parent side (A), lines only on the revision side (B), or skipped common lines.
type DiffContent struct {
	AB   []string `json:"ab"`
	A    []string `json:"a"`
	B    []string `json:"b"`
	Skip int      `json:"skip"`
	// EditA and EditB are the intraline edits of a replaced region, as
	// [skip, mark] pairs of UTF-16 code units over its lines joined by newlines.
	EditA [][2]int `json:"edit_a"`
	EditB [][2]int `json:"edit_b"`
}

// DiffInfo is the diff of a file between a revision and its parent.
type DiffInfo struct {
	MetaA      *DiffFileMeta `json:"meta_a"`
	MetaB      *DiffFileMeta `json:"meta_b"`
	ChangeType string        `json:"change_type"`
	Binary     bool          `json:"binary"`
	Content    []DiffContent `json:"content"`
}

// PatchSets returns the revisions requested, oldest first.
func (c *ChangeInfo) PatchSets() []RevisionInfo {
	out := make([]RevisionInfo, 0, len(c.Revisions))
	for _, r := range c.Revisions {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b RevisionInfo) int { return a.Number - b.Number })
	return out
}

// Current returns the current revision, if it was requested.
func (c *ChangeInfo) Current() (RevisionInfo, bool) {
	r, ok := c.Revisions[c.CurrentRevision]
	return r, ok
}

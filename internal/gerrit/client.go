package gerrit

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var xssiPrefix = []byte(")]}'")

// Client is an authenticated Gerrit REST API client.
type Client struct {
	baseURL  string
	user     string
	password string
	http     *http.Client

	versionMu sync.Mutex
	version   string
}

// NewClient creates a client authenticating with a Gerrit HTTP password.
func NewClient(baseURL, user, password string) *Client {
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		user:     user,
		password: password,
		http:     &http.Client{Timeout: 30 * time.Second},
	}
}

// BaseURL returns the Gerrit server URL.
func (c *Client) BaseURL() string {
	return c.baseURL
}

// QueryChanges searches changes using the Gerrit query syntax, returning up
// to limit of them from start on, and whether more match. withFiles adds the
// files of their current revision.
func (c *Client) QueryChanges(ctx context.Context, query string, start, limit int, withFiles bool) ([]ChangeInfo, bool, error) {
	v := url.Values{
		"q": {query},
		"S": {fmt.Sprint(start)},
		"n": {fmt.Sprint(limit)},
		"o": {"LABELS", "DETAILED_ACCOUNTS"},
	}
	if withFiles {
		v["o"] = append(v["o"], "CURRENT_REVISION", "CURRENT_FILES")
	}
	var changes []ChangeInfo
	if err := c.get(ctx, "/changes/?"+v.Encode(), &changes); err != nil {
		return nil, false, fmt.Errorf("query changes: %w", err)
	}
	more := len(changes) > 0 && changes[len(changes)-1].MoreChanges
	return changes, more, nil
}

// SuggestAccounts returns up to limit accounts matching a part of a name,
// email or username.
func (c *Client) SuggestAccounts(ctx context.Context, query string, limit int) ([]AccountInfo, error) {
	v := url.Values{"q": {query}, "n": {fmt.Sprint(limit)}}
	var accounts []AccountInfo
	if err := c.get(ctx, "/accounts/?suggest&"+v.Encode(), &accounts); err != nil {
		return nil, fmt.Errorf("suggest accounts: %w", err)
	}
	return accounts, nil
}

// GetChange fetches a change with its revisions, the files of the current
// one, votes and messages.
func (c *Client) GetChange(ctx context.Context, id string) (*ChangeInfo, error) {
	v := url.Values{"o": {
		"DETAILED_LABELS",
		"DETAILED_ACCOUNTS",
		"ALL_REVISIONS",
		"CURRENT_COMMIT",
		"CURRENT_FILES",
		"MESSAGES",
		"SUBMITTABLE",
		"CHANGE_ACTIONS",
		"CURRENT_ACTIONS",
	}}
	var change ChangeInfo
	if err := c.get(ctx, "/changes/"+url.PathEscape(id)+"?"+v.Encode(), &change); err != nil {
		return nil, fmt.Errorf("get change %s: %w", id, err)
	}
	return &change, nil
}

// ListFiles fetches the files modified by a revision against base, a patch
// set number, or against its parent when base is 0.
func (c *Client) ListFiles(ctx context.Context, change, revision string, base int) (map[string]FileInfo, error) {
	p := fmt.Sprintf("/changes/%s/revisions/%s/files/%s", url.PathEscape(change), url.PathEscape(revision), baseQuery(base, "?"))
	var files map[string]FileInfo
	if err := c.get(ctx, p, &files); err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	return files, nil
}

// GetDiff fetches the full-file diff of a file in a revision against base,
// a patch set number, or against its parent when base is 0, with intraline
// edits.
func (c *Client) GetDiff(ctx context.Context, change, revision string, base int, path string) (*DiffInfo, error) {
	p := fmt.Sprintf("/changes/%s/revisions/%s/files/%s/diff?context=ALL&intraline=true%s",
		url.PathEscape(change), url.PathEscape(revision), url.PathEscape(path), baseQuery(base, "&"))
	var diff DiffInfo
	if err := c.get(ctx, p, &diff); err != nil {
		return nil, fmt.Errorf("get diff of %s: %w", path, err)
	}
	return &diff, nil
}

func baseQuery(base int, sep string) string {
	if base == 0 {
		return ""
	}
	return sep + "base=" + strconv.Itoa(base)
}

// ListComments fetches the published inline comments of all revisions, by file path.
func (c *Client) ListComments(ctx context.Context, change string) (map[string][]CommentInfo, error) {
	var comments map[string][]CommentInfo
	if err := c.get(ctx, fmt.Sprintf("/changes/%s/comments", url.PathEscape(change)), &comments); err != nil {
		return nil, fmt.Errorf("list comments: %w", err)
	}
	return withPaths(comments), nil
}

// PortedComments fetches the unresolved threads of earlier patch sets, with
// their lines mapped onto revision.
func (c *Client) PortedComments(ctx context.Context, change, revision string) (map[string][]CommentInfo, error) {
	var comments map[string][]CommentInfo
	p := fmt.Sprintf("/changes/%s/revisions/%s/ported_comments", url.PathEscape(change), url.PathEscape(revision))
	if err := c.get(ctx, p, &comments); err != nil {
		return nil, fmt.Errorf("list ported comments: %w", err)
	}
	return withPaths(comments), nil
}

// ListDrafts fetches the draft comments of the authenticated user on all revisions.
func (c *Client) ListDrafts(ctx context.Context, change string) (map[string][]CommentInfo, error) {
	var drafts map[string][]CommentInfo
	if err := c.get(ctx, fmt.Sprintf("/changes/%s/drafts", url.PathEscape(change)), &drafts); err != nil {
		return nil, fmt.Errorf("list drafts: %w", err)
	}
	for _, list := range drafts {
		for i := range list {
			list[i].Draft = true
		}
	}
	return withPaths(drafts), nil
}

// CreateDraft creates a draft comment on a revision.
func (c *Client) CreateDraft(ctx context.Context, change, revision string, in CommentInput) error {
	p := fmt.Sprintf("/changes/%s/revisions/%s/drafts", url.PathEscape(change), url.PathEscape(revision))
	if err := c.do(ctx, http.MethodPut, p, in, nil); err != nil {
		return fmt.Errorf("create draft: %w", err)
	}
	return nil
}

// UpdateDraft replaces a draft comment.
func (c *Client) UpdateDraft(ctx context.Context, change, revision, id string, in CommentInput) error {
	p := fmt.Sprintf("/changes/%s/revisions/%s/drafts/%s", url.PathEscape(change), url.PathEscape(revision), url.PathEscape(id))
	if err := c.do(ctx, http.MethodPut, p, in, nil); err != nil {
		return fmt.Errorf("update draft: %w", err)
	}
	return nil
}

// DeleteDraft deletes a draft comment.
func (c *Client) DeleteDraft(ctx context.Context, change, revision, id string) error {
	p := fmt.Sprintf("/changes/%s/revisions/%s/drafts/%s", url.PathEscape(change), url.PathEscape(revision), url.PathEscape(id))
	if err := c.do(ctx, http.MethodDelete, p, nil, nil); err != nil {
		return fmt.Errorf("delete draft: %w", err)
	}
	return nil
}

func withPaths(comments map[string][]CommentInfo) map[string][]CommentInfo {
	for path, list := range comments {
		for i := range list {
			list[i].Path = path
		}
	}
	return comments
}

// ServerVersion returns the version of the Gerrit server, such as "3.10.1",
// asking it once.
func (c *Client) ServerVersion(ctx context.Context) (string, error) {
	c.versionMu.Lock()
	defer c.versionMu.Unlock()
	if c.version != "" {
		return c.version, nil
	}
	if err := c.get(ctx, "/config/server/version", &c.version); err != nil {
		return "", fmt.Errorf("get server version: %w", err)
	}
	return c.version, nil
}

// VersionAtLeast tells whether version, such as "3.10.1-12-gabc", is at
// least major.minor.
func VersionAtLeast(version string, major, minor int) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return false
	}
	digits := func(s string) (int, bool) {
		end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
		if end < 0 {
			end = len(s)
		}
		n, err := strconv.Atoi(s[:end])
		return n, err == nil
	}
	maj, ok1 := digits(parts[0])
	mnr, ok2 := digits(parts[1])
	return ok1 && ok2 && (maj > major || (maj == major && mnr >= minor))
}

// Self fetches the account of the authenticated user.
func (c *Client) Self(ctx context.Context) (*AccountInfo, error) {
	var account AccountInfo
	if err := c.get(ctx, "/accounts/self", &account); err != nil {
		return nil, fmt.Errorf("get own account: %w", err)
	}
	return &account, nil
}

// Submit merges a change into its branch.
func (c *Client) Submit(ctx context.Context, change string) error {
	if err := c.do(ctx, http.MethodPost, "/changes/"+url.PathEscape(change)+"/submit", struct{}{}, nil); err != nil {
		return fmt.Errorf("submit: %w", err)
	}
	return nil
}

// SetWorkInProgress marks a change as work in progress, or as ready for review.
func (c *Client) SetWorkInProgress(ctx context.Context, change string, wip bool) error {
	action := "ready"
	if wip {
		action = "wip"
	}
	if err := c.do(ctx, http.MethodPost, "/changes/"+url.PathEscape(change)+"/"+action, struct{}{}, nil); err != nil {
		return fmt.Errorf("set %s: %w", action, err)
	}
	return nil
}

// SetHashtags adds hashtags to a change and removes others, returning the
// hashtags of the change.
func (c *Client) SetHashtags(ctx context.Context, change string, add, remove []string) ([]string, error) {
	var hashtags []string
	if err := c.do(ctx, http.MethodPost, "/changes/"+url.PathEscape(change)+"/hashtags", HashtagsInput{Add: add, Remove: remove}, &hashtags); err != nil {
		return nil, fmt.Errorf("set hashtags: %w", err)
	}
	return hashtags, nil
}

// Abandon abandons a change.
func (c *Client) Abandon(ctx context.Context, change string) error {
	if err := c.do(ctx, http.MethodPost, "/changes/"+url.PathEscape(change)+"/abandon", struct{}{}, nil); err != nil {
		return fmt.Errorf("abandon: %w", err)
	}
	return nil
}

// Restore restores an abandoned change.
func (c *Client) Restore(ctx context.Context, change string) error {
	if err := c.do(ctx, http.MethodPost, "/changes/"+url.PathEscape(change)+"/restore", struct{}{}, nil); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	return nil
}

// Revert creates a change reverting a merged one, returning it.
func (c *Client) Revert(ctx context.Context, change string) (*ChangeInfo, error) {
	var revert ChangeInfo
	if err := c.do(ctx, http.MethodPost, "/changes/"+url.PathEscape(change)+"/revert", struct{}{}, &revert); err != nil {
		return nil, fmt.Errorf("revert: %w", err)
	}
	return &revert, nil
}

// CherryPick creates a change applying a revision onto the branch
// destination, returning it.
func (c *Client) CherryPick(ctx context.Context, change, revision, destination string) (*ChangeInfo, error) {
	p := fmt.Sprintf("/changes/%s/revisions/%s/cherrypick", url.PathEscape(change), url.PathEscape(revision))
	var pick ChangeInfo
	if err := c.do(ctx, http.MethodPost, p, CherryPickInput{Destination: destination}, &pick); err != nil {
		return nil, fmt.Errorf("cherry-pick: %w", err)
	}
	return &pick, nil
}

// RunAction runs the action id, such as one of a plugin, of a change or,
// when revision is set, of one of its revisions.
func (c *Client) RunAction(ctx context.Context, change, revision, id string, action ActionInfo) error {
	p := "/changes/" + url.PathEscape(change)
	if revision != "" {
		p += "/revisions/" + url.PathEscape(revision)
	}
	method := cmp.Or(action.Method, http.MethodPost)
	var in any
	if method == http.MethodPost || method == http.MethodPut {
		in = struct{}{}
	}
	if err := c.do(ctx, method, p+"/"+id, in, nil); err != nil {
		return fmt.Errorf("%s: %w", cmp.Or(action.Label, id), err)
	}
	return nil
}

// Rebase rebases the current patch set of a change onto base, see RebaseInput.
func (c *Client) Rebase(ctx context.Context, change, base string) error {
	if err := c.do(ctx, http.MethodPost, "/changes/"+url.PathEscape(change)+"/rebase", RebaseInput{Base: base}, nil); err != nil {
		return fmt.Errorf("rebase: %w", err)
	}
	return nil
}

// RelatedChanges fetches the relation chain of the current patch set of a change.
func (c *Client) RelatedChanges(ctx context.Context, change string) ([]RelatedChangeInfo, error) {
	var out struct {
		Changes []RelatedChangeInfo `json:"changes"`
	}
	if err := c.get(ctx, "/changes/"+url.PathEscape(change)+"/revisions/current/related", &out); err != nil {
		return nil, fmt.Errorf("related changes: %w", err)
	}
	return out.Changes, nil
}

// SetReview posts votes and a message on a revision.
func (c *Client) SetReview(ctx context.Context, change, revision string, review ReviewInput) error {
	p := fmt.Sprintf("/changes/%s/revisions/%s/review", url.PathEscape(change), url.PathEscape(revision))
	if err := c.do(ctx, http.MethodPost, p, review, nil); err != nil {
		return fmt.Errorf("post review: %w", err)
	}
	return nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/a"+path, body)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.user, c.password)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(respBody)))
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.Unmarshal(bytes.TrimPrefix(respBody, xssiPrefix), out)
}

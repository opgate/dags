package github

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FakeIssue is one issue or pull request a Fake serves. DatabaseID is what
// survives a transfer; NodeID changes with one, and the former ones keep
// answering, as on github.com.
type FakeIssue struct {
	NodeID        string   `json:"node_id"`
	FormerNodeIDs []string `json:"former_node_ids,omitempty"`
	DatabaseID    uint64   `json:"database_id"`
	Repo          string   `json:"repo"` // owner/name, as GitHub spells it
	Number        int      `json:"number"`
	Type          string   `json:"type,omitempty"` // Issue (default) or PullRequest
	Title         string   `json:"title,omitempty"`
	State         string   `json:"state,omitempty"`
	// ClosedAt is when it closed; zero while open.
	ClosedAt time.Time `json:"closed_at,omitzero"`
}

// Fake answers the provider's GraphQL queries and web requests the way
// github.com was measured to: a renamed repository is followed, a
// transferred issue is not found at its old address but its web URL
// redirects, and node(id:) answers for a former key with the current one.
type Fake struct {
	mu        sync.Mutex
	Issues    []FakeIssue
	Renames   map[string]string // old owner/name → new
	Transfers map[string]string // old owner/name#n → new owner/name#n
	Down      bool
	Calls     int
}

// Rename renames a repository: its issues move and the old name is followed.
func (f *Fake) Rename(from, to string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Renames == nil {
		f.Renames = map[string]string{}
	}
	f.Renames[strings.ToLower(from)] = to
	for i := range f.Issues {
		if strings.EqualFold(f.Issues[i].Repo, from) {
			f.Issues[i].Repo = to
		}
	}
}

// Transfer moves one issue to another repository under a new number and a
// new node id, keeping its database id and the old node id answerable.
func (f *Fake) Transfer(from string, fromNumber int, to string, toNumber int, newNodeID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.Issues {
		is := &f.Issues[i]
		if strings.EqualFold(is.Repo, from) && is.Number == fromNumber {
			if f.Transfers == nil {
				f.Transfers = map[string]string{}
			}
			f.Transfers[fmt.Sprintf("%s#%d", strings.ToLower(from), fromNumber)] = fmt.Sprintf("%s#%d", to, toNumber)
			is.FormerNodeIDs = append(is.FormerNodeIDs, is.NodeID)
			is.NodeID, is.Repo, is.Number = newNodeID, to, toNumber
			return nil
		}
	}
	return errors.New("fake: no such issue")
}

func (f *Fake) SetDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Down = down
}

var webIssueRe = regexp.MustCompile(`^/([^/]+)/([^/]+)/issues/([0-9]+)$`)

func (f *Fake) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if f.Down {
		return nil, errors.New("fake: network down")
	}
	if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/graphql") {
		return f.graphql(req)
	}
	if m := webIssueRe.FindStringSubmatch(req.URL.Path); m != nil {
		if to, ok := f.Transfers[strings.ToLower(m[1]+"/"+m[2]+"#"+m[3])]; ok {
			repo, n, _ := strings.Cut(to, "#")
			h := http.Header{}
			h.Set("Location", fmt.Sprintf("https://github.com/%s/issues/%s", repo, n))
			return resp(http.StatusFound, h, ""), nil
		}
	}
	return resp(http.StatusNotFound, nil, ""), nil
}

// CallCount is how many requests the fake has answered.
func (f *Fake) CallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Calls
}

// ServeHTTP answers over HTTP what Do answers in process, so a Fake can
// stand behind a test server a Provider's API and Web URLs point at.
func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	res, err := f.Do(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	for k, vs := range res.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

func resp(code int, h http.Header, body string) *http.Response {
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func (f *Fake) graphql(req *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(req.Header.Get("Authorization"), "bearer ") {
		return resp(http.StatusUnauthorized, nil, `{"message":"Bad credentials"}`), nil
	}
	var body struct {
		Variables struct {
			ID     string `json:"id"`
			Owner  string `json:"owner"`
			Name   string `json:"name"`
			Number int    `json:"number"`
		} `json:"variables"`
	}
	raw, _ := io.ReadAll(req.Body)
	if err := json.Unmarshal(raw, &body); err != nil {
		return resp(http.StatusBadRequest, nil, ""), nil
	}
	v := body.Variables
	var found *FakeIssue
	if v.ID != "" {
		legacy, _ := KeyOfNodeID(v.ID)
		for i := range f.Issues {
			is := &f.Issues[i]
			if is.NodeID == v.ID || contains(is.FormerNodeIDs, v.ID) {
				found = is
			}
			if strings.HasPrefix(v.ID, "MD") && legacy != "" && legacy == Key(is.Type == "PullRequest", is.DatabaseID) {
				found = is
			}
		}
	} else {
		repo := strings.ToLower(v.Owner + "/" + v.Name)
		for range 8 {
			to, ok := f.Renames[repo]
			if !ok {
				break
			}
			repo = strings.ToLower(to)
		}
		for i := range f.Issues {
			is := &f.Issues[i]
			if strings.EqualFold(is.Repo, repo) && is.Number == v.Number {
				found = is
			}
		}
	}
	var out bytes.Buffer
	if found == nil {
		out.WriteString(`{"data":{"node":null,"repository":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve"}]}`)
		return resp(http.StatusOK, nil, out.String()), nil
	}
	typ := found.Type
	if typ == "" {
		typ = "Issue"
	}
	seg := "issues"
	if typ == "PullRequest" {
		seg = "pull"
	}
	it := map[string]any{
		"__typename": typ, "id": found.NodeID, "databaseId": found.DatabaseID, "fullDatabaseId": strconv.FormatUint(found.DatabaseID, 10),
		"number": found.Number, "title": found.Title, "state": found.State,
		"url":        "https://github.com/" + found.Repo + "/" + seg + "/" + strconv.Itoa(found.Number),
		"updatedAt":  time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		"closedAt":   closedAt(found.ClosedAt),
		"labels":     map[string]any{"nodes": []any{}},
		"repository": map[string]any{"nameWithOwner": found.Repo},
	}
	data := map[string]any{"node": it}
	if v.ID == "" {
		data = map[string]any{"repository": map[string]any{"issueOrPullRequest": it}}
	}
	b, _ := json.Marshal(map[string]any{"data": data})
	return resp(http.StatusOK, nil, string(b)), nil
}

func closedAt(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// Close closes repo#number at at, as GitHub does when an issue is closed.
func (f *Fake) Close(repo string, number int, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.Issues {
		if strings.EqualFold(f.Issues[i].Repo, repo) && f.Issues[i].Number == number {
			f.Issues[i].State, f.Issues[i].ClosedAt = "CLOSED", at
		}
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

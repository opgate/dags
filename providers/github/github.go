// Package github is the Graphlinks provider for GitHub issues and pull requests
// (prefix "gh"). The key is the issue's or pull request's DATABASE id,
// written "gh:issue:<id>" or "gh:pr:<id>"; the address is
// "gh:owner/repo#number", lowercased.
//
// GitHub behaviours that shape it, all measured against github.com:
//   - A renamed or transferred REPOSITORY is followed by the GraphQL API:
//     repository(owner:"joyent", name:"node") answers as
//     nodejs/node-v0.x-archive. The current nameWithOwner is the address.
//   - A transferred ISSUE is forgotten at its old address by both APIs (not
//     found) while the web URL answers 302 to the new one, so a not-found by
//     address is retried once at the address the web redirect names.
//   - A transferred issue's node_id changes (a new-format id embeds the
//     repository's database id) while its database id does not, which is why
//     the database id is the key. The node_id is kept as a lookup hint, and
//     node(id:) still answers for an old one with the current one.
//   - Issue and pull request database ids are separate counters, so the key
//     names which one it is.
package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/opgate/graphlinks"
)

const Prefix = "gh"

// HintNodeID is the hint a record keeps its current GraphQL node_id under:
// the cheapest way to ask about it again, though not its key.
const HintNodeID = "node_id"

// Doer is the slice of *http.Client the provider uses, so tests answer with
// a fake. It must not follow redirects (New's client does not): the web
// redirect is how a transferred issue is found.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

type Provider struct {
	HTTP Doer
	// Token returns a GitHub token; an empty one or an error makes every
	// lookup unavailable rather than failing the resolution. Credential
	// sources are in credential.go.
	Token func() (string, error)
	// PrivateSource mints ids under the channel key, for a channel whose
	// repositories are private.
	PrivateSource bool
	API, Web      string
}

// New returns a provider talking to github.com with token.
func New(token func() (string, error)) *Provider {
	return &Provider{
		HTTP: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Token: token,
		API:   "https://api.github.com/graphql",
		Web:   "https://github.com",
	}
}

func (p *Provider) Prefix() string        { return Prefix }
func (p *Provider) Kind() graphlinks.Kind { return graphlinks.Pinned }
func (p *Provider) Private() bool         { return p.PrivateSource }

// Key is the Graphlinks key of an issue or pull request: its database id, tagged
// with which counter it comes from.
func Key(pull bool, databaseID uint64) graphlinks.Key {
	if pull {
		return graphlinks.Key("gh:pr:" + strconv.FormatUint(databaseID, 10))
	}
	return graphlinks.Key("gh:issue:" + strconv.FormatUint(databaseID, 10))
}

var keyRe = regexp.MustCompile(`^gh:(issue|pr):([0-9]+)$`)

// SplitKey reads a key back: whether it is a pull request, and its database id.
func SplitKey(k graphlinks.Key) (pull bool, databaseID uint64, ok bool) {
	m := keyRe.FindStringSubmatch(string(k))
	if m == nil {
		return false, 0, false
	}
	n, err := strconv.ParseUint(m[2], 10, 64)
	if err != nil {
		return false, 0, false
	}
	return m[1] == "pr", n, true
}

// LegacyNodeID is the deprecated global id GitHub still answers node(id:)
// for: base64 of "05:Issue<id>" or "011:PullRequest<id>" ("0", the type
// name's length, ":", the type name, the id). It is the one node
// id a key alone can name, since a new-format id embeds the repository.
func LegacyNodeID(k graphlinks.Key) (string, bool) {
	pull, n, ok := SplitKey(k)
	if !ok {
		return "", false
	}
	typ := "Issue"
	if pull {
		typ = "PullRequest"
	}
	return base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "0%d:%s%d", len(typ), typ, n)), true
}

// KeyOfNodeID reads the key a node id carries, offline: a new-format id is
// "I_"/"PR_" + base64url(msgpack [0, repository id, database id]), a legacy
// one base64("05:Issue<id>") or base64("011:PullRequest<id>").
func KeyOfNodeID(id string) (graphlinks.Key, bool) {
	if m := nodeRe.FindStringSubmatch(id); m != nil {
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(m[2], "="))
		if err != nil {
			return "", false
		}
		ints, ok := msgpackUints(b)
		if !ok || len(ints) != 3 || ints[0] != 0 || ints[2] == 0 {
			return "", false
		}
		return Key(m[1] == "PR", ints[2]), true
	}
	if legacyRe.MatchString(id) {
		b, err := base64.StdEncoding.DecodeString(id)
		if err != nil {
			return "", false
		}
		m := legacyBodyRe.FindStringSubmatch(string(b))
		if m == nil {
			return "", false
		}
		n, err := strconv.ParseUint(m[2], 10, 64)
		if err != nil || n == 0 {
			return "", false
		}
		return Key(m[1] == "PullRequest", n), true
	}
	return "", false
}

// msgpackUints decodes a msgpack array of unsigned integers, the only shape
// a node id body has.
func msgpackUints(b []byte) ([]uint64, bool) {
	if len(b) == 0 || b[0]&0xf0 != 0x90 {
		return nil, false
	}
	n := int(b[0] & 0x0f)
	b = b[1:]
	out := make([]uint64, 0, n)
	for range n {
		if len(b) == 0 {
			return nil, false
		}
		var w int
		switch c := b[0]; {
		case c <= 0x7f:
			out = append(out, uint64(c))
			b = b[1:]
			continue
		case c == 0xcc:
			w = 1
		case c == 0xcd:
			w = 2
		case c == 0xce:
			w = 4
		case c == 0xcf:
			w = 8
		default:
			return nil, false
		}
		if len(b) < 1+w {
			return nil, false
		}
		var v uint64
		for _, x := range b[1 : 1+w] {
			v = v<<8 | uint64(x)
		}
		out = append(out, v)
		b = b[1+w:]
	}
	return out, len(b) == 0
}

var (
	shortRe = regexp.MustCompile(`^#?gh-([0-9]+)$`)
	repoRe  = regexp.MustCompile(`^(?:gh:)?([a-z0-9][a-z0-9-]*)/([a-z0-9._-]+)#([0-9]+)$`)
	urlRe   = regexp.MustCompile(`^https?://(?:www\.)?github\.com/([a-z0-9][a-z0-9-]*)/([a-z0-9._-]+)/(?:issues|pull)/([0-9]+)(?:[/?#].*)?$`)
	nodeRe  = regexp.MustCompile(`^(I|PR)_([A-Za-z0-9_-]+)$`)
	// Legacy global ids are base64 of "<n>:Issue<db id>" or
	// "<n>:PullRequest<db id>"; GitHub still answers for them.
	legacyRe     = regexp.MustCompile(`^MD[A-Za-z0-9+/]+=*$`)
	legacyBodyRe = regexp.MustCompile(`^[0-9]+:(Issue|PullRequest)([0-9]+)$`)
	addrRe       = regexp.MustCompile(`^gh:([^/]+)/([^#]+)#([0-9]+)$`)
)

// AddressOf is the canonical address of repo#number.
func AddressOf(owner, repo string, number int) graphlinks.Address {
	return graphlinks.Address(fmt.Sprintf("gh:%s/%s#%d", strings.ToLower(owner), strings.ToLower(repo), number))
}

// Split reads an address back into its parts.
func Split(a graphlinks.Address) (owner, repo string, number int, ok bool) {
	m := addrRe.FindStringSubmatch(string(a))
	if m == nil {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(m[3])
	if err != nil {
		return "", "", 0, false
	}
	return m[1], m[2], n, true
}

func number(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0
}

// Parse reads #gh-123 and gh-123 (through the context's "gh" binding, one
// candidate per bound repository), owner/repo#123, gh:owner/repo#123, issue
// and pull URLs, keys (gh:issue:<id>, gh:pr:<id>), and node ids, whose key is
// read from the id itself.
func (p *Provider) Parse(input string, c graphlinks.Context) []graphlinks.Candidate {
	in := strings.TrimSpace(input)
	if _, _, ok := SplitKey(graphlinks.Key(strings.ToLower(in))); ok {
		return []graphlinks.Candidate{{Key: graphlinks.Key(strings.ToLower(in)), Via: "key"}}
	}
	if nodeRe.MatchString(in) {
		if k, ok := KeyOfNodeID(in); ok {
			return []graphlinks.Candidate{{Key: k, Via: "node_id", Hints: map[string]string{HintNodeID: in}}}
		}
		// A node id whose body this reader cannot decode is still asked
		// about; it carries no key, so it cannot pin offline.
		return []graphlinks.Candidate{{Via: "node_id", Hints: map[string]string{HintNodeID: in}}}
	}
	if legacyRe.MatchString(in) {
		if k, ok := KeyOfNodeID(in); ok {
			return []graphlinks.Candidate{{Key: k, Via: "legacy node_id", Hints: map[string]string{HintNodeID: in}}}
		}
	}
	lower := strings.ToLower(in)
	if m := shortRe.FindStringSubmatch(lower); m != nil {
		n, ok := number(m[1])
		if !ok {
			return nil
		}
		repos, scope := c.Bound(Prefix)
		var out []graphlinks.Candidate
		for _, r := range repos {
			owner, repo, ok := strings.Cut(strings.ToLower(r), "/")
			if !ok {
				continue
			}
			out = append(out, graphlinks.Candidate{Address: AddressOf(owner, repo, n), Via: graphlinks.Via(Prefix, r, scope)})
		}
		return out
	}
	for _, re := range []*regexp.Regexp{repoRe, urlRe} {
		if m := re.FindStringSubmatch(lower); m != nil {
			if n, ok := number(m[3]); ok {
				return []graphlinks.Candidate{{Address: AddressOf(m[1], m[2], n)}}
			}
		}
	}
	return nil
}

// Forms are the short forms of an issue, shortest first: #gh-123 where the
// reader's context binds its repository, then owner/repo#123, then the
// address.
func (p *Provider) Forms(r graphlinks.Record, c graphlinks.Context) []graphlinks.ShortForm {
	owner, repo, n, ok := Split(r.Address)
	if !ok {
		return nil
	}
	var out []graphlinks.ShortForm
	repos, _ := c.Bound(Prefix)
	if slices.ContainsFunc(repos, func(s string) bool { return strings.EqualFold(s, owner+"/"+repo) }) {
		out = append(out, graphlinks.ShortForm(fmt.Sprintf("#gh-%d", n)))
	}
	return append(out, graphlinks.ShortForm(fmt.Sprintf("%s/%s#%d", owner, repo, n)), graphlinks.ShortForm(r.Address))
}

const fields = `__typename id databaseId fullDatabaseId number title state url updatedAt closedAt labels(first:20){nodes{name}} repository{nameWithOwner}`

var (
	byAddressQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){issueOrPullRequest(number:$number){... on Issue{` + fields + `} ... on PullRequest{` + fields + `}}}}`
	byNodeQuery    = `query($id:ID!){node(id:$id){... on Issue{` + fields + `} ... on PullRequest{` + fields + `}}}`
)

type item struct {
	Typename       string     `json:"__typename"`
	ID             string     `json:"id"`
	DatabaseID     uint64     `json:"databaseId"`
	FullDatabaseID string     `json:"fullDatabaseId"`
	Number         int        `json:"number"`
	Title          string     `json:"title"`
	State          string     `json:"state"`
	URL            string     `json:"url"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	ClosedAt       *time.Time `json:"closedAt"`
	Labels         struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
}

type gqlResponse struct {
	Data struct {
		Repository *struct {
			IssueOrPullRequest *item `json:"issueOrPullRequest"`
		} `json:"repository"`
		Node *item `json:"node"`
	} `json:"data"`
	Errors []struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"errors"`
}

// Lookup asks GitHub about ref, cheapest reliable way first: the node_id
// hint, then the legacy node id the key names (both survive every rename and
// transfer), then the address, following a transferred issue's web redirect
// once. A not-found falls through to the next way; an unavailable source
// stops at once.
func (p *Provider) Lookup(ctx context.Context, ref graphlinks.Ref) (graphlinks.Snapshot, error) {
	var ids []string
	if h := ref.Hints[HintNodeID]; h != "" {
		ids = append(ids, h)
	}
	if l, ok := LegacyNodeID(ref.Key); ok && !slices.Contains(ids, l) {
		ids = append(ids, l)
	}
	err := fmt.Errorf("%w: nothing to ask github about", graphlinks.ErrNotFound)
	for _, id := range ids {
		var snap graphlinks.Snapshot
		if snap, err = p.query(ctx, byNodeQuery, map[string]any{"id": id}); err == nil || !isNotFound(err) {
			return snap, err
		}
	}
	owner, repo, n, ok := Split(ref.Address)
	if !ok {
		return graphlinks.Snapshot{}, err
	}
	snap, err := p.byAddress(ctx, owner, repo, n)
	if err == nil || !isNotFound(err) {
		return snap, err
	}
	moved, ok, rerr := p.redirect(ctx, owner, repo, n)
	if rerr != nil || !ok || moved == ref.Address {
		return graphlinks.Snapshot{}, err
	}
	o2, r2, n2, _ := Split(moved)
	return p.byAddress(ctx, o2, r2, n2)
}

func isNotFound(err error) bool { return errors.Is(err, graphlinks.ErrNotFound) }

func (p *Provider) byAddress(ctx context.Context, owner, repo string, n int) (graphlinks.Snapshot, error) {
	return p.query(ctx, byAddressQuery, map[string]any{"owner": owner, "name": repo, "number": n})
}

func (p *Provider) query(ctx context.Context, q string, vars map[string]any) (graphlinks.Snapshot, error) {
	if p.Token == nil {
		return graphlinks.Snapshot{}, fmt.Errorf("%w: no github credential", graphlinks.ErrUnavailable)
	}
	tok, err := p.Token()
	if err != nil || tok == "" {
		// The credential source's own error may quote what it read, so only
		// its absence is reported.
		return graphlinks.Snapshot{}, fmt.Errorf("%w: no github credential", graphlinks.ErrUnavailable)
	}
	body, _ := json.Marshal(map[string]any{"query": q, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.API, bytes.NewReader(body))
	if err != nil {
		return graphlinks.Snapshot{}, err
	}
	req.Header.Set("Authorization", "bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return graphlinks.Snapshot{}, fmt.Errorf("%w: %v", graphlinks.ErrUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return graphlinks.Snapshot{}, fmt.Errorf("%w: %v", graphlinks.ErrUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		return graphlinks.Snapshot{}, fmt.Errorf("%w: github answered %d", graphlinks.ErrUnavailable, resp.StatusCode)
	}
	var g gqlResponse
	if err := json.Unmarshal(raw, &g); err != nil {
		return graphlinks.Snapshot{}, fmt.Errorf("%w: %v", graphlinks.ErrUnavailable, err)
	}
	it := g.Data.Node
	if g.Data.Repository != nil {
		it = g.Data.Repository.IssueOrPullRequest
	}
	if it == nil || it.ID == "" {
		for _, e := range g.Errors {
			if e.Type != "NOT_FOUND" {
				return graphlinks.Snapshot{}, fmt.Errorf("%w: %s", graphlinks.ErrUnavailable, e.Message)
			}
		}
		return graphlinks.Snapshot{}, fmt.Errorf("%w: github has no such issue or pull request", graphlinks.ErrNotFound)
	}
	dbID := it.DatabaseID
	if n, err := strconv.ParseUint(it.FullDatabaseID, 10, 64); err == nil && n > 0 {
		dbID = n
	}
	if dbID == 0 {
		return graphlinks.Snapshot{}, fmt.Errorf("%w: github answered without a database id", graphlinks.ErrUnavailable)
	}
	owner, repo, _ := strings.Cut(it.Repository.NameWithOwner, "/")
	snap := graphlinks.Snapshot{
		Key: Key(it.Typename == "PullRequest", dbID), Address: AddressOf(owner, repo, it.Number),
		Title: it.Title, State: it.State, URL: it.URL, UpdatedAt: it.UpdatedAt,
		Hints: map[string]string{HintNodeID: it.ID},
	}
	if it.ClosedAt != nil {
		snap.ClosedAt = *it.ClosedAt
	}
	for _, l := range it.Labels.Nodes {
		snap.Labels = append(snap.Labels, l.Name)
	}
	return snap, nil
}

// redirect asks the web for owner/repo/issues/n and returns the issue
// address a redirect names, which is where a transferred issue went.
func (p *Provider) redirect(ctx context.Context, owner, repo string, n int) (graphlinks.Address, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, fmt.Sprintf("%s/%s/%s/issues/%d", p.Web, owner, repo, n), nil)
	if err != nil {
		return "", false, err
	}
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return "", false, err
	}
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return "", false, nil
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		return "", false, nil
	}
	m := urlRe.FindStringSubmatch(strings.ToLower("https://github.com" + loc.Path))
	if m == nil {
		return "", false, nil
	}
	nn, ok := number(m[3])
	if !ok {
		return "", false, nil
	}
	return AddressOf(m[1], m[2], nn), true, nil
}

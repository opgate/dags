// Package doc is the DAGS provider for documentation files and heading
// sections (prefix "doc"). It is Pinned, uses the canonical address as its
// deterministic key (Key = Key(address)), and supports offline resolution.
//
// Canonical address forms:
//   - doc:<repo>:<path>:#H1>H2
//   - doc:<repo>:<path>
//
// Repository names are lowercased; file paths and headings preserve case,
// with whitespace around '>' separators trimmed.
package doc

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/opgate/dags"
)

const Prefix = "doc"

// Source is an optional lookup hook for verifying or enriching doc targets.
// When nil, Lookup answers offline directly from the canonical address.
type Source func(ctx context.Context, ref dags.Ref) (dags.Snapshot, error)

// Provider is the DAGS provider for documentation files and heading paths.
type Provider struct {
	PrivateSource bool
	Source        Source
}

func (p *Provider) Prefix() string  { return Prefix }
func (p *Provider) Kind() dags.Kind { return dags.Pinned }
func (p *Provider) Private() bool   { return p.PrivateSource }

// Key returns the deterministic DAGS key for a canonical doc address.
func Key(a dags.Address) dags.Key { return dags.Key(a) }

var repoRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*)*$`)

func cleanRepo(repo string) (string, bool) {
	r := strings.ToLower(strings.TrimSpace(repo))
	if !repoRe.MatchString(r) {
		return "", false
	}
	for _, seg := range strings.Split(r, "/") {
		if seg == "." || seg == ".." {
			return "", false
		}
	}
	return r, true
}

func cleanPath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsAny(p, " \t\r\n:#\\\x00") {
		return "", false
	}
	p = strings.TrimPrefix(p, "/")
	p = path.Clean(p)
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

func cleanHeadings(raw string) ([]string, bool) {
	if raw == "" {
		return nil, false
	}
	parts := strings.Split(raw, ">")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		h := strings.TrimSpace(part)
		if h == "" || strings.ContainsAny(h, "#\r\n\x00") {
			return nil, false
		}
		out = append(out, h)
	}
	return out, true
}

// AddressOf builds a canonical doc address ("doc:<repo>:<path>" or
// "doc:<repo>:<path>:#H1>H2"). Returns ("", false) if any component is invalid.
func AddressOf(repo, filePath string, headings ...string) (dags.Address, bool) {
	r, ok := cleanRepo(repo)
	if !ok {
		return "", false
	}
	fp, ok := cleanPath(filePath)
	if !ok {
		return "", false
	}
	if len(headings) == 0 {
		return dags.Address(Prefix + ":" + r + ":" + fp), true
	}
	cleaned := make([]string, 0, len(headings))
	for _, h := range headings {
		h = strings.TrimSpace(h)
		if h == "" || strings.ContainsAny(h, "#>\r\n\x00") {
			return "", false
		}
		cleaned = append(cleaned, h)
	}
	return dags.Address(Prefix + ":" + r + ":" + fp + ":#" + strings.Join(cleaned, ">")), true
}

// Split parses a canonical doc address into its repo, file path, and optional
// heading hierarchy.
func Split(a dags.Address) (repo, filePath string, headings []string, ok bool) {
	s := string(a)
	if !strings.HasPrefix(s, Prefix+":") {
		return "", "", nil, false
	}
	rest := s[len(Prefix)+1:]
	if before, rawH, hasH := strings.Cut(rest, ":#"); hasH {
		var valid bool
		headings, valid = cleanHeadings(rawH)
		if !valid || strings.Join(headings, ">") != rawH {
			return "", "", nil, false
		}
		rest = before
	}
	rawRepo, rawPath, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		return "", "", nil, false
	}
	r, ok := cleanRepo(rawRepo)
	if !ok || r != rawRepo {
		return "", "", nil, false
	}
	fp, ok := cleanPath(rawPath)
	if !ok || fp != rawPath {
		return "", "", nil, false
	}
	return r, fp, headings, true
}

// Parse reads full addresses ("doc:<repo>:<path>:#H1>H2",
// "doc:<repo>:<path>#H1>H2", "doc:<repo>:<path>") and repo-relative short
// forms ("doc:<path>:#H1>H2", "doc:<path>") through the context's "doc"
// binding.
func (p *Provider) Parse(input string, c dags.Context) []dags.Candidate {
	in := strings.TrimSpace(input)
	if len(in) <= len(Prefix)+1 || !strings.EqualFold(in[:len(Prefix)+1], Prefix+":") {
		return nil
	}
	rest := in[len(Prefix)+1:]
	var headings []string
	if before, rawH, hasH := strings.Cut(rest, ":#"); hasH {
		var ok bool
		headings, ok = cleanHeadings(rawH)
		if !ok {
			return nil
		}
		rest = before
	} else if before, rawH, hasH := strings.Cut(rest, "#"); hasH {
		var ok bool
		headings, ok = cleanHeadings(rawH)
		if !ok {
			return nil
		}
		rest = before
	}
	if rawRepo, rawPath, hasColon := strings.Cut(rest, ":"); hasColon {
		addr, ok := AddressOf(rawRepo, rawPath, headings...)
		if !ok {
			return nil
		}
		return []dags.Candidate{{Address: addr, Key: Key(addr)}}
	}
	repos, scope := c.Bound(Prefix)
	var out []dags.Candidate
	for _, repo := range repos {
		addr, ok := AddressOf(repo, rest, headings...)
		if !ok {
			continue
		}
		out = append(out, dags.Candidate{
			Address: addr,
			Key:     Key(addr),
			Via:     dags.Via(Prefix, repo, scope),
		})
	}
	return out
}

// Lookup confirms a doc reference. When Source is nil, Lookup works offline
// and returns a deterministic Snapshot with Key = Key(Address).
func (p *Provider) Lookup(ctx context.Context, ref dags.Ref) (dags.Snapshot, error) {
	if p.Source != nil {
		return p.Source(ctx, ref)
	}
	addr := ref.Address
	if addr == "" && ref.Key != "" {
		addr = dags.Address(ref.Key)
	}
	if _, _, _, ok := Split(addr); !ok {
		return dags.Snapshot{}, dags.ErrNotFound
	}
	return dags.Snapshot{Key: Key(addr), Address: addr}, nil
}

// Forms returns display short forms for a doc record, shortest first.
func (p *Provider) Forms(r dags.Record, c dags.Context) []dags.ShortForm {
	repo, fp, headings, ok := Split(r.Address)
	if !ok {
		return nil
	}
	var out []dags.ShortForm
	repos, _ := c.Bound(Prefix)
	if slices.ContainsFunc(repos, func(s string) bool { return strings.EqualFold(s, repo) }) {
		if len(headings) > 0 {
			out = append(out, dags.ShortForm(Prefix+":"+fp+":#"+strings.Join(headings, ">")))
		} else {
			out = append(out, dags.ShortForm(Prefix+":"+fp))
		}
	}
	return append(out, dags.ShortForm(r.Address))
}

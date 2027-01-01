// Package code is the Graphlinks provider for source code files and symbols
// (prefix "code"). It is Pinned, uses the canonical address as its
// deterministic key (Key = Key(address)), and supports offline resolution.
//
// Canonical address forms:
//   - code:<repo>:<path>:{Symbol.member}
//   - code:<repo>:<path>
//
// Repository names are lowercased; file paths and symbol names preserve case.
package code

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/opgate/graphlinks"
)

const Prefix = "code"

// Source is an optional lookup hook for verifying or enriching code targets
// (for example, checking that a file or symbol exists in a repository and
// populating Snapshot metadata). When nil, Lookup answers offline directly
// from the canonical address.
type Source func(ctx context.Context, ref graphlinks.Ref) (graphlinks.Snapshot, error)

// Provider is the Graphlinks provider for code files and symbols.
type Provider struct {
	PrivateSource bool
	Source        Source
}

func (p *Provider) Prefix() string        { return Prefix }
func (p *Provider) Kind() graphlinks.Kind { return graphlinks.Pinned }
func (p *Provider) Private() bool         { return p.PrivateSource }

// Key returns the deterministic Graphlinks key for a canonical code address.
func Key(a graphlinks.Address) graphlinks.Key { return graphlinks.Key(a) }

var (
	repoRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*)*$`)
	symbolRe = regexp.MustCompile(`^[^\s{}#]+$`)
)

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
	if p == "" || strings.ContainsAny(p, " \t\r\n:#{}\\\x00") {
		return "", false
	}
	p = strings.TrimPrefix(p, "/")
	p = path.Clean(p)
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

func cleanSymbol(sym string) (string, bool) {
	s := strings.TrimSpace(sym)
	if s == "" || !symbolRe.MatchString(s) {
		return "", false
	}
	return s, true
}

// AddressOf constructs a canonical code address. If symbol is empty, the
// returned address names the file ("code:<repo>:<path>"); otherwise it names
// the symbol ("code:<repo>:<path>:{<symbol>}"). Returns ("", false) if any
// component is invalid.
func AddressOf(repo, filePath, symbol string) (graphlinks.Address, bool) {
	r, ok := cleanRepo(repo)
	if !ok {
		return "", false
	}
	fp, ok := cleanPath(filePath)
	if !ok {
		return "", false
	}
	if symbol == "" {
		return graphlinks.Address(Prefix + ":" + r + ":" + fp), true
	}
	sym, ok := cleanSymbol(symbol)
	if !ok {
		return "", false
	}
	return graphlinks.Address(Prefix + ":" + r + ":" + fp + ":{" + sym + "}"), true
}

// Split parses a canonical code address into its repo, path, and optional
// symbol components.
func Split(a graphlinks.Address) (repo, filePath, symbol string, ok bool) {
	s := string(a)
	if !strings.HasPrefix(s, Prefix+":") {
		return "", "", "", false
	}
	rest := s[len(Prefix)+1:]
	if strings.HasSuffix(rest, "}") {
		idx := strings.LastIndex(rest, ":{")
		if idx < 0 {
			return "", "", "", false
		}
		symbol = rest[idx+2 : len(rest)-1]
		rest = rest[:idx]
		if _, valid := cleanSymbol(symbol); !valid {
			return "", "", "", false
		}
	}
	rawRepo, rawPath, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		return "", "", "", false
	}
	r, ok := cleanRepo(rawRepo)
	if !ok || r != rawRepo {
		return "", "", "", false
	}
	fp, ok := cleanPath(rawPath)
	if !ok || fp != rawPath {
		return "", "", "", false
	}
	return r, fp, symbol, true
}

// Parse reads full addresses ("code:<repo>:<path>:{Symbol.member}" and
// "code:<repo>:<path>") as well as repo-relative short forms
// ("code:<path>:{Symbol.member}" and "code:<path>") through the context's
// "code" binding.
func (p *Provider) Parse(input string, c graphlinks.Context) []graphlinks.Candidate {
	in := strings.TrimSpace(input)
	if len(in) <= len(Prefix)+1 || !strings.EqualFold(in[:len(Prefix)+1], Prefix+":") {
		return nil
	}
	rest := in[len(Prefix)+1:]
	var symbol string
	if strings.HasSuffix(rest, "}") {
		idx := strings.LastIndex(rest, ":{")
		if idx < 0 {
			return nil
		}
		var ok bool
		symbol, ok = cleanSymbol(rest[idx+2 : len(rest)-1])
		if !ok {
			return nil
		}
		rest = rest[:idx]
	}
	if rawRepo, rawPath, hasColon := strings.Cut(rest, ":"); hasColon {
		addr, ok := AddressOf(rawRepo, rawPath, symbol)
		if !ok {
			return nil
		}
		return []graphlinks.Candidate{{Address: addr, Key: Key(addr)}}
	}
	// No repo specified: expand through context's "code" binding.
	repos, scope := c.Bound(Prefix)
	var out []graphlinks.Candidate
	for _, repo := range repos {
		addr, ok := AddressOf(repo, rest, symbol)
		if !ok {
			continue
		}
		out = append(out, graphlinks.Candidate{
			Address: addr,
			Key:     Key(addr),
			Via:     graphlinks.Via(Prefix, repo, scope),
		})
	}
	return out
}

// Lookup confirms a code reference. When Source is nil, Lookup works offline
// and returns a deterministic Snapshot with Key = Key(Address).
func (p *Provider) Lookup(ctx context.Context, ref graphlinks.Ref) (graphlinks.Snapshot, error) {
	if p.Source != nil {
		return p.Source(ctx, ref)
	}
	addr := ref.Address
	if addr == "" && ref.Key != "" {
		addr = graphlinks.Address(ref.Key)
	}
	if _, _, _, ok := Split(addr); !ok {
		return graphlinks.Snapshot{}, graphlinks.ErrNotFound
	}
	return graphlinks.Snapshot{Key: Key(addr), Address: addr}, nil
}

// Forms returns display short forms for a code record, shortest first:
// repo-relative form when the reader's context binds the repo, then the full
// canonical address.
func (p *Provider) Forms(r graphlinks.Record, c graphlinks.Context) []graphlinks.ShortForm {
	repo, fp, sym, ok := Split(r.Address)
	if !ok {
		return nil
	}
	var out []graphlinks.ShortForm
	repos, _ := c.Bound(Prefix)
	if slices.ContainsFunc(repos, func(s string) bool { return strings.EqualFold(s, repo) }) {
		if sym != "" {
			out = append(out, graphlinks.ShortForm(Prefix+":"+fp+":{"+sym+"}"))
		} else {
			out = append(out, graphlinks.ShortForm(Prefix+":"+fp))
		}
	}
	return append(out, graphlinks.ShortForm(r.Address))
}

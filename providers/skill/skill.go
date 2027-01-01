// Package skill is the Graphlinks provider for agent skills (prefix "skill").
// It is Pinned, uses the canonical address as its deterministic key
// (Key = Key(address)), and validates lowercase hyphenated skill names.
//
// Canonical address form:
//   - skill:<scope>:<name>
package skill

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/opgate/graphlinks"
)

const Prefix = "skill"

// Source is an optional lookup hook for verifying or enriching skill targets.
// When nil, Lookup answers offline directly from the canonical address.
type Source func(ctx context.Context, ref graphlinks.Ref) (graphlinks.Snapshot, error)

// Provider is the Graphlinks provider for skills.
type Provider struct {
	PrivateSource bool
	Source        Source
}

func (p *Provider) Prefix() string        { return Prefix }
func (p *Provider) Kind() graphlinks.Kind { return graphlinks.Pinned }
func (p *Provider) Private() bool         { return p.PrivateSource }

// Key returns the deterministic Graphlinks key for a canonical skill address.
func Key(a graphlinks.Address) graphlinks.Key { return graphlinks.Key(a) }

var (
	scopeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*)*$`)
	nameRe  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)
)

// ValidName reports whether name is a valid lowercase hyphenated skill name
// matching [a-z0-9-]+ (without leading or trailing hyphens).
func ValidName(name string) bool { return nameRe.MatchString(name) }

func cleanScope(scope string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(scope))
	if !scopeRe.MatchString(s) {
		return "", false
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "." || seg == ".." {
			return "", false
		}
	}
	return s, true
}

// AddressOf builds a canonical skill address ("skill:<scope>:<name>").
// Name must already be a valid lowercase hyphenated skill name ([a-z0-9-]+).
func AddressOf(scope, name string) (graphlinks.Address, bool) {
	s, ok := cleanScope(scope)
	if !ok || !ValidName(name) {
		return "", false
	}
	return graphlinks.Address(Prefix + ":" + s + ":" + name), true
}

// Split parses a canonical skill address into its scope and skill name.
func Split(a graphlinks.Address) (scope, name string, ok bool) {
	s := string(a)
	if !strings.HasPrefix(s, Prefix+":") {
		return "", "", false
	}
	rawScope, rawName, hasColon := strings.Cut(s[len(Prefix)+1:], ":")
	if !hasColon {
		return "", "", false
	}
	sc, ok := cleanScope(rawScope)
	if !ok || sc != rawScope || !ValidName(rawName) {
		return "", "", false
	}
	return sc, rawName, true
}

// Parse reads full skill addresses ("skill:<scope>:<name>") and scope-bound
// short forms ("skill:<name>") through the context's "skill" binding.
func (p *Provider) Parse(input string, c graphlinks.Context) []graphlinks.Candidate {
	in := strings.TrimSpace(input)
	if len(in) <= len(Prefix)+1 || !strings.EqualFold(in[:len(Prefix)+1], Prefix+":") {
		return nil
	}
	rest := in[len(Prefix)+1:]
	if rawScope, rawName, hasColon := strings.Cut(rest, ":"); hasColon {
		addr, ok := AddressOf(rawScope, rawName)
		if !ok {
			return nil
		}
		return []graphlinks.Candidate{{Address: addr, Key: Key(addr)}}
	}
	if !ValidName(rest) {
		return nil
	}
	scopes, scopeName := c.Bound(Prefix)
	var out []graphlinks.Candidate
	for _, sc := range scopes {
		addr, ok := AddressOf(sc, rest)
		if !ok {
			continue
		}
		out = append(out, graphlinks.Candidate{
			Address: addr,
			Key:     Key(addr),
			Via:     graphlinks.Via(Prefix, sc, scopeName),
		})
	}
	return out
}

// Lookup confirms a skill reference. When Source is nil, Lookup works offline
// and returns a deterministic Snapshot with Key = Key(Address).
func (p *Provider) Lookup(ctx context.Context, ref graphlinks.Ref) (graphlinks.Snapshot, error) {
	if p.Source != nil {
		return p.Source(ctx, ref)
	}
	addr := ref.Address
	if addr == "" && ref.Key != "" {
		addr = graphlinks.Address(ref.Key)
	}
	if _, _, ok := Split(addr); !ok {
		return graphlinks.Snapshot{}, graphlinks.ErrNotFound
	}
	return graphlinks.Snapshot{Key: Key(addr), Address: addr}, nil
}

// Forms returns display short forms for a skill record, shortest first.
func (p *Provider) Forms(r graphlinks.Record, c graphlinks.Context) []graphlinks.ShortForm {
	sc, name, ok := Split(r.Address)
	if !ok {
		return nil
	}
	var out []graphlinks.ShortForm
	scopes, _ := c.Bound(Prefix)
	if slices.ContainsFunc(scopes, func(s string) bool { return strings.EqualFold(s, sc) }) {
		out = append(out, graphlinks.ShortForm(Prefix+":"+name))
	}
	return append(out, graphlinks.ShortForm(r.Address))
}

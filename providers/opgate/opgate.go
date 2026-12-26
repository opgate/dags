// Package opgate is the Graphlinks provider for opgate objects such as decisions,
// proposals, and principles (prefix "og"). It is Pinned, uses the canonical
// address as its deterministic key (Key = Key(address)), and supports offline
// resolution.
//
// Canonical address form:
//   - og:<handle>
//
// Bare 8-character handles (e.g. "og:mkkhb7ur") and decision handles
// ("dec-mkkhb7ur", "#dec-mkkhb7ur", "og:dec-mkkhb7ur") all normalize to
// "og:dec-<8chars>". Other typed handles ("og:prop-gir8sf2y") preserve their
// kind prefix.
package opgate

import (
	"context"
	"regexp"
	"strings"

	"github.com/opgate/graphlinks"
)

const Prefix = "og"

// Source is an optional lookup hook for verifying or enriching opgate objects.
// When nil, Lookup answers offline directly from the canonical address.
type Source func(ctx context.Context, ref graphlinks.Ref) (graphlinks.Snapshot, error)

// Provider is the Graphlinks provider for opgate objects.
type Provider struct {
	PrivateSource bool
	Source        Source
}

func (p *Provider) Prefix() string        { return Prefix }
func (p *Provider) Kind() graphlinks.Kind { return graphlinks.Pinned }
func (p *Provider) Private() bool         { return p.PrivateSource }

// Key returns the deterministic Graphlinks key for a canonical opgate address.
func Key(a graphlinks.Address) graphlinks.Key { return graphlinks.Key(a) }

var (
	bareHandleRe  = regexp.MustCompile(`^[a-z0-9]{8}$`)
	typedHandleRe = regexp.MustCompile(`^([a-z][a-z0-9]{0,7})-([a-z0-9]{8})$`)
	decInputRe    = regexp.MustCompile(`^#?(dec-[a-z0-9]{8})$`)
)

// NormalizeHandle normalizes an opgate handle: bare 8-character handles and
// "dec-<8chars>" both normalize to "dec-<8chars>", and typed handles like
// "prop-<8chars>" normalize to lowercase "<kind>-<8chars>". An optional
// leading "og:" scheme is stripped.
func NormalizeHandle(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, Prefix+":")
	if bareHandleRe.MatchString(s) {
		return "dec-" + s, true
	}
	if typedHandleRe.MatchString(s) {
		return s, true
	}
	return "", false
}

// AddressOf builds a canonical opgate address ("og:<handle>") after
// normalizing handle.
func AddressOf(handle string) (graphlinks.Address, bool) {
	h, ok := NormalizeHandle(handle)
	if !ok {
		return "", false
	}
	return graphlinks.Address(Prefix + ":" + h), true
}

// Split parses a canonical opgate address ("og:<handle>") into its handle.
func Split(a graphlinks.Address) (handle string, ok bool) {
	s := string(a)
	if !strings.HasPrefix(s, Prefix+":") {
		return "", false
	}
	raw := s[len(Prefix)+1:]
	if !typedHandleRe.MatchString(raw) {
		return "", false
	}
	return raw, true
}

// Parse reads "og:<handle>" (normalizing bare 8-char handles to
// "og:dec-<8chars>") and decision handles ("dec-<8chars>", "#dec-<8chars>").
func (p *Provider) Parse(input string, _ graphlinks.Context) []graphlinks.Candidate {
	in := strings.TrimSpace(input)
	lower := strings.ToLower(in)
	if strings.HasPrefix(lower, Prefix+":") {
		addr, ok := AddressOf(lower[len(Prefix)+1:])
		if !ok {
			return nil
		}
		return []graphlinks.Candidate{{Address: addr, Key: Key(addr)}}
	}
	if m := decInputRe.FindStringSubmatch(lower); m != nil {
		addr := graphlinks.Address(Prefix + ":" + m[1])
		return []graphlinks.Candidate{{Address: addr, Key: Key(addr)}}
	}
	return nil
}

// Lookup confirms an opgate reference. When Source is nil, Lookup works
// offline and returns a deterministic Snapshot with Key = Key(Address).
func (p *Provider) Lookup(ctx context.Context, ref graphlinks.Ref) (graphlinks.Snapshot, error) {
	if p.Source != nil {
		return p.Source(ctx, ref)
	}
	addr := ref.Address
	if addr == "" && ref.Key != "" {
		addr = graphlinks.Address(ref.Key)
	}
	if _, ok := Split(addr); !ok {
		return graphlinks.Snapshot{}, graphlinks.ErrNotFound
	}
	return graphlinks.Snapshot{Key: Key(addr), Address: addr}, nil
}

// Forms returns display short forms for an opgate record: its handle
// ("dec-mkkhb7ur"), then its canonical address ("og:dec-mkkhb7ur").
func (p *Provider) Forms(r graphlinks.Record, _ graphlinks.Context) []graphlinks.ShortForm {
	h, ok := Split(r.Address)
	if !ok {
		return nil
	}
	return []graphlinks.ShortForm{graphlinks.ShortForm(h), graphlinks.ShortForm(r.Address)}
}

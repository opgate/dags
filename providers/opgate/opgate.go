// Package opgate is the Graphlinks provider for opgate objects: decisions,
// projects, proposals and principles (prefix "og"). Opgate gives each object
// an 8-character handle that never changes and is unique across all of them,
// so the handle is the key and "og-<handle>" is the id. What kind of object it
// is comes from its record, never from the id.
//
// Canonical address form:
//   - og:<handle>
//
// Opgate also writes a handle as "dec-<handle>" whatever its kind, so
// "og:dec-<handle>" names the same object. Unqualified dec- names belong to
// Fray, including in display shortcuts.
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

var handleRe = regexp.MustCompile(`^[a-z0-9]{8}$`)

// NormalizeHandle answers the bare 8-character handle for a handle written
// with or without opgate's "dec-" prefix, and with or without "og:".
func NormalizeHandle(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, Prefix+":")
	s = strings.TrimPrefix(s, "dec-")
	return s, handleRe.MatchString(s)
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
	h, ok := strings.CutPrefix(string(a), Prefix+":")
	return h, ok && handleRe.MatchString(h)
}

// NativeID is "og-<handle>". A private source has none: its handle must not
// show in an id, so the resolver mints an opaque one under the channel key.
func (p *Provider) NativeID(k graphlinks.Key) (graphlinks.ID, bool) {
	h, ok := Split(graphlinks.Address(k))
	if !ok || p.PrivateSource {
		return "", false
	}
	return graphlinks.ID(Prefix + "-" + h), true
}

// Parse reads "og:<handle>" and, for a public source, the id itself
// ("og-<handle>", "#og-<handle>"), so an id copied from another store resolves
// here. A private source's ids are opaque: one this store does not hold must
// not be read as a handle.
func (p *Provider) Parse(input string, _ graphlinks.Context) []graphlinks.Candidate {
	in := strings.ToLower(strings.TrimSpace(input))
	if h, ok := strings.CutPrefix(strings.TrimPrefix(in, "#"), Prefix+"-"); ok && !p.PrivateSource && handleRe.MatchString(h) {
		in = Prefix + ":" + h
	}
	if !strings.HasPrefix(in, Prefix+":") {
		return nil
	}
	addr, ok := AddressOf(in)
	if !ok {
		return nil
	}
	return []graphlinks.Candidate{{Address: addr, Key: Key(addr)}}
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

// Forms keeps the provider explicit when the resolver claims a view shortcut.
func (p *Provider) Forms(r graphlinks.Record, _ graphlinks.Context) []graphlinks.ShortForm {
	if _, ok := Split(r.Address); !ok {
		return nil
	}
	return []graphlinks.ShortForm{graphlinks.ShortForm(r.Address)}
}

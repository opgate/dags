package graphlinks

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// Provider is one source of names: it owns a prefix, an input grammar, and
// the way to ask the source about a key or an address.
type Provider interface {
	// Prefix is the id prefix this provider registers ("gh", "code", "doc").
	Prefix() string
	Kind() Kind
	// Parse returns every thing input could mean to this provider in context
	// c. It never does I/O: parsing must work offline.
	Parse(input string, c Context) []Candidate
	// Lookup asks the source. It returns ErrNotFound when the source answered
	// that the thing does not exist and ErrUnavailable when it could not be
	// asked; any other error is treated as unavailable.
	Lookup(ctx context.Context, ref Ref) (Snapshot, error)
	// Private says the source's keys are not public, so ids are minted under
	// the channel key.
	Private() bool
}

// ShortFormer is an optional Provider method: the short forms of a record
// in a reader's context, shortest first. Without it a record's forms are its
// address and its id.
type ShortFormer interface {
	Forms(r Record, c Context) []ShortForm
}

// Native is an optional Provider method for a source whose keys already are
// Graphlinks ids: the id is the key, not minted.
type Native interface {
	NativeID(k Key) (ID, bool)
}

// Registry holds providers by prefix. A prefix belongs to one provider.
type Registry struct {
	mu sync.RWMutex
	m  map[string]Provider
}

func NewRegistry() *Registry { return &Registry{m: map[string]Provider{}} }

// Register adds p, refusing a malformed prefix or one already held.
func (r *Registry) Register(p Provider) error {
	pre := p.Prefix()
	if !ValidPrefix(pre) {
		return fmt.Errorf("%w: %q", ErrBadPrefix, pre)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[pre]; ok {
		return fmt.Errorf("%w: %q", ErrPrefixTaken, pre)
	}
	r.m[pre] = p
	return nil
}

func (r *Registry) Get(prefix string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.m[prefix]
	return p, ok
}

// All returns the providers in prefix order, so parsing is deterministic.
func (r *Registry) All() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]string, 0, len(r.m))
	for k := range r.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Provider, len(keys))
	for i, k := range keys {
		out[i] = r.m[k]
	}
	return out
}

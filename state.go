package graphlinks

import (
	"slices"
	"sort"
	"strings"
	"sync"
)

// State is what Graphlinks persists: the records (id ↔ key ↔ address ↔ aliases),
// the scope bindings, and the short-form table that keeps short forms
// sticky. A store implements it; MemState is the in-memory one tests use.
//
// The short-form table is reader-side state, not a record: it remembers
// which id first held a short form in a view, so that form never moves to
// something else. Nothing in it is ever written to a tape.
type State interface {
	Get(id ID) (Record, bool, error)
	// ByKey finds the record holding k as its current or a former key.
	ByKey(prefix string, k Key) (Record, bool, error)
	// ByAddress returns the record whose current address is a; failing that,
	// every record holding a as an alias (more than one is ambiguous).
	ByAddress(a Address) ([]Record, error)
	// ByIDPrefix returns the records whose id starts with p.
	ByIDPrefix(p string) ([]Record, error)
	// Put inserts or replaces the record with r.ID.
	Put(r Record) error

	ShortFormOf(view string, id ID) (ShortForm, bool, error)
	ShortFormHolder(view string, l ShortForm) (ID, bool, error)
	// ClaimShortForm gives l to id in view, or fails with ErrShortFormHeld.
	ClaimShortForm(view string, l ShortForm, id ID) error

	Bindings(scope string) (map[string][]string, error)
	Bind(scope, prefix string, values []string) error
}

// MemState is an in-memory State, safe for concurrent use.
type MemState struct {
	mu       sync.Mutex
	recs     map[ID]Record
	shorts   map[string]map[ShortForm]ID
	byID     map[string]map[ID]ShortForm
	bindings map[string]map[string][]string
}

func NewMemState() *MemState {
	return &MemState{
		recs:     map[ID]Record{},
		shorts:   map[string]map[ShortForm]ID{},
		byID:     map[string]map[ID]ShortForm{},
		bindings: map[string]map[string][]string{},
	}
}

func cloneRecord(r Record) Record {
	r.FormerKeys = slices.Clone(r.FormerKeys)
	r.Aliases = slices.Clone(r.Aliases)
	r.SplitInto = slices.Clone(r.SplitInto)
	r.Hints = cloneHints(r.Hints)
	if r.Snapshot != nil {
		s := *r.Snapshot
		s.Labels = slices.Clone(s.Labels)
		s.Hints = cloneHints(s.Hints)
		r.Snapshot = &s
	}
	return r
}

func (m *MemState) Get(id ID) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[id]
	return cloneRecord(r), ok, nil
}

func (m *MemState) ByKey(prefix string, k Key) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.sortedIDs() {
		r := m.recs[id]
		if r.Prefix == prefix && k != "" && (r.Key == k || slices.Contains(r.FormerKeys, k)) {
			return cloneRecord(r), true, nil
		}
	}
	return Record{}, false, nil
}

func (m *MemState) ByAddress(a Address) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var alias []Record
	for _, id := range m.sortedIDs() {
		r := m.recs[id]
		if r.Address == a {
			return []Record{cloneRecord(r)}, nil
		}
		if slices.Contains(r.Aliases, a) {
			alias = append(alias, cloneRecord(r))
		}
	}
	return alias, nil
}

func (m *MemState) ByIDPrefix(p string) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Record
	for _, id := range m.sortedIDs() {
		if strings.HasPrefix(string(id), p) {
			out = append(out, cloneRecord(m.recs[id]))
		}
	}
	return out, nil
}

func (m *MemState) Put(r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recs[r.ID] = cloneRecord(r)
	return nil
}

func (m *MemState) sortedIDs() []ID {
	ids := make([]ID, 0, len(m.recs))
	for id := range m.recs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (m *MemState) ShortFormOf(view string, id ID) (ShortForm, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.byID[view][id]
	return l, ok, nil
}

func (m *MemState) ShortFormHolder(view string, l ShortForm) (ID, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.shorts[view][l]
	return id, ok, nil
}

func (m *MemState) ClaimShortForm(view string, l ShortForm, id ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h, ok := m.shorts[view][l]; ok && h != id {
		return ErrShortFormHeld
	}
	if m.shorts[view] == nil {
		m.shorts[view] = map[ShortForm]ID{}
		m.byID[view] = map[ID]ShortForm{}
	}
	m.shorts[view][l] = id
	m.byID[view][id] = l
	return nil
}

func (m *MemState) Bindings(scope string) (map[string][]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]string{}
	for k, v := range m.bindings[scope] {
		out[k] = slices.Clone(v)
	}
	return out, nil
}

func (m *MemState) Bind(scope, prefix string, values []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bindings[scope] == nil {
		m.bindings[scope] = map[string][]string{}
	}
	m.bindings[scope][prefix] = slices.Clone(values)
	return nil
}

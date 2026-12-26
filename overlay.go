package graphlinks

import (
	"slices"
	"strings"
	"sync"
)

// Overlay is a State that reads through to a base State and keeps its own
// writes (records, short-form claims, bindings) in memory, never touching the
// base. A resolution run over an Overlay answers exactly what the same
// resolution over the base would, and leaves the base as it was: that is
// what a signed write's prepare needs, since its commit resolves the same
// input again over the base and must reach the same answer (a mint or a
// short form claimed by the prepare would turn the commit's "provisional" or
// "id" into "short").
type Overlay struct {
	base State

	mu       sync.Mutex
	recs     map[ID]Record
	shorts   map[string]map[ShortForm]ID
	byID     map[string]map[ID]ShortForm
	bindings map[string]map[string][]string
}

func NewOverlay(base State) *Overlay {
	return &Overlay{base: base, recs: map[ID]Record{}, shorts: map[string]map[ShortForm]ID{},
		byID: map[string]map[ID]ShortForm{}, bindings: map[string]map[string][]string{}}
}

// merge replaces each base record the overlay has rewritten with its
// rewritten form, dropping those keep rejects, and adds the overlay's own
// records keep accepts.
func (o *Overlay) merge(base []Record, keep func(Record) bool) []Record {
	var out []Record
	seen := map[ID]bool{}
	for _, r := range base {
		if mine, ok := o.recs[r.ID]; ok {
			r = mine
		}
		seen[r.ID] = true
		if keep(r) {
			out = append(out, cloneRecord(r))
		}
	}
	for _, id := range o.sortedIDs() {
		if r := o.recs[id]; !seen[id] && keep(r) {
			out = append(out, cloneRecord(r))
		}
	}
	return out
}

func (o *Overlay) sortedIDs() []ID {
	ids := make([]ID, 0, len(o.recs))
	for id := range o.recs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (o *Overlay) Get(id ID) (Record, bool, error) {
	o.mu.Lock()
	r, ok := o.recs[id]
	o.mu.Unlock()
	if ok {
		return cloneRecord(r), true, nil
	}
	return o.base.Get(id)
}

func (o *Overlay) ByKey(prefix string, k Key) (Record, bool, error) {
	holds := func(r Record) bool {
		return r.Prefix == prefix && k != "" && (r.Key == k || slices.Contains(r.FormerKeys, k))
	}
	o.mu.Lock()
	for _, id := range o.sortedIDs() {
		if r := o.recs[id]; holds(r) {
			o.mu.Unlock()
			return cloneRecord(r), true, nil
		}
	}
	o.mu.Unlock()
	r, ok, err := o.base.ByKey(prefix, k)
	if err != nil || !ok {
		return r, ok, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if mine, rewritten := o.recs[r.ID]; rewritten && !holds(mine) {
		return Record{}, false, nil
	}
	return r, true, nil
}

func (o *Overlay) ByAddress(a Address) ([]Record, error) {
	base, err := o.base.ByAddress(a)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if current := o.merge(base, func(r Record) bool { return r.Address == a }); len(current) > 0 {
		return current[:1], nil
	}
	return o.merge(base, func(r Record) bool { return slices.Contains(r.Aliases, a) }), nil
}

func (o *Overlay) ByIDPrefix(p string) ([]Record, error) {
	base, err := o.base.ByIDPrefix(p)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.merge(base, func(r Record) bool { return strings.HasPrefix(string(r.ID), p) }), nil
}

func (o *Overlay) Put(r Record) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.recs[r.ID] = cloneRecord(r)
	return nil
}

func (o *Overlay) ShortFormOf(view string, id ID) (ShortForm, bool, error) {
	o.mu.Lock()
	l, ok := o.byID[view][id]
	o.mu.Unlock()
	if ok {
		return l, true, nil
	}
	return o.base.ShortFormOf(view, id)
}

func (o *Overlay) ShortFormHolder(view string, l ShortForm) (ID, bool, error) {
	o.mu.Lock()
	id, ok := o.shorts[view][l]
	o.mu.Unlock()
	if ok {
		return id, true, nil
	}
	return o.base.ShortFormHolder(view, l)
}

func (o *Overlay) ClaimShortForm(view string, l ShortForm, id ID) error {
	h, ok, err := o.ShortFormHolder(view, l)
	if err != nil {
		return err
	}
	if ok && h != id {
		return ErrShortFormHeld
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.shorts[view] == nil {
		o.shorts[view] = map[ShortForm]ID{}
		o.byID[view] = map[ID]ShortForm{}
	}
	o.shorts[view][l] = id
	o.byID[view][id] = l
	return nil
}

func (o *Overlay) Bindings(scope string) (map[string][]string, error) {
	out, err := o.base.Bindings(scope)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string][]string{}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for p, v := range o.bindings[scope] {
		if len(v) == 0 {
			delete(out, p)
			continue
		}
		out[p] = slices.Clone(v)
	}
	return out, nil
}

func (o *Overlay) Bind(scope, prefix string, values []string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.bindings[scope] == nil {
		o.bindings[scope] = map[string][]string{}
	}
	o.bindings[scope][prefix] = slices.Clone(values)
	return nil
}

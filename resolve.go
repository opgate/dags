package graphlinks

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultLookupTimeout bounds one provider lookup made while resolving. A
// resolver is DNS-like: it uses what it has, and a slow source yields a
// provisional record rather than a stalled send.
const DefaultLookupTimeout = 2 * time.Second

// maxFollowDepth caps SameAs chain traversal as a defensive guard beyond
// explicit cycle detection.
const maxFollowDepth = 64

// Resolver turns input into a Result, local first: short forms, ids and known
// addresses are answered from State, and a provider is asked only about a
// thing the store has never seen.
type Resolver struct {
	Reg   *Registry
	State State
	// ChannelKey mints private sources' ids; nil refuses them.
	ChannelKey []byte
	// Offline never calls a provider: every new pinned thing is provisional
	// unless the input itself carries its key.
	Offline       bool
	LookupTimeout time.Duration

	mu sync.Mutex
}

type offlineKey struct{}

// WithOffline marks ctx so that no resolution made under it asks a provider:
// a new pinned thing is provisional (or pinned by the key its input
// carried). A send uses it, so the append path never waits on the network;
// a background refresh upgrades what it minted.
func WithOffline(ctx context.Context) context.Context {
	return context.WithValue(ctx, offlineKey{}, true)
}

func offline(ctx context.Context) bool { v, _ := ctx.Value(offlineKey{}).(bool); return v }

var idShapeRe = regexp.MustCompile(`^([a-z][a-z0-9]{0,7})-([a-z0-9]{3,8})$`)

type interp struct {
	p    Provider
	cand Candidate
	rec  *Record
	how  How
}

// Resolve says what input means in context c. A resolved input that was new
// to the store is minted (or upgraded) as a side effect; an ambiguous or
// unknown one writes nothing. If the resolved record has been split (300),
// Resolve fails loud with OutcomeSplit and lists SplitInto. The error is for
// State or cycle failures only: an unreachable provider is never an error.
func (r *Resolver) Resolve(ctx context.Context, input string, c Context) (Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	in := strings.TrimSpace(input)
	if in == "" {
		return Result{Outcome: Unknown, Reason: "empty input"}, nil
	}
	lower := strings.ToLower(in)
	bare := strings.TrimPrefix(lower, "#")

	// 1. A short form this view already shows means what it shows.
	if c.View != "" {
		shorts := []ShortForm{ShortForm(in)}
		if lower != in {
			shorts = append(shorts, ShortForm(lower))
		}
		if hb := ShortForm("#" + bare); hb != ShortForm(in) && hb != ShortForm(lower) {
			shorts = append(shorts, hb)
		}
		for _, l := range shorts {
			id, ok, err := r.State.ShortFormHolder(c.View, l)
			if err != nil {
				return Result{}, err
			}
			if ok {
				rec, err := r.follow(id)
				if err != nil {
					return Result{}, err
				}
				return r.resolved(in, rec, HowShort, ""), nil
			}
		}
	}

	// 2. An exact id.
	if idShapeRe.MatchString(bare) {
		rec, ok, err := r.State.Get(ID(bare))
		if err != nil {
			return Result{}, err
		}
		if ok {
			if rec, err = r.followRec(rec); err != nil {
				return Result{}, err
			}
			return r.resolved(in, rec, HowID, ""), nil
		}
	}

	// 3. Every other reading, pooled: id prefixes and each provider's
	// grammar. They are decided together so that an input two rules read
	// differently is refused rather than settled by rule order.
	var all []interp
	if m := idShapeRe.FindStringSubmatch(bare); m != nil {
		if p, ok := r.Reg.Get(m[1]); ok {
			recs, err := r.State.ByIDPrefix(bare)
			if err != nil {
				return Result{}, err
			}
			for _, rec := range recs {
				rec, err := r.followRec(rec)
				if err != nil {
					return Result{}, err
				}
				all = append(all, interp{p: p, cand: Candidate{Prefix: p.Prefix(), Address: rec.Address}, rec: &rec, how: HowIDPrefix})
			}
		}
	}
	for _, p := range r.Reg.All() {
		for _, cand := range p.Parse(in, c) {
			cand.Prefix = p.Prefix()
			found, err := r.findLocal(p, cand)
			if err != nil {
				return Result{}, err
			}
			if len(found) == 0 {
				all = append(all, interp{p: p, cand: cand})
			}
			all = append(all, found...)
		}
	}

	all = dedupe(all)
	switch len(all) {
	case 0:
		return Result{Outcome: Unknown, Reason: r.unknownReason(bare, c)}, nil
	case 1:
	default:
		out := Result{Outcome: Ambiguous}
		for _, it := range all {
			cand := it.cand
			if it.rec != nil {
				cand.ID, cand.Address = it.rec.ID, it.rec.Address
			}
			out.Candidates = append(out.Candidates, cand)
		}
		return out, nil
	}
	it := all[0]
	if it.rec != nil {
		return r.resolved(in, *it.rec, it.how, it.cand.Via), nil
	}
	return r.admit(ctx, in, it.p, it.cand)
}

func (r *Resolver) unknownReason(bare string, c Context) string {
	if m := idShapeRe.FindStringSubmatch(bare); m != nil {
		if _, ok := r.Reg.Get(m[1]); ok {
			if v, _ := c.Bound(m[1]); len(v) == 0 {
				return fmt.Sprintf("no id starts %q, and nothing in this context binds %q", bare, m[1])
			}
		}
	}
	return "no provider reads this input"
}

// findLocal returns the records a candidate already names: by current address
// or alias when the candidate carries an address (so current addresses beat
// aliases and moved records keep resolving cleanly), falling back to key when
// the input carried one.
func (r *Resolver) findLocal(p Provider, cand Candidate) ([]interp, error) {
	if cand.Address != "" {
		recs, err := r.State.ByAddress(cand.Address)
		if err != nil {
			return nil, err
		}
		if len(recs) > 0 {
			var out []interp
			for _, rec := range recs {
				rec, err := r.followRec(rec)
				if err != nil {
					return nil, err
				}
				how := HowAddress
				if rec.Address != cand.Address {
					how = HowAlias
				}
				if rec.Kind == Routed {
					how = HowRouted
				}
				out = append(out, interp{p: p, cand: cand, rec: &rec, how: how})
			}
			return out, nil
		}
	}
	if cand.Key != "" {
		rec, ok, err := r.State.ByKey(p.Prefix(), cand.Key)
		if err != nil || !ok {
			return nil, err
		}
		rec, err = r.followRec(rec)
		if err != nil {
			return nil, err
		}
		return []interp{{p: p, cand: cand, rec: &rec, how: HowKey}}, nil
	}
	return nil, nil
}

func dedupe(in []interp) []interp {
	seen := map[string]bool{}
	var out []interp
	for _, it := range in {
		var k string
		switch {
		case it.rec != nil:
			k = "id:" + string(it.rec.ID)
		case it.cand.Key != "":
			k = "key:" + it.cand.Prefix + ":" + string(it.cand.Key)
		default:
			k = "addr:" + string(it.cand.Address)
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, it)
		}
	}
	return out
}

func (r *Resolver) resolved(in string, rec Record, how How, via string) Result {
	res := &Resolution{
		Input:       in,
		ID:          rec.ID,
		Address:     rec.Address,
		Kind:        rec.Kind,
		How:         how,
		Via:         via,
		Provisional: rec.Provisional,
		Private:     rec.Private,
		Retired:     rec.Retired,
		Fingerprint: rec.Fingerprint,
	}
	if len(rec.SplitInto) > 0 {
		res.How = HowSplit
		return Result{
			Outcome:    OutcomeSplit,
			Resolution: res,
			SplitInto:  slices.Clone(rec.SplitInto),
			Reason:     fmt.Sprintf("%s was split into %d successors", rec.ID, len(rec.SplitInto)),
		}
	}
	return Result{Outcome: Resolved, Resolution: res}
}

// admit makes the record for a thing this store has never seen.
func (r *Resolver) admit(ctx context.Context, in string, p Provider, cand Candidate) (Result, error) {
	if p.Kind() == Routed {
		rec := Record{Prefix: p.Prefix(), Kind: Routed, Address: cand.Address, MintedFrom: AddrInput(cand.Address)}
		if err := r.mintInto(p, &rec, ""); err != nil {
			return Result{}, err
		}
		res := r.resolved(in, rec, HowRouted, cand.Via)
		res.Resolution.Minted = true
		return res, nil
	}

	snap, err := r.lookup(ctx, p, Ref{Key: cand.Key, Address: cand.Address, Hints: cand.Hints})
	switch {
	case err == nil:
		rec, minted, err := r.admitSnapshot(p, cand, snap)
		if err != nil {
			return Result{}, err
		}
		res := r.resolved(in, rec, HowLookup, cand.Via)
		res.Resolution.Minted = minted
		return res, nil
	case errors.Is(err, ErrNotFound):
		return Result{Outcome: Unknown, Reason: fmt.Sprintf("%s says %s does not exist", p.Prefix(), describe(cand))}, nil
	}

	// The provider could not be asked. A key in the input is enough to pin;
	// otherwise the record is provisional, keyed by its address until a
	// lookup upgrades it.
	if cand.Key != "" {
		addr := cand.Address
		if addr == "" {
			addr = Address(string(cand.Key))
			if !strings.HasPrefix(string(cand.Key), p.Prefix()+":") {
				addr = Address(p.Prefix() + ":" + string(cand.Key))
			}
		}
		rec := Record{Prefix: p.Prefix(), Kind: Pinned, Key: cand.Key, Address: addr, MintedFrom: KeyInput(cand.Key)}
		if err := r.mintInto(p, &rec, cand.Key); err != nil {
			return Result{}, err
		}
		res := r.resolved(in, rec, HowKey, cand.Via)
		res.Resolution.Minted = true
		return res, nil
	}
	if cand.Address == "" {
		return Result{Outcome: Unknown, Reason: fmt.Sprintf("%s could not be asked, and the input names neither a key nor an address", p.Prefix())}, nil
	}
	rec := Record{Prefix: p.Prefix(), Kind: Pinned, Address: cand.Address, MintedFrom: AddrInput(cand.Address), Provisional: true}
	if err := r.mintInto(p, &rec, ""); err != nil {
		return Result{}, err
	}
	res := r.resolved(in, rec, HowProvisional, cand.Via)
	res.Resolution.Minted = true
	return res, nil
}

func describe(c Candidate) string {
	if c.Address != "" {
		return string(c.Address)
	}
	return string(c.Key)
}

// lookup asks p with the resolver's lock released, so one slow source does
// not hold up every other resolution.
func (r *Resolver) lookup(ctx context.Context, p Provider, ref Ref) (Snapshot, error) {
	if r.Offline || offline(ctx) {
		return Snapshot{}, ErrUnavailable
	}
	t := r.LookupTimeout
	if t <= 0 {
		t = DefaultLookupTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	r.mu.Unlock()
	snap, err := p.Lookup(ctx, ref)
	r.mu.Lock()
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Snapshot{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return snap, err
}

// admitSnapshot records a confirmed thing. The key may already be held (a
// rename or transfer the store saw under another address) or its new address
// may be held by a provisional record; either way no second id is minted.
func (r *Resolver) admitSnapshot(p Provider, cand Candidate, snap Snapshot) (Record, bool, error) {
	if rec, ok, err := r.State.ByKey(p.Prefix(), snap.Key); err != nil {
		return Record{}, false, err
	} else if ok {
		rec, err = r.followRec(rec)
		if err != nil {
			return Record{}, false, err
		}
		if len(rec.SplitInto) > 0 {
			return rec, false, nil
		}
		addAlias(&rec, cand.Address)
		rec, err := r.apply(rec, snap)
		return rec, false, err
	}
	if recs, err := r.State.ByAddress(snap.Address); err != nil {
		return Record{}, false, err
	} else if len(recs) == 1 && recs[0].Provisional {
		rec := recs[0]
		addAlias(&rec, cand.Address)
		rec, err := r.apply(rec, snap)
		return rec, false, err
	}
	rec := Record{Prefix: p.Prefix(), Kind: Pinned, Key: snap.Key, Address: snap.Address, MintedFrom: KeyInput(snap.Key), Hints: cloneHints(snap.Hints)}
	addAlias(&rec, cand.Address)
	s := snap
	rec.Snapshot = &s
	if err := r.mintInto(p, &rec, snap.Key); err != nil {
		return Record{}, false, err
	}
	return rec, true, r.releaseAddress(rec)
}

func cloneHints(h map[string]string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = v
	}
	return out
}

func addAlias(rec *Record, a Address) {
	if a != "" && a != rec.Address && !slices.Contains(rec.Aliases, a) {
		rec.Aliases = append(rec.Aliases, a)
	}
}

// apply folds a fresh snapshot into rec: a provisional record is upgraded
// (its id stays), a changed key is kept as a former key, a changed address
// becomes an alias. A provisional record whose key turns out to be held
// already points at that record instead (SameAs).
func (r *Resolver) apply(rec Record, snap Snapshot) (Record, error) {
	if rec.Provisional {
		other, ok, err := r.State.ByKey(rec.Prefix, snap.Key)
		if err != nil {
			return Record{}, err
		}
		if ok && other.ID != rec.ID {
			rec.SameAs = other.ID
			rec.Provisional = false
			if err := r.State.Put(rec); err != nil {
				return Record{}, err
			}
			addAlias(&other, rec.Address)
			for _, a := range rec.Aliases {
				addAlias(&other, a)
			}
			return r.apply(other, snap)
		}
		rec.Key, rec.Provisional = snap.Key, false
	} else if snap.Key != "" && snap.Key != rec.Key {
		if rec.Key != "" && !slices.Contains(rec.FormerKeys, rec.Key) {
			rec.FormerKeys = append(rec.FormerKeys, rec.Key)
		}
		rec.Key = snap.Key
	}
	if snap.Address != "" && snap.Address != rec.Address {
		old := rec.Address
		rec.Address = snap.Address
		addAlias(&rec, old)
	}
	rec.Aliases = slices.DeleteFunc(rec.Aliases, func(a Address) bool { return a == rec.Address })
	for k, v := range snap.Hints {
		if rec.Hints == nil {
			rec.Hints = map[string]string{}
		}
		rec.Hints[k] = v
	}
	s := snap
	rec.Snapshot = &s
	if err := r.State.Put(rec); err != nil {
		return Record{}, err
	}
	return rec, r.releaseAddress(rec)
}

// releaseAddress removes rec's current address from every other record's
// aliases. A current address beats a former one: when a repository is
// renamed and its old name taken by a new one, the old name means the new
// repository's issues once the store has seen one.
func (r *Resolver) releaseAddress(rec Record) error {
	recs, err := r.State.ByAddress(rec.Address)
	if err != nil {
		return err
	}
	for _, o := range recs {
		if o.ID == rec.ID {
			continue
		}
		n := len(o.Aliases)
		o.Aliases = slices.DeleteFunc(o.Aliases, func(a Address) bool { return a == rec.Address })
		if len(o.Aliases) != n {
			if err := r.State.Put(o); err != nil {
				return err
			}
		}
	}
	return nil
}

// mintInto gives rec its id and stores it: the native id when the provider
// has one, else the shortest free minted id.
func (r *Resolver) mintInto(p Provider, rec *Record, key Key) error {
	rec.Private = p.Private()
	if n, ok := p.(Native); ok && key != "" {
		if id, ok := n.NativeID(key); ok {
			rec.ID = id
			return r.State.Put(*rec)
		}
	}
	var ck []byte
	if p.Private() {
		if r.ChannelKey == nil {
			return ErrNoChannelKey
		}
		ck = r.ChannelKey
	}
	for n := MinIDLen; n <= MaxIDLen; n++ {
		id := Mint(p.Prefix(), rec.MintedFrom, ck, n)
		old, ok, err := r.State.Get(id)
		if err != nil {
			return err
		}
		if !ok || old.MintedFrom == rec.MintedFrom {
			rec.ID = id
			return r.State.Put(*rec)
		}
	}
	return fmt.Errorf("%w: %s %s", ErrCollision, p.Prefix(), rec.MintedFrom)
}

func (r *Resolver) follow(id ID) (Record, error) {
	rec, ok, err := r.State.Get(id)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, fmt.Errorf("graphlinks: state names %s but holds no record", id)
	}
	return r.followRec(rec)
}

func (r *Resolver) followRec(rec Record) (Record, error) {
	visited := map[ID]bool{rec.ID: true}
	for range maxFollowDepth {
		if rec.SameAs == "" {
			return rec, nil
		}
		if visited[rec.SameAs] {
			return Record{}, fmt.Errorf("%w: same_as cycle involving %s", ErrCycle, rec.SameAs)
		}
		next, ok, err := r.State.Get(rec.SameAs)
		if err != nil {
			return Record{}, err
		}
		if !ok {
			return rec, nil
		}
		visited[next.ID] = true
		rec = next
	}
	return Record{}, fmt.Errorf("%w: same_as chain from %s exceeds depth %d", ErrCycle, rec.ID, maxFollowDepth)
}

// reachesLocked reports whether following SameAs or SplitInto edges from
// start reaches target. Caller must hold r.mu.
func (r *Resolver) reachesLocked(start, target ID) (bool, error) {
	visited := map[ID]bool{}
	stack := []ID{start}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == target {
			return true, nil
		}
		if visited[cur] {
			continue
		}
		visited[cur] = true
		rec, ok, err := r.State.Get(cur)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		if rec.SameAs != "" {
			stack = append(stack, rec.SameAs)
		}
		for _, s := range rec.SplitInto {
			if s != "" {
				stack = append(stack, s)
			}
		}
	}
	return false, nil
}

// Move records a 301 permanent move/rename for id: the former Address is
// moved into Aliases, Address is set to newAddr, and State is updated.
// Former addresses continue to resolve to id via HowAlias.
func (r *Resolver) Move(id ID, newAddr Address) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == "" || newAddr == "" {
		return Record{}, fmt.Errorf("%w: move requires id and new address", ErrInvalidRefactor)
	}
	rec, ok, err := r.State.Get(id)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, ErrNotFound
	}
	if rec, err = r.followRec(rec); err != nil {
		return Record{}, err
	}
	if len(rec.SplitInto) > 0 {
		return Record{}, fmt.Errorf("%w: cannot move split record %s", ErrInvalidRefactor, rec.ID)
	}
	if rec.Address != newAddr {
		old := rec.Address
		rec.Address = newAddr
		addAlias(&rec, old)
		rec.Aliases = slices.DeleteFunc(rec.Aliases, func(a Address) bool { return a == rec.Address })
		if err := r.State.Put(rec); err != nil {
			return Record{}, err
		}
		if err := r.releaseAddress(rec); err != nil {
			return Record{}, err
		}
	}
	return rec, nil
}

// Merge records a 301 permanent merge of fromID into intoID by setting
// from.SameAs = intoID and copying from's addresses onto the target's aliases.
// Self-merges and cycles (including chains across SameAs and SplitInto) are
// rejected with ErrCycle. Returns the updated from record.
func (r *Resolver) Merge(fromID, intoID ID) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fromID == "" || intoID == "" {
		return Record{}, fmt.Errorf("%w: merge requires from and into ids", ErrInvalidRefactor)
	}
	if fromID == intoID {
		return Record{}, fmt.Errorf("%w: cannot merge %s into itself", ErrCycle, fromID)
	}
	from, ok, err := r.State.Get(fromID)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, ErrNotFound
	}
	into, ok, err := r.State.Get(intoID)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, ErrNotFound
	}
	if len(from.SplitInto) > 0 {
		return Record{}, fmt.Errorf("%w: cannot merge split record %s", ErrInvalidRefactor, fromID)
	}
	if cyc, err := r.reachesLocked(intoID, fromID); err != nil {
		return Record{}, err
	} else if cyc {
		return Record{}, fmt.Errorf("%w: merging %s into %s creates a cycle", ErrCycle, fromID, intoID)
	}
	target, err := r.followRec(into)
	if err != nil {
		return Record{}, err
	}
	from.SameAs = intoID
	from.Provisional = false
	if err := r.State.Put(from); err != nil {
		return Record{}, err
	}
	beforeAliases := len(target.Aliases)
	addAlias(&target, from.Address)
	for _, a := range from.Aliases {
		addAlias(&target, a)
	}
	if len(target.Aliases) != beforeAliases {
		if err := r.State.Put(target); err != nil {
			return Record{}, err
		}
	}
	return from, nil
}

// Split records a 300 Multiple Choices split of fromID into two or more
// distinct, non-self successor IDs. Subsequent resolutions of fromID (whether
// by ID, prefix, address, alias, key, or short form) fail loud with
// OutcomeSplit and list SplitInto. Cycles and fewer than two distinct
// successors are rejected.
func (r *Resolver) Split(fromID ID, into ...ID) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fromID == "" {
		return Record{}, fmt.Errorf("%w: split requires source id", ErrInvalidRefactor)
	}
	if len(into) < 2 {
		return Record{}, fmt.Errorf("%w: split requires at least 2 successors", ErrInvalidRefactor)
	}
	from, ok, err := r.State.Get(fromID)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, ErrNotFound
	}
	if from.SameAs != "" {
		return Record{}, fmt.Errorf("%w: cannot split merged record %s", ErrInvalidRefactor, fromID)
	}
	seen := make(map[ID]bool, len(into))
	for _, s := range into {
		if s == "" {
			return Record{}, fmt.Errorf("%w: empty successor id", ErrInvalidRefactor)
		}
		if s == fromID {
			return Record{}, fmt.Errorf("%w: cannot split %s into itself", ErrCycle, fromID)
		}
		if seen[s] {
			return Record{}, fmt.Errorf("%w: duplicate successor %s", ErrInvalidRefactor, s)
		}
		seen[s] = true
		if _, ok, err := r.State.Get(s); err != nil {
			return Record{}, err
		} else if !ok {
			return Record{}, ErrNotFound
		}
		if cyc, err := r.reachesLocked(s, fromID); err != nil {
			return Record{}, err
		} else if cyc {
			return Record{}, fmt.Errorf("%w: splitting %s into %s creates a cycle", ErrCycle, fromID, s)
		}
	}
	from.SplitInto = slices.Clone(into)
	if err := r.State.Put(from); err != nil {
		return Record{}, err
	}
	return from, nil
}

// Retire records a 410 Gone retirement for id (deleted with no successor).
// Subsequent resolutions still return the record with Resolution.Retired set
// to true so callers can surface or handle the tombstoned reference cleanly.
func (r *Resolver) Retire(id ID) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == "" {
		return Record{}, fmt.Errorf("%w: retire requires id", ErrInvalidRefactor)
	}
	rec, ok, err := r.State.Get(id)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, ErrNotFound
	}
	if rec, err = r.followRec(rec); err != nil {
		return Record{}, err
	}
	rec.Retired = true
	if err := r.State.Put(rec); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// Refresh asks the provider about id again: it upgrades a provisional
// record, records a rename or a transfer as an alias, and stores the
// snapshot. The id never changes; a provisional id that turns out to name
// something already held returns that record and keeps resolving to it.
func (r *Resolver) Refresh(ctx context.Context, id ID) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok, err := r.State.Get(id)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, ErrNotFound
	}
	if rec, err = r.followRec(rec); err != nil {
		return Record{}, err
	}
	if len(rec.SplitInto) > 0 || rec.Retired {
		return rec, nil
	}
	p, ok := r.Reg.Get(rec.Prefix)
	if !ok || rec.Kind == Routed {
		return rec, nil
	}
	snap, err := r.lookup(ctx, p, Ref{Key: rec.Key, Address: rec.Address, Hints: rec.Hints})
	if err != nil {
		return rec, err
	}
	return r.apply(rec, snap)
}

// ShortForm is how id is shown to a reader in context c. Within c.View it is
// sticky: the first form an id is shown with stays its short form, and a
// newcomer whose shortest form is taken gets the next longer one.
func (r *Resolver) ShortForm(id ID, c Context) (ShortForm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, err := r.follow(id)
	if err != nil {
		return "", err
	}
	if c.View != "" {
		if l, ok, err := r.State.ShortFormOf(c.View, rec.ID); err != nil || ok {
			return l, err
		}
	}
	var forms []ShortForm
	if p, ok := r.Reg.Get(rec.Prefix); ok {
		if lb, ok := p.(ShortFormer); ok {
			forms = lb.Forms(rec, c)
		}
	}
	if len(forms) == 0 {
		forms = []ShortForm{ShortForm(rec.Address)}
	}
	forms = append(forms, ShortForm("#"+string(rec.ID)))
	if c.View == "" {
		return forms[0], nil
	}
	for _, f := range forms {
		holder, ok, err := r.State.ShortFormHolder(c.View, f)
		if err != nil {
			return "", err
		}
		if ok && holder != rec.ID {
			continue
		}
		if err := r.State.ClaimShortForm(c.View, f, rec.ID); err != nil {
			if errors.Is(err, ErrShortFormHeld) {
				continue
			}
			return "", err
		}
		return f, nil
	}
	return "", fmt.Errorf("graphlinks: no short form free for %s in %s", rec.ID, c.View)
}

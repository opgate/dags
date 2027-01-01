package graphlinks

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// keyedToy is a pinned provider whose input "k:<key>" carries the key directly,
// so we can test Split resolution via HowKey as well as ID/prefix/address/alias/short.
type keyedToy struct{}

func (keyedToy) Prefix() string { return "k" }
func (keyedToy) Kind() Kind     { return Pinned }
func (keyedToy) Private() bool  { return false }
func (keyedToy) Parse(in string, _ Context) []Candidate {
	if len(in) > 2 && in[:2] == "k:" {
		return []Candidate{{Key: Key(in)}}
	}
	return nil
}
func (keyedToy) Lookup(_ context.Context, ref Ref) (Snapshot, error) {
	if ref.Key == "" {
		return Snapshot{}, ErrNotFound
	}
	return Snapshot{Key: ref.Key, Address: Address(ref.Key)}, nil
}

func TestRefactorMoveMergeSplitRetire(t *testing.T) {
	r, _ := newToy(t, map[Address]Key{
		"x:a":  "KA",
		"x:b":  "KB",
		"x:c":  "KC",
		"x:p":  "KP",
		"x:c1": "KC1",
		"x:c2": "KC2",
		"x:r":  "KR",
	})
	if err := r.Reg.Register(keyedToy{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	mustResolve := func(in string) ID {
		t.Helper()
		res, err := r.Resolve(ctx, in, Context{})
		if err != nil || res.Outcome != Resolved {
			t.Fatalf("resolve %q: %+v %v", in, res, err)
		}
		return res.Resolution.ID
	}

	idA := mustResolve("x:a")
	idB := mustResolve("x:b")
	idC := mustResolve("x:c")
	idP := mustResolve("x:p")
	idC1 := mustResolve("x:c1")
	idC2 := mustResolve("x:c2")
	idR := mustResolve("x:r")
	idK := mustResolve("k:parent")

	// 1. 301 Move
	moved, err := r.Move(idA, "x:a-moved")
	if err != nil || moved.Address != "x:a-moved" || !slices.Equal(moved.Aliases, []Address{"x:a"}) {
		t.Fatalf("Move: %+v %v", moved, err)
	}
	resOld, err := r.Resolve(ctx, "x:a", Context{})
	if err != nil || resOld.Outcome != Resolved || resOld.Resolution.ID != idA || resOld.Resolution.Address != "x:a-moved" || resOld.Resolution.How != HowAlias {
		t.Fatalf("old address after move: %+v %v", resOld, err)
	}
	resNew, err := r.Resolve(ctx, "x:a-moved", Context{})
	if err != nil || resNew.Outcome != Resolved || resNew.Resolution.ID != idA || resNew.Resolution.How != HowAddress {
		t.Fatalf("new address after move: %+v %v", resNew, err)
	}

	// 2. 301 Merge chain A -> B -> C
	if _, err := r.Merge(idA, idA); !errors.Is(err, ErrCycle) {
		t.Fatalf("self-merge err: %v", err)
	}
	mAB, err := r.Merge(idA, idB)
	if err != nil || mAB.SameAs != idB {
		t.Fatalf("Merge A->B: %+v %v", mAB, err)
	}
	mBC, err := r.Merge(idB, idC)
	if err != nil || mBC.SameAs != idC {
		t.Fatalf("Merge B->C: %+v %v", mBC, err)
	}
	if _, err := r.Merge(idC, idA); !errors.Is(err, ErrCycle) {
		t.Fatalf("cycle merge C->A err: %v", err)
	}
	for _, query := range []string{string(idA), string(idB), "x:a", "x:a-moved", "x:b"} {
		res, err := r.Resolve(ctx, query, Context{})
		if err != nil || res.Outcome != Resolved || res.Resolution.ID != idC || res.Resolution.Address != "x:c" {
			t.Fatalf("chain resolve %q: %+v %v", query, res, err)
		}
	}

	// 3. 300 Split: verify every resolution path fails loud with OutcomeSplit.
	if _, err := r.Move(idP, "x:p-moved"); err != nil {
		t.Fatal(err)
	}
	sf, err := r.ShortForm(idP, Context{View: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Split(idP, idC1); !errors.Is(err, ErrInvalidRefactor) {
		t.Fatalf("split with 1 successor err: %v", err)
	}
	if _, err := r.Split(idP, idP, idC1); !errors.Is(err, ErrCycle) {
		t.Fatalf("self-split err: %v", err)
	}
	if _, err := r.Split(idP, idC1, idC1); !errors.Is(err, ErrInvalidRefactor) {
		t.Fatalf("duplicate split err: %v", err)
	}
	sp, err := r.Split(idP, idC1, idC2)
	if err != nil || !slices.Equal(sp.SplitInto, []ID{idC1, idC2}) {
		t.Fatalf("Split P: %+v %v", sp, err)
	}
	// Cycle via split -> split and merge -> split
	if _, err := r.Split(idC1, idP, idR); !errors.Is(err, ErrCycle) {
		t.Fatalf("split cycle err: %v", err)
	}
	if _, err := r.Merge(idC1, idP); !errors.Is(err, ErrCycle) {
		t.Fatalf("merge-into-split-parent cycle err: %v", err)
	}

	// Verify Split fails loud via: ID, ID prefix, address, alias, short form
	splitQueries := []struct {
		name  string
		input string
		c     Context
	}{
		{"id", string(idP), Context{}},
		{"id-prefix", string(idP)[:len(idP)-1], Context{}},
		{"address", "x:p-moved", Context{}},
		{"alias", "x:p", Context{}},
		{"short", string(sf), Context{View: "v1"}},
	}
	for _, q := range splitQueries {
		res, err := r.Resolve(ctx, q.input, q.c)
		if err != nil {
			t.Fatalf("split query %s (%q): err %v", q.name, q.input, err)
		}
		if res.Outcome != OutcomeSplit || res.Resolution == nil || res.Resolution.ID != idP || res.Resolution.How != HowSplit || !slices.Equal(res.SplitInto, []ID{idC1, idC2}) {
			t.Fatalf("split query %s (%q): got %+v (res=%+v)", q.name, q.input, res, res.Resolution)
		}
	}

	// Verify Split fails loud via key as well.
	if _, err := r.Split(idK, idC1, idC2); err != nil {
		t.Fatal(err)
	}
	resKey, err := r.Resolve(ctx, "k:parent", Context{})
	if err != nil || resKey.Outcome != OutcomeSplit || resKey.Resolution == nil || resKey.Resolution.ID != idK || !slices.Equal(resKey.SplitInto, []ID{idC1, idC2}) {
		t.Fatalf("split by key: %+v %v", resKey, err)
	}

	// Verify cloneRecord protects SplitInto from mutation.
	gotRec, ok, err := r.State.Get(idP)
	if err != nil || !ok {
		t.Fatal(err)
	}
	gotRec.SplitInto[0] = "x-mutated"
	gotRec2, _, _ := r.State.Get(idP)
	if gotRec2.SplitInto[0] != idC1 {
		t.Fatalf("cloneRecord did not clone SplitInto: %v", gotRec2.SplitInto)
	}

	// 4. 410 Retire + Fingerprint
	recR, _, _ := r.State.Get(idR)
	recR.Fingerprint = "fp:abc123"
	if err := r.State.Put(recR); err != nil {
		t.Fatal(err)
	}
	retired, err := r.Retire(idR)
	if err != nil || !retired.Retired {
		t.Fatalf("Retire: %+v %v", retired, err)
	}
	resRet, err := r.Resolve(ctx, "x:r", Context{})
	if err != nil || resRet.Outcome != Resolved || !resRet.Resolution.Retired || resRet.Resolution.Fingerprint != "fp:abc123" {
		t.Fatalf("resolve retired: %+v %v", resRet, err)
	}

	// 5. Stored SameAs cycle guard (corrupted state) must return ErrCycle, never loop.
	if err := r.State.Put(Record{ID: "x-cyc001", Prefix: "x", Kind: Pinned, Address: "x:cyc1", SameAs: "x-cyc002"}); err != nil {
		t.Fatal(err)
	}
	if err := r.State.Put(Record{ID: "x-cyc002", Prefix: "x", Kind: Pinned, Address: "x:cyc2", SameAs: "x-cyc001"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(ctx, "x-cyc001", Context{}); !errors.Is(err, ErrCycle) {
		t.Fatalf("stored cycle err: %v, want ErrCycle", err)
	}
}

package graphlinks

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestAttributableLinks(t *testing.T) {
	ts := time.Unix(123, 0).UTC()
	a := LinkEvent{ID: "fray:one", By: "a", At: ts, From: "dec-12345678", To: "og-er34ej", Kind: EdgeDecides}
	b := a
	b.ID = "og:two"
	b.By = "b"
	c := a
	c.ID = "fray:again"
	w := LinkEvent{ID: "fray:undo", By: a.By, At: ts.Add(-time.Hour), Withdraws: a.ID}
	denied := w
	denied.ID = "og:denied"
	denied.Withdraws = b.ID
	same := a
	same.At = a.At.In(time.FixedZone("east", 3600))
	if got := ReplayLinks([]LinkEvent{a, same}, nil); !slices.Equal(got.Active, []LinkEvent{a}) {
		t.Fatal(got)
	}
	events := []LinkEvent{a, b, c, w, denied}
	want := LinkView{Active: []LinkEvent{c, b}, Withdrawn: map[string][]string{a.ID: {w.ID}}, Rejected: []string{denied.ID}}
	// Every delivery order, with duplicates, including withdrawals first.
	var visit func(int)
	visit = func(i int) {
		if i == len(events) {
			got := ReplayLinks(append(slices.Clone(events), a, w), nil)
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("%+v", got)
			}
			return
		}
		for j := i; j < len(events); j++ {
			events[i], events[j] = events[j], events[i]
			visit(i + 1)
			events[i], events[j] = events[j], events[i]
		}
	}
	visit(0)
	if got := ReplayLinks([]LinkEvent{w}, nil); !slices.Equal(got.Pending, []string{w.ID}) {
		t.Fatal(got)
	}
	got := ReplayLinks(events, func(undo, target LinkEvent) bool { return undo.ID == denied.ID && target.ID == b.ID })
	if !reflect.DeepEqual(got.Active, []LinkEvent{c, a}) || !slices.Equal(got.Rejected, []string{w.ID}) {
		t.Fatal(got)
	}
	encoded, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	var restored []LinkEvent
	if err = json.Unmarshal(encoded, &restored); err != nil || !reflect.DeepEqual(ReplayLinks(restored, nil), want) {
		t.Fatal(err, restored)
	}
}

func TestLinkConflictsAndInvalidWithdrawals(t *testing.T) {
	a := LinkEvent{ID: "a", By: "p", At: time.Unix(1, 0).UTC(), From: "msg-12345678", To: "dec-12345678", Kind: EdgeReferences}
	b := a
	b.Kind = EdgeDecides
	w := LinkEvent{ID: "w", By: a.By, At: a.At, Withdraws: a.ID}
	bad := w
	bad.ID = "bad"
	bad.Kind = EdgeDecides
	undo := w
	undo.ID = "undo"
	undo.Withdraws = w.ID
	for _, rows := range [][]LinkEvent{{a, b, a, w, bad, undo}, {undo, bad, w, b, a, b}} {
		got := ReplayLinks(rows, func(LinkEvent, LinkEvent) bool { t.Fatal("invalid target reached authorization"); return true })
		if !slices.Equal(got.Conflicts, []string{"a"}) || !slices.Equal(got.Rejected, []string{"bad", "undo", "w"}) || len(got.Active)+len(got.Withdrawn) != 0 {
			t.Fatal(got)
		}
	}
	// Even a malformed conflicting envelope leaves its ID in dispute.
	for _, badID := range []string{a.ID, w.ID} {
		dispute := ReplayLinks([]LinkEvent{a, w, {ID: badID}}, nil)
		if !slices.Equal(dispute.Conflicts, []string{badID}) || len(dispute.Withdrawn) != 0 {
			t.Fatal(dispute)
		}
	}
	// An equivocated withdrawal cannot suppress a valid assertion.
	other := w
	other.By = "q"
	got := ReplayLinks([]LinkEvent{a, w, other}, nil)
	if !slices.Equal(got.Conflicts, []string{"w"}) || !slices.Equal(got.Active, []LinkEvent{a}) {
		t.Fatal(got)
	}
}

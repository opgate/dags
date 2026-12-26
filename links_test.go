package graphlinks

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPointersJSONLSortingAndRoundTrip(t *testing.T) {
	t1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	input := []PointerRecord{
		{Op: PointerRetire, ID: "code-zzzzzz", By: "adam", At: t2},
		{Op: PointerSplit, ID: "code-bbbbbb", SplitInto: []ID{"code-cccccc", "code-dddddd"}, At: t2},
		{Op: PointerMove, ID: "code-aaaaaa", FromAddress: "code:r:old.go", ToAddress: "code:r:new.go", At: t2},
		{Op: PointerPin, ID: "code-aaaaaa", Prefix: "code", Key: "code:r:old.go", Address: "code:r:old.go", Fingerprint: "sha256:1", At: t1},
		{Op: PointerMerge, ID: "code-eeeeee", Into: "code-aaaaaa", At: t2},
	}

	raw, err := MarshalPointersJSONL(input)
	if err != nil {
		t.Fatalf("MarshalPointersJSONL: %v", err)
	}

	// Marshaling a reversed copy must yield byte-identical output.
	rev := make([]PointerRecord, len(input))
	for i := range input {
		rev[i] = input[len(input)-1-i]
	}
	raw2, err := MarshalPointersJSONL(rev)
	if err != nil {
		t.Fatalf("MarshalPointersJSONL reversed: %v", err)
	}
	if string(raw) != string(raw2) {
		t.Fatalf("non-deterministic JSONL:\n%s\n---\n%s", raw, raw2)
	}

	back, err := UnmarshalPointersJSONL(raw)
	if err != nil {
		t.Fatalf("UnmarshalPointersJSONL: %v", err)
	}
	if len(back) != len(input) {
		t.Fatalf("len %d, want %d", len(back), len(input))
	}
	// Verify grouping by ID and lifecycle order: aaaaaa(pin), aaaaaa(move), bbbbbb(split), eeeeee(merge), zzzzzz(retire).
	wantOrder := []struct {
		id ID
		op PointerOp
	}{
		{"code-aaaaaa", PointerPin},
		{"code-aaaaaa", PointerMove},
		{"code-bbbbbb", PointerSplit},
		{"code-eeeeee", PointerMerge},
		{"code-zzzzzz", PointerRetire},
	}
	for i, w := range wantOrder {
		if back[i].ID != w.id || back[i].Op != w.op {
			t.Errorf("pos %d: got (%s, %s), want (%s, %s)", i, back[i].ID, back[i].Op, w.id, w.op)
		}
	}

	// Verify Link SortKey and EdgeKind constants.
	l := Link{From: "og-aaaaaa", To: "code-bbbbbb", Kind: EdgeDecides, By: "adam", At: t1}
	if l.Kind != "decides" || EdgeDocuments != "documents" || EdgeAppliesTo != "applies_to" || EdgeRestsOn != "rests_on" || EdgeExtends != "extends" || EdgeReferences != "references" {
		t.Fatal("edge kind constants mismatch")
	}
	if l.SortKey() == "" {
		t.Fatal("empty link sort key")
	}
	if !reflect.DeepEqual(back[2].SplitInto, []ID{"code-cccccc", "code-dddddd"}) {
		t.Fatalf("split_into mismatch: %v", back[2].SplitInto)
	}
}

func TestPointerRecordValidation(t *testing.T) {
	bad := []struct {
		rec PointerRecord
		err error
	}{
		{PointerRecord{Op: PointerPin, Address: "code:r:a.go"}, ErrInvalidRefactor},
		{PointerRecord{Op: PointerPin, ID: "code-aaaaaa"}, ErrInvalidRefactor},
		{PointerRecord{Op: PointerMove, ID: "code-aaaaaa"}, ErrInvalidRefactor},
		{PointerRecord{Op: PointerMerge, ID: "code-aaaaaa"}, ErrInvalidRefactor},
		{PointerRecord{Op: PointerMerge, ID: "code-aaaaaa", Into: "code-aaaaaa"}, ErrCycle},
		{PointerRecord{Op: PointerSplit, ID: "code-aaaaaa", SplitInto: []ID{"code-bbbbbb"}}, ErrInvalidRefactor},
		{PointerRecord{Op: PointerSplit, ID: "code-aaaaaa", SplitInto: []ID{"code-aaaaaa", "code-bbbbbb"}}, ErrCycle},
		{PointerRecord{Op: PointerSplit, ID: "code-aaaaaa", SplitInto: []ID{"code-bbbbbb", "code-bbbbbb"}}, ErrInvalidRefactor},
		{PointerRecord{Op: "bogus", ID: "code-aaaaaa"}, ErrInvalidRefactor},
	}
	for i, tc := range bad {
		err := tc.rec.Validate()
		if !errors.Is(err, tc.err) {
			t.Errorf("case %d (%+v): got err %v, want %v", i, tc.rec, err, tc.err)
		}
	}
}

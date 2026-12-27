package graphlinks_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	gl "github.com/opgate/graphlinks"
)

func TestAssertionVectors(t *testing.T) {
	type projection struct {
		Active, Pending, Rejected, Conflicts []string
		Withdrawn                            map[string][]string
	}
	var cases []struct {
		Name   string
		Events []gl.LinkEvent
		Expect projection
	}
	f, err := os.Open("testdata/assertions.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cases); err != nil || len(cases) == 0 {
		t.Fatalf("assertion vectors: %v", err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				input := slices.Clone(c.Events)
				if reverse {
					slices.Reverse(input)
				}
				// At-least-once delivery, with all original envelopes retained.
				view := gl.ReplayLinks(append(input, c.Events...), nil)
				got := projection{Active: []string{}, Withdrawn: view.Withdrawn,
					Pending: append([]string{}, view.Pending...), Rejected: append([]string{}, view.Rejected...),
					Conflicts: append([]string{}, view.Conflicts...)}
				for _, e := range view.Active {
					got.Active = append(got.Active, e.ID)
				}
				if !reflect.DeepEqual(got, c.Expect) {
					t.Fatalf("reverse=%v: got %+v, want %+v", reverse, got, c.Expect)
				}
			}
		})
	}
}

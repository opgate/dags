package graphlinks

import (
	"context"
	"reflect"
	"testing"
)

// A resolution over an Overlay answers what the same resolution over the
// base answers, mints and claims included, and leaves the base untouched:
// running it twice over fresh overlays gives the same answer both times,
// and the base still has nothing.
func TestOverlayResolvesLikeTheBaseAndWritesNothing(t *testing.T) {
	r, p := newToy(t, map[Address]Key{"x:a": "K1"})
	p.down = true
	base := r.State.(*MemState)
	if err := base.ClaimShortForm("v", "x:held", "x-other"); err != nil {
		t.Fatal(err)
	}
	c := Context{View: "v"}
	inputs := []string{"x:a", "x:b", "x:a"}
	dry := func() ([]Result, []ShortForm) {
		o := NewOverlay(base)
		d := &Resolver{Reg: r.Reg, State: o}
		var res []Result
		var shorts []ShortForm
		for _, in := range inputs {
			out, err := d.Resolve(WithOffline(context.Background()), in, c)
			if err != nil {
				t.Fatal(err)
			}
			res = append(res, out)
			l, err := d.ShortForm(out.Resolution.ID, c)
			if err != nil {
				t.Fatal(err)
			}
			shorts = append(shorts, l)
		}
		return res, shorts
	}
	r1, l1 := dry()
	r2, l2 := dry()
	if !reflect.DeepEqual(r1, r2) || !reflect.DeepEqual(l1, l2) {
		t.Fatalf("two dry runs differ:\n%+v %v\n%+v %v", r1, l1, r2, l2)
	}
	if !r1[0].Resolution.Minted || r1[0].Resolution.How != HowProvisional {
		t.Fatalf("first dry resolution = %+v", r1[0].Resolution)
	}
	// Within one run the overlay remembers what it wrote: the repeat reads
	// the short form its first resolution claimed.
	if r1[2].Resolution.How != HowShort || r1[2].Resolution.ID != r1[0].Resolution.ID {
		t.Fatalf("repeat in one run = %+v", r1[2].Resolution)
	}
	if ids, _ := base.ByIDPrefix("x-"); len(ids) != 0 {
		t.Fatalf("the base gained records %+v", ids)
	}
	if _, ok, _ := base.ShortFormOf("v", r1[0].Resolution.ID); ok {
		t.Fatal("the base gained a short form")
	}
	// The real run over the base answers exactly what the dry one did.
	for i, in := range inputs {
		out, err := r.Resolve(WithOffline(context.Background()), in, c)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(out, r1[i]) {
			t.Fatalf("%s: base %+v, overlay %+v", in, out.Resolution, r1[i].Resolution)
		}
		if l, _ := r.ShortForm(out.Resolution.ID, c); l != l1[i] {
			t.Fatalf("%s: base short form %q, overlay %q", in, l, l1[i])
		}
	}
}

func TestOverlayBindingsAndRewrites(t *testing.T) {
	base := NewMemState()
	base.Bind("s", "x", []string{"a"})
	base.Bind("s", "y", []string{"b"})
	base.Put(Record{ID: "x-aaaaaa", Prefix: "x", Key: "K", Address: "x:old"})
	o := NewOverlay(base)
	o.Bind("s", "x", nil)
	o.Bind("s", "z", []string{"c"})
	got, _ := o.Bindings("s")
	if want := map[string][]string{"y": {"b"}, "z": {"c"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %v", got)
	}
	o.Put(Record{ID: "x-aaaaaa", Prefix: "x", Key: "K2", Address: "x:new", Aliases: []Address{"x:old"}})
	if _, ok, _ := o.ByKey("x", "K"); ok {
		t.Fatal("a key the overlay rewrote away still finds the record")
	}
	if r, ok, _ := o.ByKey("x", "K2"); !ok || r.Address != "x:new" {
		t.Fatalf("ByKey K2 = %+v %v", r, ok)
	}
	if rs, _ := o.ByAddress("x:old"); len(rs) != 1 || rs[0].Address != "x:new" {
		t.Fatalf("ByAddress old = %+v", rs)
	}
	if b, _ := base.Bindings("s"); len(b) != 2 {
		t.Fatalf("the base's bindings changed: %v", b)
	}
	if r, _, _ := base.Get("x-aaaaaa"); r.Key != "K" {
		t.Fatalf("the base's record changed: %+v", r)
	}
}

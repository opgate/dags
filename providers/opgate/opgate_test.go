package opgate

import (
	"context"
	"errors"
	"testing"

	"github.com/opgate/graphlinks"
)

func TestParseAndNormalization(t *testing.T) {
	p := &Provider{}
	cases := []struct {
		in    string
		want  graphlinks.Address
		wantN int
	}{
		{"og:mkkhb7ur", "og:mkkhb7ur", 1},
		{"OG:MKKHB7UR", "og:mkkhb7ur", 1},
		{"og:dec-mkkhb7ur", "og:mkkhb7ur", 1},
		{"dec-mkkhb7ur", "", 0},
		{"#dec-mkkhb7ur", "", 0},
		{"og-mkkhb7ur", "og:mkkhb7ur", 1},
		{"#og-mkkhb7ur", "og:mkkhb7ur", 1},
		// The kind is not part of the name, and opgate issues no such handles.
		{"og:prop-gir8sf2y", "", 0},
		{"og-er34ej", "", 0},
		// Bare 8-char words without og: must not match.
		{"mkkhb7ur", "", 0},
		{"password", "", 0},
		{"og:short", "", 0},
		{"og:dec-short", "", 0},
		{"og:bad_handle", "", 0},
	}
	for _, tc := range cases {
		got := p.Parse(tc.in, graphlinks.Context{})
		if len(got) != tc.wantN {
			t.Errorf("%q: got %d candidates (%+v), want %d", tc.in, len(got), got, tc.wantN)
			continue
		}
		if tc.wantN == 1 {
			if got[0].Address != tc.want || got[0].Key != Key(tc.want) {
				t.Errorf("%q: got %+v, want addr=%q", tc.in, got[0], tc.want)
			}
			h, ok := Split(got[0].Address)
			if !ok {
				t.Errorf("Split(%q) failed", got[0].Address)
			}
			rebuilt, ok := AddressOf(h)
			if !ok || rebuilt != got[0].Address {
				t.Errorf("roundtrip %q -> %q", got[0].Address, rebuilt)
			}
		}
	}
}

func TestResolveEquivalentForms(t *testing.T) {
	reg := graphlinks.NewRegistry()
	p := &Provider{}
	if err := reg.Register(p); err != nil {
		t.Fatal(err)
	}
	r := &graphlinks.Resolver{Reg: reg, State: graphlinks.NewMemState()}
	ctx := context.Background()

	res1, err := r.Resolve(ctx, "og:mkkhb7ur", graphlinks.Context{})
	if err != nil || res1.Outcome != graphlinks.Resolved || !res1.Resolution.Minted || res1.Resolution.Address != "og:mkkhb7ur" {
		t.Fatalf("first resolve: %+v %v", res1, err)
	}
	const wantID = graphlinks.ID("og-mkkhb7ur")
	if res1.Resolution.ID != wantID {
		t.Fatalf("id %s, want %s", res1.Resolution.ID, wantID)
	}

	for _, alt := range []string{"OG:MKKHB7UR", "og:dec-mkkhb7ur", "og-mkkhb7ur", "#og-mkkhb7ur"} {
		res, err := r.Resolve(ctx, alt, graphlinks.Context{})
		if err != nil || res.Outcome != graphlinks.Resolved || res.Resolution.ID != wantID || res.Resolution.Minted {
			t.Fatalf("%q: got %+v %v", alt, res, err)
		}
	}

	// Display claims a sticky shortcut. It must not take Fray's decision
	// spelling even when Opgate is the only registered provider.
	view := graphlinks.Context{View: "review"}
	for _, input := range []string{"og:mkkhb7ur", "og:gir8sf2y"} {
		res, err := r.Resolve(ctx, input, view)
		if err != nil || res.Outcome != graphlinks.Resolved {
			t.Fatalf("%s: %+v %v", input, res, err)
		}
		form, err := r.ShortForm(res.Resolution.ID, view)
		if err != nil || string(form) != input {
			t.Errorf("%s displayed as %q: %v", input, form, err)
		}
	}
	for _, input := range []string{"dec-mkkhb7ur", "#dec-mkkhb7ur", "prop-gir8sf2y"} {
		res, err := r.Resolve(ctx, input, view)
		if err != nil || res.Outcome != graphlinks.Unknown {
			t.Errorf("%q should stay unclaimed: %+v %v", input, res, err)
		}
	}

	if _, err := p.Lookup(ctx, graphlinks.Ref{Address: "og:bad"}); !errors.Is(err, graphlinks.ErrNotFound) {
		t.Fatalf("invalid lookup err: %v", err)
	}
}

// A private object's id must not show its handle, and an opaque id this store
// does not hold must not be taken for one.
func TestPrivateIDsAreOpaque(t *testing.T) {
	reg := graphlinks.NewRegistry()
	if err := reg.Register(&Provider{PrivateSource: true}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r := &graphlinks.Resolver{Reg: reg, State: graphlinks.NewMemState(), ChannelKey: []byte("k")}
	res, err := r.Resolve(ctx, "og:mkkhb7ur", graphlinks.Context{})
	want := graphlinks.Mint(Prefix, graphlinks.KeyInput("og:mkkhb7ur"), []byte("k"), graphlinks.MinIDLen)
	if err != nil || res.Outcome != graphlinks.Resolved || res.Resolution.ID != want {
		t.Fatalf("got %+v %v, want id %s", res, err, want)
	}
	if res, err := r.Resolve(ctx, "og-gir8sf2y", graphlinks.Context{}); err != nil || res.Outcome != graphlinks.Unknown {
		t.Fatalf("unheld opaque id: %+v %v", res, err)
	}
	r = &graphlinks.Resolver{Reg: reg, State: graphlinks.NewMemState()}
	if _, err := r.Resolve(ctx, "og:mkkhb7ur", graphlinks.Context{}); !errors.Is(err, graphlinks.ErrNoChannelKey) {
		t.Fatalf("without a channel key: %v", err)
	}
}

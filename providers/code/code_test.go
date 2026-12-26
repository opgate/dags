package code

import (
	"context"
	"errors"
	"testing"

	"github.com/opgate/graphlinks"
)

func TestParseAndSplit(t *testing.T) {
	p := &Provider{}
	bound := graphlinks.Context{Scopes: []graphlinks.Scope{{Name: "ws", Bindings: map[string][]string{Prefix: {"opgate/opgate"}}}}}

	cases := []struct {
		in      string
		c       graphlinks.Context
		want    graphlinks.Address
		wantVia string
		wantN   int
	}{
		{"code:Opgate/Opgate:api/Auth.go:{Server.Validate}", graphlinks.Context{}, "code:opgate/opgate:api/Auth.go:{Server.Validate}", "", 1},
		{"code:opgate/opgate:api/auth.go", graphlinks.Context{}, "code:opgate/opgate:api/auth.go", "", 1},
		{"CODE:opgate:./pkg/a.go:{Foo}", graphlinks.Context{}, "code:opgate:pkg/a.go:{Foo}", "", 1},
		{"code:api/auth.go:{Validate}", bound, "code:opgate/opgate:api/auth.go:{Validate}", "code=opgate/opgate@ws", 1},
		{"code:api/auth.go", bound, "code:opgate/opgate:api/auth.go", "code=opgate/opgate@ws", 1},
		{"code:api/auth.go", graphlinks.Context{}, "", "", 0},
		{"code:opgate/opgate:../escape.go", graphlinks.Context{}, "", "", 0},
		{"code:opgate/opgate:api/auth.go:{}", graphlinks.Context{}, "", "", 0},
		{"code:opgate/opgate:api/auth.go:{bad symbol}", graphlinks.Context{}, "", "", 0},
		{"doc:opgate/opgate:README.md", graphlinks.Context{}, "", "", 0},
	}
	for _, tc := range cases {
		got := p.Parse(tc.in, tc.c)
		if len(got) != tc.wantN {
			t.Errorf("%q: got %d candidates (%+v), want %d", tc.in, len(got), got, tc.wantN)
			continue
		}
		if tc.wantN == 1 {
			if got[0].Address != tc.want || got[0].Key != Key(tc.want) || got[0].Via != tc.wantVia {
				t.Errorf("%q: got %+v, want addr=%q via=%q", tc.in, got[0], tc.want, tc.wantVia)
			}
			repo, fp, sym, ok := Split(got[0].Address)
			if !ok {
				t.Errorf("Split(%q) failed", got[0].Address)
			}
			rebuilt, ok := AddressOf(repo, fp, sym)
			if !ok || rebuilt != got[0].Address {
				t.Errorf("roundtrip %q -> (%q,%q,%q) -> %q", got[0].Address, repo, fp, sym, rebuilt)
			}
		}
	}
}

func TestLookupAndResolve(t *testing.T) {
	reg := graphlinks.NewRegistry()
	p := &Provider{}
	if err := reg.Register(p); err != nil {
		t.Fatal(err)
	}
	r := &graphlinks.Resolver{Reg: reg, State: graphlinks.NewMemState()}
	ctx := context.Background()

	res, err := r.Resolve(ctx, "code:opgate/opgate:api/auth.go:{Auth.Validate}", graphlinks.Context{})
	if err != nil || res.Outcome != graphlinks.Resolved || !res.Resolution.Minted || res.Resolution.How != graphlinks.HowLookup {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	wantID := graphlinks.Mint(Prefix, graphlinks.KeyInput("code:opgate/opgate:api/auth.go:{Auth.Validate}"), nil, graphlinks.MinIDLen)
	if res.Resolution.ID != wantID {
		t.Fatalf("id %s, want %s", res.Resolution.ID, wantID)
	}

	// Offline resolution produces the exact same non-provisional deterministic ID.
	r2 := &graphlinks.Resolver{Reg: reg, State: graphlinks.NewMemState(), Offline: true}
	res2, err := r2.Resolve(ctx, "code:opgate/opgate:api/auth.go:{Auth.Validate}", graphlinks.Context{})
	if err != nil || res2.Outcome != graphlinks.Resolved || res2.Resolution.ID != wantID || res2.Resolution.Provisional {
		t.Fatalf("offline resolve: %+v %v", res2, err)
	}

	if _, err := p.Lookup(ctx, graphlinks.Ref{Address: "code:bad"}); !errors.Is(err, graphlinks.ErrNotFound) {
		t.Fatalf("invalid lookup err: %v", err)
	}
}

func TestForms(t *testing.T) {
	p := &Provider{}
	rec := graphlinks.Record{Address: "code:opgate/opgate:api/auth.go:{Validate}"}
	bound := graphlinks.Context{Scopes: []graphlinks.Scope{{Name: "ws", Bindings: map[string][]string{Prefix: {"opgate/opgate"}}}}}
	got := p.Forms(rec, bound)
	if len(got) != 2 || got[0] != "code:api/auth.go:{Validate}" || got[1] != "code:opgate/opgate:api/auth.go:{Validate}" {
		t.Fatalf("forms: %v", got)
	}
}

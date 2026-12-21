package code

import (
	"context"
	"errors"
	"testing"

	"github.com/opgate/dags"
)

func TestParseAndSplit(t *testing.T) {
	p := &Provider{}
	bound := dags.Context{Scopes: []dags.Scope{{Name: "ws", Bindings: map[string][]string{Prefix: {"opgate/opgate"}}}}}

	cases := []struct {
		in      string
		c       dags.Context
		want    dags.Address
		wantVia string
		wantN   int
	}{
		{"code:Opgate/Opgate:api/Auth.go:{Server.Validate}", dags.Context{}, "code:opgate/opgate:api/Auth.go:{Server.Validate}", "", 1},
		{"code:opgate/opgate:api/auth.go", dags.Context{}, "code:opgate/opgate:api/auth.go", "", 1},
		{"CODE:opgate:./pkg/a.go:{Foo}", dags.Context{}, "code:opgate:pkg/a.go:{Foo}", "", 1},
		{"code:api/auth.go:{Validate}", bound, "code:opgate/opgate:api/auth.go:{Validate}", "code=opgate/opgate@ws", 1},
		{"code:api/auth.go", bound, "code:opgate/opgate:api/auth.go", "code=opgate/opgate@ws", 1},
		{"code:api/auth.go", dags.Context{}, "", "", 0},
		{"code:opgate/opgate:../escape.go", dags.Context{}, "", "", 0},
		{"code:opgate/opgate:api/auth.go:{}", dags.Context{}, "", "", 0},
		{"code:opgate/opgate:api/auth.go:{bad symbol}", dags.Context{}, "", "", 0},
		{"doc:opgate/opgate:README.md", dags.Context{}, "", "", 0},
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
	reg := dags.NewRegistry()
	p := &Provider{}
	if err := reg.Register(p); err != nil {
		t.Fatal(err)
	}
	r := &dags.Resolver{Reg: reg, State: dags.NewMemState()}
	ctx := context.Background()

	res, err := r.Resolve(ctx, "code:opgate/opgate:api/auth.go:{Auth.Validate}", dags.Context{})
	if err != nil || res.Outcome != dags.Resolved || !res.Resolution.Minted || res.Resolution.How != dags.HowLookup {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	wantID := dags.Mint(Prefix, dags.KeyInput("code:opgate/opgate:api/auth.go:{Auth.Validate}"), nil, dags.MinIDLen)
	if res.Resolution.ID != wantID {
		t.Fatalf("id %s, want %s", res.Resolution.ID, wantID)
	}

	// Offline resolution produces the exact same non-provisional deterministic ID.
	r2 := &dags.Resolver{Reg: reg, State: dags.NewMemState(), Offline: true}
	res2, err := r2.Resolve(ctx, "code:opgate/opgate:api/auth.go:{Auth.Validate}", dags.Context{})
	if err != nil || res2.Outcome != dags.Resolved || res2.Resolution.ID != wantID || res2.Resolution.Provisional {
		t.Fatalf("offline resolve: %+v %v", res2, err)
	}

	if _, err := p.Lookup(ctx, dags.Ref{Address: "code:bad"}); !errors.Is(err, dags.ErrNotFound) {
		t.Fatalf("invalid lookup err: %v", err)
	}
}

func TestForms(t *testing.T) {
	p := &Provider{}
	rec := dags.Record{Address: "code:opgate/opgate:api/auth.go:{Validate}"}
	bound := dags.Context{Scopes: []dags.Scope{{Name: "ws", Bindings: map[string][]string{Prefix: {"opgate/opgate"}}}}}
	got := p.Forms(rec, bound)
	if len(got) != 2 || got[0] != "code:api/auth.go:{Validate}" || got[1] != "code:opgate/opgate:api/auth.go:{Validate}" {
		t.Fatalf("forms: %v", got)
	}
}

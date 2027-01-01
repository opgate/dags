package doc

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
		{"doc:Opgate/Opgate:docs/GRAPHLINKS.md:#Layer 1 > Ids", graphlinks.Context{}, "doc:opgate/opgate:docs/GRAPHLINKS.md:#Layer 1>Ids", "", 1},
		{"doc:opgate/opgate:docs/GRAPHLINKS.md#Architecture>Auth", graphlinks.Context{}, "doc:opgate/opgate:docs/GRAPHLINKS.md:#Architecture>Auth", "", 1},
		{"doc:opgate/opgate:README.md", graphlinks.Context{}, "doc:opgate/opgate:README.md", "", 1},
		{"doc:docs/GRAPHLINKS.md:#Layer 1>Ids", bound, "doc:opgate/opgate:docs/GRAPHLINKS.md:#Layer 1>Ids", "doc=opgate/opgate@ws", 1},
		{"doc:README.md", bound, "doc:opgate/opgate:README.md", "doc=opgate/opgate@ws", 1},
		{"doc:README.md", graphlinks.Context{}, "", "", 0},
		{"doc:opgate/opgate:docs/GRAPHLINKS.md:#", graphlinks.Context{}, "", "", 0},
		{"doc:opgate/opgate:docs/GRAPHLINKS.md:#H1>>H2", graphlinks.Context{}, "", "", 0},
		{"doc:opgate/opgate:../secret.md", graphlinks.Context{}, "", "", 0},
		{"code:opgate/opgate:README.md", graphlinks.Context{}, "", "", 0},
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
			repo, fp, headings, ok := Split(got[0].Address)
			if !ok {
				t.Errorf("Split(%q) failed", got[0].Address)
			}
			rebuilt, ok := AddressOf(repo, fp, headings...)
			if !ok || rebuilt != got[0].Address {
				t.Errorf("roundtrip %q -> %q", got[0].Address, rebuilt)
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

	res, err := r.Resolve(ctx, "doc:opgate/opgate:docs/GRAPHLINKS.md:#Layer 1>Ids", graphlinks.Context{})
	if err != nil || res.Outcome != graphlinks.Resolved || !res.Resolution.Minted {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	wantID := graphlinks.Mint(Prefix, graphlinks.KeyInput("doc:opgate/opgate:docs/GRAPHLINKS.md:#Layer 1>Ids"), nil, graphlinks.MinIDLen)
	if res.Resolution.ID != wantID {
		t.Fatalf("id %s, want %s", res.Resolution.ID, wantID)
	}

	if _, err := p.Lookup(ctx, graphlinks.Ref{Address: "doc:invalid"}); !errors.Is(err, graphlinks.ErrNotFound) {
		t.Fatalf("invalid lookup err: %v", err)
	}
}

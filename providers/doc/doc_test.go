package doc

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
		{"doc:Opgate/Opgate:docs/DAGS.md:#Layer 1 > Ids", dags.Context{}, "doc:opgate/opgate:docs/DAGS.md:#Layer 1>Ids", "", 1},
		{"doc:opgate/opgate:docs/DAGS.md#Architecture>Auth", dags.Context{}, "doc:opgate/opgate:docs/DAGS.md:#Architecture>Auth", "", 1},
		{"doc:opgate/opgate:README.md", dags.Context{}, "doc:opgate/opgate:README.md", "", 1},
		{"doc:docs/DAGS.md:#Layer 1>Ids", bound, "doc:opgate/opgate:docs/DAGS.md:#Layer 1>Ids", "doc=opgate/opgate@ws", 1},
		{"doc:README.md", bound, "doc:opgate/opgate:README.md", "doc=opgate/opgate@ws", 1},
		{"doc:README.md", dags.Context{}, "", "", 0},
		{"doc:opgate/opgate:docs/DAGS.md:#", dags.Context{}, "", "", 0},
		{"doc:opgate/opgate:docs/DAGS.md:#H1>>H2", dags.Context{}, "", "", 0},
		{"doc:opgate/opgate:../secret.md", dags.Context{}, "", "", 0},
		{"code:opgate/opgate:README.md", dags.Context{}, "", "", 0},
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
	reg := dags.NewRegistry()
	p := &Provider{}
	if err := reg.Register(p); err != nil {
		t.Fatal(err)
	}
	r := &dags.Resolver{Reg: reg, State: dags.NewMemState()}
	ctx := context.Background()

	res, err := r.Resolve(ctx, "doc:opgate/opgate:docs/DAGS.md:#Layer 1>Ids", dags.Context{})
	if err != nil || res.Outcome != dags.Resolved || !res.Resolution.Minted {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	wantID := dags.Mint(Prefix, dags.KeyInput("doc:opgate/opgate:docs/DAGS.md:#Layer 1>Ids"), nil, dags.MinIDLen)
	if res.Resolution.ID != wantID {
		t.Fatalf("id %s, want %s", res.Resolution.ID, wantID)
	}

	if _, err := p.Lookup(ctx, dags.Ref{Address: "doc:invalid"}); !errors.Is(err, dags.ErrNotFound) {
		t.Fatalf("invalid lookup err: %v", err)
	}
}

package skill

import (
	"context"
	"errors"
	"testing"

	"github.com/opgate/graphlinks"
)

func TestParseAndValidation(t *testing.T) {
	p := &Provider{}
	bound := graphlinks.Context{Scopes: []graphlinks.Scope{{Name: "ws", Bindings: map[string][]string{Prefix: {"opgate/opgate"}}}}}

	cases := []struct {
		in      string
		c       graphlinks.Context
		want    graphlinks.Address
		wantVia string
		wantN   int
	}{
		{"skill:opgate:og-checkpoint", graphlinks.Context{}, "skill:opgate:og-checkpoint", "", 1},
		{"skill:Opgate/Opgate:opgate-api", graphlinks.Context{}, "skill:opgate/opgate:opgate-api", "", 1},
		{"skill:og-checkpoint", bound, "skill:opgate/opgate:og-checkpoint", "skill=opgate/opgate@ws", 1},
		{"skill:og-checkpoint", graphlinks.Context{}, "", "", 0},
		// Invalid skill names must be rejected (uppercase, underscore, leading/trailing hyphen).
		{"skill:opgate:MySkill", graphlinks.Context{}, "", "", 0},
		{"skill:opgate:my_skill", graphlinks.Context{}, "", "", 0},
		{"skill:opgate:-leading", graphlinks.Context{}, "", "", 0},
		{"skill:opgate:trailing-", graphlinks.Context{}, "", "", 0},
		{"skill:opgate:", graphlinks.Context{}, "", "", 0},
		{"skill::og-checkpoint", graphlinks.Context{}, "", "", 0},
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
			sc, name, ok := Split(got[0].Address)
			if !ok {
				t.Errorf("Split(%q) failed", got[0].Address)
			}
			rebuilt, ok := AddressOf(sc, name)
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

	res, err := r.Resolve(ctx, "skill:opgate:og-checkpoint", graphlinks.Context{})
	if err != nil || res.Outcome != graphlinks.Resolved || !res.Resolution.Minted {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	wantID := graphlinks.Mint(Prefix, graphlinks.KeyInput("skill:opgate:og-checkpoint"), nil, graphlinks.MinIDLen)
	if res.Resolution.ID != wantID {
		t.Fatalf("id %s, want %s", res.Resolution.ID, wantID)
	}

	if _, err := p.Lookup(ctx, graphlinks.Ref{Address: "skill:opgate:Bad_Name"}); !errors.Is(err, graphlinks.ErrNotFound) {
		t.Fatalf("invalid lookup err: %v", err)
	}
}

package opgate

import (
	"context"
	"errors"
	"testing"

	"github.com/opgate/dags"
)

func TestParseAndNormalization(t *testing.T) {
	p := &Provider{}
	cases := []struct {
		in    string
		want  dags.Address
		wantN int
	}{
		{"og:mkkhb7ur", "og:dec-mkkhb7ur", 1},
		{"OG:MKKHB7UR", "og:dec-mkkhb7ur", 1},
		{"og:dec-mkkhb7ur", "og:dec-mkkhb7ur", 1},
		{"dec-mkkhb7ur", "og:dec-mkkhb7ur", 1},
		{"#dec-mkkhb7ur", "og:dec-mkkhb7ur", 1},
		{"og:prop-gir8sf2y", "og:prop-gir8sf2y", 1},
		// Bare 8-char words without og: or dec- must not match.
		{"mkkhb7ur", "", 0},
		{"password", "", 0},
		{"og:short", "", 0},
		{"og:dec-short", "", 0},
		{"og:bad_handle", "", 0},
	}
	for _, tc := range cases {
		got := p.Parse(tc.in, dags.Context{})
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
	reg := dags.NewRegistry()
	p := &Provider{}
	if err := reg.Register(p); err != nil {
		t.Fatal(err)
	}
	r := &dags.Resolver{Reg: reg, State: dags.NewMemState()}
	ctx := context.Background()

	res1, err := r.Resolve(ctx, "og:mkkhb7ur", dags.Context{})
	if err != nil || res1.Outcome != dags.Resolved || !res1.Resolution.Minted || res1.Resolution.Address != "og:dec-mkkhb7ur" {
		t.Fatalf("first resolve: %+v %v", res1, err)
	}
	wantID := dags.Mint(Prefix, dags.KeyInput("og:dec-mkkhb7ur"), nil, dags.MinIDLen)
	if res1.Resolution.ID != wantID {
		t.Fatalf("id %s, want %s", res1.Resolution.ID, wantID)
	}

	for _, alt := range []string{"dec-mkkhb7ur", "#dec-mkkhb7ur", "og:dec-mkkhb7ur"} {
		res, err := r.Resolve(ctx, alt, dags.Context{})
		if err != nil || res.Outcome != dags.Resolved || res.Resolution.ID != wantID || res.Resolution.Minted || res.Resolution.How != dags.HowAddress {
			t.Fatalf("%q: got %+v %v", alt, res, err)
		}
	}

	if _, err := p.Lookup(ctx, dags.Ref{Address: "og:bad"}); !errors.Is(err, dags.ErrNotFound) {
		t.Fatalf("invalid lookup err: %v", err)
	}
}

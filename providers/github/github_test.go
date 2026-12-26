package github

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/opgate/graphlinks"
)

func hint(id string) map[string]string { return map[string]string{HintNodeID: id} }

func TestKeysAndNodeIDs(t *testing.T) {
	if l, ok := LegacyNodeID("gh:issue:2370242149"); !ok || l != "MDU6SXNzdWUyMzcwMjQyMTQ5" {
		t.Fatalf("legacy issue id %q", l)
	}
	if l, ok := LegacyNodeID("gh:pr:1936417544"); !ok || l != "MDExOlB1bGxSZXF1ZXN0MTkzNjQxNzU0NA==" {
		t.Fatalf("legacy pull id %q", l)
	}
	for _, bad := range []string{"I_", "I_!!", "I_kw", "PR_kwDO", "MDQ6VXNlcjE="} {
		if k, ok := KeyOfNodeID(bad); ok {
			t.Errorf("%q read as key %s", bad, k)
		}
	}
}

func bound(repos ...string) graphlinks.Context {
	return graphlinks.Context{Scopes: []graphlinks.Scope{{Name: "ch", Bindings: map[string][]string{Prefix: repos}}}}
}

func TestParse(t *testing.T) {
	p := &Provider{}
	cases := []struct {
		in   string
		c    graphlinks.Context
		want []graphlinks.Candidate
	}{
		{"#gh-123", bound("Org/Project"), []graphlinks.Candidate{{Address: "gh:org/project#123", Via: "gh=Org/Project@ch"}}},
		{"gh-123", bound("org/a", "org/b"), []graphlinks.Candidate{{Address: "gh:org/a#123", Via: "gh=org/a@ch"}, {Address: "gh:org/b#123", Via: "gh=org/b@ch"}}},
		{"#gh-123", graphlinks.Context{}, nil},
		{"org/project#123", graphlinks.Context{}, []graphlinks.Candidate{{Address: "gh:org/project#123"}}},
		{"Org/Project#123", graphlinks.Context{}, []graphlinks.Candidate{{Address: "gh:org/project#123"}}},
		{"gh:org/project#123", graphlinks.Context{}, []graphlinks.Candidate{{Address: "gh:org/project#123"}}},
		{"https://github.com/org/project/issues/123", graphlinks.Context{}, []graphlinks.Candidate{{Address: "gh:org/project#123"}}},
		{"https://github.com/org/project/pull/123/files#diff", graphlinks.Context{}, []graphlinks.Candidate{{Address: "gh:org/project#123"}}},
		{"http://www.github.com/org/my.repo/issues/7?x=1", graphlinks.Context{}, []graphlinks.Candidate{{Address: "gh:org/my.repo#7"}}},
		{"I_kwDODKw3uc6NRwZl", graphlinks.Context{}, []graphlinks.Candidate{{Key: "gh:issue:2370242149", Via: "node_id", Hints: hint("I_kwDODKw3uc6NRwZl")}}},
		// The id cli/cli#9248 had in cli/oauth: another repository, the same issue.
		{"I_kwDOEwWq9s6NRwZl", graphlinks.Context{}, []graphlinks.Candidate{{Key: "gh:issue:2370242149", Via: "node_id", Hints: hint("I_kwDOEwWq9s6NRwZl")}}},
		{"PR_kwDODKw3uc5za2MI", graphlinks.Context{}, []graphlinks.Candidate{{Key: "gh:pr:1936417544", Via: "node_id", Hints: hint("PR_kwDODKw3uc5za2MI")}}},
		{"MDU6SXNzdWUyMzcwMjQyMTQ5", graphlinks.Context{}, []graphlinks.Candidate{{Key: "gh:issue:2370242149", Via: "legacy node_id", Hints: hint("MDU6SXNzdWUyMzcwMjQyMTQ5")}}},
		{"MDExOlB1bGxSZXF1ZXN0MzI0NDk1MDI3", graphlinks.Context{}, []graphlinks.Candidate{{Key: "gh:pr:324495027", Via: "legacy node_id", Hints: hint("MDExOlB1bGxSZXF1ZXN0MzI0NDk1MDI3")}}},
		{"gh:issue:2370242149", graphlinks.Context{}, []graphlinks.Candidate{{Key: "gh:issue:2370242149", Via: "key"}}},
		// A node id this reader cannot decode is still asked about, by hint.
		{"I_abcd", graphlinks.Context{}, []graphlinks.Candidate{{Via: "node_id", Hints: hint("I_abcd")}}},
		{"MDQ6VXNlcjE=", graphlinks.Context{}, nil}, // a legacy id for a user, not an issue
		{"https://gitlab.com/org/project/issues/1", graphlinks.Context{}, nil},
		{"org/project#0", graphlinks.Context{}, nil},
		{"msg-abc12345", graphlinks.Context{}, nil},
	}
	for _, c := range cases {
		got := p.Parse(c.in, c.c)
		if len(got) != len(c.want) {
			t.Errorf("%q: %+v, want %+v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if !reflect.DeepEqual(got[i], c.want[i]) {
				t.Errorf("%q: %+v, want %+v", c.in, got[i], c.want[i])
			}
		}
	}
}

func TestLookupUnavailableIsNeverNotFound(t *testing.T) {
	ctx := context.Background()
	f := &Fake{Issues: []FakeIssue{{NodeID: "I_kw1", DatabaseID: 41, Repo: "o/r", Number: 1}}}
	ref := graphlinks.Ref{Address: "gh:o/r#1"}

	noCred := &Provider{HTTP: f, API: "https://api.github.com/graphql", Web: "https://github.com"}
	if _, err := noCred.Lookup(ctx, ref); !errors.Is(err, graphlinks.ErrUnavailable) {
		t.Fatalf("no credential: %v", err)
	}
	empty := &Provider{HTTP: f, Token: func() (string, error) { return "", nil }, API: "https://api.github.com/graphql"}
	if _, err := empty.Lookup(ctx, ref); !errors.Is(err, graphlinks.ErrUnavailable) {
		t.Fatalf("empty credential: %v", err)
	}
	ok := &Provider{HTTP: f, Token: func() (string, error) { return "t", nil }, API: "https://api.github.com/graphql", Web: "https://github.com"}
	snap, err := ok.Lookup(ctx, ref)
	if err != nil || snap.Key != "gh:issue:41" || snap.Hints[HintNodeID] != "I_kw1" || snap.Address != "gh:o/r#1" || snap.URL != "https://github.com/o/r/issues/1" {
		t.Fatalf("lookup: %+v %v", snap, err)
	}
	// By key alone: the legacy node id the key names.
	if snap, err := ok.Lookup(ctx, graphlinks.Ref{Key: "gh:issue:41"}); err != nil || snap.Address != "gh:o/r#1" {
		t.Fatalf("by key: %+v %v", snap, err)
	}
	// A stale node id hint falls through to the key, then the address.
	if snap, err := ok.Lookup(ctx, graphlinks.Ref{Key: "gh:issue:999", Address: "gh:o/r#1", Hints: hint("I_gone")}); err != nil || snap.Key != "gh:issue:41" {
		t.Fatalf("fall through: %+v %v", snap, err)
	}
	if _, err := ok.Lookup(ctx, graphlinks.Ref{Address: "gh:o/r#2"}); !errors.Is(err, graphlinks.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	f.SetDown(true)
	if _, err := ok.Lookup(ctx, ref); !errors.Is(err, graphlinks.ErrUnavailable) || errors.Is(err, graphlinks.ErrNotFound) {
		t.Fatalf("down: %v", err)
	}
}

func TestForms(t *testing.T) {
	p := &Provider{}
	r := graphlinks.Record{Address: "gh:org/project#123"}
	got := p.Forms(r, bound("Org/Project"))
	want := []graphlinks.ShortForm{"#gh-123", "org/project#123", "gh:org/project#123"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("%v", got)
	}
	if got := p.Forms(r, graphlinks.Context{}); got[0] != "org/project#123" {
		t.Fatalf("unbound: %v", got)
	}
}

// TestLive checks the assumptions the provider rests on against github.com.
// It runs only with FRAY_GH_LIVE=1 and a token (GH_TOKEN, GITHUB_TOKEN or
// `gh auth token`).
func TestLive(t *testing.T) {
	if os.Getenv("FRAY_GH_LIVE") != "1" {
		t.Skip("set FRAY_GH_LIVE=1 to call github.com")
	}
	ctx := context.Background()
	p := New(EnvToken)

	// A key alone answers with the current address, through the legacy node
	// id it names.
	snap, err := p.Lookup(ctx, graphlinks.Ref{Key: "gh:pr:324495027"})
	if err != nil || snap.Address != "gh:cli/cli#1" || snap.Key != "gh:pr:324495027" {
		t.Fatalf("cli/cli#1 by key: %+v %v", snap, err)
	}
	t.Logf("cli/cli#1 answers with node id %s", snap.Hints[HintNodeID])

	// A renamed and transferred repository is followed by the API.
	snap, err = p.Lookup(ctx, graphlinks.Ref{Address: "gh:joyent/node#1"})
	if err != nil {
		t.Fatalf("joyent/node#1: %v", err)
	}
	if snap.Address != "gh:nodejs/node-v0.x-archive#1" {
		t.Fatalf("joyent/node#1 answered as %s", snap.Address)
	}

	// A transferred issue: cli/oauth#61 went to cli/cli#9248. The API does
	// not know the old address; the web redirect does.
	snap, err = p.Lookup(ctx, graphlinks.Ref{Address: "gh:cli/oauth#61"})
	if err != nil || snap.Address != "gh:cli/cli#9248" || snap.Key != "gh:issue:2370242149" || snap.Hints[HintNodeID] != "I_kwDODKw3uc6NRwZl" {
		t.Fatalf("cli/oauth#61: %+v %v", snap, err)
	}
	// The node id it had in cli/oauth (repository id 319138550) still
	// answers, with the current node id and the same database id: node_id
	// is not stable across a transfer, the database id is, which is why it
	// is the key.
	snap, err = p.Lookup(ctx, graphlinks.Ref{Hints: hint("I_kwDOEwWq9s6NRwZl")})
	if err != nil || snap.Key != "gh:issue:2370242149" || snap.Hints[HintNodeID] != "I_kwDODKw3uc6NRwZl" {
		t.Fatalf("pre-transfer node id: %+v %v", snap, err)
	}
}

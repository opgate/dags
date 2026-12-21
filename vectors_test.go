package dags_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opgate/dags"
	"github.com/opgate/dags/providers/code"
	"github.com/opgate/dags/providers/doc"
	"github.com/opgate/dags/providers/github"
	"github.com/opgate/dags/providers/opgate"
	"github.com/opgate/dags/providers/skill"
)

// The vectors in testdata/vectors are the contract a port must meet: one
// file per scenario, steps run in order against one store. A value written
// as $name is an id bound the first time it is seen and checked after.

type vectorFile struct {
	Name       string `json:"name"`
	Notes      string `json:"notes"`
	ChannelKey string `json:"channel_key"`
	Github     *struct {
		Issues []github.FakeIssue `json:"issues"`
	} `json:"github"`
	Scopes map[string]map[string][]string `json:"scopes"`
	Steps  []vStep                        `json:"steps"`
	Cases  []mintCase                     `json:"cases"`
}

type mintCase struct {
	Prefix     string  `json:"prefix"`
	Input      string  `json:"input"`
	ChannelKey *string `json:"channel_key"`
	Length     int     `json:"length"`
	ID         string  `json:"id"`
}

type vStep struct {
	Note        string          `json:"note"`
	Resolve     *string         `json:"resolve"`
	In          []string        `json:"in"`
	View        string          `json:"view"`
	Expect      *vExpect        `json:"expect"`
	Shorts      []vShort        `json:"shorts"`
	Record      *vRecord        `json:"record"`
	Refresh     string          `json:"refresh"`
	ShortOf     string          `json:"short_of"`
	Want        string          `json:"expect_short"`
	Stored      json.RawMessage `json:"stored_resolution"`
	Bind        *vBind          `json:"bind"`
	Rename      *vRename        `json:"github_rename"`
	Move        *vMove          `json:"github_transfer"`
	Down        *bool           `json:"github_down"`
	DagsMove    *vDagsMove      `json:"dags_move"`
	DagsMerge   *vDagsMerge     `json:"dags_merge"`
	DagsSplit   *vDagsSplit     `json:"dags_split"`
	DagsRetire  string          `json:"dags_retire"`
	ExpectError bool            `json:"expect_error"`
}

type vDagsMove struct {
	ID string `json:"id"`
	To string `json:"to"`
}

type vDagsMerge struct {
	From string `json:"from"`
	Into string `json:"into"`
}

type vDagsSplit struct {
	From string   `json:"from"`
	Into []string `json:"into"`
}

type vExpect struct {
	Outcome     string   `json:"outcome"`
	ID          string   `json:"id"`
	Address     string   `json:"address"`
	Kind        string   `json:"kind"`
	How         string   `json:"how"`
	Via         string   `json:"via"`
	Provisional bool     `json:"provisional"`
	Minted      bool     `json:"minted"`
	Retired     bool     `json:"retired"`
	SplitInto   []string `json:"split_into"`
	Candidates  []vCand  `json:"candidates"`
}

type vCand struct {
	Address string `json:"address"`
	ID      string `json:"id"`
	Via     string `json:"via"`
}

type vShort struct {
	In    []string `json:"in"`
	View  string   `json:"view"`
	ID    string   `json:"id"`
	Short string   `json:"short"`
}

type vRecord struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Key         string   `json:"key"`
	FormerKeys  []string `json:"former_keys"`
	Address     string   `json:"address"`
	Aliases     []string `json:"aliases"`
	Provisional bool     `json:"provisional"`
	SameAs      string   `json:"same_as"`
	SplitInto   []string `json:"split_into"`
	Retired     bool     `json:"retired"`
	Fingerprint string   `json:"fingerprint"`
}

type vBind struct {
	Scope  string   `json:"scope"`
	Prefix string   `json:"prefix"`
	Values []string `json:"values"`
}

type vRename struct{ From, To string }

type vMove struct {
	From     string `json:"from"`
	Number   int    `json:"number"`
	To       string `json:"to"`
	ToNumber int    `json:"to_number"`
	NodeID   string `json:"node_id"`
}

func TestVectors(t *testing.T) {
	files, err := filepath.Glob("testdata/vectors/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no vectors: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var v vectorFile
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		t.Run(filepath.Base(f), func(t *testing.T) {
			if len(v.Cases) > 0 {
				runMint(t, v.Cases)
				return
			}
			runSteps(t, v)
		})
	}
}

func runMint(t *testing.T, cases []mintCase) {
	for _, c := range cases {
		var key []byte
		if c.ChannelKey != nil {
			key = []byte(*c.ChannelKey)
		}
		if got := dags.Mint(c.Prefix, c.Input, key, c.Length); string(got) != c.ID {
			t.Errorf("Mint(%s, %s, %v, %d) = %s, want %s", c.Prefix, c.Input, c.ChannelKey, c.Length, got, c.ID)
		}
	}
}

func runSteps(t *testing.T, v vectorFile) {
	st := dags.NewMemState()
	reg := dags.NewRegistry()
	fake := &github.Fake{}
	if v.Github != nil {
		fake.Issues = v.Github.Issues
	}
	gh := &github.Provider{HTTP: fake, Token: func() (string, error) { return "test", nil },
		API: "https://api.github.com/graphql", Web: "https://github.com", PrivateSource: v.ChannelKey != ""}
	for _, p := range []dags.Provider{
		gh,
		&code.Provider{},
		&doc.Provider{},
		&skill.Provider{},
		&opgate.Provider{},
	} {
		if err := reg.Register(p); err != nil {
			t.Fatal(err)
		}
	}
	r := &dags.Resolver{Reg: reg, State: st}
	if v.ChannelKey != "" {
		r.ChannelKey = []byte(v.ChannelKey)
	}
	for scope, b := range v.Scopes {
		for prefix, vals := range b {
			if err := st.Bind(scope, prefix, vals); err != nil {
				t.Fatal(err)
			}
		}
	}
	vars := map[string]string{}
	// id checks want against got, binding a $name on first sight.
	id := func(t *testing.T, want, got string) bool {
		t.Helper()
		if strings.HasPrefix(want, "$") {
			if b, ok := vars[want]; ok {
				want = b
			} else {
				for name, bound := range vars {
					if bound == got {
						t.Errorf("%s binds %s, already bound to %s", want, got, name)
						return false
					}
				}
				vars[want] = got
				return true
			}
		}
		if want != got {
			t.Errorf("id %s, want %s", got, want)
			return false
		}
		return true
	}
	sub := func(s string) string {
		if b, ok := vars[s]; ok {
			return b
		}
		return s
	}
	checkErr := func(i int, op string, err error, wantErr bool) {
		t.Helper()
		if wantErr {
			if err == nil {
				t.Errorf("step %d %s: expected error, got nil", i, op)
			}
			return
		}
		if err != nil {
			t.Fatalf("step %d %s: %v", i, op, err)
		}
	}
	ctx := context.Background()

	for i, s := range v.Steps {
		t.Logf("step %d: %s", i, s.Note)
		switch {
		case s.Bind != nil:
			if err := st.Bind(s.Bind.Scope, s.Bind.Prefix, s.Bind.Values); err != nil {
				t.Fatal(err)
			}
		case s.Rename != nil:
			fake.Rename(s.Rename.From, s.Rename.To)
		case s.Move != nil:
			if err := fake.Transfer(s.Move.From, s.Move.Number, s.Move.To, s.Move.ToNumber, s.Move.NodeID); err != nil {
				t.Fatal(err)
			}
		case s.Down != nil:
			fake.SetDown(*s.Down)
		case s.DagsMove != nil:
			_, err := r.Move(dags.ID(sub(s.DagsMove.ID)), dags.Address(s.DagsMove.To))
			checkErr(i, "dags_move", err, s.ExpectError)
		case s.DagsMerge != nil:
			_, err := r.Merge(dags.ID(sub(s.DagsMerge.From)), dags.ID(sub(s.DagsMerge.Into)))
			checkErr(i, "dags_merge", err, s.ExpectError)
		case s.DagsSplit != nil:
			into := make([]dags.ID, len(s.DagsSplit.Into))
			for j, x := range s.DagsSplit.Into {
				into[j] = dags.ID(sub(x))
			}
			_, err := r.Split(dags.ID(sub(s.DagsSplit.From)), into...)
			checkErr(i, "dags_split", err, s.ExpectError)
		case s.DagsRetire != "":
			_, err := r.Retire(dags.ID(sub(s.DagsRetire)))
			checkErr(i, "dags_retire", err, s.ExpectError)
		case s.Refresh != "":
			if _, err := r.Refresh(ctx, dags.ID(sub(s.Refresh))); err != nil {
				t.Fatalf("step %d refresh %s: %v", i, s.Refresh, err)
			}
		case s.Stored != nil:
			var res dags.Resolution
			if err := json.Unmarshal(s.Stored, &res); err != nil {
				t.Fatalf("step %d stored resolution: %v", i, err)
			}
			checkResult(t, i, string(s.Stored), s.Expect, dags.Result{Outcome: dags.Resolved, Resolution: &res}, sub, id)
		case s.ShortOf != "":
			c, err := dags.ContextFor(st, s.View, s.In...)
			if err != nil {
				t.Fatal(err)
			}
			got, err := r.ShortForm(dags.ID(sub(s.ShortOf)), c)
			if err != nil || string(got) != s.Want {
				t.Errorf("step %d short form of %s in %s: %q %v, want %q", i, s.ShortOf, s.View, got, err, s.Want)
			}
		case s.Resolve != nil:
			c, err := dags.ContextFor(st, s.View, s.In...)
			if err != nil {
				t.Fatal(err)
			}
			res, err := r.Resolve(ctx, sub(*s.Resolve), c)
			if err != nil {
				t.Fatalf("step %d resolve %q: %v", i, *s.Resolve, err)
			}
			checkResult(t, i, *s.Resolve, s.Expect, res, sub, id)
			for _, l := range s.Shorts {
				lid := l.ID
				if lid == "" && res.Resolution != nil {
					lid = string(res.Resolution.ID)
				}
				lc, err := dags.ContextFor(st, l.View, l.In...)
				if err != nil {
					t.Fatal(err)
				}
				got, err := r.ShortForm(dags.ID(sub(lid)), lc)
				if err != nil || string(got) != l.Short {
					t.Errorf("step %d short form of %s in %s: %q %v, want %q", i, lid, l.View, got, err, l.Short)
				}
			}
		}
		if s.Record != nil {
			checkRecord(t, i, st, s.Record, sub)
		}
	}
}

func checkResult(t *testing.T, i int, in string, e *vExpect, res dags.Result, sub func(string) string, id func(*testing.T, string, string) bool) {
	t.Helper()
	if e == nil {
		return
	}
	if string(res.Outcome) != e.Outcome {
		t.Errorf("step %d %q: outcome %s (%s), want %s", i, in, res.Outcome, res.Reason, e.Outcome)
		return
	}
	switch res.Outcome {
	case dags.Resolved:
		g := res.Resolution
		kind := e.Kind
		if kind == "" {
			kind = string(dags.Pinned)
		}
		id(t, e.ID, string(g.ID))
		if string(g.Address) != e.Address || string(g.Kind) != kind || string(g.How) != e.How || g.Via != e.Via || g.Provisional != e.Provisional || g.Minted != e.Minted || g.Retired != e.Retired {
			t.Errorf("step %d %q: got %+v, want %+v", i, in, *g, *e)
		}
	case dags.OutcomeSplit:
		g := res.Resolution
		if g == nil {
			t.Errorf("step %d %q: outcome split missing parent resolution", i, in)
			return
		}
		kind := e.Kind
		if kind == "" {
			kind = string(dags.Pinned)
		}
		id(t, e.ID, string(g.ID))
		if string(g.Address) != e.Address || string(g.Kind) != kind || string(g.How) != e.How {
			t.Errorf("step %d %q: split resolution got %+v, want %+v", i, in, *g, *e)
		}
		wantSplit := make([]dags.ID, len(e.SplitInto))
		for j, s := range e.SplitInto {
			wantSplit[j] = dags.ID(sub(s))
		}
		if !slices.Equal(res.SplitInto, wantSplit) {
			t.Errorf("step %d %q: split_into %v, want %v", i, in, res.SplitInto, wantSplit)
		}
	case dags.Ambiguous:
		if len(res.Candidates) != len(e.Candidates) {
			t.Errorf("step %d %q: candidates %+v, want %+v", i, in, res.Candidates, e.Candidates)
			return
		}
		for j, c := range res.Candidates {
			w := e.Candidates[j]
			if string(c.Address) != w.Address || c.Via != w.Via {
				t.Errorf("step %d %q: candidate %d %+v, want %+v", i, in, j, c, w)
			}
			if w.ID != "" {
				id(t, w.ID, string(c.ID))
			} else if c.ID != "" {
				t.Errorf("step %d %q: candidate %d has id %s, want none", i, in, j, c.ID)
			}
		}
	}
}

func checkRecord(t *testing.T, i int, st dags.State, w *vRecord, sub func(string) string) {
	t.Helper()
	rec, ok, err := st.Get(dags.ID(sub(w.ID)))
	if err != nil || !ok {
		t.Errorf("step %d: no record %s (%v)", i, w.ID, err)
		return
	}
	kind := w.Kind
	if kind == "" {
		kind = string(dags.Pinned)
	}
	keys := func(ks []dags.Key) []string {
		out := []string{}
		for _, k := range ks {
			out = append(out, string(k))
		}
		return out
	}
	addrs := func(as []dags.Address) []string {
		out := []string{}
		for _, a := range as {
			out = append(out, string(a))
		}
		return out
	}
	ids := func(is []dags.ID) []string {
		out := []string{}
		for _, x := range is {
			out = append(out, string(x))
		}
		return out
	}
	if w.FormerKeys == nil {
		w.FormerKeys = []string{}
	}
	if w.Aliases == nil {
		w.Aliases = []string{}
	}
	wantSplit := []string{}
	for _, s := range w.SplitInto {
		wantSplit = append(wantSplit, sub(s))
	}
	if string(rec.Kind) != kind || string(rec.Key) != w.Key || string(rec.Address) != w.Address || rec.Provisional != w.Provisional ||
		rec.Retired != w.Retired || rec.Fingerprint != w.Fingerprint ||
		!slices.Equal(keys(rec.FormerKeys), w.FormerKeys) || !slices.Equal(addrs(rec.Aliases), w.Aliases) ||
		!slices.Equal(ids(rec.SplitInto), wantSplit) || string(rec.SameAs) != sub(w.SameAs) {
		t.Errorf("step %d: record %+v, want %+v", i, rec, *w)
	}
}

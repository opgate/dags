package graphlinks

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// toy is a pinned provider "x" whose input is "x:<name>" and whose source is
// a map from address to key. down makes every lookup unavailable.
type toy struct {
	mu      sync.Mutex
	keys    map[Address]Key
	down    bool
	private bool
	calls   int
}

func (t *toy) Prefix() string { return "x" }
func (t *toy) Kind() Kind     { return Pinned }
func (t *toy) Private() bool  { return t.private }
func (t *toy) Parse(in string, c Context) []Candidate {
	if name, ok := strings.CutPrefix(in, "x:"); ok {
		return []Candidate{{Address: Address("x:" + name)}}
	}
	if name, ok := strings.CutPrefix(in, "~"); ok {
		vals, scope := c.Bound("x")
		var out []Candidate
		for _, v := range vals {
			out = append(out, Candidate{Address: Address("x:" + v + "/" + name), Via: Via("x", v, scope)})
		}
		return out
	}
	return nil
}
func (t *toy) Lookup(_ context.Context, ref Ref) (Snapshot, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls++
	if t.down {
		return Snapshot{}, ErrUnavailable
	}
	if ref.Key != "" {
		for a, k := range t.keys {
			if k == ref.Key {
				return Snapshot{Key: k, Address: a}, nil
			}
		}
		return Snapshot{}, ErrNotFound
	}
	k, ok := t.keys[ref.Address]
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	return Snapshot{Key: k, Address: ref.Address}, nil
}

func newToy(t *testing.T, keys map[Address]Key) (*Resolver, *toy) {
	t.Helper()
	p := &toy{keys: keys}
	reg := NewRegistry()
	if err := reg.Register(p); err != nil {
		t.Fatal(err)
	}
	return &Resolver{Reg: reg, State: NewMemState()}, p
}

var mintedRe = regexp.MustCompile(`^x-[a-z][a-z0-9]{5,7}$`)

func TestMintIsDeterministicLetterFirstAndPrefixStable(t *testing.T) {
	a := Mint("gh", KeyInput("I_kwDOabc"), nil, 6)
	if a != Mint("gh", KeyInput("I_kwDOabc"), nil, 6) {
		t.Fatal("mint is not deterministic")
	}
	if !regexp.MustCompile(`^gh-[a-z][a-z0-9]{5}$`).MatchString(string(a)) {
		t.Fatalf("bad id shape %q", a)
	}
	long := Mint("gh", KeyInput("I_kwDOabc"), nil, 8)
	if !strings.HasPrefix(string(long), string(a)) {
		t.Fatalf("8-char id %q does not extend 6-char %q", long, a)
	}
	if Mint("gh", KeyInput("I_kwDOabc"), []byte("k"), 6) == a {
		t.Fatal("private mint equals public mint")
	}
	if Mint("gh", AddrInput("I_kwDOabc"), nil, 6) == a {
		t.Fatal("an address input minted a key input's id")
	}
	for i := range 2000 {
		id := Mint("x", KeyInput(Key(strings.Repeat("k", i%7)+string(rune('a'+i%26))+string(rune(i)))), nil, 6)
		if !mintedRe.MatchString(string(id)) {
			t.Fatalf("id %q does not start with a letter", id)
		}
	}
}

func TestRegistryRefusesTakenAndMalformedPrefixes(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&toy{}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(&toy{}); !errors.Is(err, ErrPrefixTaken) {
		t.Fatalf("second x: %v", err)
	}
	for _, bad := range []string{"", "1x", "X", "toolongprefix", "a-b"} {
		if ValidPrefix(bad) {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestOfflineProvisionalUpgradesKeepingTheID(t *testing.T) {
	r, p := newToy(t, map[Address]Key{"x:a": "K1"})
	p.down = true
	res, err := r.Resolve(context.Background(), "x:a", Context{})
	if err != nil || res.Outcome != Resolved || !res.Resolution.Provisional || res.Resolution.How != HowProvisional {
		t.Fatalf("offline: %+v %v", res, err)
	}
	id := res.Resolution.ID
	p.down = false
	rec, err := r.Refresh(context.Background(), id)
	if err != nil || rec.ID != id || rec.Key != "K1" || rec.Provisional {
		t.Fatalf("upgrade: %+v %v", rec, err)
	}
	// The record now resolves by key and by address to the same id, and a
	// fresh resolution after the upgrade asks nobody.
	before := p.calls
	res, _ = r.Resolve(context.Background(), "x:a", Context{})
	if res.Resolution.ID != id || res.Resolution.How != HowAddress || p.calls != before {
		t.Fatalf("after upgrade: %+v calls %d→%d", res, before, p.calls)
	}
}

func TestProvisionalForAlreadyHeldKeyPointsAtTheHolder(t *testing.T) {
	r, p := newToy(t, map[Address]Key{"x:new": "K1"})
	held, _ := r.Resolve(context.Background(), "x:new", Context{})
	p.down = true
	prov, _ := r.Resolve(context.Background(), "x:old", Context{})
	if prov.Resolution.ID == held.Resolution.ID {
		t.Fatal("offline resolution reused an id it could not know")
	}
	// The source now says the old address is the same thing (a rename).
	p.mu.Lock()
	p.down = false
	p.keys["x:old"] = "K1"
	p.mu.Unlock()
	rec, err := r.Refresh(context.Background(), prov.Resolution.ID)
	if err != nil || rec.ID != held.Resolution.ID {
		t.Fatalf("refresh: %+v %v", rec, err)
	}
	res, _ := r.Resolve(context.Background(), string(prov.Resolution.ID), Context{})
	if res.Resolution.ID != held.Resolution.ID {
		t.Fatalf("the provisional id no longer resolves to the holder: %+v", res)
	}
}

func TestAmbiguousWritesNothingAndNamesCandidates(t *testing.T) {
	r, p := newToy(t, map[Address]Key{"x:a/1": "K1", "x:b/1": "K2"})
	c := Context{Scopes: []Scope{{Name: "ch", Bindings: map[string][]string{"x": {"a", "b"}}}}}
	res, err := r.Resolve(context.Background(), "~1", c)
	if err != nil || res.Outcome != Ambiguous || len(res.Candidates) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if p.calls != 0 {
		t.Fatalf("an ambiguous input asked the provider %d times", p.calls)
	}
	if recs, _ := r.State.ByIDPrefix("x-"); len(recs) != 0 {
		t.Fatalf("an ambiguous input minted %d records", len(recs))
	}
}

func TestCollisionLengthensTheNewcomer(t *testing.T) {
	r, _ := newToy(t, map[Address]Key{"x:a": "K1"})
	// Plant a record holding the 6-char id K1 would mint, from another input.
	squat := Mint("x", KeyInput("K1"), nil, 6)
	if err := r.State.Put(Record{ID: squat, Prefix: "x", Kind: Pinned, Key: "OTHER", Address: "x:other", MintedFrom: KeyInput("OTHER")}); err != nil {
		t.Fatal(err)
	}
	res, _ := r.Resolve(context.Background(), "x:a", Context{})
	if got := res.Resolution.ID; got != Mint("x", KeyInput("K1"), nil, 7) {
		t.Fatalf("got %s, want the 7-char id", got)
	}
}

func TestPrivateSourceNeedsAChannelKey(t *testing.T) {
	r, p := newToy(t, map[Address]Key{"x:a": "K1"})
	p.private = true
	if _, err := r.Resolve(context.Background(), "x:a", Context{}); !errors.Is(err, ErrNoChannelKey) {
		t.Fatalf("no channel key: %v", err)
	}
	r.ChannelKey = []byte("channel")
	res, err := r.Resolve(context.Background(), "x:a", Context{})
	if err != nil || res.Resolution.ID != Mint("x", KeyInput("K1"), []byte("channel"), 6) {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestResolutionFactsCarryRefAndRecord(t *testing.T) {
	f := Resolution{Input: "#gh-1", ID: "gh-abcdef", Address: "gh:o/r#1", Kind: Pinned, How: HowLookup}.Facts()
	if len(f) != 2 || f[0].Kind != FactRef || f[0].Value != "gh-abcdef" || f[1].Kind != FactResolution || !strings.Contains(f[1].Value, `"how":"lookup"`) {
		t.Fatalf("%+v", f)
	}
}

func TestPrivateResolutionFactsRedactSensitiveFields(t *testing.T) {
	f := Resolution{
		Input:       "secret/repo#1",
		ID:          "gh-b7ly7q",
		Address:     "gh:secret/repo#1",
		Kind:        Pinned,
		How:         HowLookup,
		Via:         "gh=secret/repo@ch",
		Fingerprint: "sha256:secret",
		Retired:     true,
		Private:     true,
	}.Facts()
	if len(f) != 2 || f[0].Kind != FactRef || f[0].Value != "gh-b7ly7q" {
		t.Fatalf("%+v", f)
	}
	for _, leak := range []string{"secret/repo", "sha256:secret", "@ch"} {
		if strings.Contains(f[1].Value, leak) {
			t.Fatalf("private fact leaked %q: %s", leak, f[1].Value)
		}
	}
	if !strings.Contains(f[1].Value, `"private":true`) || !strings.Contains(f[1].Value, `"retired":true`) {
		t.Fatalf("private fact dropped status fields: %s", f[1].Value)
	}
}

// A resolution already on a tape may spell the short-form rule "label";
// facts are never rewritten, so it must read as HowShort, and writing it
// back out uses the one current spelling.
func TestStoredResolutionWithHowLabelReadsAsShort(t *testing.T) {
	stored := `{"input":"#gh-1","id":"gh-abcdef","address":"gh:o/r#1","kind":"pinned","how":"label"}`
	var r Resolution
	if err := json.Unmarshal([]byte(stored), &r); err != nil {
		t.Fatal(err)
	}
	if r.How != HowShort || r.ID != "gh-abcdef" || r.Address != "gh:o/r#1" {
		t.Fatalf("read %+v, want how %q", r, HowShort)
	}
	if f := r.Facts(); !strings.Contains(f[1].Value, `"how":"short"`) || strings.Contains(f[1].Value, `"label"`) {
		t.Fatalf("written back as %s", f[1].Value)
	}
	for _, h := range []How{HowShort, HowID, HowLookup, HowSplit} {
		b, _ := json.Marshal(h)
		var back How
		if err := json.Unmarshal(b, &back); err != nil || back != h {
			t.Fatalf("%s round-trips as %q %v", h, back, err)
		}
	}
}

func TestConcurrentResolvesMintOnce(t *testing.T) {
	r, _ := newToy(t, map[Address]Key{"x:a": "K1"})
	var wg sync.WaitGroup
	ids := make([]ID, 16)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := r.Resolve(context.Background(), "x:a", Context{})
			if err == nil && res.Resolution != nil {
				ids[i] = res.Resolution.ID
			}
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] || id == "" {
			t.Fatalf("ids differ: %v", ids)
		}
	}
	if recs, _ := r.State.ByIDPrefix("x-"); len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
}

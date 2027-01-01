// Package graphlinks is the Graphlinks specification (GRAPHLINKS.md): one way to
// name anything linked across tools (issues, code symbols, document sections,
// skills, opgate objects, agents, messages) and to resolve what somebody typed
// into one of those names.
//
// The value types are kept apart on purpose, because each changes on a
// different schedule: a Key is the source's own immutable id, an ID is the
// short id minted from it, an Address is the long canonical form that a rename
// or move can refresh, and a ShortForm is what one reader is shown, computed
// for that reader and never stored in a record.
package graphlinks

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

// Key is the source's immutable id: a GitHub database id
// ("gh:issue:2370242149"), a Linear UUID, or a deterministic address key. An
// ID is minted from it, so it is never shown and never typed.
type Key string

// ID is the stable short id, "<prefix>-<6..8 base36>". It never changes,
// including when the thing it names is renamed, moved, or upgraded from a
// provisional record.
type ID string

// Address is the canonical, resolved long form ("gh:org/repo#123"). It may be
// refreshed; the addresses it held before are kept as aliases.
type Address string

// ShortForm is the display form computed for one reader's context
// ("#gh-123"). It never appears in a record or on a tape.
type ShortForm string

// Kind says how a name relates to the thing it names.
type Kind string

const (
	// Pinned names one thing for good, keyed to the provider's immutable id
	// (issues, code symbols, doc sections, skills, opgate objects).
	Pinned Kind = "pinned"
	// Routed names a service its owner may repoint (an AAP agent): a
	// resolution stores the address and never freezes a key behind it.
	Routed Kind = "routed"
)

// Outcome is what a resolution came to.
type Outcome string

const (
	Resolved     Outcome = "resolved"
	Ambiguous    Outcome = "ambiguous"
	Unknown      Outcome = "unknown"
	OutcomeSplit Outcome = "split"
)

// How says which rule resolved an input. It is stored with the resolution,
// so a reader can tell a typed id from a guess made through a binding.
type How string

const (
	HowShort       How = "short"       // the input is a short form this view already shows
	HowID          How = "id"          // the input is an id
	HowIDPrefix    How = "id-prefix"   // a unique prefix of an id
	HowAddress     How = "address"     // a known record's current address
	HowAlias       How = "alias"       // a known record's former address
	HowKey         How = "key"         // the input carried the source key
	HowLookup      How = "lookup"      // new to this store; the provider confirmed it
	HowProvisional How = "provisional" // new, and the provider could not be asked
	HowRouted      How = "routed"      // a routed name; the owner's side delivers it
	HowSplit       How = "split"       // the resolved record was split into multiple successors (300)
)

// howShortLegacy is a second spelling of HowShort that stored resolutions
// may carry. Facts on a tape are never rewritten, so a reader accepts it for
// as long as a tape holding it can be read.
const howShortLegacy = "label"

// UnmarshalJSON reads a stored How, accepting howShortLegacy as HowShort.
// Writers only ever emit HowShort.
func (h *How) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if s == howShortLegacy {
		s = string(HowShort)
	}
	*h = How(s)
	return nil
}

var (
	// ErrNotFound: the provider answered, and the thing does not exist.
	ErrNotFound = errors.New("graphlinks: not found")
	// ErrUnavailable: the provider could not be asked (offline, no
	// credential, rate limited, timed out). Never a reason to block.
	ErrUnavailable = errors.New("graphlinks: provider unavailable")
	// ErrPrefixTaken: a provider tried to register a prefix already held.
	ErrPrefixTaken = errors.New("graphlinks: prefix already registered")
	// ErrBadPrefix: a prefix is not [a-z][a-z0-9]{0,7}.
	ErrBadPrefix = errors.New("graphlinks: bad prefix")
	// ErrCollision: no id length up to MaxIDLen is free for this key.
	ErrCollision = errors.New("graphlinks: id collision")
	// ErrShortFormHeld: a short form is already held by another id in this
	// view.
	ErrShortFormHeld = errors.New("graphlinks: short form held")
	// ErrNoChannelKey: a private provider's id cannot be minted without the
	// channel key, and minting it in the clear would reveal the key.
	ErrNoChannelKey = errors.New("graphlinks: private source needs a channel key")
	// ErrCycle: a merge or split motion (or stored SameAs chain) forms a cycle.
	ErrCycle = errors.New("graphlinks: redirect cycle")
	// ErrInvalidRefactor: a move, merge, split, or retire motion is malformed.
	ErrInvalidRefactor = errors.New("graphlinks: invalid refactor motion")
)

var prefixRe = regexp.MustCompile(`^[a-z][a-z0-9]{0,7}$`)

// ValidPrefix reports whether p may be registered.
func ValidPrefix(p string) bool { return prefixRe.MatchString(p) }

// Candidate is one thing an input might mean, as a provider parsed it. Key is
// set only when the input itself carries the key (a node id, a deterministic
// address key, or a native guid).
type Candidate struct {
	Prefix  string  `json:"prefix"`
	Address Address `json:"address,omitempty"`
	Key     Key     `json:"key,omitempty"`
	ID      ID      `json:"id,omitempty"` // filled by the resolver when a record exists
	Via     string  `json:"via,omitempty"`
	// Hints are what the input said that helps ask the source but is not
	// the key (a GitHub node_id).
	Hints map[string]string `json:"hints,omitempty"`
}

// Ref asks a provider about one thing, by key, by address, or both.
type Ref struct {
	Key     Key
	Address Address
	Hints   map[string]string
}

// Snapshot is what a provider says about one thing at one moment.
type Snapshot struct {
	Key       Key       `json:"key"`
	Address   Address   `json:"address"`
	Title     string    `json:"title,omitempty"`
	State     string    `json:"state,omitempty"`
	URL       string    `json:"url,omitempty"`
	Labels    []string  `json:"labels,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	// ClosedAt is when the item last closed, for a source that says; zero
	// while it is open. An await on a close keys its wake by it.
	ClosedAt time.Time `json:"closed_at,omitzero"`
	// Hints are lookup aids the source handed out with the answer (its
	// current node_id); a refresh copies them onto the record.
	Hints map[string]string `json:"hints,omitempty"`
}

// Record is the persisted entry for one id.
type Record struct {
	ID     ID     `json:"id"`
	Prefix string `json:"prefix"`
	Kind   Kind   `json:"kind"`
	// Key is the current source key; empty for a routed name and for a
	// provisional record.
	Key        Key       `json:"key,omitempty"`
	FormerKeys []Key     `json:"former_keys,omitempty"`
	Address    Address   `json:"address"`
	Aliases    []Address `json:"aliases,omitempty"`
	// MintedFrom is the exact input the id was minted from ("key:…" or
	// "addr:…"), so a collision can be told from the same thing seen twice.
	MintedFrom  string `json:"minted_from"`
	Provisional bool   `json:"provisional,omitempty"`
	// SameAs is set when a provisional record turned out to name something
	// already held under another id, or after a 301 Merge motion. Both ids
	// keep resolving, to SameAs.
	SameAs ID `json:"same_as,omitempty"`
	// SplitInto is set after a 300 Split motion into two or more distinct
	// successors. Resolution fails loud with OutcomeSplit instead of picking
	// one successor silently.
	SplitInto []ID `json:"split_into,omitempty"`
	// Retired is set after a 410 Retire motion (deleted with no successor).
	// Resolution still returns the record with Resolution.Retired == true.
	Retired bool `json:"retired,omitempty"`
	// Fingerprint is an optional content or structure fingerprint (such as a
	// symbol signature digest or heading content hash) used for drift checks.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Private: the provider's source is private, so the id was minted under
	// the channel key and a sealed store seals the record's names.
	Private bool `json:"private,omitempty"`
	// Hints are lookup aids, never keys: nothing resolves by them.
	Hints    map[string]string `json:"hints,omitempty"`
	Snapshot *Snapshot         `json:"snapshot,omitempty"`
}

// Resolution is the record of what an input meant, made at send time and
// stored as facts. It is never recomputed from a later context.
type Resolution struct {
	Input       string  `json:"input,omitempty"`
	ID          ID      `json:"id"`
	Address     Address `json:"address,omitempty"`
	Kind        Kind    `json:"kind"`
	How         How     `json:"how"`
	Via         string  `json:"via,omitempty"`
	Provisional bool    `json:"provisional,omitempty"`
	Minted      bool    `json:"minted,omitempty"`
	Retired     bool    `json:"retired,omitempty"`
	Fingerprint string  `json:"fingerprint,omitempty"`
	// Private: the source is private. Facts carries only what the id
	// already says, because facts are plain envelope metadata and an
	// address names a private repository.
	Private bool `json:"private,omitempty"`
}

// Result is what Resolve returns: a Resolution (outcome Resolved), a parent
// Resolution plus SplitInto successors (outcome OutcomeSplit), a list of
// candidates (outcome Ambiguous), or nothing (outcome Unknown, with a reason).
type Result struct {
	Outcome    Outcome     `json:"outcome"`
	Resolution *Resolution `json:"resolution,omitempty"`
	Candidates []Candidate `json:"candidates,omitempty"`
	SplitInto  []ID        `json:"split_into,omitempty"`
	Reason     string      `json:"reason,omitempty"`
}

// Fact is an envelope-level metadata item emitted by a Resolution.
type Fact struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// FactRef is the fact kind carrying a plain referenced id (an edge in the
// graph index).
const FactRef = "ref"

// FactResolution is the fact kind carrying a whole resolution as JSON, beside
// the plain ref fact the graph index already reads.
const FactResolution = "graphlinks.resolution"

// Facts returns what a message that used this resolution declares: a ref to
// the id (an edge in the graph) and the resolution itself, so a later reader
// learns what the writer meant without resolving anything again.
//
// A private source's resolution keeps out of the facts what was typed, the
// address, the binding, and any fingerprint: facts stay plain in a sealed
// store, and each of those can reveal private details. The writer keeps the
// whole resolution in the (sealed) payload instead.
func (r Resolution) Facts() []Fact {
	if r.Private {
		r = Resolution{
			ID:          r.ID,
			Kind:        r.Kind,
			How:         r.How,
			Provisional: r.Provisional,
			Minted:      r.Minted,
			Retired:     r.Retired,
			Private:     true,
		}
	}
	b, _ := json.Marshal(r)
	return []Fact{
		{Kind: FactRef, Value: string(r.ID)},
		{Kind: FactResolution, Value: string(b)},
	}
}

# The Graphlinks Specification

**Status:** draft 0.2. **Reference implementation:** `github.com/opgate/graphlinks`
(Go stdlib only). **Test vectors:** `testdata/vectors/`.

Graphlinks is a distributed reference graph. It gives everything linked across engineering tools one way to be named and
one way to be linked: GitHub and Linear issues, source code files and symbols,
documentation files and heading sections, agent skills, opgate objects, agents,
messages, threads, tickets, and sessions. It grew out of fray's
`research/platform` thread and opgate's code/doc/skill addressing work. The
agent part builds on the Agent Address Protocol (AAP §1), whose rules for
display and resolution (§1.9, §1.10) are the rules Graphlinks applies to everything
else.

The key words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119.

## 0. Why

Today a name means whatever the text says it means, read whenever somebody
reads it. `#123` in a message means "issue 123 of whatever repository this
channel is about *now*", and `api/auth.go` means whatever sits at that path on
`main` *now*. When a repository is renamed, an issue is moved, a file is
refactored, or a symbol is split into two functions, old references silently
break or change meaning. And a reference written offline cannot be named at
all if resolution requires a live lookup.

Graphlinks separates five things that were one string:

| term | what it is | example | changes? |
|---|---|---|---|
| **key** | the source's own immutable id | `gh:issue:2370242149`, `code:opgate/opgate:api/auth.go:{Auth.Validate}` | never |
| **id** | the short Graphlinks id, minted from the key | `gh-bmxb8k`, `code-it73k9` | never |
| **address** | the canonical long form | `gh:cli/cli#9248`, `code:opgate/opgate:api/auth.go:{Auth.Validate}` | refreshable; old ones kept as **aliases** |
| **short form** | what one reader is shown | `#gh-9248`, `code:api/auth.go:{Auth.Validate}` | computed per reader, never stored in a record, sticky |
| **input** | anything a person or agent typed | `#gh-123`, `org/repo#123`, `dec-mkkhb7ur`, an issue URL, an id prefix | — |

Plus two that make input mean something:

- **context**: the bindings in force where the input was written (a thread
  inherits its channel's: "this channel's `gh` is `org/project`").
- **resolution**: the record *input + context → id + address + how*, made
  once, when the reference is written, and stored with it.

## 1. Layer 1: Addresses

### 1.1 Ids

1. An id MUST have the shape `<prefix>-<body>`, where the prefix is
   registered by a provider (§3.8) and is `[a-z][a-z0-9]{0,7}`, and the body
   is 6 to 8 characters of lowercase base36.
2. A minted id's body MUST begin with a letter. This is what lets `gh-123`
   always mean "issue 123" and never "an id beginning 123": no minted id can
   be read as a number. (It is AAP §1.7's letter-first rule, for the same
   reason.)
3. An id MUST NOT change once issued. Renames, moves, transfers, upgrades
   from provisional (§3.6), and merges (§3.7) all keep it.
4. **Minting.** The id is minted from the key, never from the address, so
   that two machines that have never talked mint the same id for the same
   thing:

   ```
   d    = SHA-256("dags-id" NUL prefix NUL input)                    (public source)
   d    = HMAC-SHA-256(channel key, "dags-id" NUL prefix NUL input)  (private source)
   body = letters[d[0] mod 26] ++ base36 digits of int(d[1:]),
          least significant first, to the length wanted
   ```

   `dags-id` is a fixed byte string in the original ID algorithm, not a
   package or protocol name. Changing it would remint every existing ID.

   `input` is `key:<key>`, or `addr:<address>` for a provisional record or a
   routed name. The tag stops a key that looks like an address from minting
   that address's id.
5. A provider MUST declare whether its source is public or private. A
   private source's ids MUST be minted under the channel key, so the id
   reveals nothing about the key to someone without it (a key minted in the
   clear can be confirmed by anyone who guesses it).
   Without a channel key, a private source's id MUST NOT be minted at all.
6. **Collisions.** The first id tried is 6 characters long. If a different
   thing already holds it, the next length is tried, up to 8; a longer id
   begins with the shorter one. Past 8 the mint fails.
7. **Native ids.** A source whose keys are already Graphlinks-shaped ids (such as
   fray's `msg-`, `thrd-`, `tk-` guids) MAY declare them native: the key is
   the id, and nothing is minted. A native id's body need not begin with a
   letter, since the source has no numeric form.

### 1.2 Addresses and aliases

1. An address is `<scheme>:<provider-defined path>`:
   `gh:org/repo#123`, `code:opgate/opgate:api/auth.go:{Auth.Validate}`,
   `doc:opgate/opgate:docs/GRAPHLINKS.md:#Layer 1>Ids`,
   `skill:opgate:og-checkpoint`, `og:mkkhb7ur`.
   Provider schemes and repository/scope identifiers are lowercased; paths,
   code symbols, and document headings preserve case where their source is
   case-sensitive.
2. The address is the long display and the thing a provider is asked about.
   It MAY change: a provider lookup or a `301` Move (§3.7) moves the record's
   address, and the old one MUST be kept as an **alias**.
3. An alias MUST keep resolving to its record, so that old messages, old
   links, and old habits keep working.
4. A current address beats an alias. When a record's current address is
   somebody else's alias (a repository was renamed and a new repository
   then took the old name), the alias MUST be removed from the other record.
   Until a lookup or move has seen the new holder, the alias still resolves
   to the former one; an offline store is allowed to be out of date, not
   wrong about what it has seen.

### 1.3 Short forms

A short form is AAP §1.9 applied to everything: **an address is what is
stored, a short form is what is shown.**

1. A short form MUST NOT appear in a record or on a tape. It is computed
   for one reader, in one **view** (normally a channel or workspace), from
   the record and the reader's context.
2. A provider offers a record's display **forms**, shortest first. For a
   GitHub issue: `#gh-123` where the reader's context binds its repository,
   then `org/repo#123`, then `gh:org/repo#123`. For a code symbol:
   `code:api/auth.go:{Auth.Validate}` where the repo is bound, then the full
   address. The id (`#gh-bmxb8k`) is always the last form, because it is
   always unambiguous.
3. **Sticky.** Within a view, the first form a record is shown with stays
   its short form. A newcomer whose shortest form is already held gets its
   next form. A short form already read MUST NOT change because something
   new arrived or because the record was renamed.
4. **What you see you can type.** Input that equals a short form the view
   holds MUST resolve to that short form's holder (§3.3, step 1), even when
   the same input would otherwise be ambiguous. A short form is a promise in
   both directions.
5. Stickiness is held per view, in a small short-form table that is
   reader-side state, like a cursor. Where two machines share a view and
   each claimed one form for different records while apart, the holder
   after they merge is the claim made first (by the time each machine
   recorded), ties broken by the lower id; the other record lengthens on
   both machines.
6. Owners are not disambiguated by lengthening (AAP §1.9). Two owners' `pm`
   are shown `@pm` and `@pm~adam`: the second form shows the owner.

### 1.4 Pinned and routed

1. A **pinned** name means one thing for good. It is keyed to the source's
   immutable id: an issue, a code symbol, a doc section, a skill, an opgate
   object, a message, a commit. A resolution of a pinned name records the id.
2. A **routed** name is a service its owner may repoint: an AAP agent
   (`dev~adam` means "adam's dev, whichever that currently is", AAP §1.10).
   A resolution of a routed name MUST store the address and MUST NOT freeze
   a key behind it; delivery resolves the address fresh each time, on the
   owner's side. A routed name still gets an id (minted from its address),
   so that links to it are edges like any other.
3. A provider MUST declare which kind its names are.

## 2. Layer 2: Links and pointer logs

1. A **link** says two ids are related. It is a record
   projected as Link{from, to, kind, by, ts, derived}. For new assertions
   the authoritative inputs are immutable LinkEvent records. An assertion
   carries id, by, ts, from, to and kind. A withdrawal carries id, by, ts
   and withdraws (one assertion id). The server MUST bind the qualified
   event id, globally scoped principal and timestamp to an authenticated
   envelope and check endpoint syntax and permitted kinds before replay.
   Admission MUST prevent a principal from reusing another principal’s id.
   Retries MUST resend the original envelope, including timestamp precision.
   Admission and disclosure remain server responsibilities. A link survives while any
   independent assertion supports it; a reassertion has a fresh id.

   Replay is independent of arrival order and clock order. Equality compares all fields, with timestamps compared as instants to nanosecond precision. Equal duplicates
   coalesce; conflicting uses of an id quarantine that id, including an
   equivocated withdrawal. Conflicts take precedence over shape errors even
   for a malformed duplicate in an admitted log. Keep both versions for
   review. A disputed withdrawal does not suppress its target. Adapters
   project one Link per active assertion, preserving by and ts and setting
   derived=false. A grouped display must retain the individual vouchers.
   An absent target remains pending. Reject malformed events, withdrawals
   of withdrawals, withdrawals targeting malformed or conflicting assertions, and
   unauthorized withdrawals. By default a voucher may withdraw only its
   own assertion; deployments with other rules MUST evaluate recorded authority
   at the act, not current membership. Retain source events for re-evaluation.
   In historical last-write logs only, the last link or unlink in log order
   for (from, to, kind) wins. These entries do not imply independent
   assertions or blanket withdrawals against new events. At cutover freeze
   that projection. Adapters retaining historical links must give each
   surviving asserted row a stable, source-qualified id from its original
   event (including the row ordinal) or a persisted migration manifest.
   Preserve its voucher and time; never infer missing authority. New events
   and admitted historical assertions form one collection for replay.
   Withdraw by that id, never by tuple. Without that mapping, voucher or time, keep history
   read-only and separate until it can be reconciled.
2. `by` is the **provenance**: who vouches for the link. A link is only as
   good as its voucher, and a reader MAY weigh or hide links by who made them.
3. A link is **asserted** (somebody said so: "this decision applies to
   `code-it73k9`") or **derived** (it follows from the data: a message cites
   `#gh-123`, a doc links a symbol). A derived link is recomputed from its
   source and is not unlinked by hand; to remove it, change the source.
4. Resolutions travel as `Fact` entries on the envelope of the event that
   makes them:
   - `{kind: "ref", value: "<id>"}` (`FactRef`): the graph edge;
   - `{kind: "graphlinks.resolution", value: <the resolution as JSON>}` (`FactResolution`):
     what was typed, in what context, and how it resolved.

   For a private source, `Resolution.Facts()` redacts `input`, `address`,
   `via`, and `fingerprint`, leaving only `id`, `kind`, `how`, `provisional`,
   `minted`, `retired`, and `private: true`.
5. Edge kinds (`EdgeKind`) are an open set; readers ignore kinds they do not
   know. Standard kinds defined in this module:
   - `decides`: a decision settles an issue, proposal, or code/doc target
   - `documents`: a doc section or skill documents a code target or concept
   - `applies_to`: a decision, principle, or skill applies to a code/doc target
   - `rests_on`: a choice or artifact rests on an earlier decision or evidence
   - `extends`: a target or proposal extends another
   - `references`: a general citation between two targets
6. **Pointer log (`.opgate/pointers.jsonl`).** Repositories that track Graphlinks
   identities and refactor motions in git store them as sorted JSONL lines of
   `PointerRecord` with `op` in `{"pin", "move", "merge", "split", "retire"}`.
   Writers sort entries by `PointerRecord.SortKey()` (grouped by `id`, then
   ordered by lifecycle op `pin < move < merge < split < retire`, then
   timestamp and target fields) so concurrent edits to disjoint targets do
   not conflict in git merges.

## 3. Layer 3: Resolution, refactors, and providers

### 3.1 Input

Be liberal in what you accept (Postel). A provider SHOULD accept every form
a person is likely to paste. Every provider's names also resolve by id and by
unique id prefix.

### 3.2 Context and bindings

1. A **scope** (a thread, a channel, a workspace) MAY **bind** a prefix to
   one or more values: `gh → [org/project]`, `code → [opgate/opgate]`.
2. Scopes form a chain, innermost first. The **nearest scope that binds a
   prefix decides**, and bindings do not merge across scopes.
3. An input needing a binding with none in force resolves to `unknown`, and
   the reason SHOULD say which binding is missing.

### 3.3 The order of resolution

A resolver MUST go **local first**, and only ask a provider about something
it has never seen:

1. **Short form.** If the input (exact, lowercased, or `#` + lowercased) is
   a short form held in the reader's view, it resolves to the holder. Done.
2. **Id.** If the input is exactly a known id, it resolves to it. Done.
3. **Every other reading, pooled.** Collect at once:
   - known ids the input is a prefix of (at least 3 body characters);
   - every registered provider's parse of the input in context, each matched
     against known records by current address or alias (when the candidate
     carries an address), falling back to key (when the candidate carries a
     key).

   Follow `same_as` chains with cycle protection, and remove duplicates (two
   readings naming one canonical record are one reading).
4. **Decide.** No reading: **unknown**. More than one: **ambiguous** (refuse
   with candidates, write nothing, ask no provider). Exactly one reading of a
   known record:
   - If `len(record.SplitInto) > 0`: fail loud with **`split`** (§3.7).
   - Otherwise: **`resolved`** (carrying `retired` and `fingerprint` if set),
     with no provider asked.
5. **New.** Exactly one reading of something the store has never seen: ask
   the provider (§3.6 for what happens when it cannot be asked), then mint.
   If the answer's key is already held, follow `same_as`, check `split_into`,
   and otherwise update the existing record and add the typed address as an
   alias.

### 3.4 A resolution is a record

1. A resolution MUST be made when the reference is written, in the writer's
   context, and stored with it as facts (§2.4).
2. A reader MUST NOT re-resolve a stored input from its own or current
   context.
3. A resolution records `how`: `short`, `id`, `id-prefix`, `address`,
   `alias`, `key`, `lookup`, `provisional`, `routed`, or `split`; and `via`,
   the binding used, as `prefix=value@scope`. A reader MUST also accept
   `label` as a legacy spelling of `short`; a writer emits only `short`.

### 3.5 Outcomes

| outcome | when | writes |
|---|---|---|
| `resolved` | exactly one non-split reading (may carry `retired: true`) | possibly a new record |
| `split` | target record has `split_into` (`300 Multiple Choices`); fails loud with parent `Resolution` (`how: "split"`) and `split_into` | nothing |
| `ambiguous` | two or more distinct readings | nothing |
| `unknown` | none, or the provider answered that it does not exist | nothing |

A provider that **could not be asked** is not an outcome. It is never a
reason for a write to fail or to wait (§3.6).

### 3.6 Provisional ids and the upgrade

1. When a pinned thing is new and its provider cannot be asked (offline, no
   credential, rate limited, slow past the resolver's timeout), the resolver
   MUST NOT block. If the input carried the key (a node id, a deterministic
   `code`/`doc`/`skill`/`og` address, or a native guid), it mints from the
   key as usual. Otherwise it mints a **provisional** id from the address
   (`addr:<address>`), records it as provisional, and resolves.
2. When a later lookup succeeds (`Refresh`), the record is **upgraded**: it
   gains the real key, its address moves if the provider answered with
   another, and the old address becomes an alias. **The id stays the same.**
3. If the real key is already held by another id, the provisional record is
   marked `same_as` that id. Both ids keep resolving to the holder.

### 3.7 Refactor and lifecycle semantics (301 / 300 / 410)

Code symbols, document sections, skills, and tracked objects move, merge,
split, and get deleted. Graphlinks models these four refactor motions explicitly
using HTTP redirect semantics:

1. **Move (`301 Moved Permanently`) — `Resolver.Move(id, newAddr)`:**
   Moves `record.Address` into `record.Aliases`, sets `record.Address = newAddr`,
   releases `newAddr` from any other record's aliases, and persists the
   updated record. The id never changes. Old addresses keep resolving via
   `how: "alias"`, and `newAddr` resolves via `how: "address"`.
2. **Merge (`301 Moved Permanently`) — `Resolver.Merge(fromID, intoID)`:**
   Sets `from.SameAs = intoID`, copies `from`'s address and aliases onto the
   canonical target, and persists. Self-merges and any cycle across `same_as`
   or `split_into` MUST be rejected with `ErrCycle`. `SameAs` chains
   (`A → B → C`) are followed transparently with cycle protection on every
   lookup; a stored cycle returns `ErrCycle` and never loops infinitely.
3. **Split (`300 Multiple Choices`) — `Resolver.Split(fromID, into...)`:**
   Sets `from.SplitInto = into`, requiring at least two distinct, non-self
   successor IDs and rejecting cycles across `same_as` and `split_into`.
   A split MUST NOT silently pick one successor: every subsequent `Resolve`
   hitting `fromID` — whether by exact ID, ID prefix, address, alias, key,
   short form, or via a `same_as` chain — MUST fail loud and return:
   - `Outcome: "split"` (`OutcomeSplit`)
   - `Resolution`: the parent record's metadata with `How: "split"` (`HowSplit`)
   - `SplitInto`: the ordered list of successor IDs
4. **Retire (`410 Gone`) — `Resolver.Retire(id)`:**
   Sets `record.Retired = true` (deleted with no successor). Subsequent
   resolutions still return `Outcome: "resolved"` with `Resolution.Retired == true`
   so callers can flag stale or tombstoned references cleanly without losing
   historical graph links.
5. **Fingerprints:** `Record.Fingerprint` (copied onto `Resolution.Fingerprint`)
   optionally records a content or structure hash (e.g. AST signature hash or
   heading digest) so drift detectors can tell an intact target from a
   changed one.

### 3.8 Providers

A provider registers:

1. a **prefix**, unique in the registry (`[a-z][a-z0-9]{0,7}`).
2. its **kind**: `pinned` or `routed`.
3. its **input grammar**: `Parse(input, context) → candidates`, with no I/O.
4. **key lookup**: `Lookup(ctx, ref) → snapshot | ErrNotFound | ErrUnavailable`.
5. **public or private** (§1.1, rule 5).
6. optionally, display **forms** (`ShortFormer`) and whether its keys are
   native ids (`Native`).

## 4. Layer 4: Access

1. A link is visible to a reader only if **both ends** are.
2. An external **snapshot** fetched once is visible to readers of the scope
   where the link was made.
3. **Live** data and **write-back** MUST use the reader's own credential.
4. A private source's ids reveal nothing (§1.1, rule 5); its addresses and
   fingerprints do, so `Resolution.Facts()` omits `input`, `address`, `via`,
   and `fingerprint` when `Private` is true.

## 5. Layer 5: Profiles

### 5.1 GitHub (`providers/github`)

Prefix `gh`, **pinned**, public by default (`PrivateSource` configurable).
Key: the issue's or pull request's **database id**, written `gh:issue:<id>`
or `gh:pr:<id>`. GraphQL `node_id` is kept as a lookup **hint** (`node_id`),
never as the key, because transferred issues change `node_id` while keeping
`databaseId`. Address: `gh:owner/repo#number`, lowercased.

Inputs: `#gh-123` / `gh-123` (via `gh` context binding), `owner/repo#123`,
`gh:owner/repo#123`, GitHub issue/PR URLs, `gh:issue:<id>` / `gh:pr:<id>`,
new-format node ids (`I_…`, `PR_…`), and legacy node ids (`MD…`).

### 5.2 Code (`providers/code`)

Prefix `code`, **pinned**, public by default (`PrivateSource` configurable).
Canonical address:
- Symbol: `code:<repo>:<path>:{Symbol.member}`
- File: `code:<repo>:<path>`

`<repo>` is lowercased (`opgate/opgate`); `<path>` is cleaned relative to
repo root (rejecting `..` traversal) and preserves case; `{Symbol.member}`
preserves case.

Key: deterministic `Key = Key(address)`. `Parse` carries both `Address` and
`Key`, and `Lookup` is offline-friendly by default (returning `Snapshot{Key, Address}`
with no I/O, or delegating to an optional `Source` hook). Inputs also accept
repo-relative short forms (`code:<path>:{Symbol.member}`, `code:<path>`) when
context binds `"code"`. Refactors (`Move`, `Merge`, `Split`, `Retire`) update
addresses, aliases, `SameAs`, `SplitInto`, and `Retired` while preserving the
minted `code-…` id.

### 5.3 Docs (`providers/doc`)

Prefix `doc`, **pinned**, public by default (`PrivateSource` configurable).
Canonical address:
- Heading section: `doc:<repo>:<path>:#H1>H2`
- Whole document: `doc:<repo>:<path>`

`<repo>` is lowercased; `<path>` is cleaned and preserves case; heading
segments separated by `>` trim surrounding whitespace while preserving inner
text and case (`#H1 > H2` normalizes to `#H1>H2`). Both `doc:<repo>:<path>:#H1>H2`
and `doc:<repo>:<path>#H1>H2` are accepted, as well as bound short forms
(`doc:<path>:#H1>H2`, `doc:<path>`) when context binds `"doc"`.

Key: deterministic `Key = Key(address)`. Offline-friendly `Lookup` by default.

### 5.4 Skills (`providers/skill`)

Prefix `skill`, **pinned**, public by default (`PrivateSource` configurable).
Canonical address: `skill:<scope>:<name>`.

`<scope>` is lowercased (e.g. `opgate`, `opgate/opgate`, `global`). `<name>`
MUST strictly validate as a lowercase hyphenated skill name matching
`[a-z0-9-]+` (specifically `^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`; uppercase and
underscores are rejected). Bound short forms (`skill:<name>`) expand through
context's `"skill"` binding.

Key: deterministic `Key = Key(address)`. Offline-friendly `Lookup` by default.

### 5.5 Opgate (`providers/opgate`)

Prefix `og`, **pinned**, **native** (§1.1, rule 7), public by default
(`PrivateSource` configurable). Canonical address: `og:<handle>`.

Opgate gives every decision, project, proposal and principle an 8-character
base36 handle, unique across all of them and never changed. The handle is the
key, and the id is `og-<handle>`. The kind of object is read from its record and
MUST NOT be part of the id or address, so turning a decision into a project or
proposal changes neither. A principle made from a decision is a new object with
its own handle; Opgate records which decision it came from.

- `og:mkkhb7ur`, `og:dec-mkkhb7ur`, `og-mkkhb7ur` and `#og-mkkhb7ur` all name
  `og-mkkhb7ur`. (Opgate writes `dec-` before a handle of any kind.)
- Only Fray interprets unqualified `dec-…` and `#dec-…` decisions. Opgate
  neither parses these inputs nor claims them as display shortcuts.
- Bare 8-character words are NOT matched, so ordinary words never collide with
  handles.
- A private source has no native ids. Its ids are minted under the channel key,
  and an `og-…` id the store does not hold resolves to `unknown`, never to a
  handle.

A handle is unique within one Opgate installation. A store MUST NOT register two
installations under `og`.

Offline-friendly `Lookup` by default. Without a `Source`, a resolved `og-…` id
is well formed but not known to exist.
Display forms: `og:<handle>`, then `#<id>`. Start a fresh view when upgrading
from a prototype that already claimed bare shortcuts. Previously recorded
references keep their original IDs; never reinterpret historical evidence.

### 5.6 External / ecosystem profiles

- **Agents (`aap`):** routed provider for AAP `@name[.memory]~owner` (implemented in `fray`).
- **Fray native (`msg`, `thrd`, `tk`, `dec`):** pinned native-ID providers (implemented in `fray`).
- **Linear (`lin`):** pinned private provider keyed by Linear issue UUID.

## 6. Conformance

`testdata/vectors/*.json` are the contract:

- `mint.json`: exact minted ids across public, private (HMAC), and lengths 6–8, cross-checked against an independent Python implementation.
- `github.json`: GitHub bindings, rename, transfer, web redirect, offline provisional upgrade, and ambiguity.
- `private.json`: HMAC minting under `channel_key`.
- `short-forms.json`: sticky per-view short forms, lengthening on collision, and typed-back resolution.
- `legacy-how-label.json`: backward-compatible decoding of stored `how: "label"` as `how: "short"`.
- `refactor.json`: `301` move, `301` merge chain (`A → B → C`), `300` split fan-out (`outcome: "split"` + `split_into` across ID, address, alias, and short form), `410` retire (`retired: true`), and cycle guards.
- `code-doc-skill.json`: `code:`, `doc:`, `skill:`, and `og:` parsing, normalization, validation, deterministic minting, and resolution.

The Go conformance runner is `vectors_test.go`.

## 7. Reference implementation

| package / symbol | purpose |
|---|---|
| `graphlinks.Key`, `ID`, `Address`, `ShortForm`, `Kind`, `Outcome`, `How`, `Context`, `Resolution`, `Result`, `Fact` | core value types and envelope facts (`FactRef`, `FactResolution`) |
| `graphlinks.Mint(prefix, input, channelKey, n)` | §1.1 deterministic public / private id minting |
| `graphlinks.Registry`, `Provider`, `ShortFormer`, `Native` | §3.8 provider registry |
| `graphlinks.Resolver.Resolve(ctx, input, context)` | §3.3 local-first resolution (`Resolved`, `OutcomeSplit`, `Ambiguous`, `Unknown`) |
| `graphlinks.Resolver.Move`, `Merge`, `Split`, `Retire` | §3.7 `301` / `300` / `410` refactor and lifecycle motions with cycle protection |
| `graphlinks.Resolver.Refresh`, `ShortForm` | §1.2, §1.3, §3.6 refresh, upgrade, and sticky short forms |
| `graphlinks.State`, `MemState`, `Overlay` | persistence interface, in-memory store, and dry-run overlay |
| `graphlinks.EdgeKind`, `Link`, `PointerRecord`, `MarshalPointersJSONL`, `UnmarshalPointersJSONL` | §2 graph links and deterministic sorted `.opgate/pointers.jsonl` schema |
| `github.com/opgate/graphlinks/providers/github` | §5.1 GitHub provider (`Fake`, `credential.go`) |
| `github.com/opgate/graphlinks/providers/code` | §5.2 code file/symbol provider |
| `github.com/opgate/graphlinks/providers/doc` | §5.3 documentation file/heading provider |
| `github.com/opgate/graphlinks/providers/skill` | §5.4 agent skill provider |
| `github.com/opgate/graphlinks/providers/opgate` | §5.5 opgate handle provider |

### Portable assertion conformance

`testdata/assertions.json` contains independent replay cases. Each `events`
array is the complete input under the default same-principal rule. Compare
`expect` with the sorted **event IDs** (ascending UTF-8 byte order) for active, pending, rejected and
conflicting events, and with the map of assertion ID to sorted withdrawal
IDs (`withdrawn`). Use empty lists and maps for absent categories. The
same answer is required on reordered or repeated delivery. Compare RFC 3339
instants, not timezone spellings, without losing nanoseconds. Do not use a
millisecond date or a database timestamp alone to check envelope equality.

The fixture domain is a collection of **decoded** envelopes, not an admission
API. Optional string fields use the empty string for absence; do not trim or
normalize nonblank values before comparing. Blank means empty or entirely
Unicode `White_Space`. The zero instant `0001-01-01T00:00:00Z` represents
missing time. Conflict detection precedes shape checks, which in turn precede
pending-target classification. Retries cannot clear a conflict. These rules
also apply to malformed rows retained for replay; they do not grant permission
to admit malformed IDs, principals, or endpoints.

Portable fixtures use RFC 3339 timestamps with uppercase T and Z or explicit numeric offset, at most nine fractional
digits and no leap seconds. More precise wire inputs are outside this test
profile: an adapter must not silently truncate precision and then infer
identity. The fixtures compare projected IDs, not payload fidelity, server
admission, or custom authority.

Two independent readers consume this **same file** from the repository root:

```sh
go test -run '^TestAssertionVectors$' .
cargo test --locked --manifest-path conformance/rust/Cargo.toml --lib shared_assertion_vectors
```

The test-only Rust reader groups distinct envelopes by ID before partitioning
assertions and withdrawals. It exercises each case rotated to every possible
starting position, then reversed with duplicate delivery. No Go executable,
server, network service or installed mlld is needed to run the Rust reader.

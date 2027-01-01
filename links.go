package graphlinks

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// EdgeKind names the semantic relationship between two Graphlinks IDs (Graphlinks §2).
// Edge kinds are an open set; readers ignore kinds they do not recognize.
type EdgeKind string

const (
	EdgeDecides    EdgeKind = "decides"
	EdgeDocuments  EdgeKind = "documents"
	EdgeAppliesTo  EdgeKind = "applies_to"
	EdgeRestsOn    EdgeKind = "rests_on"
	EdgeExtends    EdgeKind = "extends"
	EdgeReferences EdgeKind = "references"
)

// Link is a directed, provenance-bearing edge between two Graphlinks IDs.
type Link struct {
	From    ID        `json:"from"`
	To      ID        `json:"to"`
	Kind    EdgeKind  `json:"kind"`
	By      string    `json:"by,omitempty"`
	At      time.Time `json:"ts,omitzero"`
	Derived bool      `json:"derived,omitempty"`
}

// SortKey returns a deterministic sort key for Link records.
func (l Link) SortKey() string {
	return strings.Join([]string{string(l.From), string(l.Kind), string(l.To), l.By}, "\x00")
}

// PointerOp is the kind of entry in a .opgate/pointers.jsonl file.
type PointerOp string

const (
	PointerPin    PointerOp = "pin"
	PointerMove   PointerOp = "move"
	PointerMerge  PointerOp = "merge"
	PointerSplit  PointerOp = "split"
	PointerRetire PointerOp = "retire"
)

// PointerRecord is one JSONL line in .opgate/pointers.jsonl, capturing a
// pinned Graphlinks target or a refactor/lifecycle motion (301 move/merge, 300
// split, 410 retire). Writers sort records by SortKey so concurrent git
// edits to different targets stay merge-friendly.
type PointerRecord struct {
	Op          PointerOp `json:"op"`
	ID          ID        `json:"id"`
	Prefix      string    `json:"prefix,omitempty"`
	Key         Key       `json:"key,omitempty"`
	Address     Address   `json:"address,omitempty"`
	FromAddress Address   `json:"from_address,omitempty"`
	ToAddress   Address   `json:"to_address,omitempty"`
	Into        ID        `json:"into,omitempty"`
	SplitInto   []ID      `json:"split_into,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	By          string    `json:"by,omitempty"`
	At          time.Time `json:"ts,omitzero"`
	Note        string    `json:"note,omitempty"`
}

func pointerOpRank(op PointerOp) string {
	switch op {
	case PointerPin:
		return "0:pin"
	case PointerMove:
		return "1:move"
	case PointerMerge:
		return "2:merge"
	case PointerSplit:
		return "3:split"
	case PointerRetire:
		return "4:retire"
	default:
		return "9:" + string(op)
	}
}

// SortKey returns a deterministic sort key for merge-friendly sorted JSONL.
// Entries are grouped by ID first so edits to distinct targets land on
// disjoint lines, then ordered by lifecycle operation, timestamp, and target
// addresses/IDs.
func (p PointerRecord) SortKey() string {
	ts := ""
	if !p.At.IsZero() {
		ts = p.At.UTC().Format(time.RFC3339Nano)
	}
	split := make([]string, len(p.SplitInto))
	for i, id := range p.SplitInto {
		split[i] = string(id)
	}
	return strings.Join([]string{
		string(p.ID),
		pointerOpRank(p.Op),
		ts,
		string(p.Address),
		string(p.FromAddress),
		string(p.ToAddress),
		string(p.Into),
		strings.Join(split, ","),
	}, "\x00")
}

// Validate checks that a PointerRecord carries the fields required by its Op.
func (p PointerRecord) Validate() error {
	if p.ID == "" {
		return fmt.Errorf("%w: pointer record missing id", ErrInvalidRefactor)
	}
	switch p.Op {
	case PointerPin:
		if p.Address == "" {
			return fmt.Errorf("%w: pin record for %s missing address", ErrInvalidRefactor, p.ID)
		}
	case PointerMove:
		if p.ToAddress == "" {
			return fmt.Errorf("%w: move record for %s missing to_address", ErrInvalidRefactor, p.ID)
		}
	case PointerMerge:
		if p.Into == "" {
			return fmt.Errorf("%w: merge record for %s missing into id", ErrInvalidRefactor, p.ID)
		}
		if p.Into == p.ID {
			return fmt.Errorf("%w: merge record for %s targets itself", ErrCycle, p.ID)
		}
	case PointerSplit:
		if len(p.SplitInto) < 2 {
			return fmt.Errorf("%w: split record for %s requires at least 2 successors", ErrInvalidRefactor, p.ID)
		}
		seen := make(map[ID]bool, len(p.SplitInto))
		for _, s := range p.SplitInto {
			if s == "" {
				return fmt.Errorf("%w: split record for %s has empty successor", ErrInvalidRefactor, p.ID)
			}
			if s == p.ID {
				return fmt.Errorf("%w: split record for %s targets itself", ErrCycle, p.ID)
			}
			if seen[s] {
				return fmt.Errorf("%w: split record for %s has duplicate successor %s", ErrInvalidRefactor, p.ID, s)
			}
			seen[s] = true
		}
	case PointerRetire:
		// ID is sufficient.
	default:
		return fmt.Errorf("%w: unknown pointer op %q", ErrInvalidRefactor, p.Op)
	}
	return nil
}

// SortPointerRecords sorts recs in place by PointerRecord.SortKey.
func SortPointerRecords(recs []PointerRecord) {
	slices.SortFunc(recs, func(a, b PointerRecord) int {
		return strings.Compare(a.SortKey(), b.SortKey())
	})
}

// MarshalPointersJSONL validates, sorts by SortKey, and encodes recs as
// deterministic newline-delimited JSON suitable for .opgate/pointers.jsonl.
func MarshalPointersJSONL(recs []PointerRecord) ([]byte, error) {
	sorted := make([]PointerRecord, len(recs))
	for i, rec := range recs {
		if err := rec.Validate(); err != nil {
			return nil, err
		}
		rec.SplitInto = slices.Clone(rec.SplitInto)
		sorted[i] = rec
	}
	SortPointerRecords(sorted)
	var buf bytes.Buffer
	for _, rec := range sorted {
		b, err := json.Marshal(rec)
		if err != nil {
			return nil, err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// UnmarshalPointersJSONL parses newline-delimited JSON pointer records,
// skipping empty lines and validating each entry.
func UnmarshalPointersJSONL(data []byte) ([]PointerRecord, error) {
	var out []PointerRecord
	sc := bufio.NewScanner(bytes.NewReader(data))
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec PointerRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("pointers.jsonl line %d: %w", lineNo, err)
		}
		if err := rec.Validate(); err != nil {
			return nil, fmt.Errorf("pointers.jsonl line %d: %w", lineNo, err)
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

package graphlinks

import (
	"slices"
	"strings"
	"time"
)

// LinkEvent is one admitted event, not an authorization request. The adapter
// supplies a globally qualified immutable event ID, authenticated principal
// and time from its envelope. Never trust these fields from user content.
// An assertion names its endpoints and kind. A withdrawal instead names the
// event ID of one assertion. Derived links are not events in this log.
type LinkEvent struct {
	ID        string    `json:"id"`
	By        string    `json:"by"`
	At        time.Time `json:"ts"`
	From      ID        `json:"from,omitempty"`
	To        ID        `json:"to,omitempty"`
	Kind      EdgeKind  `json:"kind,omitempty"`
	Withdraws string    `json:"withdraws,omitempty"`
}

// LinkView is a projection, not a replacement for the input history.
// Slices are sorted by event ID. Withdrawn maps an assertion to all accepted
// withdrawals; Pending and Rejected contain the acting event IDs.
type LinkView struct {
	Active                       []LinkEvent
	Withdrawn                    map[string][]string
	Pending, Rejected, Conflicts []string
}

func (e LinkEvent) valid() bool {
	if strings.TrimSpace(e.ID) == "" || strings.TrimSpace(e.By) == "" || e.At.IsZero() {
		return false
	}
	if e.Withdraws != "" {
		return strings.TrimSpace(e.Withdraws) != "" && e.From == "" && e.To == "" && e.Kind == "" && e.Withdraws != e.ID
	}
	return strings.TrimSpace(string(e.From)) != "" && strings.TrimSpace(string(e.To)) != "" && strings.TrimSpace(string(e.Kind)) != ""
}

// ReplayLinks reduces a complete collection, including out-of-order arrivals.
// A nil authorize allows only the same authenticated principal. A non-nil
// authorizer replaces that rule and must use recorded authority, not today's
// membership. Callers retain the events and apply reader visibility separately.
func ReplayLinks(events []LinkEvent, authorize func(withdrawal, assertion LinkEvent) bool) LinkView {
	byID := make(map[string]LinkEvent, len(events))
	conflicts := make(map[string]bool)
	var ids []string
	for _, e := range events {
		e.At = e.At.UTC()
		if old, ok := byID[e.ID]; ok {
			if old != e {
				conflicts[e.ID] = true
			}
			continue
		}
		ids = append(ids, e.ID)
		byID[e.ID] = e
	}
	slices.Sort(ids)
	v := LinkView{Withdrawn: make(map[string][]string)}
	for _, id := range ids {
		e := byID[id]
		switch {
		case conflicts[id]:
			v.Conflicts = append(v.Conflicts, id)
		case !e.valid():
			v.Rejected = append(v.Rejected, id)
		case e.Withdraws != "":
			a, found := byID[e.Withdraws]
			if !found {
				v.Pending = append(v.Pending, id)
				continue
			}
			if conflicts[a.ID] || !a.valid() || a.Withdraws != "" {
				v.Rejected = append(v.Rejected, id)
				continue
			}
			allowed := a.By == e.By
			if authorize != nil {
				allowed = authorize(e, a)
			}
			if !allowed {
				v.Rejected = append(v.Rejected, id)
				continue
			}
			v.Withdrawn[a.ID] = append(v.Withdrawn[a.ID], id)
		}
	}
	for _, id := range ids {
		e := byID[id]
		if !conflicts[id] && e.valid() && e.Withdraws == "" && len(v.Withdrawn[id]) == 0 {
			v.Active = append(v.Active, e)
		}
	}
	return v
}

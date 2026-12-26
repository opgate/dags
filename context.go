package graphlinks

import "fmt"

// Scope is one level of context: a thread, a channel, or a repository. Its
// bindings make short input resolve, e.g. "gh" → ["org/project"] lets
// "#gh-123" mean org/project#123.
type Scope struct {
	Name     string              `json:"name"`
	Bindings map[string][]string `json:"bindings,omitempty"`
}

// Context is everything that makes one input mean one thing: the chain of
// scopes it was written in (innermost first, so a thread before its channel)
// and the View, the namespace its short forms are sticky in (usually the channel).
type Context struct {
	View   string  `json:"view,omitempty"`
	Scopes []Scope `json:"scopes,omitempty"`
}

// Bound returns the values bound to prefix by the nearest scope that binds
// it, and that scope's name. Scopes do not merge: a thread that binds "gh"
// replaces its channel's binding rather than adding to it, so what a short
// input means can be read from one place.
func (c Context) Bound(prefix string) ([]string, string) {
	for _, s := range c.Scopes {
		if v, ok := s.Bindings[prefix]; ok {
			return v, s.Name
		}
	}
	return nil, ""
}

// Via describes a binding the way a resolution records it.
func Via(prefix, value, scope string) string {
	return fmt.Sprintf("%s=%s@%s", prefix, value, scope)
}

// ContextFor builds a Context from persisted bindings: view is the
// short-form namespace, scopes are scope names innermost first.
func ContextFor(st State, view string, scopes ...string) (Context, error) {
	c := Context{View: view}
	for _, name := range scopes {
		b, err := st.Bindings(name)
		if err != nil {
			return Context{}, err
		}
		c.Scopes = append(c.Scopes, Scope{Name: name, Bindings: b})
	}
	return c, nil
}

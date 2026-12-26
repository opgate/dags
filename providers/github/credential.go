package github

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Credential sources. Each returns a token or an error, and none ever puts
// the token in its error: errors are logged, tokens never are.
//
// A source is a func() (string, error), so Provider.Token takes any of them,
// a Chain of them, or something else entirely (a per-reader credential for
// live reads and write-back, Graphlinks §4.3).

// ErrNoCredential: no source had a token.
var ErrNoCredential = errors.New("github: no credential")

// FromEnv reads the first of names that is set.
func FromEnv(names ...string) func() (string, error) {
	return func() (string, error) {
		for _, n := range names {
			if v := strings.TrimSpace(os.Getenv(n)); v != "" {
				return v, nil
			}
		}
		return "", ErrNoCredential
	}
}

// FromGHCLI asks the gh CLI (`gh auth token`). Its output is the token, so
// only the fact that it failed is reported.
func FromGHCLI() func() (string, error) {
	return func() (string, error) {
		out, err := exec.Command("gh", "auth", "token").Output()
		if err != nil {
			return "", errors.New("github: gh auth token failed")
		}
		t := strings.TrimSpace(string(out))
		if t == "" {
			return "", ErrNoCredential
		}
		return t, nil
	}
}

// Chain returns the first token any source gives.
func Chain(sources ...func() (string, error)) func() (string, error) {
	return func() (string, error) {
		for _, s := range sources {
			if t, err := s(); err == nil && t != "" {
				return t, nil
			}
		}
		return "", ErrNoCredential
	}
}

// Cached remembers a token for ttl, and a failure for ttl/10 (so a machine
// with no credential does not spawn gh on every lookup, and one that signs in
// is noticed soon).
func Cached(src func() (string, error), ttl time.Duration) func() (string, error) {
	var mu sync.Mutex
	var tok string
	var err error
	var until time.Time
	return func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if time.Now().Before(until) {
			return tok, err
		}
		tok, err = src()
		if err != nil {
			until = time.Now().Add(ttl / 10)
		} else {
			until = time.Now().Add(ttl)
		}
		return tok, err
	}
}

// EnvToken reads GH_TOKEN, then GITHUB_TOKEN, then `gh auth token`.
func EnvToken() (string, error) {
	return Chain(FromEnv("GH_TOKEN", "GITHUB_TOKEN"), FromGHCLI())()
}

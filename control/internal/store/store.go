// Package store persists what the dashboard edits.
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/gateway"
	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/rules"
	"blood-mqtt/control/internal/types"
)

// State is everything the dashboard edits apart from the bridges. It lives in
// <config>.state.json, owner-only.
type State struct {
	Rules    []rules.Rule    `json:"rules"`
	Schemas  []rules.Schema  `json:"schemas"`
	Rewrites []rules.Rewrite `json:"rewrites"`
	Auto     []rules.AutoSub `json:"auto_subscribe"`
	Banned   []auth.Ban      `json:"banned"`
	Auth     []auth.Backend  `json:"auth"`
	Users    []auth.User     `json:"users"`
	ACL      auth.ACL        `json:"acl"`
	// Applied is what the running broker enforces: ACL plus backend rows.
	Applied auth.ACL `json:"acl_applied"`
	// AppliedFrom is ACL as it was then; a difference is not applied yet.
	AppliedFrom auth.ACL `json:"acl_applied_from"`

	OTel     observability.OTelConfig  `json:"otel"`
	Gateways map[string]gateway.Config `json:"gateways,omitempty"`
}

type Store struct {
	path string
	mu   sync.Mutex
	s    State
}

func Open(path string) (*Store, error) {
	st := &Store{path: path}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		st.s.Auth = []auth.Backend{{Type: "builtin"}, {Type: "jwt"}}
		st.s.ACL.Fallback, st.s.Applied.Fallback, st.s.AppliedFrom.Fallback = "allow", "allow", "allow"
		return st, nil
	case err != nil:
		return nil, err
	}
	// Starting with empty access rules after a bad edit would open the broker.
	if err := json.Unmarshal(raw, &st.s); err != nil {
		return nil, errors.New(path + " is not valid JSON")
	}
	return st, nil
}

// Get copies the state.
func (st *Store) Get() State {
	st.mu.Lock()
	defer st.mu.Unlock()
	raw, _ := json.Marshal(st.s)
	var out State
	_ = json.Unmarshal(raw, &out)
	return out
}

// Update applies change and writes the file; nothing changes when either fails.
func (st *Store) Update(change func(*State) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	raw, err := json.Marshal(st.s)
	if err != nil {
		return err
	}
	var next State
	if err := json.Unmarshal(raw, &next); err != nil {
		return err
	}
	if err := change(&next); err != nil {
		return err
	}
	out, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(st.path), ".blood-mqtt-state-*")
	if err != nil {
		return &types.SaveError{Err: err}
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(out)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), st.path)
	}
	if err != nil {
		return &types.SaveError{Err: err}
	}
	st.s = next
	return nil
}

// AppliedACL and IsBanned are read for every message, so they do not copy the
// whole state.
func (st *Store) AppliedACL() auth.ACL {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.Applied
}

func (st *Store) IsBanned(clientID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	return slices.ContainsFunc(st.s.Banned, func(b auth.Ban) bool { return b.By == "clientid" && b.Value == clientID && b.Live(now) })
}

func (st *Store) IsBannedIP(ip string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	now, want := time.Now(), net.ParseIP(ip)
	return slices.ContainsFunc(st.s.Banned, func(b auth.Ban) bool { return b.By == "ip" && want.Equal(net.ParseIP(b.Value)) && b.Live(now) })
}

// credentials is what a login is checked against.
func (st *Store) Credentials() ([]auth.Backend, []auth.User) {
	s := st.Get()
	return s.Auth, s.Users
}

// The rest is what the other modules read of the saved state.

func (st *Store) SavedRules() []rules.Rule            { return st.Get().Rules }
func (st *Store) SavedSchemas() []rules.Schema        { return st.Get().Schemas }
func (st *Store) SavedRewrites() []rules.Rewrite      { return st.Get().Rewrites }
func (st *Store) SavedOTel() observability.OTelConfig { return st.Get().OTel }

// Publishes judges a publish by the access rules the broker enforces.
func (st *Store) Publishes(username, clientID, topic string) bool {
	return st.AppliedACL().Publishes(username, clientID, topic)
}

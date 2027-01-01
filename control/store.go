package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// State is everything the dashboard edits apart from the bridges. It lives in
// <config>.state.json, owner-only.
type State struct {
	Rules    []Rule    `json:"rules"`
	Schemas  []Schema  `json:"schemas"`
	Rewrites []Rewrite `json:"rewrites"`
	Auto     []AutoSub `json:"auto_subscribe"`
	Banned   []Ban     `json:"banned"`
	Auth     []Backend `json:"auth"`
	Users    []User    `json:"users"`
	ACL      ACL       `json:"acl"`
	// Applied is what the running broker enforces: ACL plus backend rows.
	Applied ACL `json:"acl_applied"`
	// AppliedFrom is ACL as it was then; a difference is not applied yet.
	AppliedFrom ACL `json:"acl_applied_from"`

	OTel     OTelConfig         `json:"otel"`
	Gateways map[string]Gateway `json:"gateways,omitempty"`
}

type Store struct {
	path string
	mu   sync.Mutex
	s    State
}

func openStore(path string) (*Store, error) {
	st := &Store{path: path}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		st.s.Auth = []Backend{{Type: "builtin"}, {Type: "jwt"}}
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
		return &saveError{err}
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
		return &saveError{err}
	}
	st.s = next
	return nil
}

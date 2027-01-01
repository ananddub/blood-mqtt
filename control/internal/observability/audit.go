package observability

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"sync"
)

// AuditEntry is one change somebody made, or was refused.
type AuditEntry struct {
	Time   int64          `json:"time"` // ms
	Actor  string         `json:"actor"`
	Role   string         `json:"role"`
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Status int            `json:"status"`
	Remote string         `json:"remote"`
	Detail map[string]any `json:"detail,omitempty"`
}

const (
	auditKeep    = 1000
	auditMaxSize = 8 << 20
)

// Audit keeps the latest entries in memory and appends each to an owner-only
// JSON-lines file, which is renamed to .1 when it grows large.
type Audit struct {
	Path    string
	mu      sync.Mutex
	entries []AuditEntry
}

func OpenAudit(path string) (*Audit, error) {
	a := &Audit{Path: path}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var e AuditEntry
		if json.Unmarshal(line, &e) == nil && e.Time != 0 {
			a.entries = append(a.entries, e)
		}
	}
	a.trim()
	return a, nil
}

func (a *Audit) trim() {
	if n := len(a.entries) - auditKeep; n > 0 {
		a.entries = slices.Delete(a.entries, 0, n)
	}
}

func (a *Audit) Add(e AuditEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	a.trim()
	if s, err := os.Stat(a.Path); err == nil && s.Size() > auditMaxSize {
		_ = os.Rename(a.Path, a.Path+".1")
	}
	line, _ := json.Marshal(e)
	f, err := os.OpenFile(a.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(line, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		log.Printf("cannot write the audit log: %v", err)
	}
}

// List is newest first.
func (a *Audit) List() []AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := append([]AuditEntry{}, a.entries...)
	slices.Reverse(out)
	return out
}

package auth

import (
	"crypto/rand"
	"maps"

	"blood-mqtt/control/internal/redact"
	"blood-mqtt/control/internal/types"
)

// publicBackends hides what the stored backends keep secret.
func PublicBackends(list []Backend) []Backend {
	out := []Backend{}
	for _, b := range list {
		if b.URL != "" {
			b.URL = redact.URL(b.URL)
		}
		b.Headers = maps.Clone(b.Headers)
		for k := range b.Headers {
			b.Headers[k] = types.Hidden
		}
		out = append(out, b)
	}
	return out
}

// restoreSecrets puts the stored secrets back where the client returned a
// redacted value unchanged, and gives new backends an ID.
func RestoreSecrets(next, old []Backend) {
	for i := range next {
		n := &next[i]
		for _, o := range old {
			if o.Type != n.Type || (n.ID != "" && o.ID != n.ID) {
				continue
			}
			if o.URL != "" && n.URL == redact.URL(o.URL) {
				n.URL = o.URL
			}
			// Headers follow the URL, so a new host never gets an old secret.
			for k, v := range n.Headers {
				if v == types.Hidden && n.URL == o.URL {
					n.Headers[k] = o.Headers[k]
				}
			}
		}
		if n.ID == "" {
			n.ID = rand.Text()
		}
	}
}

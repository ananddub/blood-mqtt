package auth

import (
	"log"
	"sync"
	"time"
)

var lastLogged sync.Map

// logLimited logs one message at most once in ten seconds: failed logins come
// as fast as clients retry.
func logLimited(message string) {
	now := time.Now()
	if at, ok := lastLogged.Load(message); ok && now.Sub(at.(time.Time)) < 10*time.Second {
		return
	}
	lastLogged.Store(message, now)
	log.Print(message)
}

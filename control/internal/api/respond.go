package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}

// update saves a change of state and answers with no content.
func (a *Server) update(w http.ResponseWriter, status int, change func(*store.State) error, after func()) bool {
	if err := a.Control.Store.Update(change); err != nil {
		fail(w, err)
		return false
	}
	if after != nil {
		after()
	}
	if status == 204 {
		w.WriteHeader(204)
	}
	return true
}

// fail answers for an error of the control plane.
func fail(w http.ResponseWriter, err error) {
	var se *types.SaveError
	var he httpError
	switch {
	case errors.As(err, &he):
		writeError(w, he.status, he.code, he.message)
	case errors.As(err, &se):
		log.Printf("cannot save: %v", se.Err)
		writeError(w, 500, "save_failed", "the state file could not be written")
	default:
		writeError(w, 422, "invalid", err.Error())
	}
}

type httpError struct {
	status        int
	code, message string
}

func (e httpError) Error() string { return e.message }

func notFound(what string) error { return httpError{404, "not_found", "there is no such " + what} }

func read[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&v); err != nil {
		writeError(w, 400, "invalid_json", "the body is not the expected JSON")
		return v, false
	}
	return v, true
}

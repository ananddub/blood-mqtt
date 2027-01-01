package api

import "blood-mqtt/control/internal/auth"

// Request bodies that no other package has a type for.

type traceRequest struct {
	ClientID string `json:"client_id" validate:"required_without=Topic,maxbytes=512"`
	Topic    string `json:"topic"`
}

func (traceRequest) validationMessage() string {
	return "give a client_id of at most 512 bytes, a topic filter or both"
}

type banRequest struct {
	auth.Ban
	Seconds int64 `json:"seconds" validate:"min=0"`
}

type userRequest struct {
	Username string `json:"username" validate:"required,maxbytes=256"`
	Password string `json:"password" validate:"required,minbytes=8,maxbytes=1024"`
}

func (userRequest) validationMessage() string {
	return "give a username and a password of at least 8 characters"
}

type tokenRequest struct {
	Sub  string `json:"sub" validate:"required,maxbytes=128"`
	Role string `json:"role" validate:"required,oneof=viewer operator admin"`
	// TTL is 0 for the default of 8 hours, else a minute to 30 days.
	TTL int64 `json:"ttl_seconds" validate:"omitempty,min=60,max=2592000"`
}

func (tokenRequest) validationMessage() string {
	return "give sub, a role (viewer, operator or admin) and ttl_seconds from 60 to 30 days"
}

func (banRequest) validationMessage() string {
	return "give by (clientid or ip), a value of at most 1024 bytes and seconds of 0 or more"
}

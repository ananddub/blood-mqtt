package types

import (
	"regexp"
	"strconv"
	"time"
)

// NamePattern is what bridges, rules and schemas may be called.
var NamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// HeaderNamePattern is an HTTP header field name.
var HeaderNamePattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// SaveError marks a change that could not be written to disk.
type SaveError struct{ Err error }

func (e SaveError) Error() string { return e.Err.Error() }

// NewID is prefix and the current time in base 36.
func NewID(prefix string) string { return prefix + strconv.FormatInt(time.Now().UnixNano(), 36) }

// Hidden stands for a secret value in API answers.
const Hidden = "***"

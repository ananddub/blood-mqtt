package rules

import (
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	"blood-mqtt/control/internal/types"
)

// Action is one thing a rule does with a matching message.
type Action struct {
	Type   string `json:"type" validate:"required,oneof=bridge republish"` // bridge, republish
	Bridge string `json:"bridge,omitempty" validate:"required_if=Type bridge"`
	// Topic and Payload are templates: ${field.path} names a selected field or
	// a message field, and ${error} and ${bridge} the failure in a fallback.
	Topic   string `json:"topic,omitempty" validate:"required_if=Type republish"`
	Payload string `json:"payload,omitempty"`
	QoS     int    `json:"qos,omitempty"`
	Retain  bool   `json:"retain,omitempty"`
}

// Rule is a statement with its actions. Fallback runs when a bridge action
// gives up.
type Rule struct {
	ID       string   `json:"id"`
	SQL      string   `json:"sql" validate:"required"`
	Enabled  bool     `json:"enabled"`
	Schema   string   `json:"schema,omitempty"` // payloads that fail it skip the actions
	Actions  []Action `json:"actions" validate:"max=16,dive"`
	Fallback []Action `json:"fallback,omitempty" validate:"max=16,dive"`
}

type ruleStats struct {
	matched, passed, errors, invalid, ok, failed, fallback atomic.Uint64
	lastError                                              atomic.Pointer[string]
}

func (s *ruleStats) note(err string) { s.lastError.Store(&err) }

type compiledRule struct {
	Rule
	query  *Query
	stats  *ruleStats
	window *window // set on an enabled rule with a window
}

func compileRule(r Rule) (compiledRule, error) {
	c := compiledRule{Rule: r}
	if !types.NamePattern.MatchString(r.ID) || r.ID == "test" {
		return c, errors.New("the id must be 1 to 64 letters, digits, '_', '-' or '.', and not 'test'")
	}
	var err error
	if c.query, err = ParseSQL(r.SQL); err != nil {
		return c, fmt.Errorf("sql: %w", err)
	}
	if len(r.Actions) > 16 || len(r.Fallback) > 16 {
		return c, errors.New("too many actions")
	}
	for _, a := range slices.Concat(r.Actions, r.Fallback) {
		switch a.Type {
		case "bridge":
			if a.Bridge == "" {
				return c, errors.New("a bridge action needs a bridge")
			}
		case "republish":
			if a.Topic == "" || a.QoS < 0 || a.QoS > 1 {
				return c, errors.New("a republish action needs a topic and a QoS of 0 or 1")
			}
		default:
			return c, errors.New("an action is bridge or republish")
		}
	}
	return c, nil
}

// CheckRule says why a rule cannot be installed.
func CheckRule(r Rule) error {
	_, err := compileRule(r)
	return err
}

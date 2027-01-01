package rules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"time"

	"blood-mqtt/control/internal/types"
)

// env is what one message offers a query.
type env struct {
	msg      types.Message
	username string
	now      time.Time
	decoded  any
	parsed   bool
	schemas  *Schemas

	// item is the FOREACH name, bound to itemValue.
	item      string
	itemValue any
	// group is the window's messages while aggregates are computed.
	group []*env
}

// payload is the decoded JSON of the payload, or else its text.
func (e *env) payload() any {
	if !e.parsed {
		e.parsed = true
		dec := json.NewDecoder(bytes.NewReader(e.msg.Payload))
		var v any
		if dec.Decode(&v) == nil && !dec.More() {
			e.decoded = v
		} else {
			e.decoded = string(e.msg.Payload)
		}
	}
	return e.decoded
}

type expr interface{ eval(*env) (any, error) }

type (
	literal struct{ v any }
	path    struct {
		parts []any // string keys and int indexes
	}
	unary struct {
		op string
		x  expr
	}
	binary struct {
		op   string
		a, b expr
	}
	call struct {
		name string
		fn   function
		args []expr
	}
	inList struct {
		x    expr
		list []expr
		not  bool
	}
	like struct {
		x   expr
		re  *regexp.Regexp
		not bool
	}
	between struct {
		x, low, high expr
		not          bool
	}
	// match is =~ and !~; re is nil when the pattern is not a literal.
	match struct {
		x, pattern expr
		re         *regexp.Regexp
		not        bool
	}
	// caseOf is CASE: with a subject each when is a value to equal, without
	// one a condition.
	caseOf struct {
		subject, otherwise expr
		whens, thens       []expr
	}
	isNull struct {
		x   expr
		not bool
	}
)

type column struct {
	name string
	x    expr
}

// Query is a compiled statement.
type Query struct {
	all          bool
	columns      []column
	From         []string
	where        expr
	usesUsername bool

	// FOREACH: each gives the array, and incase filters its items.
	each   expr
	item   string
	incase expr

	groupBy []expr
	window  *windowSpec
}

// result is one message's worth of output, and the env its templates read.
type result struct {
	out map[string]any
	env *env
}

// maxItems bounds what one FOREACH can turn a message into.
const maxItems = 1000

func (q *Query) matches(e *env) (bool, error) {
	if q.where == nil {
		return true, nil
	}
	v, err := q.where.eval(e)
	return err == nil && truth(v), err
}

// Run applies the WHERE clause and, when it holds, builds the selected fields:
// one result for SELECT, one for each item FOREACH keeps. A windowed query is
// run over its window by aggregateRows instead.
func (q *Query) Run(e *env) ([]result, error) {
	if ok, err := q.matches(e); err != nil || !ok {
		return nil, err
	}
	if q.each == nil {
		out, err := q.selected(e)
		if err != nil {
			return nil, err
		}
		return []result{{out, e}}, nil
	}
	v, err := q.each.eval(e)
	if err != nil {
		return nil, err
	}
	items, _ := v.([]any)
	if len(items) > maxItems {
		return nil, fmt.Errorf("FOREACH: more than %d items", maxItems)
	}
	// Decoded once here, not once per item.
	e.payload()
	var results []result
	size := 0
	for _, item := range items {
		ie := *e
		ie.item, ie.itemValue = q.item, item
		if q.incase != nil {
			v, err := q.incase.eval(&ie)
			if err != nil {
				return nil, err
			}
			if !truth(v) {
				continue
			}
		}
		out, err := q.selected(&ie)
		if err != nil {
			return nil, err
		}
		// Every item can carry the whole payload, so the total is bounded too.
		b, err := json.Marshal(out)
		if err != nil {
			return nil, err
		}
		if size += len(b); size > 8*maxString {
			return nil, errors.New("FOREACH: the output is too large")
		}
		results = append(results, result{out, &ie})
	}
	return results, nil
}

// selected builds the fields of one output. * is every field of the message,
// or in FOREACH the fields of the item.
func (q *Query) selected(e *env) (map[string]any, error) {
	out := map[string]any{}
	switch {
	case q.all && q.each != nil:
		if m, ok := e.itemValue.(map[string]any); ok {
			maps.Copy(out, m)
		} else {
			out[q.item] = e.itemValue
		}
	case q.all:
		out["topic"], out["clientid"], out["username"] = e.msg.Topic, e.msg.ClientID, e.username
		out["qos"], out["timestamp"], out["payload"] = float64(e.msg.QoS), float64(e.now.UnixMilli()), e.payload()
	}
	for _, c := range q.columns {
		v, err := c.x.eval(e)
		if err != nil {
			return nil, err
		}
		out[c.name] = v
	}
	return out, nil
}

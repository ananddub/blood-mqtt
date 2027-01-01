package rules

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

func (l literal) eval(*env) (any, error) { return l.v, nil }

func (p path) eval(e *env) (any, error) {
	var v any
	switch root := p.parts[0]; root {
	case e.item:
		v = e.itemValue
	case "topic":
		v = e.msg.Topic
	case "clientid":
		v = e.msg.ClientID
	case "username":
		v = e.username
	case "qos":
		v = float64(e.msg.QoS)
	case "timestamp":
		v = float64(e.now.UnixMilli())
	case "payload":
		v = e.payload()
	default:
		return nil, nil
	}
	for _, part := range p.parts[1:] {
		switch k := part.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			a, _ := v.([]any)
			if k < 0 || k >= len(a) {
				return nil, nil
			}
			v = a[k]
		}
	}
	return v, nil
}

func truth(v any) bool { b, _ := v.(bool); return b }

func (u unary) eval(e *env) (any, error) {
	v, err := u.x.eval(e)
	if err != nil {
		return nil, err
	}
	if u.op == "not" {
		return !truth(v), nil
	}
	if f, ok := v.(float64); ok {
		return -f, nil
	}
	return nil, nil
}

func equal(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return false
	case float64, string, bool:
		return x == b
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

const maxString = 1 << 20

func (b binary) eval(e *env) (any, error) {
	x, err := b.a.eval(e)
	if err != nil {
		return nil, err
	}
	if b.op == "and" && !truth(x) {
		return false, nil
	}
	if b.op == "or" && truth(x) {
		return true, nil
	}
	y, err := b.b.eval(e)
	if err != nil {
		return nil, err
	}
	switch b.op {
	case "and", "or":
		return truth(y), nil
	case "=":
		return equal(x, y), nil
	case "!=", "<>":
		return x != nil && y != nil && !equal(x, y), nil
	}
	if s, ok := x.(string); ok {
		if t, ok := y.(string); ok {
			switch b.op {
			case "+":
				if len(s)+len(t) > maxString {
					return nil, errors.New("the string is too long")
				}
				return s + t, nil
			case "<":
				return s < t, nil
			case "<=":
				return s <= t, nil
			case ">":
				return s > t, nil
			case ">=":
				return s >= t, nil
			}
		}
	}
	m, ok1 := x.(float64)
	n, ok2 := y.(float64)
	comparison := b.op[0] == '<' || b.op[0] == '>'
	if !ok1 || !ok2 {
		if comparison {
			return false, nil
		}
		return nil, nil
	}
	var r float64
	switch b.op {
	case "<":
		return m < n, nil
	case "<=":
		return m <= n, nil
	case ">":
		return m > n, nil
	case ">=":
		return m >= n, nil
	case "+":
		r = m + n
	case "-":
		r = m - n
	case "*":
		r = m * n
	case "/":
		r = m / n
	case "%":
		r = math.Mod(m, n)
	}
	// Division by zero and overflow have no JSON form.
	if math.IsInf(r, 0) || math.IsNaN(r) {
		return nil, nil
	}
	return r, nil
}

func (l inList) eval(e *env) (any, error) {
	x, err := l.x.eval(e)
	if err != nil || x == nil {
		return false, err
	}
	for _, item := range l.list {
		v, err := item.eval(e)
		if err != nil {
			return nil, err
		}
		if equal(x, v) {
			return !l.not, nil
		}
	}
	return l.not, nil
}

func (l like) eval(e *env) (any, error) {
	x, err := l.x.eval(e)
	s, ok := x.(string)
	if err != nil || !ok {
		return false, err
	}
	return l.re.MatchString(s) != l.not, nil
}

func (n isNull) eval(e *env) (any, error) {
	x, err := n.x.eval(e)
	return (x == nil) != n.not, err
}

// text is v as a string: strings as they are, everything else as JSON.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func number(v any) any {
	switch x := v.(type) {
	case float64:
		return x
	case bool:
		if x {
			return 1.0
		}
		return 0.0
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			return f
		}
	}
	return nil
}

func (c call) eval(e *env) (any, error) {
	args := make([]any, len(c.args))
	for i, x := range c.args {
		v, err := x.eval(e)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	return c.fn.run(e, args, c.args)
}

func (b between) eval(e *env) (any, error) {
	var v [3]any
	for i, x := range []expr{b.x, b.low, b.high} {
		var err error
		if v[i], err = x.eval(e); err != nil {
			return nil, err
		}
	}
	above, ok1 := order(v[0], v[1])
	below, ok2 := order(v[0], v[2])
	// Null and unlike types are false, negated or not.
	if !ok1 || !ok2 {
		return false, nil
	}
	return (above >= 0 && below <= 0) != b.not, nil
}

// order compares two numbers or two strings.
func order(a, b any) (int, bool) {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return cmp.Compare(x, y), ok
	case string:
		y, ok := b.(string)
		return cmp.Compare(x, y), ok
	}
	return 0, false
}

func (m match) eval(e *env) (any, error) {
	x, err := m.x.eval(e)
	s, ok := x.(string)
	if err != nil || !ok {
		return false, err
	}
	re := m.re
	if re == nil {
		v, err := m.pattern.eval(e)
		pattern, ok := v.(string)
		if err != nil || !ok {
			return false, err
		}
		if re, err = regexp.Compile(pattern); err != nil {
			return nil, errors.New("bad regular expression")
		}
	}
	return re.MatchString(s) != m.not, nil
}

func (c caseOf) eval(e *env) (any, error) {
	var subject any
	var err error
	if c.subject != nil {
		if subject, err = c.subject.eval(e); err != nil {
			return nil, err
		}
	}
	for i, when := range c.whens {
		v, err := when.eval(e)
		if err != nil {
			return nil, err
		}
		if c.subject == nil && truth(v) || c.subject != nil && equal(subject, v) {
			return c.thens[i].eval(e)
		}
	}
	if c.otherwise == nil {
		return nil, nil
	}
	return c.otherwise.eval(e)
}

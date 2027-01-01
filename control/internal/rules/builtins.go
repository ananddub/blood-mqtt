package rules

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode/utf8"
)

type function struct {
	min, max int
	run      func(e *env, args []any, raw []expr) (any, error)
}

func str1(f func(string) any) function {
	return function{1, 1, func(_ *env, a []any, _ []expr) (any, error) {
		s, ok := a[0].(string)
		if !ok {
			return nil, nil
		}
		return f(s), nil
	}}
}

func str2(f func(a, b string) any) function {
	return function{2, 2, func(_ *env, a []any, _ []expr) (any, error) {
		s, ok1 := a[0].(string)
		t, ok2 := a[1].(string)
		if !ok1 || !ok2 {
			return nil, nil
		}
		return f(s, t), nil
	}}
}

func num1(f func(float64) float64) function {
	return function{1, 1, func(_ *env, a []any, _ []expr) (any, error) {
		if n, ok := a[0].(float64); ok {
			return f(n), nil
		}
		return nil, nil
	}}
}

// rawBytes is the bytes a schema function works on: the payload as received
// when the argument is left out or is `payload`, else the value as JSON.
func rawBytes(e *env, args []any, exprs []expr) []byte {
	if len(args) < 2 {
		return e.msg.Payload
	}
	if p, ok := exprs[1].(path); ok && len(p.parts) == 1 && p.parts[0] == "payload" {
		return e.msg.Payload
	}
	b, _ := json.Marshal(args[1])
	return b
}

var functions map[string]function

func init() {
	functions = map[string]function{
		"upper":      str1(func(s string) any { return strings.ToUpper(s) }),
		"lower":      str1(func(s string) any { return strings.ToLower(s) }),
		"trim":       str1(func(s string) any { return strings.TrimSpace(s) }),
		"contains":   str2(func(a, b string) any { return strings.Contains(a, b) }),
		"startswith": str2(func(a, b string) any { return strings.HasPrefix(a, b) }),
		"endswith":   str2(func(a, b string) any { return strings.HasSuffix(a, b) }),
		"split":      str2(func(a, b string) any { return anys(strings.Split(a, b)) }),
		"abs":        num1(math.Abs),
		"round":      num1(math.Round),
		"floor":      num1(math.Floor),
		"ceil":       num1(math.Ceil),
		"int":        {1, 1, func(_ *env, a []any, _ []expr) (any, error) { return truncated(number(a[0])), nil }},
		"float":      {1, 1, func(_ *env, a []any, _ []expr) (any, error) { return number(a[0]), nil }},
		"str":        {1, 1, func(_ *env, a []any, _ []expr) (any, error) { return text(a[0]), nil }},
		"bool": {1, 1, func(_ *env, a []any, _ []expr) (any, error) {
			return a[0] == true || a[0] == "true" || a[0] == 1.0, nil
		}},
		"json_encode": {1, 1, func(_ *env, a []any, _ []expr) (any, error) { b, err := json.Marshal(a[0]); return string(b), err }},
		"json_decode": str1(func(s string) any {
			var v any
			if json.Unmarshal([]byte(s), &v) != nil {
				return nil
			}
			return v
		}),
		"strlen": str1(func(s string) any { return float64(utf8.RuneCountInString(s)) }),
		"len": {1, 1, func(_ *env, a []any, _ []expr) (any, error) {
			switch x := a[0].(type) {
			case string:
				return float64(utf8.RuneCountInString(x)), nil
			case []any:
				return float64(len(x)), nil
			case map[string]any:
				return float64(len(x)), nil
			}
			return nil, nil
		}},
		"substr": {2, 3, func(_ *env, a []any, _ []expr) (any, error) {
			s, ok := a[0].(string)
			from, ok2 := a[1].(float64)
			if !ok || !ok2 {
				return nil, nil
			}
			r := []rune(s)
			i := clamp(from, len(r))
			j := len(r)
			if len(a) == 3 {
				n, ok := a[2].(float64)
				if !ok {
					return nil, nil
				}
				j = i + clamp(n, len(r)-i)
			}
			return string(r[i:j]), nil
		}},
		"concat": {1, -1, func(_ *env, a []any, _ []expr) (any, error) {
			var b strings.Builder
			for _, v := range a {
				b.WriteString(text(v))
				if b.Len() > maxString {
					return nil, errors.New("the string is too long")
				}
			}
			return b.String(), nil
		}},
		"coalesce": {1, -1, func(_ *env, a []any, _ []expr) (any, error) {
			for _, v := range a {
				if v != nil {
					return v, nil
				}
			}
			return nil, nil
		}},
		"topic_level": {1, 1, func(e *env, a []any, _ []expr) (any, error) {
			levels := strings.Split(e.msg.Topic, "/")
			n, ok := a[0].(float64)
			if !ok || n < 1 || int(n) > len(levels) {
				return nil, nil
			}
			return levels[int(n)-1], nil
		}},
		"schema_check": {1, 2, func(e *env, a []any, x []expr) (any, error) {
			if e.schemas == nil {
				return false, nil
			}
			_, err := e.schemas.Decode(text(a[0]), rawBytes(e, a, x))
			if errors.Is(err, ErrNoSchema) {
				return nil, err
			}
			return err == nil, nil
		}},
		"schema_decode": {1, 2, func(e *env, a []any, x []expr) (any, error) {
			if e.schemas == nil {
				return nil, ErrNoSchema
			}
			v, err := e.schemas.Decode(text(a[0]), rawBytes(e, a, x))
			if errors.Is(err, ErrNoSchema) {
				return nil, err
			}
			if err != nil {
				return nil, nil
			}
			return v, nil
		}},
	}
	addFunctions(functions)
}

func clamp(f float64, n int) int { return int(max(0, min(f, float64(n)))) }

func truncated(v any) any {
	if f, ok := v.(float64); ok {
		return math.Trunc(f)
	}
	return nil
}

func anys(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

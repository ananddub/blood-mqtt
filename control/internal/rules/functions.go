package rules

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The date, hash, encoding, type, array, map and string functions, named and
// ordered as EMQX has them.

var errTooLong = errors.New("the string is too long")

func finite(f float64) any {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return nil
	}
	return f
}

// pure is a function of its arguments alone.
func pure(low, high int, f func(a []any) (any, error)) function {
	return function{low, high, func(_ *env, a []any, _ []expr) (any, error) { return f(a) }}
}

func is(ok func(any) bool) function {
	return pure(1, 1, func(a []any) (any, error) { return ok(a[0]), nil })
}

func isType[T any](v any) bool { _, ok := v.(T); return ok }

// ofBytes works on a string's bytes, on the payload as received when the
// argument is `payload`, and else on the value as JSON. Null stays null.
func ofBytes(f func([]byte) string) function {
	return function{1, 1, func(e *env, a []any, x []expr) (any, error) {
		if p, ok := x[0].(path); ok && len(p.parts) == 1 && p.parts[0] == "payload" && e.item != "payload" {
			return f(e.msg.Payload), nil
		}
		if a[0] == nil {
			return nil, nil
		}
		return f([]byte(text(a[0]))), nil
	}}
}

// units are the EMQX time units, as the length of one.
var units = map[string]time.Duration{
	"second": time.Second, "millisecond": time.Millisecond, "microsecond": time.Microsecond, "nanosecond": time.Nanosecond,
}

func timeUnit(a []any, i int) (time.Duration, error) {
	if len(a) <= i {
		return time.Millisecond, nil
	}
	s, _ := a[i].(string)
	u, ok := units[s]
	if !ok {
		return 0, errors.New("a time unit is 'second', 'millisecond', 'microsecond' or 'nanosecond'")
	}
	return u, nil
}

func unixIn(t time.Time, u time.Duration) float64 {
	return float64(t.Unix())*float64(time.Second/u) + float64(t.Nanosecond()/int(u))
}

func fromUnix(f float64, u time.Duration) time.Time {
	per := float64(time.Second / u)
	s := math.Floor(f / per)
	return time.Unix(int64(s), int64((f-s*per)*float64(u)))
}

// zone reads 'Z', 'local', '+08:00' or a number of seconds east of UTC.
func zone(v any) (*time.Location, error) {
	switch x := v.(type) {
	case float64:
		if math.Abs(x) < 24*3600 {
			return time.FixedZone("", int(x)), nil
		}
	case string:
		switch x {
		case "Z", "z":
			return time.UTC, nil
		case "local":
			return time.Local, nil
		}
		for _, layout := range []string{"-07:00", "-0700", "-07:00:00"} {
			if t, err := time.Parse(layout, x); err == nil {
				_, offset := t.Zone()
				return time.FixedZone("", offset), nil
			}
		}
	}
	return nil, errors.New("an offset is 'Z', 'local', '+08:00' or seconds")
}

// dateLayouts are the directives of format_date with their Go layouts.
var dateLayouts = []struct{ directive, layout string }{
	{"%Y", "2006"}, {"%m", "01"}, {"%d", "02"}, {"%H", "15"}, {"%M", "04"}, {"%S", "05"},
	{"%3N", ".000"}, {"%6N", ".000000"}, {"%N", ".000000000"},
	{"%::z", "-07:00:00"}, {"%:z", "-07:00"}, {"%z", "-0700"},
}

// formatDate writes each directive on its own, so that the rest of the format
// is never read as a Go layout.
func formatDate(t time.Time, format string) (string, error) {
	var b strings.Builder
next:
	for i := 0; i < len(format); {
		if strings.HasPrefix(format[i:], "%%") {
			b.WriteByte('%')
			i += 2
			continue
		}
		for _, d := range dateLayouts {
			if strings.HasPrefix(format[i:], d.directive) {
				// A fraction layout starts with a dot that the format writes itself.
				b.WriteString(strings.TrimPrefix(t.Format(d.layout), "."))
				i += len(d.directive)
				continue next
			}
		}
		b.WriteByte(format[i])
		if i++; b.Len() > maxString {
			return "", errTooLong
		}
	}
	return b.String(), nil
}

// parseDate reads s by the same directives; loc applies when s names no offset.
func parseDate(s, format string, loc *time.Location) (time.Time, bool) {
	var pattern strings.Builder
	var found []string
	pattern.WriteString("^")
next:
	for i := 0; i < len(format); {
		if strings.HasPrefix(format[i:], "%%") {
			pattern.WriteString("%")
			i += 2
			continue
		}
		for _, d := range dateLayouts {
			if !strings.HasPrefix(format[i:], d.directive) {
				continue
			}
			switch {
			case d.directive == "%Y":
				pattern.WriteString(`(\d{4})`)
			case strings.HasSuffix(d.directive, "N"):
				pattern.WriteString(`(\d{1,9})`)
			case strings.HasSuffix(d.directive, "z"):
				pattern.WriteString(`(Z|[+-]\d\d(?::?\d\d){1,2})`)
			default:
				pattern.WriteString(`(\d\d)`)
			}
			found = append(found, d.directive)
			i += len(d.directive)
			continue next
		}
		_, n := utf8.DecodeRuneInString(format[i:])
		pattern.WriteString(regexp.QuoteMeta(format[i : i+n]))
		i += n
	}
	pattern.WriteString("$")
	re, err := regexp.Compile(pattern.String())
	if err != nil {
		return time.Time{}, false
	}
	m := re.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	year, month, day, hour, minute, second, nanos := 1970, 1, 1, 0, 0, 0, 0
	for i, d := range found {
		v := m[i+1]
		n, _ := strconv.Atoi(v)
		switch d {
		case "%Y":
			year = n
		case "%m":
			month = n
		case "%d":
			day = n
		case "%H":
			hour = n
		case "%M":
			minute = n
		case "%S":
			second = n
		case "%N", "%3N", "%6N":
			nanos, _ = strconv.Atoi((v + "00000000")[:9])
		default:
			if loc, err = zone(v); err != nil {
				return time.Time{}, false
			}
		}
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, nanos, loc)
	// time.Date carries 30 February into March; that is not a date.
	ok := t.Year() == year && int(t.Month()) == month && t.Day() == day && t.Hour() == hour && t.Minute() == minute && t.Second() == second
	return t, ok
}

// verb matches one of sprintf with %s %v %q %d %x %X %o %b %c %f %e %g %t and %%.
var verb = regexp.MustCompile(`%[-+# 0]*(\d*)(\.\d*)?(.?)`)

func formatted(format string, args []any) (any, error) {
	var bad error
	size := 0
	out := verb.ReplaceAllStringFunc(format, func(spec string) string {
		m := verb.FindStringSubmatch(spec)
		if spec == "%%" {
			return "%"
		}
		// Bounded, so a format cannot ask for gigabytes of padding.
		if len(m[1]) > 3 || len(m[2]) > 4 || len(args) == 0 || m[3] == "" || !strings.Contains("svqdxXobcfeEgGt", m[3]) {
			bad = fmt.Errorf("sprintf: bad or unmatched %q", spec)
			return ""
		}
		a := args[0]
		args = args[1:]
		switch m[3] {
		case "s", "v", "q":
			a = text(a)
		case "d", "x", "X", "o", "b", "c":
			if f, ok := a.(float64); ok {
				a = int64(f)
			}
		}
		s := fmt.Sprintf(spec, a)
		if size += len(s); size > maxString {
			bad, args = errTooLong, nil
			return ""
		}
		return s
	})
	if bad == nil && len(out) > maxString {
		bad = errTooLong
	}
	return out, bad
}

var backslashGroup = regexp.MustCompile(`\\(\d)`)

// pattern gives the subject and compiled pattern of a regex function.
func pattern(a []any) (string, *regexp.Regexp, error) {
	s, ok1 := a[0].(string)
	p, ok2 := a[1].(string)
	if !ok1 || !ok2 {
		return "", nil, nil
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return "", nil, errors.New("bad regular expression")
	}
	return s, re, nil
}

// regexReplace takes $1 or \1 for a group, and stops before it grows too large.
func regexReplace(s string, re *regexp.Regexp, with string) (any, error) {
	with = backslashGroup.ReplaceAllString(with, "$${$1}")
	var out []byte
	last := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		// Each $ in the replacement can stand for at most the whole match.
		if len(out)+len(with)+strings.Count(with, "$")*(m[1]-m[0]) > maxString {
			return nil, errTooLong
		}
		out = append(out, s[last:m[0]]...)
		out = re.ExpandString(out, with, s, m)
		last = m[1]
	}
	if len(out)+len(s)-last > maxString {
		return nil, errTooLong
	}
	return string(append(out, s[last:]...)), nil
}

// join takes a separator and an array in either order; the separator may be
// left out.
func join(a []any) (any, error) {
	sep := ", "
	list, ok := a[0].([]any)
	if len(a) == 2 {
		other := a[1]
		if !ok {
			list, ok = a[1].([]any)
			other = a[0]
		}
		s, isString := other.(string)
		if !isString {
			return nil, nil
		}
		sep = s
	}
	if !ok {
		return nil, nil
	}
	var b strings.Builder
	for i, v := range list {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(text(v))
		if b.Len() > maxString {
			return nil, errTooLong
		}
	}
	return b.String(), nil
}

func item(list any, i int) any {
	a, _ := list.([]any)
	if i < 0 {
		i += len(a)
	}
	if i < 0 || i >= len(a) {
		return nil
	}
	return a[i]
}

// mapPut copies the maps along the key, so the payload is never changed.
func mapPut(m map[string]any, keys []string, v any) map[string]any {
	out := maps.Clone(m)
	if out == nil {
		out = map[string]any{}
	}
	if len(keys) > 1 {
		inner, _ := out[keys[0]].(map[string]any)
		v = mapPut(inner, keys[1:], v)
	}
	out[keys[0]] = v
	return out
}

func addFunctions(f map[string]function) {
	f["is_null"] = is(func(v any) bool { return v == nil })
	f["is_not_null"] = is(func(v any) bool { return v != nil })
	f["is_str"] = is(isType[string])
	f["is_num"] = is(isType[float64])
	f["is_bool"] = is(isType[bool])
	f["is_array"] = is(isType[[]any])
	f["is_map"] = is(isType[map[string]any])

	f["md5"] = ofBytes(func(b []byte) string { h := md5.Sum(b); return hex.EncodeToString(h[:]) })
	f["sha"] = ofBytes(func(b []byte) string { h := sha1.Sum(b); return hex.EncodeToString(h[:]) })
	f["sha256"] = ofBytes(func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) })
	f["base64_encode"] = ofBytes(base64.StdEncoding.EncodeToString)
	f["hex_encode"] = ofBytes(hex.EncodeToString)
	f["base64_decode"] = str1(func(s string) any {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil
		}
		return string(b)
	})
	f["hex_decode"] = str1(func(s string) any {
		b, err := hex.DecodeString(s)
		if err != nil {
			return nil
		}
		return string(b)
	})
	f["uuid_v4"] = pure(0, 0, func([]any) (any, error) {
		var b [16]byte
		rand.Read(b[:])
		b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
		return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
	})

	// Milliseconds unless a unit is given; EMQX would default to seconds.
	f["now_timestamp"] = function{0, 1, func(e *env, a []any, _ []expr) (any, error) {
		u, err := timeUnit(a, 0)
		if err != nil {
			return nil, err
		}
		return unixIn(e.now, u), nil
	}}
	f["now_rfc3339"] = function{0, 1, func(e *env, a []any, _ []expr) (any, error) {
		u := time.Second
		if len(a) > 0 {
			var err error
			if u, err = timeUnit(a, 0); err != nil {
				return nil, err
			}
		}
		layout := map[time.Duration]string{
			time.Second: time.RFC3339, time.Millisecond: "2006-01-02T15:04:05.000Z07:00",
			time.Microsecond: "2006-01-02T15:04:05.000000Z07:00", time.Nanosecond: "2006-01-02T15:04:05.000000000Z07:00",
		}[u]
		return e.now.Format(layout), nil
	}}
	// format_date(unit, offset, format [, timestamp])
	f["format_date"] = function{3, 4, func(e *env, a []any, _ []expr) (any, error) {
		u, err := timeUnit(a, 0)
		if err != nil {
			return nil, err
		}
		loc, err := zone(a[1])
		if err != nil {
			return nil, err
		}
		format, ok := a[2].(string)
		t := e.now
		if len(a) == 4 {
			n, isNumber := a[3].(float64)
			ok = ok && isNumber && math.Abs(n/float64(time.Second/u)) < 1e11
			t = fromUnix(n, u)
		}
		if !ok {
			return nil, nil
		}
		return formatDate(t.In(loc), format)
	}}
	// date_to_unix_ts(unit, [offset,] format, date)
	f["date_to_unix_ts"] = pure(3, 4, func(a []any) (any, error) {
		u, err := timeUnit(a, 0)
		if err != nil {
			return nil, err
		}
		loc := time.UTC
		if len(a) == 4 {
			if loc, err = zone(a[1]); err != nil {
				return nil, err
			}
		}
		format, ok1 := a[len(a)-2].(string)
		date, ok2 := a[len(a)-1].(string)
		if !ok1 || !ok2 {
			return nil, nil
		}
		t, ok := parseDate(date, format, loc)
		if !ok {
			return nil, nil
		}
		return unixIn(t, u), nil
	})

	// nth(n, array), counting from 1.
	f["nth"] = pure(2, 2, func(a []any) (any, error) {
		n, ok := a[0].(float64)
		if !ok || n < 1 || n > maxString {
			return nil, nil
		}
		return item(a[1], int(n)-1), nil
	})
	f["first"] = pure(1, 1, func(a []any) (any, error) { return item(a[0], 0), nil })
	f["last"] = pure(1, 1, func(a []any) (any, error) { return item(a[0], -1), nil })
	// map_get(key, map [, default]); the key may be a.b.c.
	f["map_get"] = pure(2, 3, func(a []any) (any, error) {
		key, ok := a[0].(string)
		v := a[1]
		for k := range strings.SplitSeq(key, ".") {
			m, _ := v.(map[string]any)
			v = m[k]
		}
		if (!ok || v == nil) && len(a) == 3 {
			return a[2], nil
		}
		if !ok {
			return nil, nil
		}
		return v, nil
	})
	// map_put(key, value, map)
	f["map_put"] = pure(3, 3, func(a []any) (any, error) {
		key, ok := a[0].(string)
		m, isMap := a[2].(map[string]any)
		keys := strings.Split(key, ".")
		if !ok || !isMap && a[2] != nil || len(keys) > maxDepth {
			return nil, nil
		}
		return mapPut(m, keys, a[1]), nil
	})
	f["join"] = pure(1, 2, join)
	f["join_to_string"] = f["join"]

	f["replace"] = pure(3, 3, func(a []any) (any, error) {
		s, ok1 := a[0].(string)
		find, ok2 := a[1].(string)
		with, ok3 := a[2].(string)
		if !ok1 || !ok2 || !ok3 {
			return nil, nil
		}
		if find == "" {
			return s, nil
		}
		if len(s)+strings.Count(s, find)*(len(with)-len(find)) > maxString {
			return nil, errTooLong
		}
		return strings.ReplaceAll(s, find, with), nil
	})
	f["regex_match"] = pure(2, 2, func(a []any) (any, error) {
		s, re, err := pattern(a)
		if err != nil || re == nil {
			return false, err
		}
		return re.MatchString(s), nil
	})
	f["regex_replace"] = pure(3, 3, func(a []any) (any, error) {
		s, re, err := pattern(a)
		with, ok := a[2].(string)
		if err != nil || re == nil || !ok {
			return nil, err
		}
		return regexReplace(s, re, with)
	})
	// The captured groups, or the whole match of a pattern without any.
	f["regex_extract"] = pure(2, 2, func(a []any) (any, error) {
		s, re, err := pattern(a)
		if err != nil || re == nil {
			return nil, err
		}
		m := re.FindStringSubmatch(s)
		if len(m) > 1 {
			m = m[1:]
		}
		return anys(slices.Clone(m)), nil
	})
	f["sprintf"] = pure(1, -1, func(a []any) (any, error) {
		format, ok := a[0].(string)
		if !ok {
			return nil, nil
		}
		return formatted(format, a[1:])
	})
}

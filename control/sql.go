package main

// The rule language:
//
//	SELECT <expr> [AS name], ... | *
//	FROM "<filter>"[, "<filter>"]  [WHERE <expr>]  [GROUP BY <expr>, ..., <window>]
//
//	FOREACH <array> [AS item]  [DO <expr> [AS name], ... | *]  [INCASE <expr>]
//	FROM "<filter>"[, "<filter>"]  [WHERE <expr>]
//
// A window is TumblingWindow(unit, length), SlidingWindow(unit, length, step)
// or CountWindow(n); it may also follow WHERE without GROUP BY.
//
// Strings are 'single quoted'; topic filters "double quoted". Fields are
// payload.a.b[0], topic, clientid, username, qos and timestamp (ms). A missing
// field is null, and comparing null or unlike types is false.

import (
	"bytes"
	"cmp"
	"encoding/json"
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

const (
	maxSQL   = 8 << 10
	maxDepth = 64
)

type token struct {
	kind byte // i identifier, n number, s string, q double quoted, p punctuation, 0 end
	text string
}

func lex(src string) ([]token, error) {
	var out []token
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '\'' || c == '"':
			var s strings.Builder
			j := i + 1
			for ; ; j++ {
				if j >= len(src) {
					return nil, errors.New("unterminated string")
				}
				if src[j] == c {
					// A doubled quote stands for itself.
					if j+1 < len(src) && src[j+1] == c {
						j++
					} else {
						break
					}
				}
				s.WriteByte(src[j])
			}
			kind := byte('s')
			if c == '"' {
				kind = 'q'
			}
			out = append(out, token{kind, s.String()})
			i = j + 1
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.' || src[j] == 'e' || src[j] == 'E' ||
				(src[j] == '-' || src[j] == '+') && (src[j-1] == 'e' || src[j-1] == 'E')) {
				j++
			}
			out = append(out, token{'n', src[i:j]})
			i = j
		case isIdent(c):
			j := i
			for j < len(src) && (isIdent(src[j]) || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			out = append(out, token{'i', src[i:j]})
			i = j
		default:
			if i+1 < len(src) && slices.Contains([]string{"!=", "<>", "<=", ">=", "=~", "!~"}, src[i:i+2]) {
				out = append(out, token{'p', src[i : i+2]})
				i += 2
			} else if strings.IndexByte("=<>+-*/%(),.[]", c) >= 0 {
				out = append(out, token{'p', string(c)})
				i++
			} else {
				return nil, fmt.Errorf("unexpected character %q", c)
			}
		}
	}
	return append(out, token{}), nil
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// env is what one message offers a query.
type env struct {
	msg      Message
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

type parser struct {
	toks  []token
	pos   int
	depth int
	q     *Query

	// windowed is set when the statement names a window, and aggregates while
	// parsing a place where aggregate functions may stand.
	windowed, aggregates bool
}

func (p *parser) peek() token { return p.toks[p.pos] }

func (p *parser) next() token {
	t := p.toks[p.pos]
	if t.kind != 0 {
		p.pos++
	}
	return t
}

func (p *parser) keyword(words ...string) bool {
	for i, w := range words {
		t := p.toks[min(p.pos+i, len(p.toks)-1)]
		if t.kind != 'i' || !strings.EqualFold(t.text, w) {
			return false
		}
	}
	p.pos += len(words)
	return true
}

func (p *parser) punct(s string) bool {
	if t := p.peek(); t.kind == 'p' && t.text == s {
		p.pos++
		return true
	}
	return false
}

var reserved = []string{"select", "from", "where", "as", "and", "or", "not", "in", "like", "is",
	"between", "case", "when", "then", "else", "end", "foreach", "do", "incase", "group", "by"}

// ParseSQL compiles a rule statement.
func ParseSQL(src string) (*Query, error) {
	if len(src) > maxSQL {
		return nil, errors.New("the statement is too long")
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	q := &Query{}
	p := &parser{toks: toks, q: q, windowed: namesWindow(toks)}
	switch {
	case p.keyword("select"):
		p.aggregates = true
		if err := p.columns(); err != nil {
			return nil, err
		}
		p.aggregates = false
	case p.keyword("foreach"):
		if err := p.foreach(); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("a rule starts with SELECT or FOREACH")
	}
	if !p.keyword("from") {
		return nil, errors.New("expected FROM")
	}
	for {
		t := p.next()
		if t.kind != 'q' && t.kind != 's' || !validFilter(t.text) {
			return nil, errors.New("FROM needs a quoted topic filter")
		}
		q.From = append(q.From, t.text)
		if !p.punct(",") {
			break
		}
	}
	if p.keyword("where") {
		if q.where, err = p.or(); err != nil {
			return nil, err
		}
	}
	if err := p.grouping(); err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != 0 {
		return nil, fmt.Errorf("unexpected %q", t.text)
	}
	switch {
	case q.window == nil && q.groupBy != nil:
		return nil, errors.New("GROUP BY needs a window")
	case q.window == nil && p.windowed:
		return nil, errors.New("a window follows FROM, WHERE or GROUP BY")
	case q.window != nil && q.each != nil:
		return nil, errors.New("FOREACH cannot be used with a window")
	case q.window != nil && q.all:
		return nil, errors.New("a windowed rule selects fields, not *")
	}
	return q, nil
}

// columns reads the list of SELECT or DO.
func (p *parser) columns() error {
	q := p.q
	for {
		if p.punct("*") {
			q.all = true
		} else {
			x, err := p.or()
			if err != nil {
				return err
			}
			name := columnName(x, len(q.columns))
			if p.keyword("as") {
				if name, err = p.name(); err != nil {
					return err
				}
			}
			q.columns = append(q.columns, column{name, x})
		}
		if !p.punct(",") {
			return nil
		}
	}
}

func (p *parser) name() (string, error) {
	t := p.next()
	if t.kind != 'i' && t.kind != 'q' {
		return "", errors.New("AS needs a name")
	}
	return t.text, nil
}

func (p *parser) foreach() (err error) {
	q := p.q
	q.item = "item"
	if q.each, err = p.or(); err != nil {
		return err
	}
	if p.keyword("as") {
		if q.item, err = p.name(); err != nil {
			return err
		}
	}
	if p.keyword("do") {
		if err = p.columns(); err != nil {
			return err
		}
	} else {
		q.all = true
	}
	if p.keyword("incase") {
		q.incase, err = p.or()
	}
	return err
}

// grouping reads GROUP BY and the window, which may also stand alone.
func (p *parser) grouping() error {
	if !p.keyword("group", "by") {
		if p.atWindow() {
			return p.window()
		}
		return nil
	}
	for {
		if p.atWindow() {
			if err := p.window(); err != nil {
				return err
			}
		} else {
			x, err := p.or()
			if err != nil {
				return err
			}
			if p.q.groupBy = append(p.q.groupBy, x); len(p.q.groupBy) > 16 {
				return errors.New("too many GROUP BY expressions")
			}
		}
		if !p.punct(",") {
			return nil
		}
	}
}

func columnName(x expr, n int) string {
	if pa, ok := x.(path); ok {
		for i := len(pa.parts) - 1; i >= 0; i-- {
			if s, ok := pa.parts[i].(string); ok {
				return s
			}
		}
	}
	switch c := x.(type) {
	case call:
		return c.name
	case aggregate:
		return c.name
	}
	return "column" + strconv.Itoa(n+1)
}

// chain parses a left-associative level of binary operators.
func (p *parser) chain(next func() (expr, error), op func() (string, bool)) (expr, error) {
	a, err := next()
	for n := 0; err == nil; n++ {
		o, ok := op()
		if !ok {
			break
		}
		if n > 200 {
			return nil, errors.New("the expression is too long")
		}
		var b expr
		if b, err = next(); err == nil {
			a = binary{o, a, b}
		}
	}
	return a, err
}

func (p *parser) word(w string) func() (string, bool) {
	return func() (string, bool) { return w, p.keyword(w) }
}

func (p *parser) symbol(ops ...string) func() (string, bool) {
	return func() (string, bool) {
		for _, o := range ops {
			if p.punct(o) {
				return o, true
			}
		}
		return "", false
	}
}

func (p *parser) or() (expr, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, errors.New("the expression is nested too deeply")
	}
	return p.chain(func() (expr, error) { return p.chain(p.not, p.word("and")) }, p.word("or"))
}

func (p *parser) not() (expr, error) {
	n := 0
	for p.keyword("not") {
		n++
	}
	x, err := p.compare()
	if err == nil && n%2 == 1 {
		x = unary{"not", x}
	}
	return x, err
}

func (p *parser) sum() (expr, error) {
	return p.chain(func() (expr, error) { return p.chain(p.term, p.symbol("*", "/", "%")) }, p.symbol("+", "-"))
}

func (p *parser) compare() (expr, error) {
	a, err := p.sum()
	if err != nil {
		return nil, err
	}
	if o, ok := p.symbol("=", "!=", "<>", "<=", ">=", "<", ">")(); ok {
		b, err := p.sum()
		return binary{o, a, b}, err
	}
	if o, ok := p.symbol("=~", "!~")(); ok {
		b, err := p.sum()
		if err != nil {
			return nil, err
		}
		m := match{x: a, pattern: b, not: o == "!~"}
		if l, ok := b.(literal); ok {
			s, ok := l.v.(string)
			if !ok {
				return nil, errors.New("a regular expression is a string")
			}
			if m.re, err = regexp.Compile(s); err != nil {
				return nil, fmt.Errorf("bad regular expression %q", s)
			}
		}
		return m, nil
	}
	if p.keyword("is") {
		not := p.keyword("not")
		if !p.keyword("null") {
			return nil, errors.New("expected NULL after IS")
		}
		return isNull{a, not}, nil
	}
	not := p.keyword("not")
	switch {
	case p.keyword("in"):
		if !p.punct("(") {
			return nil, errors.New("IN needs a list")
		}
		list, err := p.list()
		return inList{a, list, not}, err
	case p.keyword("like"):
		t := p.next()
		if t.kind != 's' {
			return nil, errors.New("LIKE needs a string")
		}
		re, err := regexp.Compile(likePattern(t.text))
		return like{a, re, not}, err
	case p.keyword("between"):
		// The bounds are sums, so this AND is not the logical one.
		low, err := p.sum()
		if err != nil {
			return nil, err
		}
		if !p.keyword("and") {
			return nil, errors.New("BETWEEN needs AND")
		}
		high, err := p.sum()
		return between{a, low, high, not}, err
	case not:
		return nil, errors.New("expected IN, LIKE or BETWEEN after NOT")
	}
	return a, nil
}

// likePattern turns % and _ into their regular expression; \% and \_ are literal.
func likePattern(s string) string {
	var b strings.Builder
	b.WriteString("(?s)^")
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		switch {
		case r[i] == '\\' && i+1 < len(r) && (r[i+1] == '%' || r[i+1] == '_'):
			i++
			b.WriteString(regexp.QuoteMeta(string(r[i])))
		case r[i] == '%':
			b.WriteString(".*")
		case r[i] == '_':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r[i])))
		}
	}
	b.WriteString("$")
	return b.String()
}

// caseExpr reads what follows CASE.
func (p *parser) caseExpr() (expr, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, errors.New("the expression is nested too deeply")
	}
	var c caseOf
	var err error
	if !p.keyword("when") {
		if c.subject, err = p.or(); err != nil {
			return nil, err
		}
		if !p.keyword("when") {
			return nil, errors.New("CASE needs WHEN")
		}
	}
	for {
		when, err := p.or()
		if err != nil {
			return nil, err
		}
		if !p.keyword("then") {
			return nil, errors.New("WHEN needs THEN")
		}
		then, err := p.or()
		if err != nil {
			return nil, err
		}
		c.whens, c.thens = append(c.whens, when), append(c.thens, then)
		if len(c.whens) > 100 {
			return nil, errors.New("too many WHEN branches")
		}
		if !p.keyword("when") {
			break
		}
	}
	if p.keyword("else") {
		if c.otherwise, err = p.or(); err != nil {
			return nil, err
		}
	}
	if !p.keyword("end") {
		return nil, errors.New("CASE needs END")
	}
	return c, nil
}

// list reads expressions up to and including ')'.
func (p *parser) list() ([]expr, error) {
	var out []expr
	if p.punct(")") {
		return out, nil
	}
	for {
		x, err := p.or()
		if err != nil {
			return nil, err
		}
		out = append(out, x)
		if p.punct(")") {
			return out, nil
		}
		if !p.punct(",") || len(out) > 100 {
			return nil, errors.New("expected ')'")
		}
	}
}

func (p *parser) term() (expr, error) {
	negate := 0
	for p.punct("-") {
		negate++
	}
	x, err := p.primary()
	if err == nil && negate%2 == 1 {
		x = unary{"-", x}
	}
	return x, err
}

func (p *parser) primary() (expr, error) {
	t := p.next()
	switch t.kind {
	case 'n':
		f, err := strconv.ParseFloat(t.text, 64)
		if err != nil {
			return nil, fmt.Errorf("bad number %q", t.text)
		}
		return literal{f}, nil
	case 's', 'q':
		return literal{t.text}, nil
	case 'p':
		if t.text == "(" {
			x, err := p.or()
			if err == nil && !p.punct(")") {
				err = errors.New("expected ')'")
			}
			return x, err
		}
	case 'i':
		switch strings.ToLower(t.text) {
		case "true":
			return literal{true}, nil
		case "false":
			return literal{false}, nil
		case "null":
			return literal{nil}, nil
		case "case":
			return p.caseExpr()
		}
		if slices.Contains(reserved, strings.ToLower(t.text)) {
			break
		}
		if p.punct("(") {
			name := strings.ToLower(t.text)
			if p.aggregates && p.windowed && isAggregate(name) {
				return p.aggregate(name)
			}
			fn, ok := functions[name]
			if !ok && isAggregate(name) {
				return nil, fmt.Errorf("%s() stands only in the SELECT list of a windowed rule", name)
			}
			if !ok {
				return nil, fmt.Errorf("unknown function %s", t.text)
			}
			args, err := p.list()
			if err != nil {
				return nil, err
			}
			if len(args) < fn.min || (fn.max >= 0 && len(args) > fn.max) {
				return nil, fmt.Errorf("wrong number of arguments for %s", name)
			}
			return call{name, fn, args}, nil
		}
		parts := []any{t.text}
		for {
			if p.punct(".") {
				k := p.next()
				if k.kind != 'i' && k.kind != 'q' {
					return nil, errors.New("expected a field name after '.'")
				}
				parts = append(parts, k.text)
			} else if p.punct("[") {
				k := p.next()
				n, err := strconv.Atoi(k.text)
				if k.kind != 'n' || err != nil || !p.punct("]") {
					return nil, errors.New("an index is a whole number")
				}
				parts = append(parts, n)
			} else {
				break
			}
		}
		if parts[0] == "username" {
			p.q.usesUsername = true
		}
		return path{parts}, nil
	}
	if t.kind == 0 {
		return nil, errors.New("the statement ends too early")
	}
	return nil, fmt.Errorf("unexpected %q", t.text)
}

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
			if errors.Is(err, errNoSchema) {
				return nil, err
			}
			return err == nil, nil
		}},
		"schema_decode": {1, 2, func(e *env, a []any, x []expr) (any, error) {
			if e.schemas == nil {
				return nil, errNoSchema
			}
			v, err := e.schemas.Decode(text(a[0]), rawBytes(e, a, x))
			if errors.Is(err, errNoSchema) {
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

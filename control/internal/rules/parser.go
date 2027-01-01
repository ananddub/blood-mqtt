package rules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"blood-mqtt/control/internal/types"
)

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
		if t.kind != 'q' && t.kind != 's' || !types.ValidFilter(t.text) {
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

package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// Streaming windows and the aggregate functions over them. A window gathers the
// messages a rule lets through, and when it fires they are grouped by GROUP BY
// and each group becomes one output.

const (
	maxWindowRows   = 10_000
	maxWindowBytes  = 16 << 20
	minWindowLength = 10 * time.Millisecond
	maxWindowLength = 24 * time.Hour
)

// windowSpec is a count, or a length of time that fires every step.
type windowSpec struct {
	count        int
	length, step time.Duration
}

var windowNames = []string{"tumblingwindow", "slidingwindow", "hoppingwindow", "countwindow"}

func namesWindow(toks []token) bool {
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].kind == 'i' && slices.Contains(windowNames, strings.ToLower(toks[i].text)) && toks[i+1].text == "(" {
			return true
		}
	}
	return false
}

func (p *parser) atWindow() bool {
	t := p.peek()
	return t.kind == 'i' && slices.Contains(windowNames, strings.ToLower(t.text))
}

var windowUnits = map[string]time.Duration{"ms": time.Millisecond, "ss": time.Second, "mi": time.Minute, "hh": time.Hour}

func (p *parser) window() error {
	if p.q.window != nil {
		return errors.New("a rule has one window")
	}
	name := strings.ToLower(p.next().text)
	usage := errors.New("use TumblingWindow(unit, length), SlidingWindow(unit, length, step) or CountWindow(n); a unit is ms, ss, mi or hh")
	whole := func(limit int64) (int64, bool) {
		var n int64
		t := p.next()
		_, err := fmt.Sscan(t.text, &n)
		return n, t.kind == 'n' && err == nil && n > 0 && n <= limit && !strings.ContainsAny(t.text, ".eE")
	}
	if !p.punct("(") {
		return usage
	}
	if name == "countwindow" {
		n, ok := whole(maxWindowRows)
		if !ok || !p.punct(")") {
			return fmt.Errorf("CountWindow takes a count of 1 to %d", maxWindowRows)
		}
		p.q.window = &windowSpec{count: int(n)}
		return nil
	}
	unit, ok := windowUnits[strings.ToLower(p.next().text)]
	if !ok {
		return usage
	}
	duration := func() (time.Duration, error) {
		if !p.punct(",") {
			return 0, usage
		}
		n, ok := whole(int64(maxWindowLength / unit))
		if d := time.Duration(n) * unit; ok && d >= minWindowLength {
			return d, nil
		}
		return 0, errors.New("a window lasts from 10 ms to 24 hours")
	}
	length, err := duration()
	if err != nil {
		return err
	}
	step := length
	if name != "tumblingwindow" {
		if step, err = duration(); err != nil {
			return err
		}
		if step > length {
			return errors.New("the step of a window is at most its length")
		}
	}
	if !p.punct(")") {
		return usage
	}
	p.q.window = &windowSpec{length: length, step: step}
	return nil
}

// window is the open window of one rule.
type window struct {
	spec windowSpec
	emit func(compiledRule, []*env)

	// mu is held while emitting, so that outputs keep their order and nothing
	// is sent once close has returned.
	mu     sync.Mutex
	rule   compiledRule
	rows   []*env
	bytes  int
	timer  *time.Timer
	next   time.Time // when the window of a time spec ends
	closed bool
}

func (w *window) setRule(r compiledRule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rule = r
}

func (w *window) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed, w.rows, w.bytes = true, nil, 0
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

func (w *window) add(e *env) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if len(w.rows) >= maxWindowRows || w.bytes+len(e.msg.Payload) > maxWindowBytes {
		w.rule.stats.errors.Add(1)
		w.rule.stats.note("the window is full; the message was left out")
		return
	}
	w.rows, w.bytes = append(w.rows, e), w.bytes+len(e.msg.Payload)
	switch {
	case w.spec.count > 0:
		if len(w.rows) >= w.spec.count {
			rows := w.rows
			w.rows, w.bytes = nil, 0
			w.emit(w.rule, rows)
		}
	case w.timer == nil:
		// A window opens with its first message.
		w.next = e.now.Add(w.spec.step)
		w.timer = time.AfterFunc(time.Until(w.next), w.tick)
	}
}

func (w *window) tick() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	end := w.next
	var due []*env
	for _, r := range w.rows {
		if r.now.Before(end) && !r.now.Before(end.Add(-w.spec.length)) {
			due = append(due, r)
		}
	}
	if len(due) > 0 {
		w.emit(w.rule, due)
	}
	// Keep what the next window still covers.
	w.next = end.Add(w.spec.step)
	from := w.next.Add(-w.spec.length)
	w.rows = slices.DeleteFunc(w.rows, func(r *env) bool {
		old := r.now.Before(from)
		if old {
			w.bytes -= len(r.msg.Payload)
		}
		return old
	})
	if len(w.rows) == 0 {
		w.timer = nil
		return
	}
	w.timer.Reset(time.Until(w.next))
}

// aggregateRows groups a window's messages and selects once for each group, in
// the order the groups appeared. Fields outside an aggregate are those of the
// group's last message.
func (q *Query) aggregateRows(rows []*env) ([]result, error) {
	var keys []string
	groups := map[string][]*env{}
	for _, r := range rows {
		values := make([]any, len(q.groupBy))
		for i, x := range q.groupBy {
			v, err := x.eval(r)
			if err != nil {
				return nil, err
			}
			values[i] = v
		}
		b, err := json.Marshal(values)
		if err != nil {
			return nil, err
		}
		k := string(b)
		if groups[k] == nil {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], r)
	}
	results := make([]result, 0, len(keys))
	for _, k := range keys {
		g := groups[k]
		e := *g[len(g)-1]
		e.group = g
		out, err := q.selected(&e)
		if err != nil {
			return nil, err
		}
		e.group = nil
		results = append(results, result{out, &e})
	}
	return results, nil
}

// aggregate is a function over the window; x is nil for count(*).
type aggregate struct {
	name string
	x    expr
}

func isAggregate(name string) bool {
	switch name {
	case "count", "sum", "avg", "min", "max", "first", "last":
		// first and last are also array functions; see the parser.
		return true
	}
	return false
}

// aggregate reads the argument, '(' already taken.
func (p *parser) aggregate(name string) (expr, error) {
	a := aggregate{name: name}
	if name != "count" || !p.punct("*") {
		p.aggregates = false
		x, err := p.or()
		p.aggregates = true
		if err != nil {
			return nil, err
		}
		a.x = x
	}
	if !p.punct(")") {
		return nil, fmt.Errorf("%s() takes one argument", name)
	}
	return a, nil
}

// eval skips nulls, and sum and avg anything that is not a number. With nothing
// left the answer is null, except for count.
func (a aggregate) eval(e *env) (any, error) {
	if a.x == nil {
		return float64(len(e.group)), nil
	}
	var first, last, low, high any
	count, numbers, sum := 0, 0, 0.0
	for _, r := range e.group {
		v, err := a.x.eval(r)
		if err != nil {
			return nil, err
		}
		if v == nil {
			continue
		}
		if count++; count == 1 {
			first = v
		}
		last = v
		if n, ok := v.(float64); ok {
			numbers++
			sum += n
		}
		switch v.(type) {
		case float64, string:
			if low == nil {
				low, high = v, v
				continue
			}
			if c, ok := order(v, low); ok && c < 0 {
				low = v
			}
			if c, ok := order(v, high); ok && c > 0 {
				high = v
			}
		}
	}
	switch a.name {
	case "count":
		return float64(count), nil
	case "first":
		return first, nil
	case "last":
		return last, nil
	case "min":
		return low, nil
	case "max":
		return high, nil
	}
	if numbers == 0 {
		return nil, nil
	}
	if a.name == "avg" {
		sum /= float64(numbers)
	}
	return finite(sum), nil
}

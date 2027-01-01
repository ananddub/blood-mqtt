package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// outputs gives the outputs of a statement on one message, as JSON.
func outputs(t *testing.T, sql, payload string) []string {
	t.Helper()
	q, err := ParseSQL(sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	results, err := q.Run(&env{msg: Message{Topic: "s/1", Payload: []byte(payload), ClientID: "dev-1"}, now: time.Unix(1700000000, 123e6)})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	var out []string
	for _, r := range results {
		b, _ := json.Marshal(r.out)
		out = append(out, string(b))
	}
	return out
}

// value is the result of one expression.
func value(t *testing.T, x, payload string) string {
	t.Helper()
	out := outputs(t, `SELECT `+x+` AS v FROM "#"`, payload)
	return strings.TrimSuffix(strings.TrimPrefix(out[0], `{"v":`), "}")
}

const sample = `{"temp":31.5,"name":"pump-07","tags":["a","b","c"],"m":{"a":{"b":1}},"z":null,"u":"a_b%"}`

func TestClauses(t *testing.T) {
	for x, want := range map[string]string{
		`CASE WHEN payload.temp > 30 THEN 'hot' WHEN payload.temp > 10 THEN 'warm' ELSE 'cold' END`: `"hot"`,
		`case when payload.temp > 99 then 1 end`:                                                    `null`,
		`CASE payload.name WHEN 'x' THEN 1 WHEN 'pump-07' THEN 2 ELSE 3 END`:                        `2`,
		`CASE payload.z WHEN null THEN 1 ELSE 3 END`:                                                `3`,
		`CASE WHEN true THEN CASE WHEN false THEN 1 ELSE 2 END END`:                                 `2`,
		`payload.temp IN (1, 31.5)`:                                                                 `true`,
		`payload.temp NOT IN (1, 31.5)`:                                                             `false`,
		`payload.z NOT IN (1)`:                                                                      `false`,
		`payload.z IS NULL`:                                                                         `true`,
		`payload.temp IS NOT NULL`:                                                                  `true`,
		`payload.name LIKE 'pump-__'`:                                                               `true`,
		`payload.name NOT LIKE 'pump%'`:                                                             `false`,
		`payload.u LIKE 'a\_b\%'`:                                                                   `true`,
		`payload.name LIKE 'pump\_07'`:                                                              `false`,
		`payload.name =~ '^pump-\d+$'`:                                                              `true`,
		`payload.name !~ '^pump'`:                                                                   `false`,
		`payload.temp =~ '3'`:                                                                       `false`,
		`payload.temp !~ '3'`:                                                                       `false`,
		`payload.name =~ concat('^', 'pu')`:                                                         `true`,
		`payload.temp BETWEEN 30 AND 31.5`:                                                          `true`,
		`payload.temp NOT BETWEEN 30 AND 40`:                                                        `false`,
		`payload.temp BETWEEN 1 + 1 AND 10 * 2 or payload.name = 'pump-07'`:                         `true`,
		`payload.name BETWEEN 'a' AND 'q'`:                                                          `true`,
		`payload.z NOT BETWEEN 1 AND 2`:                                                             `false`,
		`not payload.temp in (1) and payload.temp between 31 and 32`:                                `true`,
	} {
		if got := value(t, x, sample); got != want {
			t.Errorf("%s = %s, want %s", x, got, want)
		}
	}
}

func TestFunctions(t *testing.T) {
	for x, want := range map[string]string{
		`md5('abc')`:            `"900150983cd24fb0d6963f7d28e17f72"`,
		`sha('abc')`:            `"a9993e364706816aba3e25717850c26c9cd0d89d"`,
		`sha256('abc')`:         `"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"`,
		`base64_encode('hi')`:   `"aGk="`,
		`base64_decode('aGk=')`: `"hi"`,
		`base64_decode('!')`:    `null`,
		`hex_encode('hi')`:      `"6869"`,
		`hex_decode('6869')`:    `"hi"`,
		`md5(payload.z)`:        `null`,

		`is_null(payload.z)`: `true`, `is_not_null(payload.z)`: `false`, `is_str(payload.name)`: `true`,
		`is_num(payload.temp)`: `true`, `is_bool(payload.temp)`: `false`, `is_array(payload.tags)`: `true`,
		`is_map(payload.m)`: `true`,

		`nth(2, payload.tags)`: `"b"`, `nth(9, payload.tags)`: `null`, `first(payload.tags)`: `"a"`,
		`last(payload.tags)`: `"c"`, `first(payload.z)`: `null`,
		`map_get('a.b', payload.m)`: `1`, `map_get('x', payload.m, 'd')`: `"d"`,
		`map_put('a.c', 2, payload.m)`: `{"a":{"b":1,"c":2}}`, `payload.m`: `{"a":{"b":1}}`,
		`join('-', payload.tags)`: `"a-b-c"`, `join(payload.tags, '+')`: `"a+b+c"`, `join_to_string(payload.tags)`: `"a, b, c"`,
		`replace(payload.name, '-', '/')`:                           `"pump/07"`,
		`regex_match(payload.name, '\d')`:                           `true`,
		`regex_replace(payload.name, '(\d+)', 'n\1')`:               `"pump-n07"`,
		`regex_replace(payload.name, 'p(u)', '$1$1')`:               `"uump-07"`,
		`regex_extract(payload.name, '(\w+)-(\d+)')`:                `["pump","07"]`,
		`regex_extract(payload.name, '\d+')`:                        `["07"]`,
		`regex_extract(payload.name, 'zz')`:                         `[]`,
		`sprintf('%s=%.2f (%d) %%', payload.name, payload.temp, 7)`: `"pump-07=31.50 (7) %"`,

		`now_timestamp()`:         `1700000000123`,
		`now_timestamp('second')`: `1700000000`,
		`format_date('second', 'Z', '%Y-%m-%d %H:%M:%S%:z', 0)`:                                     `"1970-01-01 00:00:00+00:00"`,
		`format_date('millisecond', '+05:30', 'Jan 1 %H:%M.%3N', 1700000000123)`:                    `"Jan 1 03:43.123"`,
		`date_to_unix_ts('second', '%Y-%m-%d %H:%M:%S', '2023-11-14 22:13:20')`:                     `1700000000`,
		`date_to_unix_ts('second', '+01:00', '%Y-%m-%d %H', '1970-01-01 01')`:                       `0`,
		`date_to_unix_ts('millisecond', '%Y-%m-%dT%H:%M:%S.%3N%:z', '1970-01-01T00:00:01.5+00:00')`: `1500`,
		`date_to_unix_ts('second', '%Y-%m-%d', '2023-02-30')`:                                       `null`,
	} {
		if got := value(t, x, sample); got != want {
			t.Errorf("%s = %s, want %s", x, got, want)
		}
	}
	if got := value(t, `now_rfc3339('millisecond')`, ""); !strings.HasPrefix(got, `"2023-11-1`) || !strings.Contains(got, ".123") {
		t.Error(got)
	}
	if got := value(t, `uuid_v4()`, ""); !regexp.MustCompile(`^"[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}"$`).MatchString(got) {
		t.Error(got)
	}
	// The payload is hashed as received, not as re-encoded JSON.
	if value(t, `sha256(payload)`, `{ "a" : 1 }`) != value(t, `sha256('{ "a" : 1 }')`, "") {
		t.Error("sha256(payload) re-encoded the payload")
	}
	for _, x := range []string{
		`sprintf('%999999999d', 1)`, `sprintf('%d')`, `sprintf('%*d', 1, 2)`, `now_timestamp('year')`,
		`format_date('second', 'x', '%Y')`, `replace(payload, 'a', payload)`, `regex_replace(payload, 'a', payload)`,
	} {
		q, err := ParseSQL(`SELECT ` + x + ` FROM "#"`)
		if err != nil {
			t.Fatal(x, err)
		}
		if _, err := q.Run(&env{msg: Message{Payload: []byte(strings.Repeat("a", 2000))}}); err == nil {
			t.Error("no error:", x)
		}
	}
}

func TestForEach(t *testing.T) {
	const payload = `{"dev":"d1","sensors":[{"n":"a","t":10},{"n":"b","t":40},{"n":"c","t":50}]}`
	got := outputs(t, `FOREACH payload.sensors AS s DO s.n AS name, s.t, payload.dev AS dev, clientid INCASE s.t > 30 FROM "s/#" WHERE payload.dev = 'd1'`, payload)
	want := []string{`{"clientid":"dev-1","dev":"d1","name":"b","t":40}`, `{"clientid":"dev-1","dev":"d1","name":"c","t":50}`}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal(got)
	}
	if got := outputs(t, `FOREACH payload.sensors DO item.n INCASE item.t < 20 FROM "#"`, payload); fmt.Sprint(got) != `[{"n":"a"}]` {
		t.Fatal(got)
	}
	// Without DO, and with *, an item is its own fields, or a value under its name.
	if got := outputs(t, `FOREACH payload.sensors FROM "#"`, payload); len(got) != 3 || got[0] != `{"n":"a","t":10}` {
		t.Fatal(got)
	}
	if got := outputs(t, `FOREACH split('x,y', ',') AS w DO * FROM "#"`, ""); fmt.Sprint(got) != `[{"w":"x"} {"w":"y"}]` {
		t.Fatal(got)
	}
	for _, none := range []string{`FOREACH payload.dev FROM "#"`, `FOREACH payload.sensors FROM "#" WHERE payload.dev = 'x'`} {
		if got := outputs(t, none, payload); len(got) != 0 {
			t.Fatal(none, got)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, bad := range []string{
		`SELECT CASE END FROM "a"`, `SELECT CASE WHEN 1 THEN 2 FROM "a"`, `SELECT CASE WHEN 1 END FROM "a"`,
		`SELECT * FROM "a" WHERE 1 BETWEEN 2`, `SELECT * FROM "a" WHERE 1 NOT 2`, `SELECT * FROM "a" WHERE 'x' =~ '('`,
		`SELECT * FROM "a" WHERE 'x' =~ 5`, `FOREACH FROM "a"`, `FOREACH payload DO FROM "a"`,
		`SELECT count(*) FROM "a"`, `SELECT max(payload) FROM "a"`, `SELECT qos FROM "a" GROUP BY qos`,
		`SELECT * FROM "a" TumblingWindow(ss, 1)`, `FOREACH payload FROM "a" CountWindow(2)`,
		`SELECT count(*) FROM "a" WHERE count(*) > 1 CountWindow(2)`, `SELECT sum(max(payload)) FROM "a" CountWindow(2)`,
		`SELECT avg(*) FROM "a" CountWindow(2)`, `SELECT qos FROM "a" CountWindow(0)`, `SELECT qos FROM "a" CountWindow(20000)`,
		`SELECT qos FROM "a" TumblingWindow(dd, 1)`, `SELECT qos FROM "a" TumblingWindow(ms, 1)`,
		`SELECT qos FROM "a" TumblingWindow(hh, 25)`, `SELECT qos FROM "a" SlidingWindow(ss, 1, 2)`,
		`SELECT qos FROM "a" GROUP BY CountWindow(1), CountWindow(2)`, `SELECT CountWindow(2) FROM "a"`,
	} {
		if _, err := ParseSQL(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestAggregates(t *testing.T) {
	q, err := ParseSQL(`SELECT clientid, count(*) AS n, count(payload.v) AS c, sum(payload.v) AS s, round(avg(payload.v)) AS a,
		min(payload.v) AS lo, max(payload.v) AS hi, first(payload.v) AS f, last(payload.v) AS l, first(last(payload.list)) AS x
		FROM "#" GROUP BY clientid, CountWindow(5)`)
	if err != nil {
		t.Fatal(err)
	}
	var rows []*env
	for _, m := range []struct{ id, payload string }{
		{"a", `{"v":1,"list":[1,2]}`}, {"b", `{"v":"text"}`}, {"a", `{}`}, {"a", `{"v":6}`},
	} {
		rows = append(rows, &env{msg: Message{ClientID: m.id, Payload: []byte(m.payload)}})
	}
	results, err := q.aggregateRows(rows)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range results {
		b, _ := json.Marshal(r.out)
		got = append(got, string(b))
	}
	want := []string{
		`{"a":4,"c":2,"clientid":"a","f":1,"hi":6,"l":6,"lo":1,"n":3,"s":7,"x":2}`,
		`{"a":null,"c":1,"clientid":"b","f":"text","hi":"text","l":"text","lo":"text","n":1,"s":null,"x":null}`,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal(got)
	}
}

// windowEngine is an engine with one windowed rule that republishes.
func windowEngine(t *testing.T, sql string) (*Engine, Rule, chan outgoing) {
	t.Helper()
	schemas, _ := newSchemas(nil)
	published := make(chan outgoing, 256)
	e := newEngine(&fakeBridges{}, schemas, func(m outgoing) error { published <- m; return nil })
	rule := Rule{ID: "w", Enabled: true, SQL: sql, Actions: []Action{{Type: "republish", Topic: "out/${clientid}"}}}
	if err := e.SetRules([]Rule{rule}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.StopWindows)
	return e, rule, published
}

func send(e *Engine, id string, v int) {
	e.Handle(Message{Topic: "in", ClientID: id, Payload: fmt.Appendf(nil, `{"v":%d}`, v)})
}

func receive(t *testing.T, c chan outgoing) string {
	t.Helper()
	select {
	case m := <-c:
		return m.Topic + " " + string(m.Payload)
	case <-time.After(3 * time.Second):
		t.Fatal("nothing published")
		return ""
	}
}

func quiet(t *testing.T, c chan outgoing, d time.Duration) {
	t.Helper()
	select {
	case m := <-c:
		t.Fatal("published", m.Topic, string(m.Payload))
	case <-time.After(d):
	}
}

func TestCountWindow(t *testing.T) {
	const sql = `SELECT clientid, sum(payload.v) AS s FROM "in" WHERE payload.v > 0 GROUP BY clientid, CountWindow(3)`
	e, rule, out := windowEngine(t, sql)
	send(e, "a", 1)
	send(e, "a", -5) // WHERE keeps it out of the window
	send(e, "b", 2)
	quiet(t, out, 50*time.Millisecond)
	send(e, "a", 3)
	for _, want := range []string{`out/a {"clientid":"a","s":4}`, `out/b {"clientid":"b","s":2}`} {
		if got := receive(t, out); got != want {
			t.Fatal(got)
		}
	}
	v := e.Views()[0]
	if v.Matched != 4 || v.Passed != 3 || v.Succeeded != 2 {
		t.Fatalf("%+v", v)
	}

	// A change of the actions keeps the window; a change of statement does not.
	send(e, "a", 1)
	send(e, "a", 1)
	rule.Actions = []Action{{Type: "republish", Topic: "new"}}
	if err := e.SetRules([]Rule{rule}); err != nil {
		t.Fatal(err)
	}
	send(e, "a", 1)
	if got := receive(t, out); got != `new {"clientid":"a","s":3}` {
		t.Fatal(got)
	}
	send(e, "a", 1)
	send(e, "a", 1)
	rule.SQL = strings.Replace(sql, "> 0", "> -1", 1)
	if err := e.SetRules([]Rule{rule}); err != nil {
		t.Fatal(err)
	}
	send(e, "a", 1)
	quiet(t, out, 100*time.Millisecond)
}

func TestTumblingWindow(t *testing.T) {
	e, _, out := windowEngine(t, `SELECT clientid, count(*) AS n, max(payload.v) AS hi FROM "in" GROUP BY clientid, TumblingWindow(ms, 200)`)
	for round := range 2 {
		send(e, "a", 1)
		send(e, "a", 5+round)
		want := fmt.Sprintf(`out/a {"clientid":"a","hi":%d,"n":2}`, 5+round)
		if got := receive(t, out); got != want {
			t.Fatal(got)
		}
		// Empty windows say nothing.
		quiet(t, out, 300*time.Millisecond)
	}
}

func TestSlidingWindow(t *testing.T) {
	e, _, out := windowEngine(t, `SELECT clientid, count(*) AS n FROM "in" SlidingWindow(ms, 600, 200)`)
	send(e, "a", 1)
	// One message stays in three windows, one step apart, then leaves.
	for range 3 {
		if got := receive(t, out); got != `out/a {"clientid":"a","n":1}` {
			t.Fatal(got)
		}
	}
	quiet(t, out, 500*time.Millisecond)
}

func TestWindowCleanup(t *testing.T) {
	const sql = `SELECT clientid, count(*) AS n FROM "in" TumblingWindow(ms, 100)`
	for name, change := range map[string]func(Rule) []Rule{
		"delete":  func(Rule) []Rule { return nil },
		"disable": func(r Rule) []Rule { r.Enabled = false; return []Rule{r} },
		"edit":    func(r Rule) []Rule { r.SQL += " "; return []Rule{r} },
	} {
		t.Run(name, func(t *testing.T) {
			e, rule, out := windowEngine(t, sql)
			send(e, "a", 1)
			if err := e.SetRules(change(rule)); err != nil {
				t.Fatal(err)
			}
			quiet(t, out, 250*time.Millisecond)
		})
	}
}

func TestWindowIsBounded(t *testing.T) {
	e, _, _ := windowEngine(t, `SELECT count(*) AS n FROM "in" TumblingWindow(hh, 1)`)
	for range maxWindowRows + 3 {
		send(e, "a", 1)
	}
	if v := e.Views()[0]; v.Errors != 3 {
		t.Fatalf("%+v", v)
	}
}

// Messages, rule changes and timers at once, for the race detector.
func TestWindowConcurrency(t *testing.T) {
	e, rule, out := windowEngine(t, `SELECT clientid, count(*) AS n FROM "in" TumblingWindow(ms, 10)`)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 300 {
			rule.Actions[0].QoS = 0
			_ = e.SetRules([]Rule{{ID: rule.ID, Enabled: i%7 != 0, SQL: rule.SQL, Actions: []Action{{Type: "republish", Topic: "x"}}}})
			time.Sleep(100 * time.Microsecond)
		}
	}()
	for {
		select {
		case <-done:
			return
		case <-out:
		default:
			send(e, "a", 1)
		}
	}
}

func TestRuleTestEndpoint(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig()
	store, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := NewManager(nil, nil)
	control, err := newControl(cfg, store, manager, &fakeBroker{})
	if err != nil {
		t.Fatal(err)
	}
	defer control.auth.Close()
	audit, err := openAudit(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	h := (&api{cfg: cfg, manager: manager, core: nil, control: control, audit: audit, started: time.Now()}).handler(fstest.MapFS{})
	token := hs256(map[string]any{"sub": "x", "role": "admin", "exp": time.Now().Unix() + 60})
	test := func(sql, payload string) string {
		body, _ := json.Marshal(map[string]any{"sql": sql, "topic": "t", "payload": payload, "clientid": "c"})
		r := httptest.NewRequest("POST", "/api/rules/test", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return fmt.Sprint(w.Code, " ", strings.TrimSpace(w.Body.String()))
	}
	for _, c := range []struct{ sql, payload, want string }{
		{`SELECT CASE WHEN payload.v IN (1,2) AND clientid =~ '^c' THEN 'y' END AS r FROM "t"`, `{"v":2}`,
			`200 {"matched":true,"output":{"r":"y"}}`},
		{`FOREACH payload.a AS x DO x INCASE x > 1 FROM "t"`, `{"a":[1,2,3]}`,
			`200 {"matched":true,"output":{"x":2},"outputs":[{"x":2},{"x":3}]}`},
		{`FOREACH payload.a FROM "t"`, `{"a":[]}`, `200 {"matched":false,"reason":"FOREACH gave no items: it needs an array with an item INCASE keeps"}`},
		{`SELECT count(*) AS n FROM "t" CountWindow(5)`, `1`,
			`200 {"matched":true,"output":{"n":1},"outputs":[{"n":1}],"note":"window preview: the aggregates cover this one sample"}`},
		{`SELECT count(*) AS n FROM "t" WHERE false CountWindow(5)`, `1`, `200 {"matched":false,"reason":"WHERE is not true for this message"}`},
	} {
		if got := test(c.sql, c.payload); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.sql, got, c.want)
		}
	}
	if got := test(`SELECT * FROM "t" WHERE`, ""); !strings.HasPrefix(got, fmt.Sprint(http.StatusUnprocessableEntity)) {
		t.Error(got)
	}
}

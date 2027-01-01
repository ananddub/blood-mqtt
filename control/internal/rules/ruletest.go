package rules

import (
	"errors"
	"slices"
	"time"

	"blood-mqtt/control/internal/types"
)

// testResult is the answer of the SQL tester. Outputs is set when a rule can
// give several (FOREACH, a window), and Output is then the first.
type testResult struct {
	Matched bool           `json:"matched"`
	Reason  string         `json:"reason,omitempty"`
	Output  map[string]any `json:"output,omitempty"`

	Outputs []map[string]any `json:"outputs,omitempty"`
	Note    string           `json:"note,omitempty"`
}

// testInput is a statement and the sample message to try it on.
type TestInput struct {
	SQL      string `json:"sql" validate:"required"`
	Topic    string `json:"topic" validate:"required"`
	Payload  string `json:"payload"`
	ClientID string `json:"clientid"`
	Username string `json:"username"`
	QoS      byte   `json:"qos"`
	Schema   string `json:"schema"`
}

// testStatement runs a statement on a sample; nothing is sent anywhere. The
// string is the API error code that goes with an error.
func TestStatement(in TestInput, schemas *Schemas) (testResult, string, error) {
	q, err := ParseSQL(in.SQL)
	if err != nil {
		return testResult{}, "invalid_sql", err
	}
	if !types.ValidTopicName(in.Topic) {
		return testResult{}, "invalid", errors.New("give a sample topic without wildcards")
	}
	if !slices.ContainsFunc(q.From, func(f string) bool { return types.TopicMatches(f, in.Topic) }) {
		return testResult{Reason: "the topic does not match FROM"}, "", nil
	}
	e := &env{msg: types.Message{Topic: in.Topic, Payload: []byte(in.Payload), QoS: in.QoS, ClientID: in.ClientID},
		username: in.Username, now: time.Now(), schemas: schemas}
	var results []result
	if q.window == nil {
		results, err = q.Run(e)
	} else if matched, werr := q.matches(e); matched {
		results, err = q.aggregateRows([]*env{e})
	} else {
		err = werr
	}
	if err != nil {
		return testResult{}, "invalid_sql", err
	}
	if len(results) == 0 {
		reason := "WHERE is not true for this message"
		if ok, _ := q.matches(e); ok && q.each != nil {
			reason = "FOREACH gave no items: it needs an array with an item INCASE keeps"
		}
		return testResult{Reason: reason}, "", nil
	}
	if in.Schema != "" {
		if _, err := schemas.Decode(in.Schema, e.msg.Payload); err != nil {
			return testResult{Reason: "schema " + in.Schema + ": " + err.Error()}, "", nil
		}
	}
	answer := testResult{Matched: true, Output: results[0].out}
	if q.each != nil || q.window != nil {
		for _, r := range results {
			answer.Outputs = append(answer.Outputs, r.out)
		}
	}
	if q.window != nil {
		answer.Note = "window preview: the aggregates cover this one sample"
	}
	return answer, "", nil
}

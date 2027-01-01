// Package types holds the message and topic types the other packages share.
package types

import (
	"unicode/utf8"
)

// Message is one published MQTT message.
type Message struct {
	Topic    string
	Payload  []byte
	QoS      byte
	ClientID string
	Username string
	// Done, when set, is told the outcome: "" or why delivery failed.
	Done func(string)
	// Span is set on the few messages OpenTelemetry traces.
	Span *SpanRef
}

func (m Message) Report(err string) {
	if m.Done != nil {
		m.Done(err)
	}
}

func (m Message) Text() (string, bool) { return string(m.Payload), utf8.Valid(m.Payload) }

// SpanRef ties a message's delivery spans to its publish span.
type SpanRef struct{ TraceID, SpanID string }

// Outgoing is a message the control plane wants the broker to publish.
type Outgoing struct {
	Topic   string `json:"topic"`
	Payload []byte `json:"payload"`
	QoS     int    `json:"qos"`
	Retain  bool   `json:"retain"`
}

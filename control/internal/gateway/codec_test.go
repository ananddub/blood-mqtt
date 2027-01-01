package gateway

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestStompFrames(t *testing.T) {
	raw := encodeStomp("SEND", []byte("a\x00b"), "destination", "x:y\nz")
	f, err := readStomp(bufio.NewReader(bytes.NewReader(append([]byte("\n\n"), raw...))))
	if err != nil || f.command != "SEND" || f.headers["destination"] != "x:y\nz" || string(f.body) != "a\x00b" {
		t.Fatalf("%v %+v", err, f)
	}
	for _, bad := range []string{"SEND\ncontent-length:99999999\n\n", "SEND\n\n" + strings.Repeat("a", maxStompFrame+1), "SEND\nnocolon\n\n\x00"} {
		if _, err := readStomp(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Fatalf("%.30q was accepted", bad)
		}
	}
}

func TestCoAPCodec(t *testing.T) {
	m := coapMessage{kind: coapCON, code: codePOST, id: 7, token: []byte{1, 2}, payload: []byte("p"),
		options: []coapOption{{optURIPath, []byte("mqtt")}, {optURIPath, bytes.Repeat([]byte("a"), 300)}, {optURIQuery, []byte("u=bob")}}}
	got, err := parseCoAP(m.marshal())
	a, _ := json.Marshal([]any{m.kind, m.code, m.id, m.token, m.payload})
	b, _ := json.Marshal([]any{got.kind, got.code, got.id, got.token, got.payload})
	if err != nil || !bytes.Equal(a, b) || len(got.options) != 3 || len(got.options[1].value) != 300 || string(got.options[2].value) != "u=bob" {
		t.Fatalf("%v %+v", err, got)
	}
	// Truncations and junk must fail or parse, never panic.
	raw := m.marshal()
	for i := range raw {
		parseCoAP(raw[:i])
	}
	for _, bad := range [][]byte{{0x49, 1, 0, 0}, {0x40, 1, 0, 0, 0xF0}, {0x40, 1, 0, 0, 0xFF}, {0x40, 1, 0, 0, 0x15}} {
		if _, err := parseCoAP(bad); err == nil {
			t.Fatalf("%x was accepted", bad)
		}
	}
}

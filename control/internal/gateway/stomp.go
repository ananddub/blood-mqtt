package gateway

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// STOMP 1.0 to 1.2 over TCP. A destination is an MQTT topic (a leading /topic/
// is dropped); SUBSCRIBE takes MQTT filters. Acknowledgement is the broker's:
// ACK and NACK are accepted and ignored. Transactions are not supported, and
// neither side sends heart-beats.

const (
	maxStompFrame   = 1 << 20
	maxStompHeaders = 64
	maxStompSubs    = 100
)

type stompFrame struct {
	command string
	headers map[string]string
	body    []byte
}

var (
	stompUnescape = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\c`, ":", `\r`, "\r")
	stompEscape   = strings.NewReplacer(`\`, `\\`, "\n", `\n`, ":", `\c`, "\r", `\r`)
)

// readStomp reads one frame, skipping the newlines that may precede it.
func readStomp(r *bufio.Reader) (*stompFrame, error) {
	budget := maxStompFrame
	line := func() (string, error) {
		var b []byte
		for {
			part, err := r.ReadSlice('\n')
			if budget -= len(part); budget < 0 {
				return "", errors.New("the frame is too large")
			}
			b = append(b, part...)
			if err == nil {
				return strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"), nil
			}
			if err != bufio.ErrBufferFull {
				return "", err
			}
		}
	}
	f := &stompFrame{headers: map[string]string{}}
	for f.command == "" {
		var err error
		if f.command, err = line(); err != nil {
			return nil, err
		}
	}
	for {
		l, err := line()
		if err != nil {
			return nil, err
		}
		if l == "" {
			break
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok || len(f.headers) >= maxStompHeaders {
			return nil, errors.New("bad header")
		}
		if f.command != "CONNECT" && f.command != "STOMP" {
			k, v = stompUnescape.Replace(k), stompUnescape.Replace(v)
		}
		// The first of a repeated header counts.
		if _, seen := f.headers[k]; !seen {
			f.headers[k] = v
		}
	}
	if s, ok := f.headers["content-length"]; ok {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > budget {
			return nil, errors.New("bad content-length")
		}
		f.body = make([]byte, n)
		if _, err := io.ReadFull(r, f.body); err != nil {
			return nil, err
		}
		if b, err := r.ReadByte(); err != nil || b != 0 {
			return nil, errors.New("the frame does not end in a NUL")
		}
		return f, nil
	}
	for {
		part, err := r.ReadSlice(0)
		if budget -= len(part); budget < 0 {
			return nil, errors.New("the frame is too large")
		}
		f.body = append(f.body, part...)
		if err == nil {
			f.body = f.body[:len(f.body)-1]
			return f, nil
		}
		if err != bufio.ErrBufferFull {
			return nil, err
		}
	}
}

// encodeStomp writes headers as key, value pairs.
func encodeStomp(command string, body []byte, headers ...string) []byte {
	var b strings.Builder
	b.WriteString(command + "\n")
	for i := 0; i+1 < len(headers); i += 2 {
		k, v := headers[i], headers[i+1]
		if command != "CONNECTED" {
			k, v = stompEscape.Replace(k), stompEscape.Replace(v)
		}
		b.WriteString(k + ":" + v + "\n")
	}
	if len(body) > 0 {
		fmt.Fprintf(&b, "content-length:%d\n", len(body))
	}
	b.WriteByte('\n')
	b.Write(body)
	b.WriteByte(0)
	return []byte(b.String())
}

type stompServer struct {
	env    gatewayEnv
	l      net.Listener
	cancel context.CancelFunc

	mu     sync.Mutex
	conns  map[net.Conn]bool
	closed bool
}

func startSTOMP(c Config, env gatewayEnv) (server, error) {
	l, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &stompServer{env: env, l: l, cancel: cancel, conns: map[net.Conn]bool{}}
	go s.accept()
	go everySecond(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for conn := range s.conns {
			if env.bannedIP(ipOf(conn.RemoteAddr())) {
				conn.Close()
			}
		}
	})
	return s, nil
}

func (s *stompServer) Addr() string { return s.l.Addr().String() }

func (s *stompServer) Close() {
	s.cancel()
	s.l.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for conn := range s.conns {
		conn.Close()
	}
}

func (s *stompServer) accept() {
	for {
		conn, err := s.l.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		ok := !s.closed && len(s.conns) < maxGatewayClients && !s.env.bannedIP(ipOf(conn.RemoteAddr()))
		if ok {
			s.conns[conn] = true
		}
		s.mu.Unlock()
		if !ok {
			s.env.stats.refused.Add(1)
			conn.Close()
			continue
		}
		go func() {
			defer func() {
				conn.Close()
				s.mu.Lock()
				delete(s.conns, conn)
				s.mu.Unlock()
			}()
			s.serve(conn)
		}()
	}
}

type stompSub struct{ id, filter, prefix string }

func (s *stompServer) serve(conn net.Conn) {
	var writing sync.Mutex
	send := func(frame []byte) {
		writing.Lock()
		defer writing.Unlock()
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write(frame); err != nil {
			conn.Close()
		}
	}
	refuse := func(message string) { send(encodeStomp("ERROR", nil, "message", message)) }

	r := bufio.NewReader(conn)
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	hello, err := readStomp(r)
	if err != nil || (hello.command != "CONNECT" && hello.command != "STOMP") {
		refuse("send CONNECT first")
		return
	}
	conn.SetReadDeadline(time.Time{})

	var mu sync.Mutex
	subs := map[string]stompSub{}
	var seq uint64
	receive := func(topic string, payload []byte, qos byte, retained bool) {
		mu.Lock()
		var matching []stompSub
		for _, sub := range subs {
			if subscribed(sub.filter, topic) {
				matching = append(matching, sub)
			}
		}
		mu.Unlock()
		for _, sub := range matching {
			seq++
			send(encodeStomp("MESSAGE", payload, "subscription", sub.id, "message-id", strconv.FormatUint(seq, 10),
				"destination", sub.prefix+topic, "qos", strconv.Itoa(int(qos)), "retained", strconv.FormatBool(retained)))
		}
	}
	id := hello.headers["client-id"]
	if id == "" {
		id = "stomp-" + strings.ToLower(rand.Text()[:12])
	}
	session, err := dialSession(s.env, id, hello.headers["login"], hello.headers["passcode"], receive, func() { conn.Close() })
	if err != nil {
		refuse(err.Error())
		return
	}
	defer session.close()
	version := "1.0"
	for _, v := range []string{"1.1", "1.2"} {
		if strings.Contains(hello.headers["accept-version"], v) {
			version = v
		}
	}
	send(encodeStomp("CONNECTED", nil, "version", version, "heart-beat", "0,0", "server", "blood-mqtt", "session", id))

	for {
		f, err := readStomp(r)
		if err != nil {
			return
		}
		destination, prefix := f.headers["destination"], ""
		if rest, ok := strings.CutPrefix(destination, "/topic/"); ok {
			destination, prefix = rest, "/topic/"
		}
		switch f.command {
		case "SEND":
			qos := byte(0)
			if f.headers["qos"] != "0" {
				qos = 1
			}
			err = session.publish(destination, qos, f.headers["retain"] == "true", f.body)
		case "SUBSCRIBE":
			// 1.0 may leave the id out.
			key := f.headers["id"]
			if key == "" {
				key = f.headers["destination"]
			}
			mu.Lock()
			_, used := subs[key]
			full := len(subs) >= maxStompSubs
			if !used && !full {
				subs[key] = stompSub{key, destination, prefix}
			}
			mu.Unlock()
			if used || full {
				err = errors.New("the subscription id is in use, or there are too many")
				break
			}
			err = session.subscribe(destination, 1)
		case "UNSUBSCRIBE":
			key := f.headers["id"]
			if key == "" {
				key = f.headers["destination"]
			}
			mu.Lock()
			sub, ok := subs[key]
			delete(subs, key)
			shared := false
			for _, o := range subs {
				shared = shared || o.filter == sub.filter
			}
			mu.Unlock()
			if ok && !shared {
				err = session.unsubscribe(sub.filter)
			}
		case "ACK", "NACK":
		case "DISCONNECT":
			if receipt := f.headers["receipt"]; receipt != "" {
				send(encodeStomp("RECEIPT", nil, "receipt-id", receipt))
			}
			return
		default:
			err = errors.New("this command is not supported")
		}
		if err != nil {
			// STOMP ends the connection after an ERROR.
			refuse(err.Error())
			return
		}
		if receipt := f.headers["receipt"]; receipt != "" {
			send(encodeStomp("RECEIPT", nil, "receipt-id", receipt))
		}
	}
}

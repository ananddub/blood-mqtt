package gateway

import (
	"context"
	"crypto/rand"
	bin "encoding/binary"
	"errors"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"blood-mqtt/control/internal/types"
)

// A CoAP (RFC 7252) gateway with Observe (RFC 7641), over plain UDP.
//
//	POST|PUT coap://host/mqtt/<topic>?u=user&p=password[&c=clientid][&qos=1][&retain=true]
//	GET      the same, with the Observe option to subscribe to a topic filter;
//	         without it, the retained message of the topic.
//
// POST publishes, PUT publishes retained. Block-wise transfer is not supported,
// so a message must fit one datagram. Credentials travel in the clear: keep the
// listener on a trusted network.

const (
	coapCON, coapNON, coapACK, coapRST = 0, 1, 2, 3

	codeGET, codePOST, codePUT, codeDELETE = 1, 2, 3, 4

	codeChanged      = 2<<5 | 4
	codeContent      = 2<<5 | 5
	codeBadRequest   = 4 << 5
	codeUnauthorized = 4<<5 | 1
	codeForbidden    = 4<<5 | 3
	codeNotFound     = 4<<5 | 4
	codeNotAllowed   = 4<<5 | 5

	optObserve, optURIPath, optContentFormat, optURIQuery = 6, 11, 12, 15

	coapIdle       = 2 * time.Minute
	coapExchange   = 250 * time.Second // how long a message id is remembered
	maxCoapPayload = 60 << 10
)

type coapOption struct {
	number uint16
	value  []byte
}

type coapMessage struct {
	kind, code byte
	id         uint16
	token      []byte
	options    []coapOption // in ascending order
	payload    []byte
}

var errCoAP = errors.New("malformed CoAP message")

func parseCoAP(b []byte) (coapMessage, error) {
	var m coapMessage
	if len(b) < 4 || b[0]>>6 != 1 {
		return m, errCoAP
	}
	m.kind, m.code, m.id = b[0]>>4&3, b[1], bin.BigEndian.Uint16(b[2:])
	n := int(b[0] & 15)
	if n > 8 || len(b) < 4+n {
		return m, errCoAP
	}
	m.token, b = slices.Clone(b[4:4+n]), b[4+n:]
	number := 0
	// ext reads an option delta or length that does not fit four bits.
	ext := func(v int) (int, bool) {
		switch {
		case v < 13:
			return v, true
		case v == 13 && len(b) >= 1:
			v, b = int(b[0])+13, b[1:]
			return v, true
		case v == 14 && len(b) >= 2:
			v, b = int(bin.BigEndian.Uint16(b))+269, b[2:]
			return v, true
		}
		return 0, false
	}
	for len(b) > 0 {
		if b[0] == 0xFF {
			if len(b) == 1 {
				return m, errCoAP
			}
			m.payload = slices.Clone(b[1:])
			break
		}
		delta, length := int(b[0]>>4), int(b[0]&15)
		b = b[1:]
		delta, ok := ext(delta)
		if !ok {
			return m, errCoAP
		}
		length, ok = ext(length)
		number += delta
		if !ok || length > len(b) || number > 0xFFFF || len(m.options) >= 64 {
			return m, errCoAP
		}
		m.options = append(m.options, coapOption{uint16(number), slices.Clone(b[:length])})
		b = b[length:]
	}
	return m, nil
}

func (m coapMessage) marshal() []byte {
	b := []byte{1<<6 | m.kind<<4 | byte(len(m.token)), m.code, byte(m.id >> 8), byte(m.id)}
	b = append(b, m.token...)
	last := 0
	split := func(v int) (nibble byte, rest []byte) {
		switch {
		case v < 13:
			return byte(v), nil
		case v < 269:
			return 13, []byte{byte(v - 13)}
		}
		return 14, bin.BigEndian.AppendUint16(nil, uint16(v-269))
	}
	for _, o := range m.options {
		d, dx := split(int(o.number) - last)
		l, lx := split(len(o.value))
		b = append(append(append(append(b, d<<4|l), dx...), lx...), o.value...)
		last = int(o.number)
	}
	if len(m.payload) > 0 {
		b = append(append(b, 0xFF), m.payload...)
	}
	return b
}

// uint is a CoAP integer option: big endian without leading zeros.
func coapUint(v uint32) []byte {
	b := bin.BigEndian.AppendUint32(nil, v)
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	return b
}

type observer struct {
	token []byte
	topic string
	seq   uint32
	// pending is the notification awaiting its acknowledgement; a newer one
	// takes its place.
	pending *coapMessage
	sent    time.Time
	tries   int
}

// coapClient is one endpoint and login, with its MQTT connection.
type coapClient struct {
	key       string
	addr      *net.UDPAddr
	session   *session
	used      time.Time
	observers map[string]*observer // by token
	// waiting collects the retained message a plain GET asked for.
	waiting map[string]chan []byte
}

type cached struct {
	reply []byte // nil while the request is being handled
	at    time.Time
}

type coapServer struct {
	env    gatewayEnv
	conn   *net.UDPConn
	cancel context.CancelFunc
	// work bounds the requests being handled at once.
	work chan struct{}

	mu      sync.Mutex
	clients map[string]*coapClient
	seen    map[string]*cached
	mid     uint16
	closed  bool
}

func startCoAP(c Config, env gatewayEnv) (server, error) {
	addr, err := net.ResolveUDPAddr("udp", c.Listen)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	var start [2]byte
	rand.Read(start[:])
	s := &coapServer{env: env, conn: conn, cancel: cancel, work: make(chan struct{}, 64),
		clients: map[string]*coapClient{}, seen: map[string]*cached{}, mid: bin.BigEndian.Uint16(start[:])}
	go s.read()
	go everySecond(ctx, s.maintain)
	return s, nil
}

func (s *coapServer) Addr() string { return s.conn.LocalAddr().String() }

func (s *coapServer) Close() {
	s.cancel()
	s.conn.Close()
	s.mu.Lock()
	s.closed = true
	open := slices.Collect(maps.Values(s.clients))
	clear(s.clients)
	s.mu.Unlock()
	// Disconnecting waits for deliveries, and those take the lock.
	for _, c := range open {
		c.session.close()
	}
}

func (s *coapServer) write(to *net.UDPAddr, b []byte) { _, _ = s.conn.WriteToUDP(b, to) }

func (s *coapServer) read() {
	buf := make([]byte, 64<<10)
	for {
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if s.env.bannedIP(from.IP.String()) {
			s.env.stats.refused.Add(1)
			continue
		}
		m, err := parseCoAP(buf[:n])
		if err != nil {
			continue
		}
		switch {
		case m.kind == coapACK || m.kind == coapRST:
			s.answered(from, m)
		case m.code == 0:
			if m.kind == coapCON { // a ping
				s.write(from, coapMessage{kind: coapRST, id: m.id}.marshal())
			}
		default:
			s.request(from, m)
		}
	}
}

// request handles m once, and answers a retransmission from memory.
func (s *coapServer) request(from *net.UDPAddr, m coapMessage) {
	key := from.String() + "/" + string([]byte{byte(m.id >> 8), byte(m.id)})
	s.mu.Lock()
	if c := s.seen[key]; c != nil {
		reply := c.reply
		s.mu.Unlock()
		if reply != nil {
			s.write(from, reply)
		}
		return
	}
	if len(s.seen) >= 20_000 {
		s.mu.Unlock()
		return
	}
	entry := &cached{at: time.Now()}
	s.seen[key] = entry
	s.mu.Unlock()
	select {
	case s.work <- struct{}{}:
	default:
		s.mu.Lock()
		delete(s.seen, key) // the client will try again
		s.mu.Unlock()
		return
	}
	go func() {
		defer func() { <-s.work }()
		reply := s.serve(from, m)
		reply.token = m.token
		if m.kind == coapCON {
			reply.kind, reply.id = coapACK, m.id
		} else {
			reply.kind, reply.id = coapNON, s.nextID()
		}
		raw := reply.marshal()
		s.mu.Lock()
		entry.reply = raw
		s.mu.Unlock()
		s.write(from, raw)
	}()
}

func (s *coapServer) nextID() uint16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mid++
	return s.mid
}

func coapError(code byte, why string) coapMessage {
	return coapMessage{code: code, payload: []byte(why)}
}

func (s *coapServer) serve(from *net.UDPAddr, m coapMessage) coapMessage {
	var path []string
	query := url.Values{}
	observe := -1
	for _, o := range m.options {
		switch o.number {
		case optURIPath:
			path = append(path, string(o.value))
		case optURIQuery:
			k, v, _ := strings.Cut(string(o.value), "=")
			query.Add(k, v)
		case optObserve:
			observe = 0
			for _, b := range o.value {
				observe = observe<<8 | int(b)
			}
		case optContentFormat, 3, 7, 60: // Uri-Host, Uri-Port and Size1
		default:
			// An odd number is critical: it must be understood.
			if o.number%2 == 1 && o.number != 17 {
				return coapError(4<<5|2, "unsupported option")
			}
		}
	}
	if len(path) < 2 || (path[0] != "mqtt" && path[0] != "ps") {
		return coapError(codeNotFound, "use /mqtt/<topic>")
	}
	topic := strings.Join(path[1:], "/")
	if len(m.payload) > maxCoapPayload {
		return coapError(4<<5|13, "too large")
	}
	c, err := s.client(from, query)
	if errors.Is(err, errRefused) {
		return coapError(codeUnauthorized, err.Error())
	}
	if err != nil {
		return coapError(5<<5|3, err.Error())
	}
	qos := byte(1)
	if query.Get("qos") == "0" {
		qos = 0
	}
	switch m.code {
	case codePOST, codePUT:
		if err := c.session.publish(topic, qos, m.code == codePUT || query.Get("retain") == "true", m.payload); err != nil {
			return coapError(codeBadRequest, err.Error())
		}
		return coapMessage{code: codeChanged}
	case codeGET:
		if observe == 0 {
			return s.observe(c, m.token, topic, qos)
		}
		if observe == 1 {
			s.cancelObserve(c, string(m.token))
		}
		return s.retained(c, topic)
	}
	return coapError(codeNotAllowed, "use GET, POST or PUT")
}

// client finds or logs in the connection for this endpoint and login.
func (s *coapServer) client(from *net.UDPAddr, q url.Values) (*coapClient, error) {
	user, pass, id := q.Get("u"), q.Get("p"), q.Get("c")
	key := strings.Join([]string{from.String(), id, user, pass}, "\x00")
	s.mu.Lock()
	if c := s.clients[key]; c != nil && c.session.client.IsConnectionOpen() {
		c.used = time.Now()
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()
	if id == "" {
		id = "coap-" + strings.ToLower(rand.Text()[:12])
	}
	c := &coapClient{key: key, addr: from, used: time.Now(), observers: map[string]*observer{}, waiting: map[string]chan []byte{}}
	var err error
	c.session, err = dialSession(s.env, id, user, pass,
		func(topic string, payload []byte, _ byte, _ bool) { s.deliver(c, topic, payload) },
		func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.clients[key] == c {
				delete(s.clients, key)
			}
		})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	old, closed := s.clients[key], s.closed
	if old != nil && !old.session.client.IsConnectionOpen() {
		old = nil
	}
	if old == nil && !closed {
		s.clients[key] = c
	}
	s.mu.Unlock()
	switch {
	case closed:
		c.session.close()
		return nil, errors.New("the gateway is closing")
	case old != nil:
		c.session.close()
		return old, nil
	}
	return c, nil
}

func (s *coapServer) observe(c *coapClient, token []byte, filter string, qos byte) coapMessage {
	s.mu.Lock()
	if len(c.observers) >= 50 && c.observers[string(token)] == nil {
		s.mu.Unlock()
		return coapError(codeForbidden, "too many observations")
	}
	o := &observer{token: token, topic: filter, seq: 1}
	c.observers[string(token)] = o
	s.mu.Unlock()
	if err := c.session.subscribe(filter, qos); err != nil {
		s.mu.Lock()
		delete(c.observers, string(token))
		s.mu.Unlock()
		return coapError(codeForbidden, err.Error())
	}
	return coapMessage{code: codeContent, options: []coapOption{{optObserve, coapUint(1)}}}
}

func (s *coapServer) cancelObserve(c *coapClient, token string) {
	s.mu.Lock()
	o := c.observers[token]
	delete(c.observers, token)
	last := o != nil
	for _, other := range c.observers {
		last = last && other.topic != o.topic
	}
	s.mu.Unlock()
	if last {
		_ = c.session.unsubscribe(o.topic)
	}
}

// retained subscribes for a moment to fetch the retained message of topic.
func (s *coapServer) retained(c *coapClient, topic string) coapMessage {
	if !types.ValidTopicName(topic) {
		return coapError(codeBadRequest, "name one topic, or observe a filter")
	}
	ch := make(chan []byte, 1)
	s.mu.Lock()
	c.waiting[topic] = ch
	observed := false
	for _, o := range c.observers {
		observed = observed || o.topic == topic
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(c.waiting, topic)
		s.mu.Unlock()
		if !observed {
			_ = c.session.unsubscribe(topic)
		}
	}()
	if err := c.session.subscribe(topic, 0); err != nil {
		return coapError(codeForbidden, err.Error())
	}
	select {
	case p := <-ch:
		return coapMessage{code: codeContent, payload: p}
	case <-time.After(700 * time.Millisecond):
		return coapError(codeNotFound, "no retained message")
	}
}

// deliver sends a message from the broker to the observations it matches.
func (s *coapServer) deliver(c *coapClient, topic string, payload []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch := c.waiting[topic]; ch != nil {
		select {
		case ch <- slices.Clone(payload):
		default:
		}
	}
	if len(payload) > maxCoapPayload {
		return
	}
	for _, o := range c.observers {
		if !subscribed(o.topic, topic) {
			continue
		}
		o.seq = (o.seq + 1) & 0xFFFFFF
		s.mid++
		o.pending = &coapMessage{kind: coapCON, code: codeContent, id: s.mid, token: o.token,
			options: []coapOption{{optObserve, coapUint(o.seq)}}, payload: slices.Clone(payload)}
		o.sent, o.tries = time.Now(), 0
		s.write(c.addr, o.pending.marshal())
	}
}

// answered takes the acknowledgement of a notification; a reset ends the
// observation.
func (s *coapServer) answered(from *net.UDPAddr, m coapMessage) {
	s.mu.Lock()
	var drop *coapClient
	var token string
	for _, c := range s.clients {
		if c.addr.String() != from.String() {
			continue
		}
		for t, o := range c.observers {
			if o.pending != nil && o.pending.id == m.id {
				o.pending, c.used = nil, time.Now()
				if m.kind == coapRST {
					drop, token = c, t
				}
			}
		}
	}
	s.mu.Unlock()
	if drop != nil {
		go s.cancelObserve(drop, token)
	}
}

// maintain retransmits notifications, gives up on silent observers, and closes
// idle connections.
func (s *coapServer) maintain() {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, c := range s.seen {
		if now.Sub(c.at) > coapExchange {
			delete(s.seen, k)
		}
	}
	for key, c := range s.clients {
		for t, o := range c.observers {
			if o.pending == nil || now.Sub(o.sent) < time.Duration(2<<o.tries)*time.Second {
				continue
			}
			if o.tries++; o.tries > 4 {
				delete(c.observers, t)
				continue
			}
			o.sent = now
			s.write(c.addr, o.pending.marshal())
		}
		if s.env.bannedIP(c.addr.IP.String()) || (len(c.observers) == 0 && now.Sub(c.used) > coapIdle) {
			delete(s.clients, key)
			go c.session.close()
		}
	}
}

package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
	"net"
	"sync"
	"time"

	quic "github.com/quic-go/quic-go"
)

// MQTT over QUIC: TLS 1.3 with ALPN "mqtt". Every bidirectional stream carries
// one ordinary MQTT connection, piped to the broker core.

const streamsPerQUIC = 16

func selfSigned() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "blood-mqtt"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

type quicServer struct {
	env    gatewayEnv
	l      *quic.EarlyListener
	tr     *quic.Transport
	cancel context.CancelFunc

	mu    sync.Mutex
	conns map[*quic.Conn]bool
}

func startQUIC(c Config, env gatewayEnv) (server, string, error) {
	var cert tls.Certificate
	var err error
	if c.CertFile != "" {
		if cert, err = tls.LoadX509KeyPair(c.CertFile, c.KeyFile); err != nil {
			return nil, "", errors.New("cannot load the certificate and key")
		}
	} else if cert, err = selfSigned(); err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(cert.Certificate[0])
	note := "certificate SHA-256 " + hex.EncodeToString(sum[:])
	if c.CertFile == "" {
		note = "self-signed " + note
	}
	addr, err := net.ResolveUDPAddr("udp", c.Listen)
	if err != nil {
		return nil, "", err
	}
	udp, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, "", err
	}
	tr := &quic.Transport{Conn: udp}
	l, err := tr.ListenEarly(
		&tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"mqtt"}, MinVersion: tls.VersionTLS13},
		&quic.Config{Allow0RTT: c.Allow0RTT, MaxIncomingStreams: streamsPerQUIC, MaxIncomingUniStreams: -1,
			HandshakeIdleTimeout: 5 * time.Second, MaxIdleTimeout: 2 * time.Minute, KeepAlivePeriod: 30 * time.Second})
	if err != nil {
		udp.Close()
		return nil, "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &quicServer{env: env, l: l, tr: tr, cancel: cancel, conns: map[*quic.Conn]bool{}}
	go s.accept(ctx)
	go everySecond(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for conn := range s.conns {
			if env.bannedIP(ipOf(conn.RemoteAddr())) {
				conn.CloseWithError(1, "banned")
			}
		}
	})
	return s, note, nil
}

func (s *quicServer) Addr() string { return s.l.Addr().String() }

func (s *quicServer) Close() {
	s.cancel()
	s.mu.Lock()
	for conn := range s.conns {
		conn.CloseWithError(0, "closing")
	}
	s.mu.Unlock()
	s.l.Close()
	s.tr.Close()
	s.tr.Conn.Close()
}

func (s *quicServer) accept(ctx context.Context) {
	for {
		conn, err := s.l.Accept(ctx)
		if err != nil {
			return
		}
		s.mu.Lock()
		ok := len(s.conns) < maxGatewayClients && !s.env.bannedIP(ipOf(conn.RemoteAddr()))
		if ok {
			s.conns[conn] = true
		}
		s.mu.Unlock()
		if !ok {
			s.env.stats.refused.Add(1)
			conn.CloseWithError(1, "refused")
			continue
		}
		go func() {
			defer func() {
				s.mu.Lock()
				delete(s.conns, conn)
				s.mu.Unlock()
			}()
			for {
				stream, err := conn.AcceptStream(ctx)
				if err != nil {
					return
				}
				go s.pipe(stream)
			}
		}()
	}
}

// pipe joins a stream to its own connection to the broker until either ends.
func (s *quicServer) pipe(stream *quic.Stream) {
	defer stream.Close()
	defer stream.CancelRead(0)
	if s.env.stats.clients.Add(1) > maxGatewayClients {
		s.env.stats.clients.Add(-1)
		return
	}
	defer s.env.stats.clients.Add(-1)
	tcp, err := net.DialTimeout("tcp", s.env.broker, 5*time.Second)
	if err != nil {
		return
	}
	defer tcp.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(tcp, stream); done <- struct{}{} }()
	go func() { _, _ = io.Copy(stream, tcp); done <- struct{}{} }()
	<-done
}

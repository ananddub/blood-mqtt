package main

// Who may log in (the backend chain), who may publish and subscribe (access
// rules), and who is banned.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

// Backend is one step of the login chain.
type Backend struct {
	// ID tells apart backends whose redacted URLs look the same.
	ID      string            `json:"id,omitempty"`
	Type    string            `json:"type"` // builtin, jwt, http, postgres, redis
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// Query selects the password hash of $1 (postgres).
	Query string `json:"query,omitempty"`
	// ACLQuery selects (username, access, effect, topic) rows (postgres).
	ACLQuery string `json:"acl_query,omitempty"`
	// Prefix names the user hash <prefix><username> and the ACL hash
	// <prefix>acl:<username> (redis).
	Prefix string `json:"prefix,omitempty"`
}

type User struct {
	Username string `json:"username"`
	Hash     string `json:"hash"`
}

type ACLRule struct {
	Who    string `json:"who"` // anyone, user, client
	Name   string `json:"name"`
	Access string `json:"access"` // publish, subscribe, all
	Effect string `json:"effect"` // allow, deny
	Topic  string `json:"topic"`
}

type ACL struct {
	Fallback string    `json:"fallback"`
	Rules    []ACLRule `json:"rules"`
}

type Ban struct {
	By     string `json:"by"` // clientid, ip
	Value  string `json:"value"`
	Reason string `json:"reason,omitempty"`
	Until  int64  `json:"until,omitempty"` // unix seconds, 0 for good
}

type AutoSub struct {
	Topic string `json:"topic"`
	QoS   int    `json:"qos"`
}

const (
	pbkdf2Rounds = 100_000
	// authTimeout is under the 2 s the broker waits for an answer.
	authTimeout      = 1500 * time.Millisecond
	defaultUserQuery = "SELECT password_hash FROM mqtt_user WHERE username = $1"
)

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Rounds, 32)
	return fmt.Sprintf("pbkdf2$%d$%x$%x", pbkdf2Rounds, salt, key), err
}

// checkHash accepts pbkdf2$rounds$salthex$hex, sha256$salt$hex and bcrypt.
func checkHash(stored, password string) bool {
	parts := strings.Split(stored, "$")
	switch {
	case len(parts) == 4 && parts[0] == "pbkdf2":
		rounds, err := strconv.Atoi(parts[1])
		salt, err2 := hex.DecodeString(parts[2])
		want, err3 := hex.DecodeString(parts[3])
		if errors.Join(err, err2, err3) != nil || rounds < 1 || rounds > 2_000_000 || len(want) < 16 || len(want) > 64 {
			return false
		}
		got, err := pbkdf2.Key(sha256.New, password, salt, rounds, len(want))
		return err == nil && subtle.ConstantTimeCompare(got, want) == 1
	case len(parts) == 3 && parts[0] == "sha256":
		sum := sha256.Sum256([]byte(parts[1] + password))
		return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(parts[2])) == 1
	case strings.HasPrefix(stored, "$2"):
		return bcrypt.CompareHashAndPassword([]byte(stored), []byte(password)) == nil
	}
	return false
}

func (b Backend) validate() error {
	schemes := map[string][]string{"http": {"http", "https"}, "postgres": {"postgres", "postgresql"}, "redis": {"redis", "rediss"}}
	switch b.Type {
	case "builtin", "jwt":
		return nil
	case "http", "postgres", "redis":
		u, err := url.Parse(b.URL)
		if err != nil || u.Host == "" || !slices.Contains(schemes[b.Type], u.Scheme) {
			return fmt.Errorf("the %s backend needs a %s url", b.Type, strings.Join(schemes[b.Type], " or "))
		}
		return nil
	}
	return errors.New("a backend is builtin, jwt, http, postgres or redis")
}

type verdict int

const (
	ignore verdict = iota // not this backend's user
	allow
	deny
)

// Auth answers the broker's login questions.
type Auth struct {
	cfg   *Config
	state func() State

	mu    sync.Mutex
	pools map[string]*pgxpool.Pool
	reds  map[string]*redis.Client
	// good remembers slow password checks, so a reconnect storm does not
	// stall the broker.
	good map[[32]byte]time.Time
	key  []byte
}

func newAuth(cfg *Config, state func() State) *Auth {
	key := make([]byte, 32)
	rand.Read(key)
	return &Auth{cfg: cfg, state: state, pools: map[string]*pgxpool.Pool{}, reds: map[string]*redis.Client{},
		good: map[[32]byte]time.Time{}, key: key}
}

func (a *Auth) check(stored, password string) bool {
	m := hmac.New(sha256.New, a.key)
	fmt.Fprintf(m, "%d:%s%s", len(stored), stored, password)
	id := [32]byte(m.Sum(nil))
	a.mu.Lock()
	until := a.good[id]
	a.mu.Unlock()
	if time.Now().Before(until) {
		return true
	}
	if !checkHash(stored, password) {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.good) > 10_000 {
		clear(a.good)
	}
	a.good[id] = time.Now().Add(time.Minute)
	return true
}

func (a *Auth) postgres(raw string) (*pgxpool.Pool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.pools[raw]; p != nil {
		return p, nil
	}
	p, err := pgxpool.New(context.Background(), raw)
	if err == nil {
		a.pools[raw] = p
	}
	return p, err
}

func (a *Auth) redis(raw string) (*redis.Client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.reds[raw]; c != nil {
		return c, nil
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		return nil, errors.New("invalid Redis url")
	}
	c := redis.NewClient(opts)
	a.reds[raw] = c
	return c, nil
}

func (a *Auth) ask(ctx context.Context, b Backend, username, password string) (verdict, error) {
	switch b.Type {
	case "builtin":
		for _, u := range a.state().Users {
			if u.Username == username {
				if a.check(u.Hash, password) {
					return allow, nil
				}
				return deny, nil
			}
		}
		return ignore, nil
	case "jwt":
		if strings.Count(password, ".") != 2 || !strings.HasPrefix(password, "ey") {
			return ignore, nil
		}
		if mqttToken(username, password, a.cfg, time.Now()) {
			return allow, nil
		}
		return deny, nil
	case "http":
		body, _ := json.Marshal(map[string]string{"username": username, "password": password})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.URL, bytes.NewReader(body))
		if err != nil {
			return deny, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range b.Headers {
			req.Header.Set(k, v)
		}
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		if err != nil {
			return deny, err
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if res.StatusCode == 204 {
			return allow, nil
		}
		if res.StatusCode != 200 {
			return deny, nil
		}
		var answer struct {
			Result string `json:"result"`
		}
		if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &answer) != nil {
			return deny, errors.New("the auth webhook did not answer with JSON")
		}
		switch answer.Result {
		case "", "allow":
			return allow, nil
		case "ignore":
			return ignore, nil
		}
		return deny, nil
	case "postgres":
		pool, err := a.postgres(b.URL)
		if err != nil {
			return deny, err
		}
		query := b.Query
		if query == "" {
			query = defaultUserQuery
		}
		var stored string
		err = pool.QueryRow(ctx, query, username).Scan(&stored)
		if errors.Is(err, pgx.ErrNoRows) {
			return ignore, nil
		}
		if err != nil {
			return deny, err
		}
		if a.check(stored, password) {
			return allow, nil
		}
		return deny, nil
	case "redis":
		c, err := a.redis(b.URL)
		if err != nil {
			return deny, err
		}
		stored, err := c.HGet(ctx, redisPrefix(b)+username, "password_hash").Result()
		if errors.Is(err, redis.Nil) {
			return ignore, nil
		}
		if err != nil {
			return deny, err
		}
		if a.check(stored, password) {
			return allow, nil
		}
		return deny, nil
	}
	return deny, errors.New("unknown backend")
}

func redisPrefix(b Backend) string {
	if b.Prefix == "" {
		return "mqtt_user:"
	}
	return b.Prefix
}

// Verify walks the chain: the first backend that knows the user decides. A
// backend that fails refuses, and so does a chain nobody answers.
func (a *Auth) Verify(ctx context.Context, username, password string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, authTimeout)
	defer cancel()
	for _, b := range a.state().Auth {
		v, err := a.ask(ctx, b, username, password)
		if v != ignore {
			if err != nil {
				err = errors.New(b.Type + ": " + safeError(err, BridgeConfig{URL: b.URL, Headers: b.Headers}))
			}
			return v == allow, err
		}
	}
	return false, nil
}

// mqttToken reports whether password is a JWT issued to username with a role
// that may connect over MQTT.
func mqttToken(username, password string, cfg *Config, now time.Time) bool {
	c, err := verifyToken(password, cfg, now)
	return err == nil && c.Sub == username && (c.Role == "mqtt" || c.Role == "admin")
}

// handler answers the broker: 200 lets the client in.
func (a *Auth) handler(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Username string `json:"username"`
			Password []byte `json:"password"`
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), []byte(token)) != 1 ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&q) != nil {
			w.WriteHeader(403)
			return
		}
		ok, err := a.Verify(r.Context(), q.Username, string(q.Password))
		if err != nil {
			logLimited("auth backend: " + err.Error())
		}
		if !ok {
			w.WriteHeader(401)
		}
	})
}

func (a *Auth) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.pools {
		p.Close()
	}
	for _, c := range a.reds {
		c.Close()
	}
}

// ---- access rules ----

func (r ACLRule) validate() error {
	switch {
	case !slices.Contains([]string{"anyone", "user", "client"}, r.Who):
		return errors.New("who must be anyone, user or client")
	case r.Who != "anyone" && r.Name == "":
		return errors.New("a user or client rule needs a name")
	case !slices.Contains([]string{"publish", "subscribe", "all"}, r.Access):
		return errors.New("access must be publish, subscribe or all")
	case r.Effect != "allow" && r.Effect != "deny":
		return errors.New("effect must be allow or deny")
	case !validFilter(r.Topic):
		return errors.New("invalid topic filter")
	}
	return nil
}

func (a ACL) validate() error {
	if a.Fallback != "allow" && a.Fallback != "deny" {
		return errors.New("fallback must be allow or deny")
	}
	if len(a.Rules) > 10_000 {
		return errors.New("too many rules")
	}
	for i, r := range a.Rules {
		if err := r.validate(); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
	}
	return nil
}

// open says the rules allow everything, so the broker needs none.
func (a ACL) open() bool { return len(a.Rules) == 0 && a.Fallback != "deny" }

// Publishes judges a publish as the broker does: the first rule that names the
// client, the access and the topic decides.
func (a ACL) Publishes(username, clientID, topic string) bool {
	for _, r := range a.Rules {
		if r.Access == "subscribe" || r.Who == "user" && r.Name != username || r.Who == "client" && r.Name != clientID {
			continue
		}
		filter, name := r.Topic, topic
		// A deny covers $-topics with a wildcard, an allow does not.
		if r.Effect == "deny" && strings.HasPrefix(name, "$") {
			filter, name = "x/"+filter, "x/"+name
			if r.Topic == "#" {
				return false
			}
		}
		if topicMatches(filter, name) {
			return r.Effect == "allow"
		}
	}
	return a.Fallback != "deny"
}

// loadBackendRules reads the access rules the database backends hold.
func (a *Auth) loadBackendRules(ctx context.Context, backends []Backend) ([]ACLRule, error) {
	var out []ACLRule
	for _, b := range backends {
		fail := func(err error) ([]ACLRule, error) {
			return nil, errors.New(b.Type + ": " + safeError(err, BridgeConfig{URL: b.URL}))
		}
		switch {
		case b.Type == "postgres" && b.ACLQuery != "":
			pool, err := a.postgres(b.URL)
			if err != nil {
				return fail(err)
			}
			rows, err := pool.Query(ctx, b.ACLQuery)
			if err != nil {
				return fail(err)
			}
			for rows.Next() {
				r := ACLRule{Who: "user"}
				if err := rows.Scan(&r.Name, &r.Access, &r.Effect, &r.Topic); err != nil {
					rows.Close()
					return fail(err)
				}
				out = append(out, r)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return fail(err)
			}
		case b.Type == "redis":
			c, err := a.redis(b.URL)
			if err != nil {
				return fail(err)
			}
			prefix := redisPrefix(b) + "acl:"
			it := c.Scan(ctx, 0, prefix+"*", 500).Iterator()
			var keys []string
			for it.Next(ctx) {
				keys = append(keys, it.Val())
			}
			if err := it.Err(); err != nil {
				return fail(err)
			}
			slices.Sort(keys)
			for _, key := range slices.Compact(keys) {
				// field: topic filter, value: "allow publish", "deny all", ...
				entries, err := c.HGetAll(ctx, key).Result()
				if err != nil {
					return fail(err)
				}
				for topic, v := range entries {
					effect, access, _ := strings.Cut(v, " ")
					out = append(out, ACLRule{"user", strings.TrimPrefix(key, prefix), access, effect, topic})
				}
			}
		}
	}
	for _, r := range out {
		if err := r.validate(); err != nil {
			return nil, fmt.Errorf("a backend holds a bad rule for %q: %w", r.Name, err)
		}
	}
	return out, nil
}

// ---- bans ----

func (b *Ban) validate() error {
	switch b.By {
	case "clientid":
		if b.Value == "" || len(b.Value) > 1024 {
			return errors.New("name the client id")
		}
	case "ip":
		ip, err := netip.ParseAddr(b.Value)
		if err != nil {
			return errors.New("not an IP address")
		}
		b.Value = ip.Unmap().String()
	default:
		return errors.New("by must be clientid or ip")
	}
	return nil
}

func (b Ban) live(now time.Time) bool { return b.Until == 0 || now.Unix() < b.Until }

// policy is what the broker core enforces on its own.
type policy struct {
	BannedClients []string  `json:"banned_clients"`
	BannedIPs     []string  `json:"banned_ips"`
	Subscribe     []AutoSub `json:"subscribe"`
}

func policyOf(s State, now time.Time) policy {
	p := policy{[]string{}, []string{}, append([]AutoSub{}, s.Auto...)}
	for _, b := range s.Banned {
		switch {
		case !b.live(now):
		case b.By == "ip":
			p.BannedIPs = append(p.BannedIPs, b.Value)
		default:
			p.BannedClients = append(p.BannedClients, b.Value)
		}
	}
	return p
}

var lastLogged sync.Map

// logLimited logs one message at most once in ten seconds: failed logins come
// as fast as clients retry.
func logLimited(message string) {
	now := time.Now()
	if at, ok := lastLogged.Load(message); ok && now.Sub(at.(time.Time)) < 10*time.Second {
		return
	}
	lastLogged.Store(message, now)
	log.Print(message)
}

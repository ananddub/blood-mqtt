// Package core runs the Blood broker as a child process and talks to it.
package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

// Core supervises the Blood broker process. It serves MQTT and answers broker
// queries on a loopback admin port; publishes arrive on the IPC listener.
type Core struct {
	bin, confPath, dir string
	secret, token      string
	apiBase            atomic.Pointer[string]
	ipc                net.Listener
	publish            func(types.Message)
	client             *http.Client
	cfg                *config.Config
	hooks              Hooks
	authURL            string
	authServer         *http.Server

	// child is the running broker; restarting marks a wanted exit.
	mu         sync.Mutex
	child      *os.Process
	restarting bool
	names      map[string]name

	up       atomic.Bool
	stop     context.CancelFunc
	done     chan struct{}
	attached chan struct{}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// coreBinary returns override, or writes the embedded broker into dir.
func coreBinary(override string, builtin []byte, dir string) (string, error) {
	if override != "" {
		return filepath.Abs(override)
	}
	if len(builtin) == 0 {
		return "", errors.New("no broker core is built in; run build.sh or pass -core")
	}
	path := filepath.Join(dir, "blood-mqtt-core")
	return path, os.WriteFile(path, builtin, 0o700)
}

// Hooks is what the broker asks of the control plane.
type Hooks struct {
	Publish func(types.Message)
	// Auth answers login questions sent with the token.
	Auth func(token string) http.Handler
	// ACL is read at every start of the broker.
	ACL func() auth.ACL
	// Attached runs each time a broker comes up.
	Attached func(*Core)
}

type name struct {
	username string
	until    time.Time
}

// Start runs the broker and returns once its event feed is attached. A core
// that later exits is restarted.
func Start(cfg *config.Config, override string, builtin []byte, hooks Hooks) (*Core, error) {
	dir, err := os.MkdirTemp("", "blood-mqtt-")
	if err != nil {
		return nil, err
	}
	c := &Core{
		dir: dir, secret: cfg.JWT.Secret, publish: hooks.Publish, cfg: cfg, hooks: hooks, names: map[string]name{},
		client: &http.Client{Timeout: 5 * time.Second},
		done:   make(chan struct{}), attached: make(chan struct{}, 1),
	}
	fail := func(err error) (*Core, error) {
		if c.ipc != nil {
			c.ipc.Close()
		}
		os.RemoveAll(dir)
		return nil, err
	}
	// The core would share a taken port's failure with no useful message.
	probe, err := net.Listen("tcp4", net.JoinHostPort(cfg.MQTTBind(), strconv.Itoa(cfg.Broker.Port)))
	if err != nil {
		return fail(fmt.Errorf("the MQTT port is not free: %w", err))
	}
	probe.Close()
	if c.bin, err = coreBinary(override, builtin, dir); err != nil {
		return fail(err)
	}
	c.confPath = filepath.Join(dir, "core.toml")
	token := make([]byte, 32)
	rand.Read(token)
	c.token = hex.EncodeToString(token)
	if c.ipc, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
		return fail(err)
	}
	go c.accept()
	authListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return fail(err)
	}
	c.authURL = "http://" + authListener.Addr().String() + "/auth"
	c.authServer = &http.Server{Handler: hooks.Auth(c.token), ReadHeaderTimeout: 2 * time.Second}
	go c.authServer.Serve(authListener)

	ctx, cancel := context.WithCancel(context.Background())
	c.stop = cancel
	started := make(chan error, 1)
	go c.supervise(ctx, started)
	select {
	case err = <-started:
	case <-time.After(15 * time.Second):
		err = errors.New("the broker core did not attach within 15 s")
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// configure writes the core's config file with a new admin port: the one of the
// run before cannot be listened on again at once.
func (c *Core) configure() error {
	port, err := freePort()
	if err != nil {
		return err
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	c.apiBase.Store(&base)
	jwt := map[string]any{}
	if c.cfg.JWT.Issuer != "" {
		jwt["issuer"] = c.cfg.JWT.Issuer
	}
	if c.cfg.JWT.Audience != "" {
		jwt["audience"] = c.cfg.JWT.Audience
	}
	var out bytes.Buffer
	if err := toml.NewEncoder(&out).Encode(map[string]any{
		"admin":  map[string]any{"port": port},
		"broker": map[string]any{"port": c.cfg.Broker.Port, "io_uring": c.cfg.Broker.IOUring},
		"mqtt":   map[string]any{"bind": c.cfg.MQTTBind()},
		"jwt":    jwt,
	}); err != nil {
		return err
	}
	return os.WriteFile(c.confPath, out.Bytes(), 0o600)
}

func (c *Core) command(ctx context.Context) *exec.Cmd {
	// A stale file would only fail the same way again, and be retried.
	if err := c.configure(); err != nil {
		log.Printf("cannot write the broker core's config: %v", err)
	}
	cmd := exec.CommandContext(ctx, c.bin, "core", c.confPath)
	cmd.Env = append(os.Environ(),
		config.JWTSecretEnv+"="+c.secret,
		"BLOOD_MQTT_IPC_PORT="+strconv.Itoa(c.ipc.Addr().(*net.TCPAddr).Port),
		"BLOOD_MQTT_IPC_TOKEN="+c.token,
		"BLOOD_MQTT_AUTH_URL="+c.authURL)
	if acl := c.hooks.ACL(); !acl.Open() {
		path := filepath.Join(c.dir, "acl.json")
		raw, _ := json.Marshal(acl)
		// Should the write fail, the core finds no file and refuses to start.
		_ = os.WriteFile(path, raw, 0o600)
		cmd.Env = append(cmd.Env, "BLOOD_MQTT_ACL_FILE="+path)
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	// The broker must not outlive this process, even if it is killed.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setpgid: true}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

func (c *Core) supervise(ctx context.Context, started chan<- error) {
	// Pdeathsig follows the thread that started the child.
	runtime.LockOSThread()
	defer close(c.done)
	delay := time.Second
	for first := true; ctx.Err() == nil; first = false {
		select {
		case <-c.attached:
		default:
		}
		cmd := c.command(ctx)
		if err := cmd.Start(); err != nil {
			if first {
				started <- fmt.Errorf("cannot start the broker core: %w", err)
				return
			}
			log.Printf("cannot restart the broker core: %v", err)
		} else {
			c.mu.Lock()
			c.child = cmd.Process
			c.mu.Unlock()
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			began := time.Now()
			var err error
			select {
			case <-c.attached:
				c.up.Store(true)
				if !first {
					go c.hooks.Attached(c)
				}
				if first {
					started <- nil
				}
				err = <-exited
			case err = <-exited:
				if first {
					started <- fmt.Errorf("the broker core exited during startup: %v", err)
					return
				}
			}
			c.up.Store(false)
			if ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			wanted := c.restarting
			c.restarting, c.child = false, nil
			clear(c.names)
			c.mu.Unlock()
			if wanted {
				delay = 0
				log.Print("restarting the broker core")
			} else {
				log.Printf("the broker core exited (%v); restarting", err)
			}
			if !wanted && time.Since(began) > time.Minute {
				delay = time.Second
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
		delay = min(max(delay*2, time.Second), 30*time.Second)
	}
}

func (c *Core) accept() {
	for {
		conn, err := c.ipc.Accept()
		if err != nil {
			return
		}
		go c.read(conn)
	}
}

// read takes the token line and then one JSON event per line.
func (c *Core) read(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReaderSize(conn, 64<<10)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	hello := make([]byte, len(c.token)+1)
	if _, err := io.ReadFull(r, hello); err != nil || subtle.ConstantTimeCompare(hello, []byte(c.token+"\n")) != 1 {
		return
	}
	conn.SetReadDeadline(time.Time{})
	select {
	case c.attached <- struct{}{}:
	default:
	}
	dec := json.NewDecoder(r)
	for {
		var e struct {
			Topic    string `json:"topic"`
			Payload  []byte `json:"payload"`
			QoS      byte   `json:"qos"`
			ClientID string `json:"client_id"`
		}
		if err := dec.Decode(&e); err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("event feed: %v", err)
			}
			return
		}
		c.publish(types.Message{Topic: e.Topic, Payload: e.Payload, QoS: e.QoS, ClientID: e.ClientID})
	}
}

// Get asks the core's admin API, with the caller's own (already checked) token.
func (c *Core) Get(ctx context.Context, path, authorization string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, *c.apiBase.Load()+path, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", authorization)
	res, err := c.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return res.StatusCode, body, err
}

// call posts a command to the core.
func (c *Core) call(path string, body any) (int, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequest(http.MethodPost, *c.apiBase.Load()+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+auth.AdminToken(c.cfg, time.Now()))
	res, err := c.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode, nil
}

func expect204(status int, err error) error {
	if err == nil && status != http.StatusNoContent {
		err = fmt.Errorf("the broker answered %d", status)
	}
	return err
}

func (c *Core) Publish(m types.Outgoing) error { return expect204(c.call("/api/core/publish", m)) }

func (c *Core) SetPolicy(p Policy) error { return expect204(c.call("/api/core/policy", p)) }

func (c *Core) Kick(clientID string) (bool, error) {
	status, err := c.call("/api/core/kick", map[string]string{"client_id": clientID})
	if status == http.StatusNotFound {
		return false, nil
	}
	return err == nil, expect204(status, err)
}

// Username is who a connected client logged in as, remembered briefly.
func (c *Core) Username(clientID string) string {
	c.mu.Lock()
	n, ok := c.names[clientID]
	c.mu.Unlock()
	if ok && time.Now().Before(n.until) {
		return n.username
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	status, body, err := c.Get(ctx, "/api/clients/"+url.PathEscape(clientID), "Bearer "+auth.AdminToken(c.cfg, time.Now()))
	var client struct {
		Username string `json:"username"`
	}
	if err != nil || status != 200 || json.Unmarshal(body, &client) != nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.names) > 10_000 {
		clear(c.names)
	}
	c.names[clientID] = name{client.Username, time.Now().Add(5 * time.Second)}
	return client.Username
}

// Restart ends the broker process; the supervisor starts a new one at once.
func (c *Core) Restart() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.child != nil {
		c.restarting = true
		c.up.Store(false)
		_ = c.child.Signal(syscall.SIGTERM)
	}
}

// Up says whether the broker is running and feeding events.
func (c *Core) Up() bool { return c.up.Load() }

// Close stops the broker and removes its private files.
func (c *Core) Close() {
	c.stop()
	<-c.done
	c.ipc.Close()
	c.authServer.Close()
	os.RemoveAll(c.dir)
}

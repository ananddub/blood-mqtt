<p align="center">
  <img src="logo.jpg" alt="blood-mqtt logo" width="200" />
</p>

<h1 align="center">blood-mqtt</h1>

<p align="center">
  <strong>A small, fast MQTT 3.1.1 and 5.0 broker and client library written in Blood.</strong><br/>
  1.2 MB binary · ~1.2 MiB idle in Docker · 3.1–3.8M msg/s fan-out on one core
</p>

---

## Features

- **Protocol:** MQTT 3.1.1 and 5.0 with QoS 0, 1 and 2, retained messages, wills,
  session expiry, shared subscriptions and 5.0 topic aliases.
- **Persistence:** optional disk snapshot of retained messages and sessions
  (`--data-dir`).
- **Transports:** TCP, TLS, mutual TLS and WebSocket.
- **Control:** username and password login, topic ACL, per-connection publish
  rate limiting and connection limits.
- **Operations:** Prometheus `GET /metrics`, one event loop by default or one per
  CPU (`--shards 0`), and a container image with no shell or package manager.

## Footprint and performance

| Metric | Result |
|---|---|
| QoS 0 fan-out, 1 CPU core | 3.11M – 3.83M msg/s |
| Idle memory in Docker (`docker stats`) | ~1.2 MiB |
| Idle resident set (`VmRSS`) | ~4.7 MiB |
| Peak memory under the benchmark load (`VmHWM`) | 135 – 141 MiB |
| Binary (`--release --lto full`) | 1.2 MB |
| Container image | 15.5 MB |

Idle figures are for one event loop with no clients. `docker stats` counts the
memory charged to the container; the resident set also includes shared library
pages.

### Benchmark method

[`emqtt-bench`](https://github.com/emqx/emqtt-bench) over host networking, with
the broker limited to 1 CPU core and 1 GB RAM: 200 subscribers, 20 publishers
and 50,000 published QoS 0 messages (10 million deliveries). The throughput
figure is the peak rate. Throughput and peak memory were measured before shared
subscriptions, topic aliases and persistence were added. Results depend on
hardware, payload and subscriber count.

## Requirements

Building from source needs Blood 0.0.28 or later and OpenSSL 3.0 or later
(`libssl`, `libcrypto`). The Docker build needs neither on the host.

## Quick start

    git clone https://github.com/ananddub/blood-mqtt.git
    cd blood-mqtt
    docker build -t dubeyanand/blood-mqtt:latest .
    docker run --rm -p 1883:1883 dubeyanand/blood-mqtt:latest
    docker run --rm dubeyanand/blood-mqtt:latest demo

Without `--users`, `-p 1883:1883` lets anyone who can reach the host
connect; use `-p 127.0.0.1:1883:1883` to keep it local. The image starts with
`--bind 0.0.0.0`. Arguments of your own replace that, so repeat it:

    docker run --rm -p 1883:1883 -v "$PWD/users:/users:ro" -v blood-data:/data \
        dubeyanand/blood-mqtt:latest \
        --bind 0.0.0.0 --users /users --data-dir /data

The image runs as user 65534, which must be able to read any mounted files. A
new named volume on `/data` is writable by it; a host directory mounted there
must be made so. `docker stop` shuts the broker down cleanly.

## Run

    blood build --release
    ./blood_mqtt                              # broker on 127.0.0.1:1883
    ./blood_mqtt broker 1884                  # broker on another port
    ./blood_mqtt sub 'sensors/#'              # print messages, reconnecting
    ./blood_mqtt pub sensors/temp 21.5        # publish once at QoS 1
    ./blood_mqtt demo                         # broker, sub and pub in one process

`blood run -- <args>` does the same without a separate build. `sub` and `pub`
send no username, so they cannot connect to a broker started with `--users`.

## Broker options

    ./blood_mqtt [broker] [port] [flags]      # ./blood_mqtt help lists them

| Flag | Default | Effect |
|---|---|---|
| `--bind <ip>` | 127.0.0.1 | IPv4 or IPv6 address every listener is on |
| `--users <file>` | off | Require a username and password, see below |
| `--acl <file>` | off | Topic access rules, see below |
| `--rate-limit <n>` | off | `PUBLISH` packets a second per connection |
| `--max-connections <n>` | 1,024,000 | Connections and sessions allowed |
| `--shards <n>` | 1 | Event loops; `0` is one per CPU |
| `--data-dir <dir>` | off | Keep retained messages and sessions across restarts |
| `--no-plain` | off | No plain TCP listener; needs `--ws-port` or TLS |
| `--metrics-port <port>` | off | Prometheus `GET /metrics` |
| `--ws-port <port>` | off | MQTT over WebSocket |
| `--tls-cert <file>`, `--tls-key <file>` | off | TLS listener; give both |
| `--tls-ca <file>` | off | Require client certificates (mutual TLS) |
| `--tls-port <port>` | 8883 | Port of the TLS listener |

The plain TCP listener stays open unless `--no-plain` is given. Every listener,
metrics included, is on the `--bind` address. Without `--users` anyone who can
reach a listener may connect. Passwords cross a plain TCP or WebSocket
connection unencrypted, so use TLS beyond a network you trust.

### Users

    # username:password
    sensor:correct horse
    hub:s3cret

    ./blood_mqtt --users users.txt

With `--users`, a client must give a listed name and its password. The name ends
at the first `:`; the rest of the line is the password. Passwords are stored in
plain text, so restrict who can read the file. A bad line, or a file naming
nobody, stops the broker from starting. The file is read at start.

### Persistence

    ./blood_mqtt --data-dir ./data

On start the broker loads `blood-mqtt.snapshot` from the directory, and on
Ctrl+C or SIGTERM it saves it. Saved are retained messages and the sessions that
outlive their connection, with their subscriptions, queued and unacknowledged
messages and delayed wills. Message and session expiry keep running while the
broker is down.

It is a snapshot, not a journal: after a crash, `SIGKILL` or power loss, what
changed since the last clean shutdown is lost. A damaged snapshot stops the
broker from starting rather than being overwritten. Run one broker per
directory.

### Shared subscriptions

    ./blood_mqtt sub '$share/workers/jobs/#'

Subscribers to `$share/<group>/<filter>` form a group, and each matching message
goes to one member in turn, preferring those connected. Every group, and every
ordinary subscriber, still gets its own copy. Retained messages are not sent to a
shared subscription, and messages already queued for a member are not moved to
another. ACL rules apply to `<filter>`.

### Topic aliases

An MQTT 5.0 publisher may set up to 16 topic aliases per connection
(`Config.max_topic_alias`) and then send the number in place of the topic.
Subscribers are always sent the full topic. The broker does not use aliases for
what it sends.

### Shutdown

Ctrl+C or SIGTERM closes every connection, which publishes their wills, then
saves the snapshot.

### QoS 2

Both directions run the full `PUBLISH`, `PUBREC`, `PUBREL`, `PUBCOMP` exchange,
and a subscription may be granted QoS 2. A publish sent again before its
`PUBREL` is routed once. A session may have `max_awaiting_rel` (1024) publishes
waiting. Without `--data-dir`, "exactly once" holds only while the broker runs. The bundled `sub` and `pub` commands use QoS 0 and 1.

### TLS and mutual TLS

    ./blood_mqtt --tls-cert server.crt --tls-key server.key
    ./blood_mqtt --tls-cert server.crt --tls-key server.key --tls-ca clients-ca.crt

Files are PEM and keys must not be encrypted. TLS 1.2 is the oldest accepted.
With `--tls-ca`, a client without a certificate signed by that CA is refused.
A certificate does not name the MQTT user: authentication is still `--users`.

### WebSocket

    ./blood_mqtt --ws-port 8083               # ws://127.0.0.1:8083

Clients must ask for the `mqtt` subprotocol and send binary frames. Any path is
accepted. `Origin` is not checked, so with no users configured, a web page open
in a browser that can reach the listener can connect. There is no `wss://` listener.

TLS and WebSocket clients are relayed to the plain listener over loopback, so
each takes two more descriptors and the broker does not see their address.

With `--no-plain` that listener is still needed for the relay: it moves to
`127.0.0.1` (`::1`) on a port the system picks, unreachable from other machines.
A process on the same host can find and connect to it without TLS or a client
certificate, so on a shared host use `--users` as well. The port argument is
ignored.

### Metrics

    ./blood_mqtt --metrics-port 9100
    curl http://127.0.0.1:9100/metrics

`blood_mqtt_active_connections`, `_messages_in_total`, `_messages_out_total`,
`_dropped_qos0_total` and `_bytes_queued`. They are brought up to date once a
turn of the event loop.

### Sharding

    ./blood_mqtt --shards 0

Each shard has its own event loop and `SO_REUSEPORT` listener (POSIX only);
routing and sessions are shared behind one lock, so shards help socket I/O more
than fan-out. With more than one shard, a second broker started on the same port
is not refused, and the kernel splits connections between the two.

## Access rules and rate limits

All are off by default. On the command line, `--rate-limit 100` sets the publish
rate, and `--acl <file>` reads rules, one to a line:

    # <allow|deny> <read|write|readwrite> <all|client:ID> <topic filter>
    deny  readwrite all        secret/#
    allow readwrite client:hub #
    allow read      all        sensors/#

The first matching line decides. What no line matches is refused, unless the
file has `default allow`. A client chooses its own id, so a `client:` rule is
not protection against someone who knows the id. The file is read at start.

In code, both are fields of `blood_mqtt.broker.Config`, as are the other limits:

    let acl = blood_mqtt.broker.Acl.new(blood_mqtt.broker.AclEffect.Allow)
    acl.add(blood_mqtt.broker.AclRule {
        subject: blood_mqtt.broker.AclSubject.Anyone,
        access: blood_mqtt.broker.AclAccess.ReadWrite,
        effect: blood_mqtt.broker.AclEffect.Deny,
        filter: "secret/#",
    })?
    let config = blood_mqtt.broker.Config {
        acl: .Some(move acl),
        publish_rate: 100u64,       // PUBLISH packets a second, per connection
        publish_burst: 200u64,
        max_connects: 10u64,        // per client id and connect_window_ns (10 s)
    }

- The first matching rule decides. Publishes, subscriptions, deliveries and wills
  are checked. A refused QoS 1 or 2 publish is dropped and, in 5.0, answered
  "not authorized".
- `User` rules apply only when `Config.users` is not empty, since otherwise any
  name is taken at its word.
- A connection over `publish_rate` is closed (5.0: "message rate too high").
- A client id over `max_connects` is refused for `connect_ban_ns` (60 s). An
  empty client id is not counted.

## Check

    blood check
    blood test
    blood lint

`blood-lint.json` turns off `unwired_export` (the library's public API is used
only by tests here) and keeps the decoder's `Reader` move-only.

## Layout

    src/main.blood, demo.blood   the command line
    src/broker/                  state, routing, delivery, event loops, front ends,
                                 snapshots and the users and ACL files
    src/client/                  one session (reader, writer, keep-alive) and reconnect
    src/session/                 the client's QoS bookkeeping
    src/codec/                   packets to bytes and back
    src/transport/               the byte stream: TCP, TLS, WebSocket or a mock

Each file starts with a comment saying what it holds. Tests sit beside the code
as `*_test.blood`. A file or test name with `mqtt311` / `mqtt 3.1.1` or `mqtt5`
/ `mqtt 5.0` covers that protocol version; names without one are not about a
version. `*_helpers_test.blood` holds shared test code.

## Limits

- No subscription identifiers or enhanced authentication.
- Sessions and retained messages are held in memory; without `--data-dir` a
  restart forgets them.
- Without `--users`, anyone who can reach the broker (127.0.0.1 unless `--bind`
  says otherwise) can connect.
- Defaults: 1,024,000 connections and sessions, 1 MiB per packet, 128 queued writes
  per connection, 32 unacknowledged and 1,000 queued QoS 1 and 2 messages per
  session (8 MiB per session, 256 MiB in all), 1,000 retained messages (64 MiB).
  See `ServerOptions` and `Config`.
- The connection limit reserves nothing: memory grows with the clients there
  are. Each idle one costs about 7 KiB, so a million need several GiB.
- Each connection needs a file descriptor: raise `ulimit -n` (and the kernel's
  `fs.nr_open`) for large counts. TLS and WebSocket clients need three each, and
  their loopback relay is bounded by the ephemeral port range, about 28,000.
- Deadlines are kept in time buckets, so idle clients are not scanned. A million
  has not been tried.

## License

[MIT](LICENSE)

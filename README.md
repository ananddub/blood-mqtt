<p align="center">
  <img src="logo.jpg" alt="blood-mqtt logo" width="220" />
</p>

# blood-mqtt

An MQTT broker and client library written in Blood. It speaks MQTT 3.1.1 and
5.0; the broker serves QoS 0, 1 and 2, over TCP, TLS or WebSocket.

Building needs OpenSSL 3.0 or later (`libssl`, `libcrypto`).

## Docker

    docker build -t dubeyanand/blood-mqtt:latest .
    docker run --rm --init --network host dubeyanand/blood-mqtt:latest
    docker run --rm dubeyanand/blood-mqtt:latest demo

The broker listens on 127.0.0.1 only, so it needs `--network host` (Linux);
publishing a port with `-p` does not reach it. `--init` makes Ctrl+C work. The
image runs as user 65534, which must be able to read any mounted TLS files.

## Run

    blood build --release
    ./blood_mqtt                              # broker on 127.0.0.1:1883
    ./blood_mqtt broker 1884                  # broker on another port
    ./blood_mqtt sub 'sensors/#'              # print messages, reconnecting
    ./blood_mqtt pub sensors/temp 21.5        # publish once at QoS 1
    ./blood_mqtt demo                         # broker, sub and pub in one process

`blood run -- <args>` does the same without a separate build.

## Broker options

    ./blood_mqtt [broker] [port] [flags]      # ./blood_mqtt help lists them

| Flag | Default | Effect |
|---|---|---|
| `--max-connections <n>` | 1,024,000 | Connections and sessions allowed |
| `--shards <n>` | 1 | Event loops; `0` is one per CPU |
| `--metrics-port <port>` | off | Prometheus `GET /metrics` |
| `--ws-port <port>` | off | MQTT over WebSocket |
| `--tls-cert <file>`, `--tls-key <file>` | off | TLS listener; give both |
| `--tls-ca <file>` | off | Require client certificates (mutual TLS) |
| `--tls-port <port>` | 8883 | Port of the TLS listener |

The plain TCP listener stays open whatever else is asked for. Every listener is
on 127.0.0.1, so to serve other machines, put a proxy or tunnel in front.

### QoS 2

Both directions run the full `PUBLISH`, `PUBREC`, `PUBREL`, `PUBCOMP` exchange,
and a subscription may be granted QoS 2. A publish sent again before its
`PUBREL` is routed once. A session may have `max_awaiting_rel` (1024) publishes
waiting. Sessions are in memory, so "exactly once" holds only while the broker
runs. The bundled `sub` and `pub` commands use QoS 0 and 1.

### TLS and mutual TLS

    ./blood_mqtt --tls-cert server.crt --tls-key server.key
    ./blood_mqtt --tls-cert server.crt --tls-key server.key --tls-ca clients-ca.crt

Files are PEM and keys must not be encrypted. TLS 1.2 is the oldest accepted.
With `--tls-ca`, a client without a certificate signed by that CA is refused.
A certificate does not name the MQTT user: authentication is still `Config`'s.

### WebSocket

    ./blood_mqtt --ws-port 8083               # ws://127.0.0.1:8083

Clients must ask for the `mqtt` subprotocol and send binary frames. Any path is
accepted. `Origin` is not checked, so with no users configured, a web page open
on the same machine can connect. There is no `wss://` listener.

TLS and WebSocket clients are relayed to the plain listener over loopback, so
each takes two more descriptors and the broker sees 127.0.0.1 as their address.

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

These are set in code, on `blood_mqtt.broker.Config`; the command line has no
flags for them. All are off by default.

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
    src/broker/                  state, routing, delivery, event loops, front ends
    src/client/                  one session (reader, writer, keep-alive) and reconnect
    src/session/                 the client's QoS bookkeeping
    src/codec/                   packets to bytes and back
    src/transport/               the byte stream: TCP, TLS, WebSocket or a mock

Each file starts with a comment saying what it holds. Tests sit beside the code
as `*_test.blood`. A file or test name with `mqtt311` / `mqtt 3.1.1` or `mqtt5`
/ `mqtt 5.0` covers that protocol version; names without one are not about a
version. `*_helpers_test.blood` holds shared test code.

## Limits

- No topic aliases, shared subscriptions, subscription identifiers or enhanced
  authentication.
- Sessions and retained messages are in memory; a restart forgets them.
- The command-line broker listens on 127.0.0.1 only and has no users, so any
  local process can connect.
- Defaults: 1,024,000 connections and sessions, 1 MiB per packet, 128 queued writes
  per connection, 32 unacknowledged and 1,000 queued QoS 1 and 2 messages per
  session (8 MiB per session, 256 MiB in all), 1,000 retained messages (64 MiB).
  See `ServerOptions` and `Config`.
- The connection limit reserves nothing: memory grows with the clients there
  are. Each idle one costs about 7 KiB, so a million need several GiB.
- Each connection needs a file descriptor: raise `ulimit -n` (and the kernel's
  `fs.nr_open`) for large counts. TLS and WebSocket clients need three each, and
  their loopback relay is bounded by the ephemeral port range, about 28,000.
- The event loop looks at every connection each 20 ms, and the broker at every
  session each 500 ms, so CPU use grows with idle clients. A million has not
  been tried.

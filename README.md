<p align="center">
  <img src="logo.jpg" alt="blood-mqtt logo" width="200" />
</p>

<h1 align="center">blood-mqtt</h1>

<p align="center">
  <strong>A small, fast MQTT 3.1.1 and 5.0 broker and client library written in Blood.</strong><br/>
  2.5 MB static binary · 700 KiB idle in Docker · up to 6.34M msg/s fan-out on 1 core (22–27 MiB peak RAM) · 1.36 MB image
</p>

---

## Features

- **Protocol:** MQTT 3.1.1 and 5.0 with QoS 0, 1 and 2, retained messages, wills,
  session expiry, shared subscriptions, and 5.0 topic aliases, subscription
  identifiers and enhanced authentication (`SCRAM-SHA-256`, `PLAIN`).
- **Persistence:** optional crash-safe storage of retained messages and sessions:
  a write-ahead log and atomic snapshots (`--data-dir`).
- **Transports:** TCP, TLS 1.3, WebSocket and secure WebSocket (`wss://`).
- **Control:** username and password login (passwords plain or salted SHA-256),
  topic ACL, WebSocket origin checking, per-connection publish rate limiting and
  connection limits.
- **Clustering:** an optional peer mesh (`--peers`) found from one seed, with
  optional TLS between nodes, that forwards messages to the nodes with
  subscribers for them and keeps retained messages on all.
- **Operations:** Prometheus `GET /metrics`, one event loop by default or one per
  CPU (`--shards 0`), and a container image with no shell or package manager.

## Footprint and performance

| Metric | Result |
|---|---|
| QoS 0 fan-out (`emqtt-bench`, 1 CPU core, 80 B wire) | **up to 6.34M msg/s** (100 subs × 10 pubs) |
| Idle memory in Docker (`docker stats`) | **700 KiB** (`292 kB` private heap) |
| Peak RAM under 1-core max-flood fan-out | **22–27 MiB** (`std.sync.Shared` + socket cap) |
| Idle resident set (`VmRSS`, static `musl`) | **~2.3 MiB** (~4.1 MiB `glibc`) |
| Binary (static `musl`, `--release --lto full`) | **2.5 MB** (zero `.so` dependencies) |
| Container image (compressed / on disk) | **1.36 MB** (`4.02 MB` on disk, `FROM scratch`) |

The native figures were measured on Blood `0.0.30` (`x86_64-unknown-linux-musl`
static build with pure-Blood `pkg/tls`, `std.sync.Shared` zero-copy fan-out,
publisher backpressure, direct single-subscriber writes, MQTT 5.0 `scan_burst`,
and QoS 1 batching: 1 KiB fan-out reaches `2.32M msg/s` at `11 MiB` peak RAM;
1-core `mqtt-load` 1-to-1 reaches `20.2M msg/s` for 3.1.1 and `27.6M msg/s` for 5.0).
`docker stats` counts the memory charged to the container; `VmRSS` also includes
read-only mapped binary pages.

### Benchmark method

[`emqtt-bench`](https://github.com/emqx/emqtt-bench) over `--network host`,
with the broker pinned to 1 CPU core: 100 subscribers, 10 publishers, and
80 B wire QoS 0 messages (`6.34M msg/s` delivered, `22–27 MiB` peak RAM). Results
depend on hardware, payload, and subscriber count.

## Two ways to run it

| | Core broker | Full platform |
|---|---|---|
| What | the MQTT broker | broker, plus connectors, SQL rule engine, schema registry, auth/ACL, gateways, tracing and a web dashboard |
| Written in | Blood | Blood (broker), Go (control plane), React (dashboard) |
| Build | `blood build --release` | `./control/build.sh` |
| Needs | Blood | Blood, Go 1.27.1 or later, Bun |
| Result | `./blood_mqtt` (1.36 MB image) | `./blood_mqtt_platform` |
| Docker | `Dockerfile` | `Dockerfile.platform` |

The core needs nothing from the other folders. Everything here is open source
under the [MIT licence](LICENSE); there are no paid editions or licence keys.

### Full platform

```bash
./control/build.sh
cp control/blood-mqtt.example.toml blood-mqtt.toml   # set jwt.secret (32+ bytes); edit the sample bridges
./blood_mqtt_platform blood-mqtt.toml                # MQTT on 1883, dashboard on http://127.0.0.1:8080
```

Or with Docker. In a container set `public_bind = true` under both `[admin]` and
`[broker]`, and let user `65532` write the mounted directory:

```bash
docker build -f Dockerfile.platform -t blood-mqtt-platform .
docker run -d -p 1883:1883 -p 127.0.0.1:8080:8080 -v "$PWD/data:/data" blood-mqtt-platform
```

See [`control/README.md`](control/README.md) for bridges, rules, access control
and signing in.

## Requirements

Building from source needs Blood 0.0.30 or later. TLS is Blood's own `pkg/tls`,
so no OpenSSL library is linked. **`pkg/tls` is early pre-alpha and unaudited: do
not rely on it to protect production traffic.** The tests make their
certificates with the `openssl` command.

## Quick start

Start the broker:

```bash
docker run -d --name blood-mqtt -p 1883:1883 dubeyanand/blood-mqtt:latest
```

Run the built-in pub/sub demo:

```bash
docker run --rm dubeyanand/blood-mqtt:latest demo
```

Keep sessions and retained messages across restarts:

```bash
docker run -d --name blood-mqtt -p 1883:1883 -v blood-data:/data \
    dubeyanand/blood-mqtt:latest --data-dir /data
```

Build from source:

```bash
git clone https://github.com/ananddub/blood-mqtt.git
cd blood-mqtt
docker build -t blood-mqtt .
```

## Run

    blood build --release
    ./blood_mqtt                              # broker on 0.0.0.0:1883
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
| `--bind <ip>` | 0.0.0.0 | IPv4 or IPv6 address every listener is on |
| `--users <file>` | off | Require a username and password, see below |
| `--acl <file>` | off | Topic access rules, see below |
| `--rate-limit <n>` | off | `PUBLISH` packets a second per connection |
| `--max-connections <n>` | 1,024,000 | Connections and sessions allowed |
| `--shards <n>` | 1 | Event loops; `0` is one per CPU |
| `--io-uring` | off | Linux `io_uring` event loop (kernel 6.0 or newer); falls back to `epoll` where unavailable |
| `--data-dir <dir>` | off | Keep retained messages and sessions across restarts |
| `--wal-sync <mode>` | batch | When the log is synced: `batch` or `always`; needs `--data-dir` |
| `--peers <list>` | off | Seed nodes of a mesh, as `ip:port`, comma-separated |
| `--peer-advertise <a>` | from `--bind` | Where other nodes dial this one: `ip:port` or `auto` |
| `--peer-tls` | off | Links between nodes use TLS; needs `--tls-cert` |
| `--peer-auth <file>` | off | `username:password` the links to the peers log in with |
| `--no-plain` | off | No plain TCP listener; needs `--ws-port` or `--tls-cert` |
| `--metrics-port <port>` | off | Prometheus `GET /metrics` |
| `--ws-port <port>` | off | MQTT over WebSocket |
| `--wss-port <port>` | off | MQTT over WebSocket over TLS; needs `--tls-cert` |
| `--ws-origin <list>` | any | Browser origins the WebSocket listeners admit, comma-separated |
| `--tls-cert <file>`, `--tls-key <file>` | off | TLS listener; give both |
| `--tls-ca <file>` | off | Refused at startup: mutual TLS is not supported |
| `--peer-ca <file>` | system store | CA of the other nodes, with `--peer-tls` |
| `--tls-port <port>` | 8883 | Port of the TLS listener |

The plain TCP listener stays open unless `--no-plain` is given. Every listener,
metrics included, is on the `--bind` address, by default every IPv4 interface;
use `--bind 127.0.0.1` to keep them local. Without `--users` anyone who can
reach a listener may connect. Passwords cross a plain TCP or WebSocket
connection unencrypted, so use TLS beyond a network you trust.

### Users

    # username:password
    sensor:correct horse
    hub:s3cret

    ./blood_mqtt --users users.txt

With `--users`, a client must give a listed name and its password. The name ends
at the first `:`; the rest of the line is the password, or a record of it:

    sensor:sha256$<salt>$<hex>

`<hex>` is the lowercase SHA-256 of the salt followed by the password. The salt
is any non-empty text without `$`; use a random one for each user:

    salt=$(openssl rand -hex 16)
    read -rs password
    hex=$(printf '%s' "$salt$password" | sha256sum | cut -d' ' -f1)
    echo "sensor:sha256\$$salt\$$hex"

A record keeps the password out of the file, but SHA-256 is fast to guess
against, so weak passwords stay weak and the file should still be readable by
the broker alone. Plain passwords are accepted too and are hashed as they are
loaded. A bad line or record, or a file naming nobody, stops the broker from
starting. The file is read at start.

### Enhanced authentication

With `--users`, an MQTT 5.0 client may log in with `AUTH` packets instead of the
`CONNECT` password, by naming a method in its `CONNECT`:

| Method | Messages | Works with |
|---|---|---|
| `SCRAM-SHA-256` | `CONNECT`, `AUTH 0x18`, `AUTH 0x18`, `CONNACK` | plain passwords and `scram-sha-256$` records |
| `PLAIN` | `CONNECT`, `CONNACK` (or one `AUTH 0x18` round, if `CONNECT` has no data) | every entry |

SCRAM does not send the password, and the `CONNACK` proves that the broker knows
it too. The keys it needs cannot be made from a `pbkdf2$` or `sha256$` record, so
such a user can only use `PLAIN` or a `CONNECT` password. A SCRAM record is
`scram-sha-256$<iterations>$<salt>$<stored key>$<server key>`, and also checks
ordinary passwords:

    python3 -c 'import getpass, hashlib, hmac, secrets; s = secrets.token_hex(16); p = hashlib.pbkdf2_hmac("sha256", getpass.getpass().encode(), s.encode(), 100000); c = hmac.digest(p, b"Client Key", "sha256"); k = hmac.digest(p, b"Server Key", "sha256"); print(f"scram-sha-256$100000${s}${hashlib.sha256(c).hexdigest()}${k.hex()}")'

- A connected client may send `AUTH 0x19` to authenticate again with the method
  it logged in with, at most once a second. It keeps working meanwhile, and is
  disconnected if it fails or turns out to be another user.
- Each step must be answered within 10 s (`Config.auth_timeout_ns`).
- A `CONNECT` user name, if there is one, must be the one that authenticates.
- No channel binding, `SASLprep` or separate authorization identity. `PLAIN`
  sends the password as it is, so use TLS beyond a network you trust.
- A program that drives `Broker` itself, not through `serve`, calls
  `seed_auth` with random bytes before SCRAM is offered.

### Persistence

    ./blood_mqtt --data-dir ./data

Kept are retained messages and the sessions that outlive their connection, with
their subscriptions, queued and unacknowledged QoS 1 and 2 messages and delayed
wills. Message and session expiry keep running while the broker is down.

The directory holds two files:

- `blood-mqtt.snapshot`, the whole state. It is replaced atomically: a synced
  temporary file is renamed over it.
- `wal.log`, the changes since that snapshot. Records are appended and synced
  (`fsync`) before the replies they lead to are written to a client.

On start the broker loads the snapshot, replays the log and writes both anew, so
what was recorded survives a crash, `SIGKILL` or power loss. The log is also
folded into a new snapshot when it passes 8 MiB and twice the snapshot's size,
and on Ctrl+C or SIGTERM.

- A record cut short by a crash ends the replay; it and anything after it are
  dropped. A damaged snapshot stops the broker from starting rather than being
  overwritten.
- If appending or syncing fails (a full disk, say), replies are still sent and
  the broker tries to write a whole snapshot instead. Until that succeeds, new
  changes are not on disk.
- After a crash, messages a client had not acknowledged are sent again as
  duplicates, and a client that was connected has its whole session expiry
  interval from the restart. The will of a client that was connected is not sent.
- Syncing costs time, and the sync is made under the broker's lock, so it delays
  other clients too. `--wal-sync batch`, the default, holds replies to the end of
  the event loop's turn and syncs once for all the connections read in it (group
  commit). `--wal-sync always` syncs after each connection's packets are
  handled, which answers a lone client a little sooner and costs more syncs under
  load. Neither sends a reply before its sync has been tried. On an NVMe disk,
  64 publishers each waiting for every QoS 1 acknowledgement got about 20,000
  acknowledgements a second with `batch` and 800 with `always` on one event loop.
  With four shards the gain was much smaller (about 1,400 against 800), as they
  wait on each other's syncs. A lone publisher gains nothing: about 1.4 ms a
  message either way.

Run one broker per directory.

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

### Subscription identifiers

A 5.0 `SUBSCRIBE` may carry a Subscription Identifier. Each `PUBLISH` then names
those of all the client's matching subscriptions; a message picked for a shared
subscription names that one's. Identifiers are saved with the session.

### Shutdown

Ctrl+C or SIGTERM closes every connection, which publishes their wills, then
saves a new snapshot and empties the log.

### QoS 2

Both directions run the full `PUBLISH`, `PUBREC`, `PUBREL`, `PUBCOMP` exchange,
and a subscription may be granted QoS 2. A publish sent again before its
`PUBREL` is routed once. A session may have `max_awaiting_rel` (1024) publishes
waiting. Without `--data-dir`, "exactly once" holds only while the broker runs. The bundled `sub` and `pub` commands use QoS 0 and 1.

### TLS

    ./blood_mqtt --tls-cert server.crt --tls-key server.key

TLS is served by Blood's `pkg/tls` (unaudited, pre-alpha):

- TLS 1.3 only.
- **No mutual TLS.** `--tls-ca` stops the broker at startup, so that clients are
  never accepted without the check that was asked for. Use `--users`.
- Files are PEM and keys must not be encrypted. The certificate file holds only
  `CERTIFICATE` blocks, leaf first, and the leaf must not be a CA certificate
  (`openssl req -x509` makes one unless given
  `-addext basicConstraints=critical,CA:FALSE`). The key file holds only the key
  (no `EC PARAMETERS` block).

### WebSocket

    ./blood_mqtt --ws-port 8083               # ws://127.0.0.1:8083
    ./blood_mqtt --tls-cert server.crt --tls-key server.key --wss-port 8084

Clients must ask for the `mqtt` subprotocol and send binary frames. Any path is
accepted.

`--wss-port` serves the same over TLS, with the certificate of the TLS listener,
which stays open on `--tls-port`.

By default `Origin` is not checked, so with no users configured, a web page open
in a browser that can reach the listener can connect. `--ws-origin` admits only
the listed pages and answers any other origin with `403 Forbidden`:

    ./blood_mqtt --ws-port 8083 --ws-origin https://app.example,http://localhost:3000

Write each origin as a browser does: scheme, host and any non-default port, with
no path, trailing slash or wildcard. A request without `Origin` is admitted, as
only browsers are bound to send it; the check is not a substitute for `--users`.

#### How TLS and WebSocket are served

The event loops end TLS, `ws://` and `wss://` themselves, on the client's own
socket. A client of any listener takes one file descriptor, is served by the
shard it connected to (`--shards`), and counts towards the one
`--max-connections` limit. The broker is told the address each client connects
from (`Broker.peer_of`); access rules do not use it yet, and nothing logs it.

With `--no-plain` there is no plain TCP listener at all, not even on loopback,
and the port argument is not listened on.

In code, `serve_wires` and `serve_sharded_wires` take one listener for each
protocol; `serve` and `serve_sharded` are plain TCP only.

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

## Peer mesh

    ./blood_mqtt broker 1883 --bind 10.0.0.1 --peer-advertise auto
    ./blood_mqtt broker 1883 --bind 10.0.0.2 --peers 10.0.0.1:1883
    ./blood_mqtt broker 1883 --bind 10.0.0.3 --peers 10.0.0.1:1883

One seed is enough: each node tells those it dials where to dial it back, and
they tell each other, so every node ends up linked to every other. The seed
needs `--peer-advertise` (or `--peers` of its own) to be part of a mesh, and more
than one seed may be listed. A node is told apart from the rest even when two
addresses reach it.

A node gives out `--peer-advertise ip:port`, or else its `--bind` address and
port. With a wildcard `--bind`, or `auto`, it is the host's first address that is
not loopback, or `127.0.0.1` when every seed is loopback. Give it explicitly on a
host with several networks, or behind NAT.

Each node subscribes on the others to the topic filters its own clients hold, so
a message goes only to nodes that want it, and a message received from a peer is
never sent on. A retained message goes to every node, whether it is wanted there
or not, and so does its deletion. A node that joins, or comes back, gets all of
both. Where nodes differ, the one published latest wins, by their wall clocks:
keep them in step (NTP).

With `--users`, add `--peer-auth` with a `username:password` line that the other
nodes accept, and let that user read what is to cross the mesh in their `--acl`.
Give every node the same line. **Use `--peer-auth` on any network you do not
trust:** a node only dials an address it is told of by a link that knows that
password. Without it, any client can name itself a peer and have the node dial
it.

### TLS between nodes

    ./blood_mqtt broker 1883 --bind 10.0.0.1 --tls-cert node.crt --tls-key node.key \
        --peer-ca ca.crt --peer-tls --peer-advertise auto --peer-auth peers --no-plain
    ./blood_mqtt broker 1883 --bind 10.0.0.2 --tls-cert node.crt --tls-key node.key \
        --peer-ca ca.crt --peer-tls --peers 10.0.0.1:8883 --peer-auth peers --no-plain

With `--peer-tls` links are made to the other nodes' TLS ports, so list and
advertise those (`--tls-port`, 8883 by default). A node's certificate must name
the IP address it is dialled by (a `subjectAltName` of `IP:10.0.0.1`), and be
signed by `--peer-ca`, or by a CA the system trusts when that is not given. The
dialling node shows no certificate, so TLS authenticates only the node dialled:
use `--peer-auth` with `--users` to authenticate the other side. Every node of a
mesh needs `--peer-tls`, or none.

### Limits

- **Sessions stay on their node.** A client that moves to another node starts
  afresh.
- **No delivery across an outage,** except for retained messages: links are clean
  sessions. Across a link a message has at most QoS 1, and a full queue drops
  QoS 0 as for any client.
- **Joining sends retained messages through one session queue,** so what is over
  its limits (1000 waiting, 8 MiB) may not arrive at once.
- Publish times are not saved: after a restart, retained messages read from disk
  give way to what other nodes published while running, and two nodes that both
  restarted with different ones each keep their own.
- Deletions are remembered in memory only. A node that was away while a message
  was deleted brings it back if every other node has restarted since.
- **Shared subscriptions are per node.** A group with members on two nodes gets
  each message once on each.
- A new subscription takes a moment to reach the peers, so a message published on
  another node right after its `SUBACK` may be missed.
- Delivery across nodes waits for the receiving node's event loop: up to 2 ms
  with one loop, 20 ms with `--shards`.
- A node that is gone for good is still dialled until the others restart.

Client ids beginning `$peer/`, and topics under it, belong to the mesh. All nodes
of a mesh must run the same version.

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

    bridge/                      the broker as the platform runs it (see build.sh)
    control/                     Go control plane
    web/                         React dashboard, built into control/
    src/main.blood, demo.blood   the command line
    src/broker/                  the peer mesh (cluster) and persistence (persist)
      core/                      broker state, connect, packet handling, metrics
      net/                       event loops, shards, connections, TLS and WebSocket
      routing/                   topic router, publish and delivery
      auth/                      users, enhanced authentication, ACL, rate limits
    src/client/                  one session (reader, writer, keep-alive) and reconnect
    src/session/                 the client's QoS bookkeeping
    src/codec/                   packets to bytes and back
    src/transport/               the byte stream: TCP, TLS, WebSocket or a mock

Each file starts with a comment saying what it holds. Tests are in the `tests/`
folder of each module, as `*_test.blood`; the codec's benchmarks are in
`src/codec/tests/`. A file or test name with `mqtt311` / `mqtt 3.1.1` or `mqtt5`
/ `mqtt 5.0` covers that protocol version; names without one are not about a
version. `*_helpers_test.blood` holds shared test code. A folder does not change
a file's namespace: everything under `src/broker/` is `blood_mqtt.broker`.

## Defaults & Resource Limits

- **Persistence:** Sessions and retained messages stay in memory by default; pass `--data-dir <dir>` to persist via WAL (`wal.log`) and atomic snapshots.
- **Access:** Binds to `0.0.0.0` by default (use `--bind 127.0.0.1` to keep it local) and allows unauthenticated connections unless `--users` or `--acl` is configured.
- **Capacity Defaults:** `1,024,000` connections and sessions, `1 MiB` max packet size, `128` queued writes per connection, `32` unacknowledged and `1,000` queued QoS 1/2 messages per session (`8 MiB` per session, `256 MiB` global), and `1,000` retained messages (`64 MiB`). Configurable via `ServerOptions` and `Config`.
- **Memory & Event Loop:** Connection slots are allocated dynamically (~7 KiB per idle plain TCP connection; TLS/WS connections also hold session state on the connection's event loop, with backpressure pausing reads above `2 MiB` outbound). Deadlines use O(1) time buckets, and `--shards 0` scales event loops across all CPU cores.

## License

[MIT](LICENSE)

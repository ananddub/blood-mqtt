# blood-mqtt

An MQTT broker and client library written in Blood. It speaks MQTT 3.1.1 and
5.0 with QoS 0 and 1.

## Run

    blood build --release
    ./blood_mqtt                              # broker on 127.0.0.1:1883
    ./blood_mqtt broker 1884                  # broker on another port
    ./blood_mqtt sub 'sensors/#'              # print messages, reconnecting
    ./blood_mqtt pub sensors/temp 21.5        # publish once at QoS 1
    ./blood_mqtt demo                         # broker, sub and pub in one process

`blood run -- <args>` does the same without a separate build.

## Check

    blood check
    blood test
    blood lint

`blood-lint.json` turns off `unwired_export` (the library's public API is used
only by tests here) and keeps the decoder's `Reader` move-only.

## Layout

    src/main.blood, demo.blood   the command line
    src/broker/                  state, routing, delivery and the TCP event loop
    src/client/                  one session (reader, writer, keep-alive) and reconnect
    src/session/                 the client's QoS 1 bookkeeping
    src/codec/                   packets to bytes and back
    src/transport/               the byte stream: TCP, or an in-memory mock

Each file starts with a comment saying what it holds. Tests sit beside the code
as `*_test.blood`. A file or test name with `mqtt311` / `mqtt 3.1.1` or `mqtt5`
/ `mqtt 5.0` covers that protocol version; names without one are not about a
version. `*_helpers_test.blood` holds shared test code.

## Limits

- No TLS and no QoS 2, topic aliases, shared subscriptions, subscription
  identifiers or enhanced authentication.
- Sessions and retained messages are in memory; a restart forgets them.
- The command-line broker listens on 127.0.0.1 only and has no users, so any
  local process can connect.
- Defaults: 32,768 connections and sessions, 1 MiB per packet, 128 queued writes
  per connection, 32 unacknowledged and 1,000 queued QoS 1 messages per session,
  1,000 retained messages. See `ServerOptions` and `Config`.
- Each connection needs a file descriptor: raise `ulimit -n` for large counts.

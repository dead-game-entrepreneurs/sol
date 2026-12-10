# Gateway

Package `internal/service/gateway`. Index: [services](README.md).

## Role

The client's first TCP connection goes to one of eight gateway ports per
title. These ports are fixed by the disc (upstream `LobbyServer::Start`):
40800-40807 for Champions of Norrath and 40810-40817 for Return to Arms. On
that connection the client sends message 0x43, and the reply tells it where
the lobby is:

- reply 0;
- `SOL_ADVERTISE_IP`, in the title's string form (Norrath NUL-terminates it,
  Return to Arms counts it);
- the u32 lobby port.

The handler answers on every listener, as upstream did. Gateway connections
cannot sign in: login on a gateway connection is refused with reply 4.

## Options

| Option | Meaning |
| --- | --- |
| `AddressForm` | `realm.Terminated` or `realm.Counted` |

## Logging

The service logs `lobby address sent` at info (`lobby_port`).

## Tests

[tests/service/gateway](../../tests/service/gateway/gateway_test.go) covers
all eight ports for both titles, and that a gateway connection cannot sign in.

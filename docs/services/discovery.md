# Discovery

Package `internal/service/discovery`. Index: [services](README.md).

## Role

Each title has one UDP discovery port (Norrath 40901, Return to Arms 40911
by default). A client sends its discovery datagram from its game socket to
the endpoint the server named in the create or join result: u32 0x20, then
its encrypted session ID.

- **Who handles it.** The listener passes each datagram of at least 36 bytes
  to the games service's `Discover`, which records the observed endpoint and
  continues the handshake ([games](games.md)).
- **Same IP as the lobby.** A datagram whose source IP differs from the
  user's lobby connection is refused, as upstream did.
- **Allowed networks.** Datagrams from outside `SOL_ALLOWED_CIDRS` are
  ignored.
- **Relay mode.** With the relay running (the default), the server names a
  relay port instead, and the relay hands datagrams to `Discover` the same
  way. The discovery port then serves only direct mode and clients that kept
  an older endpoint.

## Logging

At debug: `discovery datagram ignored` (too short),
`discovery datagram unknown` (no matching session).

# Relay

Package `internal/service/relay`. Index: [services](README.md).

## Role

Upstream gave each client the other players' real public endpoints. That
works only when every player's NAT accepts unsolicited packets, which is why
players had to open ports (UDP 3000 for Champions of Norrath, 4000-4004 for
Return to Arms).

Sol relays every player's gameplay through a pool of UDP ports instead:

- each player in a game holds one port;
- that port stands for the player to everyone else in the game;
- datagrams are forwarded opaquely, except for the title records described
  under [packet rewriting](#packet-rewriting).

Both titles are meshes ([Norrath](../games/norrath/network.md#topology),
[Return to Arms](../games/arms/network.md#peer-networking)). Because one
port stands for one player to everyone, any two players of a game can reach
each other, whatever their NATs, as long as each NAT keeps one mapping per
destination or the relay can learn it ([path learning](#forwarding)).

## Connectivity and modes

Every title declares `title.Connectivity{Relay: codec}`; `title.Assemble`
refuses a title without a codec. `SOL_<SLUG>_RELAY_MODE` selects the mode:

| Mode | Default | Behavior |
| --- | --- | --- |
| `relay` | yes (unset or empty) | Forced relay: every player is relayed |
| `direct` | never | No relay, upstream's behavior. An operator override for LAN testing; startup logs `relay disabled; players behind NAT may be unable to host or join` at warn |
| `adaptive` | refused | No title has a documented signal for a failed direct attempt (the server never learns whether peers connected), so configuration refuses it |

Startup logs one `connectivity` line per title, with the mode, the relay
address and the pool.

## Flow

All relay state is guarded by `Runtime.Mu`. The games service calls in with
it held; the receive loops and the sweep take it themselves. Sends happen
after the lock is released.

| Step | Trigger | Behavior |
| --- | --- | --- |
| 1. Reserve | A game is created (host) or a player asks to join (join request) | `Reserve(player, game)` leases the first free pool port (not leased, past its 5 s reuse delay) and returns its advertised endpoint. A player keeps its port when it moves to another game (the lease resets). With no free port the create or join is refused (warn `relay capacity exhausted`) |
| 2. Discovery | The player's discovery datagram reaches a relay port | The relay offers every datagram to the games service's `Discover` first. A valid session ID from the user's lobby IP proves the lease: `Observe` records the observed endpoint, and also as the player's path toward that port |
| 3. Forwarding | A datagram of at most 2,048 bytes on port P from endpoint E | See [forwarding](#forwarding) |
| 4. Leave | Leave (0x05, 0x60) | `Release`: the port is freed at once |
| 5. Detach | Logout or disconnect | `Detach`: an unproved lease is freed; a proved one keeps forwarding |
| 6. Sweep | Every second | Expires held packets. Frees detached leases idle for 60 s (`IdleTimeout`) |

Leases outlive the lobby connection on purpose: Champions of Norrath leaves
the lobby when the game starts
([TestRelayOutlivesTheLobbyConnection](../../tests/games/norrath/relay_test.go)).

### Discovery through the relay

- **Where each player sends its datagram.** The server tells each client to
  send its discovery datagram to a relay port: the host to its own port, a
  joiner to the **host's** port.
- **The joiner's NAT.** The joiner's NAT then already admits datagrams from
  the host's relay port. Those datagrams carry the host's traffic (Return to
  Arms' host connects out to the joiner). The observed endpoint is also
  exactly the joiner's mapping toward that port, even behind a NAT that maps
  each destination separately.
- **Telling discovery from game traffic.** A discovery datagram is 36 bytes
  starting with u32 0x20 and decrypts to a signed-in session ID. Anything
  else is treated as game traffic.

### Forwarding

A datagram arrives on port P (player D's lease) from endpoint E:

1. **Find the sender.** It is the player S in D's game whose proved endpoint
   is E, or who has sent from E before. Otherwise, when exactly one other
   player of the game has E's IP address, the relay learns E as that player's
   path toward P (debug `relay path learned`). This handles NATs that open a
   new port for each destination, and clients that send from more than one
   socket. With no match, or with several players on that IP, the datagram
   is dropped (`unknown-source`, `ambiguous-source`).
2. **Rate limit.** 600 packets per second per player (token bucket).
3. **Record the path.** E is recorded as S's path toward P. Any packets for
   S that waited for that path are released.
4. **Rewrite**, if the title's codec does [packet rewriting](#packet-rewriting).
5. **Send** from S's port to D's path toward S's port.
   - If D has no such path yet, or D is unproved, the datagram is held: up to
     8 per player, for 5 s.
   - Held datagrams go out when D sends to S's port, which shows D's NAT is
     open to it.
   - After 5 s they go to D's proved endpoint instead, or are dropped if D
     was never proved.

## Own address

A client is told its own endpoint in 0x3E (host) and 0x40 (joiner).

- **Default.** The relay endpoint, so any copy of it the client hands to
  peers points at the relay.
- **`games.Options.OwnPublicAddress`** (Champions of Norrath). The player's
  real public endpoint. Norrath compares each peer's source IP with its own
  address, and treats a match as "same network": it then switches that peer
  to its LAN address on port 3000
  ([Norrath notes](../games/norrath/network.md#same-network-checks-and-learning)).
  Every relayed peer appears at the relay address, so the own address must
  not be the relay address.

## Packet rewriting

A codec may implement `relay.PacketRewriter`: `RewritePacket(packet, view)`
returns a rewritten copy of a datagram, or nil to forward the original.

`PacketView` gives:

- the sender and recipient (relay and public endpoints);
- a `Member` lookup of the sender's game by relay endpoint, by public
  endpoint, or by a public IP only one player has.

| Title | Rewrites |
| --- | --- |
| `norrath` | The host's start-game packet (lobby type 9). Every other player's public entry becomes that player's relay endpoint, and the recipient's own entry becomes its public endpoint ([layout](../games/norrath/network.md#start-game-packet)) |
| `arms` | None. The host records each newcomer at the address it connects from, which is a relay port |

A codec's `GameData(data, host)` rewrites listing data that carries the
host's address. Norrath replaces the LAN address at offset 220 with the relay
address.

## Limits

- **Shared address and per-destination NATs.** Two players of one game
  behind the same public address, where at least one NAT opens a new port per
  destination, cannot be told apart. Their datagrams are dropped
  (`ambiguous-source`). Players behind one address whose NATs keep one
  mapping (most home routers, and carrier-grade NAT under RFC 6888) are told
  apart by port
  ([TestForcedRelaySharedCarrierAddress](../../tests/games/norrath/relay_test.go)).
- **Learning by IP.** Path learning trusts the source IP while exactly one
  player of the game has it. Someone else on that address (behind the same
  carrier-grade NAT) who guessed the relay port could inject datagrams into
  that game until the real path is known. Native datagrams carry nothing to
  authenticate.
- **Pool size.** Each player holds one port while in a game, and detached
  leases hold theirs until 60 s idle. Pools hold at most 128 ports per title.
- **Relay on a player's address.** The relay address must differ from
  players' public addresses (Norrath's same-network check). An operator whose
  players share the server's address needs a separate
  `SOL_RELAY_ADVERTISE_IP`.

## Configuration

| Setting | Default | Effect |
| --- | --- | --- |
| `SOL_<SLUG>_RELAY_MODE` | unset: `relay` | `relay` or `direct`; `adaptive` is refused |
| `SOL_<SLUG>_RELAY_FIRST_PORT`, `_LAST_PORT` | `game.Info.RelayPool` ([ports](../ports.md)) | 2 to 128 unprivileged ports, overlapping no other port |
| `SOL_RELAY_ADVERTISE_IP` | `SOL_ADVERTISE_IP` | The relay address put in records; must be a unicast IPv4 |
| `SOL_RELAY_BIND_IP` | `SOL_BIND_IP` | The pool sockets' address |

## Logging

- **Info:** `relay lease opened`, `relay lease confirmed` (`observed`),
  `relay lease detached`, and `relay lease released` (`reason`: `left-game`,
  `unconfirmed`, `idle`; with `packets` and `dropped`).
- **Debug:**
  - `relay packet dropped` (`reason`: `too-large`, `no-lease`,
    `unknown-source`, `ambiguous-source`, `rate-limit`);
  - `relay packet held`, `relay held packets flushed`;
  - `relay path learned`, `relay packet rewritten`, `relay send failed`.

## Tests

| Suite | Covers |
| --- | --- |
| [tests/games/norrath/relay_test.go](../../tests/games/norrath/relay_test.go) | Simulated NATs (`tests/support/nattest`): port-restricted, per-destination mapping on either side or both, a shared carrier-grade address, a four-player mesh, play after the lobby closes and idle expiry, the start-packet rewrite, and direct mode working and blocked |
| [tests/games/arms/arms_test.go](../../tests/games/arms/arms_test.go) | `TestForcedRelayJoin`: Return to Arms' create, list, look-up, discovery, introduction and host-connects-out flow |
| [tests/service/relay](../../tests/service/relay/relay_test.go) | Configuration, modes, and a full pool refusing the game |
| [tests/title](../../tests/title/connectivity_test.go) | The connectivity contract |

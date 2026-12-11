# Champions of Norrath: network protocol and relay assessment

Slug `norrath`. Disc examined: SLUS-20565, Champions of Norrath (USA), the
v1.02 executable `SLUS_205.65`, which keeps its symbols. Index:
[services](../../services/README.md), [Return to Arms](../arms/network.md).

Every claim carries one of these labels:

- **[upstream]**: read from the Champions Reborn Server source that Sol ports.
- **[client]**: read from the disc's code in Ghidra, with the client address.
- **[test]**: shown by Sol's tests over loopback with simulated NATs (not a
  real console).
- **[run]**: observed against Sol with real clients (see [local run](#local-run-2026-12-10)).
- **[candidate]**: not yet confirmed; the PCSX2 or retail check that would
  settle it is listed under [still to test](#still-to-test).

One local run has been made against Sol; no internet or carrier-grade NAT run
yet.

## Local run, 2026-12-10

Two clients on one LAN, a PCSX2 host on the machine running Sol and a joiner on
another machine, forced relay, anonymous `foo` logins **[run]**:

- **Gateway.** Both clients dialled gateway port 40801, then the lobby.
- **Lobby handshake.** The host's type-7 pings were 256 bytes and the joiner's
  pings 108 (0x6C) bytes, about two a second each way through the relay.
- **Start packet.** The host sent the type-9 packet about every 0.5 s; the
  rewritten copies were accepted and both players reached Kelethin.
- **Leaving the lobby.** Both clients closed the lobby connection within 5 s
  of the start; play continued through the relay.
- **Game phase.** About 30 datagrams a second each way; the sampled ones were
  40 bytes, so 512 bytes is not a fixed size.
- **Relay on the host's address.** With the relay on the host's own IP, the
  handshake failed: the joiner's pings arrived but the host never answered
  them, and the joiner gave up ("game cannot be found"). Moving the relay to a
  second address fixed it. This confirms the
  [relay on a player's address](#limits) limit; Sol now logs a warning
  when it sees it.

## Sign-in

- **DNS name.** The client resolves `con.soegames.net` **[client: string in
  SLUS_205.65]**. It then connects to one of the TCP gateway ports
  40800-40807 **[upstream: LobbyServer::Start]**. Which of the eight it picks
  is a **[candidate]**.
- **Gateway.** The client sends message 0x43 and gets the lobby address as a
  NUL-terminated string plus a u32 port **[upstream]**: Sol's lobby port, 22000 by default (upstream used 40900).
- **Login.** The client logs in with message 0x16, sending `foo` / `bar` as
  encrypted UTF-16 **[upstream: RequestLogin::ProcessLoginCON]**.
  - Sol signs that pair in anonymously.
  - Sol checks any other name and password against the shared account store,
    so an account made in Return to Arms also works here. Upstream refused
    other credentials; it says the network beta sent real ones, which is
    **[candidate]**.
- **Lobby keep-alive.** The client sends 0x24. Upstream drops a client that
  is silent for 30 seconds, and so does Sol **[upstream]**.

## Games

| Step | Message | Fields | Label |
| --- | --- | --- | --- |
| Create public game | 0x0A | encrypted session ID; u16, u32, u32, u32 (unknown); UTF-16 `name [stage]` | [upstream] |
| Create private game | 0x08 | session ID; UTF-16 name | [upstream] |
| Create result | | reply; NUL-terminated discovery IP; u32 discovery port | [upstream] |
| List games | 0x18 | five parallel lists: UTF-16 `ip:port` of the host, names, owners, u32 IDs, UTF-8 game data | [upstream] |
| Look up a game by name | 0x0D | session ID; UTF-16 name. Result: UTF-16 `Kelethin`, UTF-16 `OwnerName` (upstream placeholders), u32 ID | [upstream] |
| Start joining | 0x25 | session ID; u32 game ID. Result: reply (1 not found, 2 full); discovery IP and port | [upstream] |
| Host's own address | 0x3E notice | NUL-terminated IP; u32 port | [upstream], [client 0x11093a0] |
| Joiner's own address | 0x40 notice | the same layout | [upstream], [client 0x1109000] |
| Joiner introduced to the host | 0x3F notice | NUL-terminated IP; u32 port | [upstream], [client 0x11090c8] |
| Game data | 0x44 | session ID; UTF-8 blob of at least 256 bytes, starting with `current / max :description` | [upstream], [client UpdateNumPlayers 0x11047a8] |
| Leave | 0x05 | session ID | [upstream] |
| Start | 0x23 | session ID; the game leaves the list | [upstream] |

Upstream says the client leaves the lobby when the game starts
**[upstream: comment in GameSessionManager::RequestStart]**. Sol's relay keeps
forwarding after the lobby connection closes
([TestRelayOutlivesTheLobbyConnection](../../../tests/games/norrath/relay_test.go)).

### Game data

- **LAN address at offset 220.** The client writes its own LAN IP string at
  offset 220 of the 256-byte blob, taken from GetLocalAddress at interface
  offset 0x25DC **[client 0x11047a8]**.
- **How joiners use it.** Joiners copy that string into a "server local host"
  slot (`onMatchGame` 0x1107790) and resolve it with a fixed port of 3000
  (`SetGameCodeByIndex` 0x11036f0) **[client]**.
- **Relayed listings.** Sol's relay codec replaces the string with the relay
  address, so the host's LAN address is not shown to other players
  ([parse_test.go](../../../tests/service/games/parse_test.go)).

## Peer networking

- **Socket.** Every UDP socket binds local port 3000; nothing binds 4000-4004
  **[client: VIRealmInterface::process 0x1104ae8, Open 0x1029c40]**.
- **Discovery.** The lobby-phase socket also carries discovery.
  `packDiscoveryPacket` 0x1123790 builds the datagram, and the client resends
  it every 30 frames until 0x3E or 0x40 arrives **[client]**.
- **Game phase.** The game phase opens its own socket, also on port 3000
  (`netStartNetworkGameInit` 0x12cf60, `netDoNewLaunch` 0x12d790)
  **[client]**.
- **Game packets.** These are up to 512 bytes (40 observed **[run]**): a u32 sender index, a u32 type, then
  data **[client: peerMsg 0x135508]**.

### Topology

The game is a mesh: every player sends to every other player
(`netSendPacket` 0x129fe8). The host's start-game packet gives everyone
everyone's address **[client]**.

### Lobby-phase hole punching

- **Host side.** Every 30 frames the host sends a type-7 ping to each
  joiner's 0x3F address; the ping includes the host's LAN IP string
  **[client]**.
- **Joiner side.** The joiner pings the host with types 0x0B and 0x0C. The
  ping is 0x6C bytes: its LAN IP string, its own address from 0x40 as a
  string, that port, and player info **[client]**.
- **How the host matches a ping to a joiner slot** **[client 0x1104ae8]**:
  1. By observed source: same IP and port as the slot.
  2. Otherwise by the address inside the ping, which must match the slot's
     0x3F string and port.
  3. Otherwise by IP alone, adopting the new port.

  Once a ping matches, the host sends to the observed source.
- **How the joiner treats the host's type-7 ping** **[client]**:
  - If the source IP equals the joiner's own address (from 0x40), it uses the
    host's LAN IP with port 3000.
  - Otherwise it adopts the observed source.

### Start-game packet

Lobby packet type 9, 0xEC bytes, built by the host **[client 0x1104ae8]**:

| Offset | Size | Field |
| --- | --- | --- |
| 0x00 | u32 | 9 |
| 0x04 | u32 | player count (1 to 4) |
| 0x08 + 24*i | 24 | player i's public IP string (NUL-terminated) |
| 0x68 + 4*i | u32 | player i's public port |
| 0x78 + 24*i | 24 | player i's LAN IP string |
| 0xD8 + 4*i | u32 | player i's LAN port (3000) |
| 0xE8 | u32 | the recipient's own index |

- **What the host writes.**
  - Its own entry (index 0) is the 0x3E endpoint.
  - Each joiner's entry is the 0x3F IP string with the port the host last
    heard that joiner from.
- **Accepting the packet.** A guest accepts it only from the host's learned
  IP or the host's LAN IP.
- **Using it.** The guest copies the packet into its peer table. Each peer's
  first send address is its public IP and port (`launchSRS` 0x2d01e0,
  `netStartNetworkGameInit` 0x12cf60) **[client]**.
- **No integrity check.** These lobby packets carry no checksum and no
  encryption. Only the type-4 data messages in the game phase have a 16-bit
  checksum, which covers data bytes with no addresses in them
  (`getChecksum` 0x1355b0) **[client]**.

### Same-network checks and learning

- **Send path.** The two-address `VIUDPSocket::SendTo` (0x1029ce8, 0x1029f48)
  sends to a peer's LAN address only when the peer's IP equals the client's
  own public IP. Otherwise it sends to the public address **[client]**.
- **Game-phase learning.** In `netDoNewLaunch` (recvfrom near 0x12d9c0) the
  client identifies a peer by the sender index in the packet header
  **[client]**.
  - If the source IP equals the receiver's own public IP from the start
    packet, the client switches that peer to its LAN IP with port 3000.
  - Otherwise it adopts the observed source address and port.
  - The first type-0 or type-1 packet from that peer locks the address.
- **Hello traffic.** Every player sends a type-0 hello to every peer every
  0.5 s from the start **[client]**.
- **IP comparisons only.** All of these checks compare the IP alone, never
  the port **[client]**.

### Failure and timeouts

- **Joiner.** It gives up after 10 s without hearing the host, showing
  dialog 0x742 **[client]**.
- **Host.** It drops a slot after 20 s of silence **[client]**.
- **Server.** Nothing tells the server whether a peer connection worked.
  Champions of Norrath has no "join succeeded" message; Return to Arms' 0x5F
  is the nearest equivalent **[upstream]**.

## Stats

`GET /api/v1/stats` ([stats API](../../stats-api.md)) reports this title's
players and lobbies. It carries no names, addresses, message text or
character data.

- **Lobbies.** Every chat room and every game is a lobby **[test:
  [stats_test.go](../../../tests/server/stats_test.go)]**:
  - the six public rooms while someone is in one (`kind` `public_room`), and private
    rooms (`private_room`), with `state` `waiting`, the member count and
    `max_players` `null` (no room capacity is known);
  - games (`kind` `game`; `private` is true for a private game): `waiting`
    while forming, `playing` with `started_at` once the host sends 0x23.
    A started game leaves the realm's lists but stays in the document while
    a signed-in player is attached to it.
- **IDs.** `room-<n>` and `game-<n>` come from server counters, never from a
  name.
- **Players.** `players_online` counts signed-in sessions; an account cannot
  sign in twice, and each anonymous `foo` session counts as one player.
  A waiting game's `players` and `max_players` are the host's `current / max`
  game data (0x44), as in the game list; a started game's `players` counts the
  signed-in players attached to it.
- **Settings** (`norrath.Codec.Stats`):

  | Field | Value | Label |
  | --- | --- | --- |
  | `map` | `null` | upstream calls the bracketed part of 0x0A's `name [stage]` the stage (`m_stageName`, `ParseNameAndStage`) [upstream], but whether the client fills it from a menu or the player types it is a [candidate] |
  | `game_type` | `null`: no mode field is known | |
  | attributes | none beyond `kind` and `private`; 0x0A's four leading fields are unknown | [upstream comment: "Some kind of match attributes"] |

  The stage could carry player text, which the document must never contain,
  so it is not reported until a client trace shows it is a fixed level name.
- **Limit.** Players leave the lobby when a game starts
  ([local run](#local-run-2026-12-10)), so a started game drops out of the
  document within seconds while play goes on through the relay.

## Relay assessment

**Status: peer-hosted, forced relay by default.** Internet play through home
NAT and carrier-grade NAT works in Sol's loopback tests. It has not yet been
confirmed on a console.

### Why a relay

- **Upstream hands out real addresses.** Upstream gives each client the other
  players' real public endpoints. That works only when every player's NAT
  accepts unsolicited packets on the mapped port, which is why players were
  told to open ports.
- **The open port is 3000.** The report of "4000-4004" fits Return to Arms;
  Champions of Norrath binds 3000 **[client]**.
- **Direct play as upstream did it** **[test]**:
  - It works between full-cone NATs (`working direct`).
  - It fails when the host's NAT maps each destination to a new port and the
    joiner's NAT filters by port (`blocked direct`).
  - Both are in [TestDirectModeNeedsPermissiveNATs](../../../tests/games/norrath/relay_test.go).

### What the relay does

- **One port per player.** Each player holds one relay port, and that port
  stands for the player to everyone in its game
  ([relay service](../../services/relay.md)). Because the game is a mesh,
  any two players in a game can reach each other through each other's ports.
- **Discovery through the host's port.**
  - The host is told to send its discovery datagram to its own relay port.
  - A joiner is told to send its datagram to the host's relay port.

  The joiner's NAT then already admits the host's relayed packets, and the
  relay records the exact mapping the joiner uses toward the host.
- **List and introduction.** The game list (0x18) and the introduction (0x3F)
  name relay endpoints.
- **Own address.** The own-address notices (0x3E, 0x40) name the player's
  real public endpoint.
  - Every relayed peer appears at the relay address, which therefore never
    equals the player's own IP.
  - So the same-network checks above stay false, and the learning step adopts
    the relay endpoints.
  - If 0x3E or 0x40 named the relay, every peer would appear to share the
    player's network, and the client would switch them all to LAN:3000 and
    break play **[client]**.

  This is `games.Options.OwnPublicAddress`
  ([own address](../../services/relay.md#own-address)).
- **Start-packet rewrite.** The host's start-game packet still names the
  host's real endpoint, taken from 0x3E. Guests fire hellos at whatever it
  names. So the relay rewrites the packet for each recipient
  (`norrath.RelayCodec.RewritePacket`) **[test]**:
  - Every other player's public entry becomes that player's relay endpoint.
  - The recipient's own entry becomes its real public endpoint.
  - LAN fields are left alone, because they are used only when the
    same-network test passes.

  [TestStartPacketNamesRelayEndpoints](../../../tests/games/norrath/relay_test.go)
  covers this.
- **Game data.** The game data's LAN address is rewritten to the relay
  address.

### What the tests show [test]

Server side only: real sockets, simulated NATs, no console.

- **NAT combinations**
  ([TestForcedRelayAcrossNATs](../../../tests/games/norrath/relay_test.go)):
  - both players behind port-restricted NAT;
  - the host behind a NAT that maps each destination to a new port;
  - the joiner behind such a NAT;
  - both behind such NATs.
- **Shared address.** Two players behind one carrier-grade NAT address
  ([TestForcedRelaySharedCarrierAddress](../../../tests/games/norrath/relay_test.go)).
- **Four-player mesh**, including guest-to-guest traffic
  ([TestForcedRelayFourPlayerMesh](../../../tests/games/norrath/relay_test.go)).
- **After the lobby closes.** Play continues after both players close the
  lobby connection, and the lease is released after 60 s idle
  ([TestRelayOutlivesTheLobbyConnection](../../../tests/games/norrath/relay_test.go)).

### Adaptive

Not declared. A direct attempt's success or failure never reaches the
server, so `SOL_NORRATH_RELAY_MODE=adaptive` is refused. `direct` restores
upstream behavior for LAN testing only.

### Limits

- **Locking race.** A guest locks a peer's address on the first packet from
  that peer. With the start packet rewritten and 0x3F naming the relay, no
  real address is handed out. But a peer whose NAT accepted an unsolicited
  packet could, in principle, receive a direct packet first.
  **[candidate]**: settle it with a capture.
- **Ambiguous source address.** Two players of one game behind the same
  carrier-grade address, where at least one NAT maps each destination to a
  new port, cannot be told apart. Their datagrams are dropped
  (`ambiguous-source`).
- **Relay on a player's address.** A player whose public address is the
  relay's own address trips the same-network check, and the host never
  answers relayed joiners **[run]**. Give the relay its own address
  (`SOL_RELAY_ADVERTISE_IP`). Sol logs `player shares the relay address`
  when it happens. This matters for a server hosted on a home connection
  that its own household also plays from.

## Still to test

These are also collected in [retail and PCSX2 tests](../../retail-tests.md).

1. A relayed game over the internet, then with four players including one
   behind carrier-grade NAT. Two players on one LAN work **[run]**.
2. A capture of the type-9 start packet on the wire, to confirm the layout.
   The rewritten packet is accepted **[run]**.
3. Whether any real packet reaches a guest before the relayed one and locks
   a peer's address (see [limits](#limits)).
4. Which gateway port the client picks, and whether it tries others on
   failure.
5. Whether a non-`foo` login from some Champions of Norrath build reaches the
   account check.
6. What the 0x0D result strings and the 0x0E room-list fields mean (Sol keeps
   upstream's placeholders).
7. Whether the client verifies the type-4 checksum (irrelevant to the relay,
   which leaves those packets alone).
8. What the stage in 0x0A's `name [stage]` holds (a level name such as
   `Kelethin`, or text the player typed). If it is a fixed level name, the
   [stats](#stats) can report it as the map.

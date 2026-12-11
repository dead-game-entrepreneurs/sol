# Champions: Return to Arms: network protocol and relay assessment

Slug `arms`. Disc examined: SLUS-20973, Champions: Return to Arms (USA)
v2.00, executable `SLUS_209.73` (stripped). Index:
[services](../../services/README.md), [Champions of Norrath](../norrath/network.md).
The labels are the same as in the Norrath notes:

- **[upstream]**: read from the Champions Reborn Server source.
- **[client]**: read from the disc in Ghidra, with the client address.
- **[test]**: shown by Sol's loopback tests.
- **[run]**: observed against Sol with real clients (see [local run](#local-run-2026-12-10)).
- **[candidate]**: not yet confirmed.

## Local run, 2026-12-10

Two clients on one LAN, a PCSX2 host on the machine running Sol and a joiner on
another machine, forced relay **[run]**:

- **Gateway.** Both clients dialled gateway port 40810, then the lobby.
- **Login-screen traffic.** About 9-11 s after connecting, still on the login
  or account screen, the client sends either an empty frame (length 4, no
  header) or a game-list request (0x55).
  - Upstream skips empty frames; Sol first refused them and closed the
    connection.
  - Upstream closes a connection that asks for the list before signing in,
    so a player who took longer than about 9 s to type their account was
    disconnected. Sol now answers with an empty list and keeps the
    connection ([TestLoginScreenTraffic](../../../tests/games/arms/arms_test.go)).
- **Lobby.** Account creation (0x06), login, rooms, room messages and adding a
  friend worked.
- **Characters.** Each player created a network character (0x58 chunks, 0x5D
  metadata), and both saved again (0x5E, 0x5D) after the game started.
- **Hosting and joining.** The guest's discovery datagram reached the host's
  relay port, and the guest sent join success (0x5F) about one second after
  the join started, so 0x5F does follow the connection. The lobby connections
  stay open during play, unlike Champions of Norrath.
- **Game ports.** The two clients used UDP 4001 and 4002, inside the reported
  4000-4004.
- **Game phase.** Relayed traffic in both directions, 512-byte datagrams, and
  both players reached the game. Only two players, so guest-to-guest
  connections and the inbound-matching-by-IP risk were not exercised.

## Sign-in and accounts

- **DNS name.** The client resolves `con.soegames.net`, the same name as
  Champions of Norrath **[client: string in SLUS_209.73]**. It connects to a
  gateway on TCP 40810-40817 **[upstream]**.
- **Gateway result.** Message 0x43 returns the lobby address as a
  length-prefixed string plus a u32 port **[upstream]**: Sol's lobby port, 22010 by default (upstream used 40910).
- **Account creation (0x06).** The request carries name, password, e-mail
  address, date of birth and chat handle as encrypted UTF-16
  **[upstream: RequestCreateAccount]**.
  - Sol requires all five and enforces upstream's lengths: name 3-20 and
    password 6-32 characters.
  - Sol stores only the name, a scrypt hash of the password and the handle.
  - Names and handles are unique regardless of case.
- **Login (0x16).** Checked against the shared store. A second session for
  the same account is refused with reply 1 **[upstream]**.
- **Friends, ignores and messages.** These use chat handles
  ([social](../../services/social.md)). Chat rooms are shared with Champions
  of Norrath's message numbers ([rooms](../../services/rooms.md)).

## Games

| Step | Message | Fields | Label |
| --- | --- | --- | --- |
| Create public game | 0x54 | session ID; u16, u32, u32, u32 (unknown); UTF-16 `difficulty,mode,kills,mission,save\|name`; u32, u32 (unknown); UTF-16 LAN IP; u32 LAN port | [upstream] |
| Create private game | 0x56 | session ID; UTF-16 name; UTF-16 LAN IP; u32 LAN port | [upstream] |
| Create result | | reply; length-prefixed discovery IP; u32 port | [upstream] |
| List games | 0x55 | parallel lists: UTF-16 game info, UTF-16 player-count text (always empty upstream), u32 IDs, an unknown list (a count and a single 0), then UTF-16 address, u32 port, UTF-16 address, u32 port | [upstream] |
| Look up a game | 0x57 | session ID; UTF-16 name. Result: UTF-16 `Test` (placeholder), u32 ID, UTF-16 address, u32 port, UTF-16 address, u32 port | [upstream] |
| Start joining | 0x66 | session ID; u32 game ID; UTF-16 LAN IP; u32 LAN port. Result: reply (2 not found); discovery address | [upstream] |
| Joiner introduced to the host | 0x65 notice | length-prefixed address A, u32 port A, length-prefixed address B, u32 port B | [upstream], [client 0x329ec8] |
| Own address | 0x3E, 0x40 notices | length-prefixed IP; u32 port | [upstream], [client 0x330128, 0x32a0d0] |
| Join succeeded | 0x5F | session ID; host's session ID; the joiner becomes a member | [upstream]; that the client sends it after WELCOME is a [candidate] (call near 0x381554) |
| Leave | 0x60 | session ID; also leaves the private chat room. 0x05 is acknowledged with no effect | [upstream] |

### Address order in 0x55, 0x57 and 0x65

- **Upstream's order.** Upstream sends the LAN pair first in 0x55, and the
  public pair first in 0x57 and 0x65's second pair.
- **What the client does.**
  - The 0x55 handler (0x329440) and the 0x57 handler (0x329880) store their
    **first** address as the peer's public ("ext") address.
  - 0x65 (0x329ec8) stores B as ext and A as "int", and tries int only when
    both the IP and the port differ from ext **[client]**.
- **Why it doesn't matter for Sol.** Whether upstream's 0x55 order put the
  LAN address where the client expects the public one is a **[candidate]**.
  Under Sol's relay both pairs carry the same relay endpoint, so the order
  cannot misroute a relayed player.

## Network characters

Online characters live on the server **[upstream]**.

| Step | Message | Fields |
| --- | --- | --- |
| List | 0x5B | result: count; per character u32 ID, count, UTF-16 key/value pairs (at most 4) |
| Create | 0x58 | session ID; u32, u32; slot metadata; u32 length and the first chunk of the blob |
| Append | 0x5D | session ID; u32 length; chunk; u32 end flag |
| Save | 0x5E | session ID; target player's session ID; u32 target character; u32, u32; metadata; first chunk |
| Load | 0x5C | session ID; u32 ID. Results: 1024-byte chunks with an end flag; the last chunk is zero-padded |
| Delete | 0x5A | session ID; u32 ID |

- **Blob format.** The blob is a 4-byte prefix and an RLEZ stream: a zero
  byte is followed by a count of extra zeros. The stream must expand to at
  least 19,504 bytes, and Sol trims bytes past that point, as upstream did.
- **Who may save.** Any party member may save another member's character
  **[upstream comment in CharacterSaveManager]**. Sol requires the two to be
  in the same game; upstream accepted any session ID.
- **Limits.** Sol caps an account at 12 characters per title (upstream's
  unused MAX_NUMBER_OF_CHARACTERS) and a blob at 64 KiB.
- **Field decoder not ported.** Upstream's decoder for the blob's fields
  (`RealmCharacter`) is not used by any message, so Sol stores blobs opaque.

## Peer networking

- **Library and socket.** The client uses SOE's UdpLibrary with 10
  connections, base port 4000 and a port range of 5. Its constructor tries
  4000 + ((random + i) mod 5) until a bind succeeds
  **[client: 0x32a650, 0x396624]**. That is the player report's "4000-4004".
  The library opens a second handle, probably raw ICMP **[candidate]**.
- **Discovery.** The client sends its discovery datagram from the same socket
  every 10th tick until its own address arrives **[client 0x32a8d0, 0x32d368]**.
- **Who connects to whom.** The joiner does not connect out to the host. It
  waits while the host, told about it by 0x65, calls EstablishConnection
  (0x3981a0, 15 s timeout). Both sides punch with a 1-byte 0x01 datagram for
  up to 15 s **[client 0x329d58, 0x32a4b8]**.
- **Topology: mesh.**
  - The host's WELCOME and KNOWNPEERS control messages carry peer records:
    ids, names, u32 ext IP, u32 int IP and the ports
    (writer 0x32e328, reader 0x32e468).
  - Every guest then connects to every listed peer (0x32a1b8)
    **[client]**.
- **How the host and guests fill in addresses.**
  - The host accepts any inbound connection and records the observed source
    as the newcomer's ext address.
  - A guest accepts an inbound connection only if its source IP equals a
    known record's ext IP (port not checked), or matches a record's int IP
    and int port **[client 0x32c2c0]**.
- **Same-network check.** None that compares a peer's address with the
  client's own **[client]**.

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
  sign in twice.
  A waiting game's `players` counts the host and joiners recorded by 0x5F; a
  started game's counts the signed-in players still attached to it.
  `max_players` is 4 (upstream `GameSession::m_members`).
- **Settings** (`arms.Codec.Stats`), from a public game's
  `difficulty,mode,kills,mission,save|name` (0x54). Upstream names the five
  numbers; what each value means in game is not known, so they are raw:

  | Field | Value | Label |
  | --- | --- | --- |
  | `game_type` | `mode <n>`, the second number | [upstream: `m_gameMode`] |
  | `map` | `mission <n>`, the fourth number | [upstream: `m_mission`] |
  | `difficulty` | the first number | [upstream: `m_difficulty`] |
  | `arena_kill_count` | the third number | [upstream: `m_arenaKillCount`, commit `aa3c804`] |
  | `network_save` | the fifth number | [upstream: `m_networkSave`] |

  A private game (0x56) sends no settings, and game info whose numbers do not
  parse gives none: `game_type` and `map` are then `null`.
- **Names.** The game name after `|`, room names and network characters'
  names and metadata never appear [test].

## Relay assessment

**Status: peer-hosted, forced relay by default.** Internet play through home
NAT and carrier-grade NAT works in Sol's loopback tests. It has not yet been
confirmed on a console.

### Why a relay

- **The ports players had to open.** Players had to open UDP 4000-4004
  because the host connects directly to each guest's 0x65 endpoint.
  Upstream gave out real endpoints.
- **A filtering NAT blocks it.** Behind a NAT that filters inbound packets,
  the host's connection fails after 15 s, and the guest's seek times out with
  code -7 **[client]**.

### What the relay does

- **Endpoints handed out.** Every endpoint field the server sends names relay
  endpoints, LAN fields included: 0x55, 0x57, 0x65, and the create and
  discovery results. A client therefore never learns a usable LAN or real
  address for a peer.
- **Own address.** 0x3E and 0x40 name the client's own relay endpoint.
  Nothing compares them with peers **[client]**, so the copy a client might
  pass on also points at the relay.
- **Discovery through the host's port.** The joiner's discovery datagram goes
  to the host's relay port. That opens the joiner's NAT to the host's relayed
  connection, which is the direction this game connects in **[test]**.
- **Mesh without rewriting.** The host records each newcomer at the address
  it connects from, which is the newcomer's relay port. So KNOWNPEERS and
  WELCOME already name relay ports, and the mesh works without rewriting
  UdpLibrary packets. Whether those packets are encrypted was not checked.
- **Coverage.** [TestForcedRelayJoin](../../../tests/games/arms/arms_test.go)
  covers the create, list, look-up, discovery, introduction and
  host-connects-out flow over simulated port-restricted NATs. The shared
  relay engine's NAT matrix is in the [Norrath tests](../norrath/network.md#what-the-tests-show-test).

### Adaptive

Not declared. 0x5F (join succeeded) could become a success signal and
timeouts a failure signal, but neither is confirmed on a client.
`SOL_ARMS_RELAY_MODE=adaptive` is refused.

### Limits and risks

- **Inbound matching by IP.** A guest matches an inbound connection to a
  pending record by IP alone. Through the relay every record has the relay
  IP, so with several peers pending, a guest could attach a connection to the
  wrong record. The int IP and port check is exact, and the int fields name
  the same relay endpoint. Whether the client tries the int match before an
  IP-only ext match is a **[candidate]**.
- **Same limits as Norrath.** Players sharing one carrier-grade address
  behind NATs that map each destination to a new port can be ambiguous to the
  relay; see the [Norrath limits](../norrath/network.md#limits).

## Still to test

1. A relayed game of three or four players on PCSX2 or retail consoles: WELCOME
   and KNOWNPEERS through the relay, guests connecting to each other.
2. Whether a guest with several pending peers attaches relayed connections to
   the right records (see [limits](#limits-and-risks)).
3. The wire order the client expects in 0x55 and 0x57 (break at 0x329440 and
   0x329880).
4. Whether 0x5F follows WELCOME with three or more players (it follows the
   connection with two **[run]**).
5. Private messages, and a network character saved by the host for a guest
   and then loaded. Accounts, login, friends, rooms and saves work **[run]**.
6. Whether UdpLibrary encrypts or checksums its packets (only relevant if a
   future rewrite is needed).
7. What the values of the game info's five numbers mean in game (difficulty
   names, modes, missions), so the [stats](#stats) can show the names players
   see instead of `mode 1` and `mission 3`.

# Ports

Sol keeps its listeners in one block so it can share a host with the
operator's other revival servers. Configuration rejects overlaps inside Sol;
this page keeps it clear of everything else.

## Layout

| Range | Protocol | Use |
| --- | --- | --- |
| 40800-40899 | TCP | gateway ports, 8 per title, fixed by the discs |
| 22000-22099 | TCP and UDP | per-title lobby (TCP) and discovery (UDP), 10 per title |
| 22100-22999 | UDP | per-title relay pools, 100 per title (slots 0-8) |
| 18090 | TCP, loopback | health and stats listener (`GET /healthz`, `GET /api/v1/stats`) |
| 55442 | TCP, loopback | bundled PostgreSQL (Compose `postgres` profile) |

Each title has a slot `n`:

| Slot | Title | Gateway TCP | Lobby TCP | Discovery UDP | Relay pool UDP |
| --- | --- | --- | --- | --- | --- |
| 0 | `norrath` | 40800-40807 | 22000 | 22001 | 22100-22199 |
| 1 | `arms` | 40810-40817 | 22010 | 22011 | 22200-22299 |

- **Gateway ports.** The discs dial these; read from upstream
  `LobbyServer::Start`, which opens eight per title. Moving them
  (`SOL_<SLUG>_GATEWAY_PORT`, the first of eight) only helps tests or a
  router that translates ports.
- **Lobby and discovery ports.** These are sent to the client in replies, so
  they can move freely (`SOL_<SLUG>_LOBBY_PORT`, `_DISCOVERY_PORT`).
  Upstream's defaults were 40900 and 40910 for the lobbies and one shared
  discovery port, 10101. Sol gives each title its own discovery port next to
  its lobby.
- **Relay pools.** Set with `SOL_<SLUG>_RELAY_FIRST_PORT` and `_LAST_PORT`.
  Only the pools of titles whose relay runs are bound.

## The ephemeral range

Linux hands out client source ports from `net.ipv4.ip_local_port_range`
(32768-60999 by default). Any program's outgoing socket can hold one of those
ports at the moment Sol starts, and Sol then fails to bind it. So the lobby,
discovery and relay ports sit in 22000-22999, below that range. The first
local run hit this: a remote-desktop client held a port in the old relay pool
at 41000.

The gateway ports are fixed by the discs and fall inside the range. On a
shared host, reserve them so the kernel never assigns them to client sockets:

```sh
echo 'net.ipv4.ip_local_reserved_ports = 40800-40817' | sudo tee /etc/sysctl.d/90-sol.conf
sudo sysctl --system
```

Clients do not need any port open. Their own game ports (UDP 3000 for
Champions of Norrath, 4000-4004 for Return to Arms) only ever talk outward to
the relay.

## Other services on the same host

The operator's other services, at their defaults:

- Tubisoft: TCP/UDP 30000-30099, UDP 32000-32599, TCP 18080 and 8081,
  PostgreSQL 55440.
- Quetzal: UDP ports between 30060 and 30927, PostgreSQL 55441.
- AngelWare: 3074, 3075, 2273-2274, relay 20000-20199.
- Rei Nation: 3658-3659, 9999, 18040-18073, relay 20000-20255.
- Frankie Dettori: 31200.
- The shared PostgreSQL server (revival-infra), when a service uses it
  instead of its bundled database: 55430, loopback
  ([external PostgreSQL](deployment.md#using-an-external-postgresql)).

None overlap Sol's blocks. Tubisoft also keeps its pools below 32768 for the
same reason.

## Telling Sol's traffic apart

| Traffic | Where | How to recognize it |
| --- | --- | --- |
| Gateway and lobby | TCP | each frame starts with a u32 big-endian length (counting itself; at most 2,048 from clients), then a little-endian u16 message ID, u32 track and u32 version 2 (Norrath) or 6 (Return to Arms) |
| Discovery | UDP discovery port or a relay port | exactly 36 bytes: u32 0x20 little-endian and 32 encrypted bytes |
| Relayed gameplay | UDP relay pools | the games' own peer protocols, opaque to Sol (Norrath: game packets of up to 512 bytes and lobby packets; Return to Arms: UdpLibrary); route by port |

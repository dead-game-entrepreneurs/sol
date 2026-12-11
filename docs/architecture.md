# Architecture

Sol revives the SOE realm lobby server that Champions of Norrath and
Champions: Return to Arms used for online play. It is a Go port of
[Champions Reborn Server](https://github.com/HikikoMarmy/Champions-Reborn-Server)
([what was ported](upstream.md)). It is laid out like the operator's other
revival servers (Tubisoft, Quetzal, AngelWare, Rei Nation): one process runs
every title, and each title composes shared services and supplies small
codecs.

## Process

`cmd/sol` loads the configuration (`internal/app`, `SOL_*` variables), opens
PostgreSQL (`internal/storage`, migrations applied at startup) and runs
`internal/server`. For each enabled title the server:

1. builds the title's `title.Services` from its `title.Definition`;
2. creates one `service.Runtime` and assembles the services into it
   (`title.Assemble`);
3. resolves the relay mode and, unless it is `direct`, binds the relay pool
   and attaches the relay to the games service;
4. binds the eight gateway ports, the lobby port and the discovery port.

It binds everything before serving anything. A listener on loopback answers
`GET /healthz` for the container healthcheck and `GET /api/v1/stats`, the
public stats document ([stats API](stats-api.md)), built from each title's
login, rooms and games under its `Runtime.Mu`. Stats answer only loopback
clients, even when `SOL_HTTP_BIND` is wider.

## Runtimes and locking

- **One runtime per title.** A runtime is one title's services, sessions and
  state, guarded by one lock, `Runtime.Mu`.
- **When the lock is held.** Handlers run with the lock held. So do the
  discovery listener and the relay's receive loops while they touch state,
  and close hooks.
- **When it is released.** Only around storage calls (`Session.Storage`,
  `Session.Unlocked`) and around socket writes. State read before a storage
  call may change while it runs, so handlers re-check what they depend on
  (for example `Session.Closed`) after one.
- **Bounded output.** Each connection has a bounded outbox, so a handler
  never blocks on a slow client. A client that stops reading is disconnected
  past 256 KiB of backlog.

## Services

See the [service reference](services/README.md). Services depend on each
other through small consumer-side interfaces (for example, the games service
sees the relay as `games.Relay`), and are built in this order: gateway,
login, social, rooms, games, characters.

**A shared service never checks a title's slug.** Title differences are
options (`login.Options.Anonymous`, `games.Options.OwnPublicAddress`) or
codec hooks (`games.Codec`, `relay.Codec`, `relay.PacketRewriter`).

## Titles

| Title | Slug | Package | Notes |
| --- | --- | --- | --- |
| Champions of Norrath (PS2) | `norrath` | `internal/games/norrath` | [network](games/norrath/network.md) |
| Champions: Return to Arms (PS2) | `arms` | `internal/games/arms` | [network](games/arms/network.md) |

`con` would have been the natural slug for Champions of Norrath, but it is a
reserved file name on Windows and Go refuses it as a package path.

## Storage

- **Accounts are shared** by every title: one account signs in to both.
- **Characters are per title.** `storage.Store` is `Accounts`, `Social` and
  `Characters`.
- **Implementations.**
  - `storage.Postgres` is production. Its embedded migrations live in
    `internal/storage/migrations`, are numbered without gaps and run under an
    advisory lock.
  - `storage.Memory` has the same rules and serves tests.

## Adding a title

1. Identify the disc (title, region, serial) and confirm it speaks this
   protocol. Trace its sign-in, game and peer paths in Ghidra or the PCSX2
   debugger, and write `docs/games/<slug>/network.md` with every claim
   labelled.
2. Add `internal/games/<slug>` with `Info` and default ports. Take the next
   slot in [ports](ports.md). Also add `Definition()` and the codecs
   (`games.Codec` and a relay codec). If the client compares peers' addresses
   with its own, set `OwnPublicAddress`. If its datagrams name peers, add a
   `relay.PacketRewriter`.
3. Register it in `cmd/sol` (`definitions()`).
4. Write the relay assessment in its notes: topology, which endpoints the
   client consumes, which it puts in datagrams, and NAT tests with
   `tests/support/nattest`. Peer-hosted titles default to forced relay.
5. Add its settings to `compose.yaml` and `.env.example`, its rows to the
   README tables and the [composition table](services/README.md), its
   `Definition()` to `tests/title/connectivity_test.go`, and its gateway port
   to the Compose check in `.github/workflows/ci.yml`.

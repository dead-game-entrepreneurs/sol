# Logging

Sol writes structured JSON logs (`log/slog`) to stdout. The default level is
meant to stay on in production and still be enough to investigate a player's
report: who connected, from where, what they did and why it ended.

`SOL_LOG_LEVEL` selects `debug`, `info` (default), `warn` or `error`.

Logs contain client IP addresses and account names on purpose. Treat them
like the database: keep them private. Never logged at any level:

- passwords and session IDs;
- e-mail addresses and dates of birth;
- chat and instant-message text;
- character data.

## Levels

| Level | Use it for |
| --- | --- |
| `error` | A service failed or stopped: a listener died, the database was unreachable, a storage call failed |
| `warn` | Something an operator should look at: a client dropped for not reading its replies, throttled authentication, refused connections (at most once per IP per minute), relay capacity exhausted, `direct` mode at startup |
| `info` | One line per meaningful event (below), never one per packet |
| `debug` | Packet flows: every frame header, ignored game data, room messages without text, discovery datagrams that matched nothing, every relay drop with its `reason`, held and flushed packets, learned paths, rewritten packets, stats requests (`GET /api/v1/stats`) |

Events at `info`:

- **Startup:** each title with its services and ports, its `connectivity`
  line (mode, relay address and pool), and each listener.
- **Connections:** opened (`conn`, `ip`, `port`, `listener`, `local_port`)
  and closed (`reason`, `duration_ms`).
- **Gateway:** lobby address sent.
- **Login:** accepted or rejected (`reason`), accounts created or refused,
  users leaving (`reason`).
- **Social:** friends and ignores changed, messages sent (`to`, never the
  text).
- **Rooms:** joined, left, created, refused, closed.
- **Games:** created, refused, open, joiner introduced, joined, left,
  removed, join refused, discovery refused (`address-mismatch`).
- **Characters:** created, saved, loaded, deleted, refused (`reason`).
- **Relay:** leases opened, confirmed (`observed`), detached and released
  (`reason`, `packets`, `dropped`).

## Fields

| Key | Meaning |
| --- | --- |
| `game` | title slug, on every runtime line |
| `game_id`, `name` | a game's number and name |
| `conn` | short ID of a TCP connection; every line from that session carries it |
| `ip`, `port` | client address (other ports get their own keys: `local_port`, `lobby_port`, `relay_port`, `to_port`, `from_port`) |
| `user` | the account name the client logged in with, attached at login |
| `handle`, `friend`, `player`, `to`, `owner` | chat handles in social, game and character events |
| `observed`, `from`, `via` | a UDP source endpoint and whether it reached the discovery port or a relay port |
| `listener` | `gateway` or `lobby` |
| `type` | message ID, as `0x..` |
| `reason` | why something was refused, released or closed |
| `duration_ms` | how long a connection lasted |
| `err` | an error value |

The message (`msg`) is a short event name in lower case, such as
`login accepted`; details go in fields. Services log through the session's
logger (`Session.Log`), which already carries `game`, `conn`, `ip` and `port`
(and `user` after login), or through the runtime's logger for events without
a session.

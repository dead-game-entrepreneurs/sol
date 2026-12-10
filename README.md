<p align="center"><img src="docs/images/sol.jpg" alt="Sol" width="480"></p>

# Sol

A revival of Sony Online Entertainment's realm lobby server, so unmodified
copies of the Champions games can sign in and play online again. The name is
SOE's initials with a letter changed, and what players behind closed ports
used to be.

Sol is a Go port of [Champions Reborn Server](https://github.com/HikikoMarmy/Champions-Reborn-Server).
It adds a relay, so players behind home routers or carrier-grade NAT can host
and join without opening ports.

One server runs both games. Players create one account and use it in both.
Each game gets the online features it shipped with:

- sign-in and accounts;
- friends, presence, instant messages and ignore lists;
- lobby chat rooms;
- public and private games and the game list;
- Return to Arms' network characters.

## How it works

The original server was one process with a gateway, a lobby and a UDP
discovery server. Sol keeps that shape as services: the gateway, login,
social, rooms, games, discovery, characters and a peer relay. Each game
composes the services it uses and supplies small codecs for its own message
layouts, so adding another game that spoke this protocol means writing those
codecs, not a new server.

- [Architecture](docs/architecture.md): runtimes, services, adding a game
- [Service reference](docs/services/README.md): what each service does, the wire format
- [Relay](docs/services/relay.md): how players behind NAT are connected
- [Ports and packet identification](docs/ports.md)
- [Logging](docs/logging.md)
- [What was ported from upstream](docs/upstream.md), and what
  [still needs a retail or PCSX2 test](docs/retail-tests.md)
- Per-game protocol notes and relay assessments: `docs/games/<slug>/`

## Supported games

| Game | Platform | Slug | Disc examined |
| --- | --- | --- | --- |
| Champions of Norrath | PS2 | `norrath` | SLUS-20565 (USA) |
| Champions: Return to Arms | PS2 | `arms` | SLUS-20973 (USA, v2.00) |

Both games are enabled by default. Set `SOL_GAMES` to a comma-separated list
of slugs to run fewer.

## Running a server

Requires Docker with Compose on a Linux host.

```sh
cp .env.example .env
chmod 600 .env
# Set SOL_ADVERTISE_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
curl --noproxy '*' 'http://127.0.0.1:18090/healthz'
```

Compose starts PostgreSQL and the game service. The game service uses host
networking so it sees players' real addresses. On a host with several IPv4
addresses, set `SOL_BIND_IP` to the one Sol should use. To use an existing
PostgreSQL server instead of the bundled one, set `COMPOSE_PROFILES=` and
`SOL_DATABASE_URL` ([external PostgreSQL](docs/deployment.md#using-an-external-postgresql)).
[Deployment](docs/deployment.md) covers configuration, backups, upgrades and
the automatic deployment of `main`.

### DNS

Point this name at the server:

| Name | Why |
| --- | --- |
| `con.soegames.net` | both discs connect to it for the gateway |

Everything else (lobby, discovery and relay addresses) is handed to the game
by the server. Platform services the consoles check first, such as the PS2's
DNAS, are not part of this repository; use your existing setup for those.

### Ports to open

For each enabled game, open its ports on the server (defaults; see
[docs/ports.md](docs/ports.md) for the layout and overrides):

| Game | TCP | UDP |
| --- | --- | --- |
| `norrath` | 40800-40807 (gateway), 22000 (lobby) | 22001 (discovery), relay 22100-22199 |
| `arms` | 40810-40817 (gateway), 22010 (lobby) | 22011 (discovery), relay 22200-22299 |

The health and stats listener (`/healthz`, [`/api/v1/stats`](docs/stats-api.md))
and PostgreSQL stay on loopback. **Players open nothing.**

### Relay

Both games are player-hosted: one player's console hosts the game, and up to
four players talk to each other directly. Upstream required every player to
accept inbound UDP (port 3000 for Norrath, 4000-4004 for Return to Arms).

Sol routes every player's gameplay through the server's relay by default
instead, so players behind NAT or CGNAT can host and join.

- `SOL_<SLUG>_RELAY_MODE=direct` turns the relay off, logs a warning, and is
  meant only for LAN testing.
- `adaptive` is refused, because neither game reports whether a direct
  connection worked.
- `SOL_RELAY_ADVERTISE_IP` and `SOL_RELAY_BIND_IP` default to the server's
  addresses.
- `SOL_<SLUG>_RELAY_FIRST_PORT` and `_LAST_PORT` move a pool.

See the [relay service](docs/services/relay.md) and the relay assessments for
[Norrath](docs/games/norrath/network.md#relay-assessment) and
[Return to Arms](docs/games/arms/network.md#relay-assessment).

## Accounts, data and logs

Accounts, friends, ignore lists and network characters live in PostgreSQL
(the `sol-postgres` volume, or Sol's database on an external server).

- **Passwords** are stored as salted scrypt hashes.
- **Account creation fields.** Return to Arms also asks for an e-mail address
  and a date of birth at account creation; Sol does not store them.
- **Password reuse.** The games protect passwords only with a key built into
  every disc, so players should use a password unique to the game.
- **Backups.** Back up with `pg_dump`; a deployed host keeps fourteen daily
  dumps ([details](docs/deployment.md#backup-and-restore)).

Logs contain client IP addresses and account names, so keep them as private
as the database. Passwords, session IDs and message text are never logged.
`SOL_LOG_LEVEL=debug` adds packet flows.

## Development

`scripts/go` runs the pinned Go toolchain in Docker; no local Go install is
needed.

```sh
scripts/go fmt ./...
scripts/go vet ./...
scripts/go mod tidy -diff
scripts/go test ./...
scripts/test-postgres -race ./...   # adds the PostgreSQL-backed tests
python3 tools/publication_audit.py --git
python3 -m unittest discover -s tools -p 'test_*.py'
```

- **Race detector.** It needs cgo, which the default image lacks, so use
  `scripts/test-postgres` as above.
- **Audit.** The audit's `--git` mode checks tracked and staged files, so
  `git add` new files before running it.
- **Test logs.** `SOL_TEST_LOG=1` prints server logs during tests.

Tests use testify. Suites that test a package through its public API live in
`tests/`, with harnesses in `tests/support`:

- `titletest` runs a whole title on loopback;
- `realmtest` is a scripted client;
- `nattest` simulates home and carrier-grade NATs.

CI runs formatting, vet, the race-detector suite against PostgreSQL, the
publication audit, and a Compose start-up check. Pull requests are reviewed
by CodeRabbit (`.coderabbit.yaml`). Adding or changing a game's connectivity
requires a relay assessment, as described in
[Architecture](docs/architecture.md#adding-a-title).

No game assets, extracted code, captures, credentials or deployment secrets
are distributed.

## License

Sol is licensed under the **GNU Affero General Public License v3** ([LICENSE](LICENSE)),
as is Champions Reborn Server, which it ports. If you run a modified version
for others, offer them its source. Upstream credits and the Go modules
shipped in the image are listed in the [third-party notices](THIRD_PARTY_NOTICES.md).

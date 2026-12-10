# Deployment

Sol runs as two containers: PostgreSQL and the game service. The game service
uses host networking so it sees players' real addresses.

## First start

```sh
cp .env.example .env
chmod 600 .env
# Set SOL_ADVERTISE_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
curl --noproxy '*' http://127.0.0.1:18090/healthz
```

Then:

- **DNS.** Point `con.soegames.net` at `SOL_ADVERTISE_IP`; both discs use
  that name.
- **Firewall.** Open the ports from the README's table for each enabled
  title: the gateway and lobby TCP ports, the discovery port, and the relay
  pool UDP ports.
- **DNAS.** Platform services the consoles check first, such as DNAS, are not
  part of this repository.

## Configuration

Every setting is in [.env.example](../.env.example), with Compose passing it
through ([compose.yaml](../compose.yaml)). The essentials:

| Setting | Meaning |
| --- | --- |
| `SOL_ADVERTISE_IP` | the IPv4 address players reach; required |
| `SOL_BIND_IP` | the listeners' address; set it on a host with several addresses |
| `SOL_RELAY_ADVERTISE_IP`, `SOL_RELAY_BIND_IP` | the relay's address, by default the same as above. It must differ from players' public addresses |
| `SOL_GAMES` | `norrath`, `arms` or both (default) |
| `SOL_<SLUG>_RELAY_MODE` | unset for forced relay; `direct` only for LAN tests |
| `SOL_<SLUG>_RULES` | rules screen text |
| `SOL_LOG_LEVEL` | `info` by default ([logging](logging.md)) |
| `SOL_DATABASE_URL` | set by Compose, with the password passed separately as `PGPASSWORD` |

Configuration errors stop startup with exit code 2 and a message that names
the variable.

## Backup and restore

The database holds accounts, friends, ignores and characters (the
`sol-postgres` volume).

```sh
docker compose exec -T postgres pg_dump -U sol -d sol --format=custom > sol-$(date -u +%Y%m%dT%H%M%SZ).dump
```

Restore into a stopped game service:

```sh
docker compose stop game-service
docker compose exec -T postgres pg_restore -U sol -d sol --clean --if-exists < sol-backup.dump
docker compose start game-service
```

Keep dumps private: they contain account names and password hashes.

## Upgrades

```sh
git pull
docker compose up -d --build
```

Migrations run at startup in one transaction under an advisory lock. A
database migrated by a newer binary is refused rather than run against an
older schema; restore a dump from before the upgrade to roll back.

## Automatic deployment

None is set up. The other revival servers deploy `main` to the operator's
host from CI. Sol will follow that pattern once its repository and a
production slot are approved.

## Publication boundary

The repository is public. Never commit any of these:

- `.env` files, credentials or keys (other than the clients' public built-in
  key in `internal/protocol/realm`);
- database dumps or logs;
- packet captures;
- disc images, extracted game files or decompiler output.

Docs, tests and fixtures use only documentation addresses (192.0.2.0/24,
198.51.100.0/24, 203.0.113.0/24) and loopback.
`python3 tools/publication_audit.py --git` checks tracked and staged files
for these, and CI runs it on every push.

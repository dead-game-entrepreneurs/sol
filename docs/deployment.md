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
| `SOL_RELAY_ADVERTISE_IP`, `SOL_RELAY_BIND_IP` | the relay's address, by default the same as above. It must differ from every player's public address; a player on it cannot host or join ([limits](games/norrath/network.md#limits)) |
| `SOL_GAMES` | `norrath`, `arms` or both (default) |
| `SOL_<SLUG>_RELAY_MODE` | unset for forced relay; `direct` only for LAN tests |
| `SOL_<SLUG>_RULES` | rules screen text |
| `SOL_LOG_LEVEL` | `info` by default; production runs `debug` ([logging](logging.md)) |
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

Keep dumps private: they contain account names and password hashes. A host
set up for automatic deployment takes daily dumps with `bin/backup` (see
[host layout](#host-layout)).

## Upgrades

```sh
git pull
docker compose up -d --build
```

Migrations run at startup in one transaction under an advisory lock. A
database migrated by a newer binary is refused rather than run against an
older schema; restore a dump from before the upgrade to roll back.

## Automatic deployment

[`.github/workflows/deploy.yml`](../.github/workflows/deploy.yml) runs when
"Test and audit" succeeds on a push to `main`. In the `production` environment
(restricted to `main`) it streams `git archive` of that revision over SSH with a
key that may run only [`deploy/sol-deploy`](../deploy/sol-deploy), installed
root-owned as `/usr/local/sbin/sol-deploy`. The script:

1. accepts only `deploy <40-hex revision>`, under `shared/deployment.lock`;
2. refuses archive paths that are absolute or contain `..`, and unpacks the
   revision into `releases/<revision>`;
3. validates the Compose configuration and builds `sol-game-service:<revision>`;
4. starts PostgreSQL if it is stopped and takes a `pg_dump` into
   `backups/pre-deploy-<timestamp>-<revision>/sol.dump`, using the deployed
   release's Compose file (migrations cannot be undone by an older image);
   only a host's first deployment skips it;
5. tags the running image `:rollback`, makes the new one `:local`, and runs
   `docker compose up -d --no-build --wait`;
6. if the service is not healthy within 120 s, brings the previous release
   back up. If that also fails, it writes `shared/recovery-required` naming
   the dump, and refuses every deployment until an operator restores it and
   removes the file. On success it points `current` at the release and keeps
   the ten newest pre-deploy dumps.

A deploy that changes the image restarts the game service and disconnects
everyone in the lobby. Champions of Norrath games in progress keep playing
only until the relay's ports close, so merge when a restart is acceptable.
After changing `deploy/sol-deploy`, copy it to `/usr/local/sbin/sol-deploy`
by hand.

To restore after a failed migration, stop the game service, restore the
pre-deploy dump the failed deployment printed (not the newest daily backup,
which may postdate the migration), start it again and remove the marker:

```sh
cd ~/sol-service && exec 9>shared/deployment.lock && flock 9
bin/sol stop game-service
bin/sol exec -T postgres dropdb -U sol --if-exists sol < /dev/null
bin/sol exec -T postgres createdb -U sol sol < /dev/null
bin/sol exec -T postgres pg_restore -U sol -d sol --no-owner --exit-on-error \
  --single-transaction < backups/pre-deploy-<timestamp>-<revision>/sol.dump
bin/sol up -d --no-build --wait --wait-timeout 120 game-service
rm -f shared/recovery-required
```

with `current` and the `:local` image pointing at the release the dump belongs
to (the previous image is `sol-game-service:rollback`).

### Host layout

`~/sol-service/{releases/<revision>, current, shared/.env,
shared/compose.local.yaml, bin/sol, bin/backup, backups/}`:

- [`bin/sol`](../deploy/sol) runs `docker compose --project-name sol
  --env-file shared/.env -f current/compose.yaml -f shared/compose.local.yaml`.
  Use it instead of bare `docker compose`.
- [`bin/backup`](../deploy/sol-backup) takes a verified `pg_dump` into
  `backups/<timestamp>/sol.dump` and keeps the fourteen newest. A daily cron
  entry runs it, logging to `shared/backup.log`.
- `shared/compose.local.yaml` holds host-only Compose overrides. Production
  logs at `debug` (`SOL_LOG_LEVEL=debug`), so it raises the game service's
  log rotation to 10 files of 50 MB.

To set up a new host, as the deploy user (in the `docker` group):

1. `mkdir -m 700 -p ~/sol-service/{releases,shared,bin,backups}`.
2. Write `shared/.env` (mode 0600, as under [Configuration](#configuration))
   and `shared/compose.local.yaml`.
3. Install `deploy/sol` as `bin/sol` and `deploy/sol-backup` as `bin/backup`,
   and a cron entry such as
   `37 3 * * * <user> ~/sol-service/bin/backup >> ~/sol-service/shared/backup.log 2>&1`
   in `/etc/cron.d/sol-backup`.
4. Install `deploy/sol-deploy` as root-owned `/usr/local/sbin/sol-deploy`,
   and add the deploy key to `~/.ssh/authorized_keys` as
   `restrict,command="/usr/local/sbin/sol-deploy" ssh-ed25519 ...`.
5. Reserve the gateway ports, which the discs fix inside Linux's ephemeral
   range ([ports](ports.md#the-ephemeral-range)), and open the firewall for
   the enabled titles' ports.
6. Add the `production` environment's secrets: `SOL_DEPLOY_KEY` (the private
   key), `SOL_KNOWN_HOSTS` (the host's pinned key), `SOL_RACK_HOST` and
   `SOL_RACK_USER`.

The first push to `main` after that deploys.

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

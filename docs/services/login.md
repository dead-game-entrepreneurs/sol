# Login

Package `internal/service/login`. Index: [services](README.md).

## Role

The login service signs players in and keeps the signed-in user records that
other services look up. A user exists only after a successful login or
account creation on a lobby connection.

| Message | Behavior |
| --- | --- |
| 0x27 key exchange | Replies with the clients' default key, encrypted with itself (upstream sends the same key to everyone) |
| 0x16 login | Encrypted name and password. The title's anonymous pair (Norrath `foo`/`bar`) signs in without an account. Other credentials are checked against the shared store when `Accounts` is set. Reply 0 with an encrypted 16-character session ID, 1 for a fatal error (rate limit, account already signed in), 4 for invalid credentials |
| 0x06 create account | Name, password, e-mail, date of birth, handle. All five are required; e-mail and date of birth are not stored. Only when `CreateAccounts` is set, else reply 1. Success signs the user in |
| 0x17 logout | Ends the user (leave hooks run); the connection stays open and may sign in again |
| 0x24 keep-alive | Reply 0 |
| 0x42 rules | Reply 0 and the rules text (`SOL_<SLUG>_RULES` or the title's built-in text); empty on a gateway connection |
| 0x0F realm stats | Reply 0, signed-in users, then seven zeros (upstream's unknown counters) |
| 0x41 notice | Forced logout, sent before the server closes a user's connection (`Kick`) |

Session IDs are 16 characters from `0123456789ABCDEF`, drawn with
`crypto/rand`. Clients echo them in requests, and in their discovery datagram.

## Options

| Option | Meaning |
| --- | --- |
| `Anonymous` | Credentials that sign in without an account |
| `Accounts` | Verify other credentials against `storage.Accounts` |
| `CreateAccounts` | Allow 0x06 |
| `Rules` | Rules text (set by the server from configuration) |

## Collaborators

- **Provides.** `User`, `BySessionID`, `ByHandle`, `All`, `Count`, `Kick`;
  the `OnLogin` hooks (run before the reply; they may use `Session.Storage`);
  and the `OnLeave` hooks (logout or disconnect).
- **Needs.** `storage.Accounts`, and the access policy (per-IP authentication
  rate limit, two concurrent password hashes).

## Differences from upstream

- Upstream accepted any lobby connection as a "user" before login. Sol
  requires a login for every game, social, room and character operation.
- Upstream refused every Champions of Norrath login except `foo`/`bar`. Sol
  also accepts shared accounts there, so one account works in both titles.
- Names and handles are unique regardless of case. Upstream compared names
  exactly and did not make handles unique.
- E-mail and date of birth are not stored. Passwords are scrypt hashes;
  upstream used PBKDF2-SHA256.

## Logging

At info:

- `login accepted` (`anonymous` or `handle`), `login rejected` (`reason`);
- `account created`, `account refused` (`reason`);
- `user left` (`reason`), `user disconnected`.

Throttling is logged at warn. Passwords, session IDs and e-mail addresses are
never logged.

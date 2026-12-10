# What was ported

Sol ports [Champions Reborn Server](https://github.com/HikikoMarmy/Champions-Reborn-Server)
(C++, AGPLv3) as of commit `aa3c804` ("Unknown game variable is arena kill
counter"). This page maps upstream's features to Sol. It also lists what was
left out and what Sol does differently on purpose.

## Ported

| Upstream | Sol |
| --- | --- |
| `LobbyServer`: gateway listeners 40800-40807 and 40810-40817, lobby listeners, framing, 30 s idle limit | `internal/server`, `internal/service` (sessions, outbox), `internal/protocol/realm` (`ReadFrame`, `Frame`) |
| `ByteBuffer` string and number encodings; `RealmCrypt` (AES-256-ECB, default key) | `internal/protocol/realm` |
| `DiscoveryServer` | `internal/service/discovery`, `games.Service.Discover` |
| `RequestGetServerAddress` (0x43) | [gateway](services/gateway.md) |
| `RequestGetEncryptionKey` (0x27), `RequestLogin` (0x16), `RequestCreateAccount` (0x06), `RequestLogout` (0x17), `RequestTouchSession` (0x24), `RequestGetRules` (0x42), `RequestGetRealmStats` (0x0F), `NotifyForcedLogout` (0x41) | [login](services/login.md) |
| `RequestAddFriend`, `RequestAddIgnore`, `RequestRemoveFriend`, `RequestRemoveIgnore` (0x01, 0x02, 0x1C, 0x1D), `RequestSendInstantMessage` (0x21), `RequestGetSocialListInitial` and `RequestGetSocialListUpdate` (0x61, 0x62), `NotifyFriendStatus` (0x2F), `NotifyInstantMessage` (0x30) | [social](services/social.md) |
| `ChatRoomManager`; `RequestGetPublicRooms` (0x0E), `RequestEnterRoom` (0x0C), `RequestCreatePrivateRoom` (0x09), `RequestGetRoom` (0x11), `RequestLeaveRoom` (0x15), `RequestSendRoomMessage` (0x22), `NotifyRoomMessage` (0x3D) | [rooms](services/rooms.md) |
| `GameSessionManager`, `GameSession`; create, list, look up, join, cancel and start for both titles (0x05, 0x08, 0x0A, 0x0D, 0x18, 0x23, 0x25, 0x44, 0x54-0x57, 0x5F, 0x60, 0x66); `NotifyGameDiscovered` (0x3E), `NotifyClientDiscovered` (0x40), `NotifyClientRequestConnect` (0x3F, 0x65) | [games](services/games.md), `internal/games/norrath`, `internal/games/arms` |
| `CharacterSaveManager`, `CharacterSlotData`, `RLEZ`; character messages 0x58, 0x5A-0x5E | [characters](services/characters.md) |
| `Database` (SQLite): accounts, characters, friends, ignores | `internal/storage` (PostgreSQL and memory) |
| `config.ini` | `SOL_*` variables ([deployment](deployment.md)) |

## Not ported

- **Superseded files.** Several upstream source files are not in its Visual
  Studio project (`Notify_4C`, `Notify_65`, `NotifyClientReqConnect`,
  `NotifyReserveUserSlot_RTA`, `Request_5F`, `Request_61`,
  `RequestGetFriendList`). They use an older interface, and newer handlers
  replace them.
- **`RealmCharacter` field decoder.** It decodes the character blob's fields
  (name, class, stats, items). No message uses it, so Sol stores blobs as
  received.
- **The `RealmSession` table.** Upstream creates it and never uses it.
- **Upstream's console log format and packet dumps.** Sol logs JSON and, at
  debug, frame headers ([logging](logging.md)).

## Added

- **Relay.** A UDP relay, the default for both titles, so no player needs to
  open ports ([relay](services/relay.md)). `direct` mode keeps upstream's
  behavior for LAN testing.
- **Shared accounts.** One account works in both titles: Champions of
  Norrath accepts shared accounts besides its anonymous `foo`/`bar`.
- **Limits.** Connection limits and authentication throttling per address,
  a bounded send backlog, and caps on lists, characters and blob sizes.

## Different on purpose

- **Login first.** Every game, social, room and character operation requires
  a signed-in user. Upstream treated any lobby connection as a user.
- **Fewer account fields.** E-mail and date of birth are required at account
  creation but not stored.
- **Passwords and uniqueness.** Passwords are scrypt hashes; upstream used
  PBKDF2-SHA256. Names and chat handles are unique regardless of case.
- **Presence.** Presence goes to the players who list the user as a friend.
  Upstream sent it to the players in the user's own list.
- **Rooms.** Entering a public room leaves the previous one.
- **Saving characters for others.** This requires the two players to be in
  the same game; upstream accepted any session ID. Accounts are capped at 12
  characters per title.
- **Game data and player counts.**
  - Game data is accepted only from the host. Its LAN address is read up to
    the first NUL; upstream kept the padding, which broke the
    same-network address in Norrath's game list.
  - A Norrath joiner that leaves no longer decrements the player count;
    upstream could remove a game its host was still in.
- **Return to Arms attributes.** These are parsed into the game; upstream
  stored zeros.
- **Discovery port.** Each title has its own (upstream shared 10101).
- **Game list before login (Return to Arms).** Sol answers 0x55 from a
  connection that has not signed in with an empty list; upstream closed the
  connection, which the client's login-screen traffic triggers
  ([notes](games/arms/network.md#local-run-2026-12-10)).
- **Statistics.** Realm statistics count signed-in users of the title.
  Upstream counted every connection of both titles.

Upstream's placeholder values are kept where their meaning is unknown:

- `Kelethin` and `OwnerName` in Norrath's 0x0D result;
- `Test` in Return to Arms' 0x57 result;
- `String_2` in the social list;
- `UNKNOWN`, 88 and 99 in the room list;
- the single zero in Return to Arms' fourth list.

Each one is listed under the titles' [retail and PCSX2 tests](retail-tests.md).

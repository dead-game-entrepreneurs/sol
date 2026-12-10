# Games

Package `internal/service/games`. Index: [services](README.md).

## Role

The games service handles game sessions: creating public and private games,
the game list, look-up by name, joining, leaving, starting and game data. It
also runs the discovery handshake that learns each player's NAT mapping and
introduces joiners to the host. When a relay runs, it hands out relay
endpoints instead of real ones.

| Step | Behavior |
| --- | --- |
| Create (title IDs) | Name required (at most 64 characters, unique among listed games; reply 38 when taken). The host becomes the first member. The result names the discovery endpoint (below) |
| List | Public games that are open and have a host: the host's endpoints as the viewer sees them, and the listing data (rewritten by the relay codec) |
| Look up | By name. Reply 2 when unknown, 1 when full or hostless. The player is attached to the game |
| Join (discovery request) | By ID. Attaches the player and replies with the discovery endpoint. Norrath refuses a full or unopened game with 2 |
| Discovery datagram | Matches the session ID to a signed-in user from the same IP address. The host's first one opens the game and sends 0x3E (its own address). A joiner's gets 0x40 (its own address), and the host gets the title's introduction (Norrath 0x3F, Return to Arms 0x65) |
| Join success (Return to Arms 0x5F) | Adds the joiner as a member if the game is open with room |
| Leave | Drops the player; a game left without its host is removed. Return to Arms also leaves the private room |
| Start (0x23) | Removes the game from the list and closes its chat room; players keep playing |
| Game data (0x44) | From the host, at least 256 bytes: replaces the listing data and reads `current / max :description`. Norrath's LAN address at offset 220 is kept for direct mode |

A host that disconnects removes its game, as upstream did.

## Endpoints and the relay

- **Without a relay** (`direct`), players see what upstream gave them:
  - the host's and joiners' observed endpoints;
  - their reported LAN endpoints;
  - for Norrath's list, the host's LAN address when the viewer shares its
    public address.
- **With a relay**, the following name the player's relay endpoint:
  - every endpoint in a list, look-up or introduction (LAN fields included);
  - the discovery endpoint in create and join results. A host is told its
    own relay port and a joiner the host's relay port (see
    [the relay](relay.md#discovery-through-the-relay)).
- **Own address.** The own-address notices name the relay endpoint, unless
  the title sets `OwnPublicAddress` (Norrath), in which case they name the
  player's public endpoint.

## Options

| Option | Meaning |
| --- | --- |
| `Codec` | The title's request and result layouts (`DecodeCreate`, `DecodeJoin`, `EncodeGetGame`, `EncodeMatch`, `RequestConnect`, `Form`), and `Stats`, a game's public settings for the [stats document](../stats-api.md) (the title's "Stats" notes) |
| `IDs` | The title's message IDs; `Acknowledge` lists IDs answered with an empty success |
| `JoinReplies` | Reply codes for the join request, and whether a full game is refused |
| `CancelLeavesRoom` | Leaving a game also leaves the private room |
| `MatchNeedsLogin` | Listing games before login returns an empty list (Return to Arms). Upstream closed the connection, but the client asks about 9 s after connecting even on the login screen ([notes](../games/arms/network.md#local-run-2026-12-10)) |
| `OwnPublicAddress` | See above |

## Collaborators

- **Needs.**
  - login (`User`, `BySessionID`, `OnLeave`);
  - rooms (`LeavePrivate`, `ClosePrivate`);
  - the relay (`Reserve`, `Endpoint`, `Observe`, `Release`, `Detach`,
    `GameData`).
- **Provides.**
  - `Discover`, for the discovery listener and the relay;
  - `SameParty`, for characters;
  - `Lobbies` and `Occupies`, for the stats document: waiting games, and
    started games while a member is signed in.

## Differences from upstream

- A Norrath joiner that leaves no longer decrements the host's player count.
  Upstream did, and could remove a game its host was still in.
- Game data is accepted only from the host. Its LAN address is read up to the
  first NUL.
- Return to Arms game attributes are parsed into the game. Upstream parsed
  them into a local copy and stored zeros.

## Logging

At info:

- `game created`, `game refused` (`reason`), `game open`,
  `game lookup failed`;
- `join started`, `join refused`, `joiner introduced`, `game joined`,
  `game left`, `game removed` (`reason`);
- `discovery refused` (`address-mismatch`).

`game_id` is the game number; `game` is the title slug.

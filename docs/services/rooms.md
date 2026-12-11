# Rooms

Package `internal/service/rooms`. Index: [services](README.md).

## Role

Lobby chat:

- **Public rooms.** A fixed set per title (`Sol`, `Adventurous`,
  `Courageous`, `Champion`, `Legendary`, `Epic`).
- **Private rooms.** Created by game hosts for their party.

A user is in at most one public and one private room.

| Message | Behavior |
| --- | --- |
| 0x0E public rooms | Four parallel lists: names, then three unknown lists upstream fills with `UNKNOWN`, 88 and 99 for each room (kept) |
| 0x0C enter | Joins a room by name and leaves the previous room of that kind. The result has the name, banner, member handles and an empty moderator list. Entering a private room announces "User 'handle' has joined the room." from the server |
| 0x09 create private room | Creates a room and joins it. Upstream replies 0 even when the name is taken; so does Sol |
| 0x11 get room | An empty name returns the private room, any other name the public room (upstream's rule) |
| 0x15 leave | Reply 0, or 1 when not a member |
| 0x22 message | Members only. Sent as notice 0x3D (room, handle, text) to members who do not ignore the sender |

## Collaborators

- **Provides to games.** `LeavePrivate` (Return to Arms' cancel) and
  `ClosePrivate` (a game that starts closes the room named after it).
- **Provides to stats.** `Lobbies` (every room, with an opaque ID and its
  member count) and `Occupies`.
- **Needs.** The social service's `Ignores`.

## Differences from upstream

- Entering a public room leaves the previous one; upstream kept the user
  listed in both.
- Private room names are limited to 64 characters.

## Logging

At info: `room joined`, `room left`, `room created`, `room refused`,
`room closed`. Room messages are logged at debug without their text.

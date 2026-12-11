# Services

Sol splits the SOE realm lobby server into services under
`internal/service/<name>`. Each service owns some message IDs, keeps its own
state under `Runtime.Mu`, and exposes a small Go API to the services that
depend on it. A title composes the services it uses in
`internal/games/<slug>` and supplies their codecs and options
([architecture](../architecture.md)).

| Service | Package | Owns | Page |
| --- | --- | --- | --- |
| Gateway | `gateway` | 0x43, the lobby address | [gateway.md](gateway.md) |
| Login | `login` | 0x06, 0x0F, 0x16, 0x17, 0x24, 0x27, 0x42, notice 0x41; signed-in users | [login.md](login.md) |
| Social | `social` | 0x01, 0x02, 0x1C, 0x1D, 0x21, 0x61, 0x62, notices 0x2F, 0x30 | [social.md](social.md) |
| Rooms | `rooms` | 0x09, 0x0C, 0x0E, 0x11, 0x15, 0x22, notice 0x3D | [rooms.md](rooms.md) |
| Games | `games` | create, list, look-up, join, leave and join-success IDs chosen by the title; 0x23, 0x44; notices 0x3E, 0x40 and the title's introduction | [games.md](games.md) |
| Discovery | `discovery` | the UDP discovery port | [discovery.md](discovery.md) |
| Relay | `relay` | the UDP relay pool | [relay.md](relay.md) |
| Characters | `characters` | 0x58, 0x5A to 0x5E | [characters.md](characters.md) |
| Stats | `stats` | `GET /api/v1/stats` on the loopback HTTP listener: counts and settings from login, rooms and games (codec hook `games.Codec.Stats`) | [stats API](../stats-api.md) |

## Composition

| Title | Gateway | Login | Social | Rooms | Games | Characters | Connectivity |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `norrath` | NUL-terminated address | anonymous `foo`/`bar`, accounts accepted, no creation | yes | yes | Norrath codec, own public address | no | relay, Norrath codec (start-packet rewrite, game-data address) |
| `arms` | counted address | accounts, creation | yes | yes | Return to Arms codec, join success, cancel leaves room | yes | relay, Return to Arms codec |

Services are built in this order (`title.Assemble`): gateway, login, social,
rooms, games, characters. Close hooks run in the same order, and login runs
its leave hooks (social, rooms, games) when a signed-in user disconnects.

## Wire format

Read from upstream (`LobbyServer::ReadSocket`, `ByteBuffer`, `RealmCrypt`)
and implemented in `internal/protocol/realm`:

- **TCP frames.**
  - A u32 big-endian length that counts itself, at most 2,048 bytes from the
    client.
  - Then a little-endian body.
  - Requests start with u16 message ID, u32 track ID and u32 version (2 from
    Champions of Norrath, 6 from Return to Arms).
  - Results echo the ID and track, then a u32 reply code.
  - Notices carry the ID and a zero track.
- **Strings.**

  | Kind | Encoding |
  | --- | --- |
  | UTF-8 | a u32 byte count, then the bytes |
  | terminated | the bytes, then a NUL |
  | UTF-16 | a u32 count of UTF-16LE units, then the units |
  | encrypted UTF-16 | a u32 block length in 2-byte words (counting the next field), a u32 plaintext byte length, then AES-256-ECB ciphertext zero-padded to 16 bytes |
- **Key.** The AES key is the clients' built-in default key; the key exchange
  (0x27) tells the client to keep using it.
- **Discovery datagram.** UDP: u32 0x20, then the 16-character session ID as
  UTF-16, encrypted (32 bytes).
- **RLEZ.** The compression of Return to Arms character blobs: a zero byte is
  followed by a count of extra zeros.

Unknown message IDs are logged (`unhandled message`) and ignored, as upstream
did. A request too short for the fields a handler reads closes the
connection.

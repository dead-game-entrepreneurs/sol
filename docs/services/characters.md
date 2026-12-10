# Characters

Package `internal/service/characters`. Index: [services](README.md). Used by
Return to Arms; the wire layouts are in
[its notes](../games/arms/network.md#network-characters).

## Role

Network characters live on the server, per title and account.

- **Create (0x58) and save (0x5E).** Each starts a pending save with slot
  metadata and the first chunk. Append (0x5D) adds chunks, and the chunk
  flagged as last commits the save.
- **Check before storing.** The blob must expand (RLEZ, after a 4-byte
  prefix) to the title's character size (19,504 bytes). Bytes past that
  point are trimmed before storing, as upstream did.
- **What a save writes.** A save writes the target player's currently loaded
  character. The target is the saver itself, or another party member named by
  session ID, who must be in the same game.
- **Load (0x5C).** Sends the blob in 1024-byte results with an end flag; the
  last chunk is zero-padded.
- **List (0x5B) and delete (0x5A).** Delete requires the user's own session
  ID.

## Options

| Option | Meaning |
| --- | --- |
| `DataSize` | The decompressed size a blob must reach |

## Limits

- 12 characters per account and title (`storage.MaxCharacters`).
- 64 KiB per blob.
- 4 KiB of metadata, at most 4 key/value pairs.

## Differences from upstream

- Saving another player's character requires a shared game. Upstream
  accepted any session ID.
- The character cap is enforced.

## Logging

At info:

- `character created`, `character saved` (`player`), `character loaded`,
  `character deleted`;
- `character save refused` (`reason`: `not-in-party`, `no-character`,
  `short-data`, `too-large`, `not-found`), `character refused`
  (`character-limit`).

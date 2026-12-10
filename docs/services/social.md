# Social

Package `internal/service/social`. Index: [services](README.md).

## Role

Friends, ignores, presence and instant messages between account holders,
addressed by chat handle. Anonymous users (Norrath `foo`/`bar`) have no
handle and get reply 1 for list changes.

| Message | Behavior and replies |
| --- | --- |
| 0x01 add friend | The target must be signed in and must not ignore the user. Replies: 0; 19 (ignoring you); 20 (unknown or offline); 21 (duplicate); 2 (storage error or 100-entry limit) |
| 0x02 add ignore | The target must be signed in. Replies: 0; 20; 24 (is a friend); 25 (duplicate); 2 |
| 0x1C / 0x1D remove | Replies: 0; 20 (not listed); 2 |
| 0x21 message | Encrypted session ID, handle, text. Delivered as notice 0x30 (sender handle, text). Replies: 0; 1 (unknown recipient); 19 (recipient ignores you) |
| 0x61 initial lists | Friends; a middle list upstream fills with one placeholder (`String_2`, kept: its meaning is unknown); ignores |
| 0x62 list update | Friends, then ignores |
| 0x2F notice | Handle and a status byte (1 online, 0 offline), sent to signed-in players who list the user as a friend |

Lists are loaded at login (an `OnLogin` hook) and kept per session; changes
are written through to `storage.Social`.

## Differences from upstream

- Upstream sent presence to the players in the user's own list. Sol sends it
  to the players who list the user, which is who watches that status.
- Handles compare without regard to case.

## Logging

At info: `friend added`, `friend removed`, `player ignored`,
`player unignored`, `message sent` (`to`; never the text).

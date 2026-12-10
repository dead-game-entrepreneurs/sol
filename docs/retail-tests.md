# Retail and PCSX2 tests still needed

Sol's behavior comes from three sources: the upstream server's code (which
players used with real consoles), Ghidra reads of the two discs, and loopback
tests with simulated NATs. One local run of each game (two players on one
LAN, forced relay) has worked
([Norrath](games/norrath/network.md#local-run-2026-12-10),
[Return to Arms](games/arms/network.md#local-run-2026-12-10)).

Each item below names what to check. The detail is in the game's notes
([Norrath](games/norrath/network.md#still-to-test),
[Return to Arms](games/arms/network.md#still-to-test)).

## Both titles

1. **Sign-in and basics.** On PCSX2 or a console, with DNS pointing
   `con.soegames.net` at Sol, check: the gateway (which of the eight ports
   the client picks, and whether it retries others), sign-in, the rules
   screen and the game list.
2. **A relayed game.** Two players behind real home NATs, then three or four
   players with one behind carrier-grade NAT. Capture the relay ports and
   confirm no peer traffic bypasses the relay.
3. **Placeholder values.** Whether upstream's placeholders matter: Norrath's
   0x0D strings, Return to Arms' 0x57 string, the social list's middle list,
   and the room list's three unknown lists.

## Champions of Norrath

4. **Start packet.** Capture the lobby type-9 start packet and check its
   layout. Guests accept the rewritten copy (local run).
5. **First contact.** Whether any direct packet reaches a guest before the
   relayed one and locks a peer's address.
6. **Play after the lobby.** Players leave the lobby at game start, and play
   continues through the relay (local run). Check a whole game to its end.
7. **Real credentials.** Whether any Champions of Norrath build sends
   credentials other than `foo`/`bar`.
8. **Stage.** What the stage in a public game's `name [stage]` (0x0A)
   holds: a fixed level name the stats could report as the map, or player
   text ([notes](games/norrath/network.md#stats)).

## Champions: Return to Arms

9. **Mesh through the relay.** WELCOME and KNOWNPEERS through the relay;
   guests connecting to each other.
10. **Pending peers.** A guest with several pending peers attaching each
    relayed connection to the right record.
11. **Address order.** The order the client expects in 0x55 and 0x57 (break
    at 0x329440 and 0x329880).
12. **Join success.** 0x5F follows the connection (local run); check it with
    three or more players.
13. **Accounts and characters.** Account creation, friends, rooms and
    character creation and saves work (local run). Still to check: private
    messages, and a save by the host for a guest, then a load.
14. **Game settings.** What each of the five numbers in Return to Arms' game
    info means (difficulty, mode, mission, arena kills, network save), so the
    stats can name them ([notes](games/arms/network.md#stats)).

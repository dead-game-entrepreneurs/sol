# Retail and PCSX2 tests still needed

Sol's behavior comes from three sources: the upstream server's code (which
players used with real consoles), Ghidra reads of the two discs, and loopback
tests with simulated NATs. None of Sol's own builds has been tried with a
real client yet.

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

4. **Start packet.** Capture the lobby type-9 start packet. Check its layout
   and that guests accept the rewritten copy.
5. **First contact.** Whether any direct packet reaches a guest before the
   relayed one and locks a peer's address.
6. **Play after the lobby.** Players leave the lobby at game start; check
   that the game keeps playing through the relay until it ends.
7. **Real credentials.** Whether any Champions of Norrath build sends
   credentials other than `foo`/`bar`.

## Champions: Return to Arms

8. **Mesh through the relay.** WELCOME and KNOWNPEERS through the relay;
   guests connecting to each other.
9. **Pending peers.** A guest with several pending peers attaching each
   relayed connection to the right record.
10. **Address order.** The order the client expects in 0x55 and 0x57 (break
    at 0x329440 and 0x329880).
11. **Join success.** Whether 0x5F follows WELCOME.
12. **Accounts and characters.** Account creation, friends, messages, rooms,
    and a network character save by the host for a guest, then a load.

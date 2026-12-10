# Third-party notices

## Champions Reborn Server

Sol is a Go port of [Champions Reborn Server](https://github.com/HikikoMarmy/Champions-Reborn-Server)
by HikikoMarmy and its contributors, a C++ server for Champions of Norrath and
Champions: Return to Arms. The message layouts, reply codes, game-session
behavior, character save flow and the clients' built-in symmetric key were
ported from it. Champions Reborn Server is licensed under the GNU Affero
General Public License, version 3, and so is Sol (see [LICENSE](LICENSE)).
[What was ported](docs/upstream.md) lists the correspondence and the
deliberate differences.

## Go modules in the image

The container image contains the `sol` binary, built from this repository
and these modules:

| Module | License |
| --- | --- |
| Go standard library and toolchain | BSD-3-Clause (`/licenses/Go-LICENSE.txt` in the image) |
| github.com/jackc/pgx/v5 | MIT |
| github.com/jackc/pgpassfile | MIT |
| github.com/jackc/pgservicefile | MIT |
| github.com/jackc/puddle/v2 | MIT |
| golang.org/x/crypto | BSD-3-Clause |
| golang.org/x/sync | BSD-3-Clause |
| golang.org/x/text | BSD-3-Clause |

Tests also use github.com/stretchr/testify (MIT) and its dependencies, which
are not part of the image.

## Game material

No game assets, executable code, captures or decompiler output are
distributed. Champions of Norrath and Champions: Return to Arms are
trademarks of their owners; this project is not affiliated with them.

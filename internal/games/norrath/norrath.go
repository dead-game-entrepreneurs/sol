// Package norrath is Champions of Norrath (PS2): its identity, composition and
// wire formats. docs/games/norrath/ has the protocol notes and relay assessment.
package norrath

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"strconv"
	"strings"
	"unicode"

	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service/games"
	"github.com/dead-game-entrepreneurs/sol/internal/service/gateway"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
	"github.com/dead-game-entrepreneurs/sol/internal/service/relay"
	"github.com/dead-game-entrepreneurs/sol/internal/service/rooms"
	"github.com/dead-game-entrepreneurs/sol/internal/service/social"
	"github.com/dead-game-entrepreneurs/sol/internal/title"
)

// Info is the title's identity and default ports (docs/ports.md).
var Info = game.Info{
	Slug:           "norrath",
	DisplayName:    "Champions of Norrath",
	Platform:       "PS2",
	RequestVersion: 2,
	GatewayPort:    40800,
	LobbyPort:      22000,
	DiscoveryPort:  22001,
	RelayPool:      [2]int{22100, 22199},
	Rules: "Welcome to Sol, a revival server for Champions of Norrath.\n\n" +
		"This server is in development\nand may not be fully functional.\n\n",
}

// PublicRooms are the lobby's fixed chat rooms.
var PublicRooms = []string{"Sol", "Adventurous", "Courageous", "Champion", "Legendary", "Epic"}

// Definition registers the title.
func Definition() title.Definition {
	return title.Definition{Info: Info, Build: func(title.Env) (title.Services, error) {
		return title.Services{
			Gateway: gateway.Options{AddressForm: realm.Terminated},
			Login: login.Options{
				Anonymous: &login.Credentials{Name: "foo", Password: "bar"},
				Accounts:  true,
			},
			Social: &social.Options{Lists: true},
			Rooms:  &rooms.Options{Public: PublicRooms},
			Games: games.Options{
				Codec: Codec{},
				IDs: games.IDs{CreatePublic: 0x0A, CreatePrivate: 0x08, GetGame: 0x0D, Match: 0x18,
					Discovery: 0x25, Cancel: 0x05},
				JoinReplies:      games.JoinReplies{NoUser: 1, NotFound: 1, Full: 2, CheckJoinable: true},
				OwnPublicAddress: true,
			},
			Connectivity: title.Connectivity{Relay: RelayCodec{}},
		}, nil
	}}
}

// Codec is the title's game wire formats.
type Codec struct{}

func (Codec) Form() realm.StringForm { return realm.Terminated }

// DecodeCreate reads 0x08 (a name) or 0x0A (four unknown fields and
// "name [stage]"), naming a public game "name [stage]" as upstream did.
func (Codec) DecodeCreate(r *realm.Reader, private bool) (games.Create, error) {
	if private {
		return games.Create{Name: r.UTF16()}, r.Err()
	}
	r.U16()
	r.U32()
	r.U32()
	r.U32()
	info := r.UTF16()
	name, stage := NameAndStage(info)
	if name == "" {
		return games.Create{}, r.Err()
	}
	return games.Create{Name: name + " [" + stage + "]", Info: info}, r.Err()
}

// Stats gives a public game's stage as its map, only when the game info is
// exactly "name [stage]" (docs/games/norrath/network.md#stats).
func (Codec) Stats(g *games.Game) games.Settings {
	info := g.Info
	if g.Private || strings.Count(info, "[") != 1 || strings.Count(info, "]") != 1 || !strings.HasSuffix(info, "]") {
		return games.Settings{}
	}
	_, stage := NameAndStage(info)
	return games.Settings{Map: strings.TrimSpace(stage)}
}

// NameAndStage splits "name [stage]" (upstream ParseNameAndStage).
func NameAndStage(info string) (name, stage string) {
	open, end := strings.IndexRune(info, '['), strings.IndexRune(info, ']')
	if open < 0 || end < 0 || end < open {
		return "", ""
	}
	name, stage = info[:open], info[open+1:end]
	if r := []rune(name); len(r) > 0 && unicode.IsSpace(r[len(r)-1]) {
		name = string(r[:len(r)-1])
	}
	return name, stage
}

func (Codec) DecodeJoin(r *realm.Reader) (uint32, string, uint32, error) {
	return r.U32(), "", 0, r.Err()
}

// EncodeGetGame writes upstream's placeholder strings and the game ID; what
// the two strings mean is not known.
func (Codec) EncodeGetGame(w *realm.Writer, g *games.Game, _ games.View) {
	w.UTF16("Kelethin")
	w.UTF16("OwnerName")
	w.U32(g.ID)
}

// EncodeMatch writes five parallel lists: host "ip:port", names, owners,
// IDs and game data.
func (Codec) EncodeMatch(w *realm.Writer, list []games.Listing) {
	n := uint32(len(list))
	w.U32(n)
	for _, l := range list {
		addr := ""
		if l.Host.External.IsValid() {
			addr = l.Host.External.Addr().String()
		}
		if l.Host.SameNetwork && l.Host.LocalAddr != "" {
			addr = l.Host.LocalAddr
		}
		w.UTF16(addr + ":" + strconv.Itoa(int(l.Host.External.Port())))
	}
	w.U32(n)
	for _, l := range list {
		w.UTF16(l.Game.Name)
	}
	w.U32(n)
	for _, l := range list {
		w.UTF16(l.Game.Owner)
	}
	w.U32(n)
	for _, l := range list {
		w.U32(l.Game.ID)
	}
	w.U32(n)
	for _, l := range list {
		w.UTF8(l.Data)
	}
}

// RequestConnect is 0x3F: the joiner's public endpoint.
func (Codec) RequestConnect(joiner games.View) *realm.Writer {
	w := realm.Notify(0x3F)
	addr := ""
	if joiner.External.IsValid() {
		addr = joiner.External.Addr().String()
	}
	w.SZUTF8(addr)
	w.U32(uint32(joiner.External.Port()))
	return w
}

// RelayCodec rewrites the host's LAN address in its game data.
type RelayCodec struct{}

// Game data offsets (upstream RequestUpdateGameData reads the address there).
const localAddrOffset, localAddrSize = 220, 24

// GameData replaces the NUL-padded LAN address at offset 220 with the relay
// address, so a client trying the LAN address still reaches the relay.
func (RelayCodec) GameData(data string, host netip.AddrPort) string {
	if len(data) < localAddrOffset+localAddrSize || !host.IsValid() {
		return data
	}
	field := make([]byte, localAddrSize)
	copy(field, host.Addr().String())
	return data[:localAddrOffset] + string(field) + data[localAddrOffset+localAddrSize:]
}

// Start-game packet (lobby packet type 9) layout, read from the client
// (docs/games/norrath/network.md#start-game-packet).
const (
	startType     = 9
	startSize     = 0xEC
	startSlots    = 4
	startNATAddr  = 0x08
	startNATPort  = 0x68
	startOwnIndex = 0xE8
	addrField     = 24
)

// RewritePacket gives the recipient of the host's start-game packet relay
// endpoints for its peers and its own public endpoint (see the notes).
func (RelayCodec) RewritePacket(packet []byte, view relay.PacketView) []byte {
	if len(packet) < startSize || binary.LittleEndian.Uint32(packet) != startType {
		return nil
	}
	count := binary.LittleEndian.Uint32(packet[4:])
	own := binary.LittleEndian.Uint32(packet[startOwnIndex:])
	if count == 0 || count > startSlots || own >= count {
		return nil
	}
	out := bytes.Clone(packet)
	for i := range int(count) {
		field := out[startNATAddr+i*addrField : startNATAddr+(i+1)*addrField]
		port := out[startNATPort+i*4 : startNATPort+i*4+4]
		text, _, _ := bytes.Cut(field, []byte{0})
		addr, err := netip.ParseAddr(string(text))
		if err != nil {
			continue
		}
		ep := netip.AddrPortFrom(addr, uint16(binary.LittleEndian.Uint32(port)))
		peer, ok := view.Member(ep)
		if !ok {
			continue
		}
		target := peer.Relay
		if uint32(i) == own || peer == view.Recipient {
			target = view.Recipient.Public
		}
		clear(field)
		copy(field, target.Addr().String())
		binary.LittleEndian.PutUint32(port, uint32(target.Port()))
	}
	return out
}

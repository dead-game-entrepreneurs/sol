package games

import "github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"

// IDs are a title's game message IDs; the two titles number most of them
// differently.
type IDs struct {
	CreatePublic, CreatePrivate, GetGame, Match, Discovery, Cancel uint16
	// JoinSuccess (Return to Arms 0x5F) records a joiner as a member; 0 for none.
	JoinSuccess uint16
	// Acknowledge are IDs answered with an empty success and no effect.
	Acknowledge []uint16
}

// JoinReplies are a title's reply codes for the discovery request.
type JoinReplies struct {
	NoUser, NotFound, Full uint32
	// CheckJoinable refuses a full or unopened game with Full.
	CheckJoinable bool
}

// Options are a title's game rules.
type Options struct {
	Codec       Codec
	IDs         IDs
	JoinReplies JoinReplies
	// CancelLeavesRoom also takes a cancelling player out of its private room.
	CancelLeavesRoom bool
	// MatchNeedsLogin lists no games to a connection that has not signed in.
	MatchNeedsLogin bool
	// OwnPublicAddress tells a relayed client its public endpoint in 0x3E and
	// 0x40 instead of its relay endpoint (docs/services/relay.md#own-address).
	OwnPublicAddress bool
}

// Codec is a title's game wire formats.
type Codec interface {
	// Form is how the title encodes 8-bit address strings.
	Form() realm.StringForm
	// DecodeCreate reads a create request after its session ID.
	DecodeCreate(r *realm.Reader, private bool) (Create, error)
	// DecodeJoin reads a discovery request after its session ID.
	DecodeJoin(r *realm.Reader) (game uint32, localAddr string, localPort uint32, err error)
	// EncodeGetGame writes a successful lookup's fields after the reply code.
	EncodeGetGame(w *realm.Writer, game *Game, host View)
	// EncodeMatch writes the game list after the reply code.
	EncodeMatch(w *realm.Writer, list []Listing)
	// RequestConnect is the notice telling a host where a joiner is.
	RequestConnect(joiner View) *realm.Writer
	// Stats decodes a game's public settings for the stats document; never
	// names or addresses (docs/stats-api.md, the title's "Stats" notes).
	Stats(game *Game) Settings
}

// Settings are a game's public settings. Empty text means unknown; attribute
// keys are snake_case, values strings, numbers or booleans.
type Settings struct {
	GameType, Map string
	Attributes    map[string]any
}

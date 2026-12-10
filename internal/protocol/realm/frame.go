// Package realm is the wire format of the SOE realm lobby server used by the
// Champions games: length-prefixed TCP frames with little-endian bodies,
// AES-256-ECB string fields, RLEZ character blobs and the UDP discovery
// datagram. docs/services/README.md#wire-format describes it.
package realm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxFrame is the largest frame a client may send, length prefix included
// (upstream LobbyServer::ReadSocket refuses larger ones).
const MaxFrame = 2048

// RequestHeaderSize is a request's message ID, track ID and version.
const RequestHeaderSize = 10

// ErrFrameSize reports a frame length other than 4 (an empty keep-alive) or
// 4+RequestHeaderSize..max.
var ErrFrameSize = errors.New("realm: frame size out of range")

// ReadFrame reads one frame and returns its body (the bytes after the
// 4-byte big-endian length, which counts itself); a keep-alive's body is empty.
func ReadFrame(r io.Reader, max int) ([]byte, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return nil, err
	}
	size := int(binary.BigEndian.Uint32(prefix[:]))
	if (size != 4 && size < 4+RequestHeaderSize) || size > max {
		return nil, fmt.Errorf("%w: %d", ErrFrameSize, size)
	}
	body := make([]byte, size-4)
	if _, err := io.ReadFull(r, body); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return body, nil
}

// Frame prefixes body with its big-endian length.
func Frame(body []byte) []byte {
	out := make([]byte, 4, 4+len(body))
	binary.BigEndian.PutUint32(out, uint32(4+len(body)))
	return append(out, body...)
}

// Request is a decoded request header and a reader positioned at its fields.
type Request struct {
	ID    uint16
	Track uint32
	// Version is 2 from Champions of Norrath and 6 from Return to Arms.
	Version uint32
	Body    *Reader
}

// ParseRequest decodes a frame body's header.
func ParseRequest(body []byte) (*Request, error) {
	if len(body) < RequestHeaderSize {
		return nil, fmt.Errorf("%w: %d-byte body", ErrFrameSize, len(body))
	}
	r := NewReader(body)
	req := &Request{ID: r.U16(), Track: r.U32(), Version: r.U32()}
	req.Body = r
	return req, nil
}

// Result starts a reply to req: its ID and track, then the reply code.
func Result(req *Request, reply uint32) *Writer {
	w := &Writer{}
	w.U16(req.ID)
	w.U32(req.Track)
	w.U32(reply)
	return w
}

// Notify starts an unsolicited message: its ID and a zero track.
func Notify(id uint16) *Writer {
	w := &Writer{}
	w.U16(id)
	w.U32(0)
	return w
}

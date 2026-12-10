// Package realmtest is a scripted realm client for tests: it frames requests
// the way the Champions clients do and decodes replies and notices.
package realmtest

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
)

// Client is one TCP connection to a lobby or gateway.
type Client struct {
	t       testing.TB
	conn    net.Conn
	version uint32
	track   uint32
	// SessionID is set by Login and CreateAccount.
	SessionID string
	backlog   []*Message
}

// Message is a received frame: its ID and a reader after the ID.
type Message struct {
	ID   uint16
	Body *realm.Reader
}

// Reply reads a result's track and reply code.
func (m *Message) Reply() (track, reply uint32) { return m.Body.U32(), m.Body.U32() }

// Dial connects from local (any port) to server.
func Dial(t testing.TB, local netip.Addr, server netip.AddrPort, version uint32) *Client {
	t.Helper()
	d := net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(local, 0)), Timeout: 5 * time.Second}
	conn, err := d.Dial("tcp4", server.String())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	return &Client{t: t, conn: conn, version: version}
}

// KeepAlive sends an empty frame, as Return to Arms does while idle.
func (c *Client) KeepAlive() {
	c.t.Helper()
	_, err := c.conn.Write(realm.Frame(nil))
	require.NoError(c.t, err)
}

// Close ends the connection.
func (c *Client) Close() { c.conn.Close() }

// Send sends request id with fields written by fill and returns its track.
func (c *Client) Send(id uint16, fill func(*realm.Writer)) uint32 {
	c.t.Helper()
	c.track++
	w := &realm.Writer{}
	w.U16(id)
	w.U32(c.track)
	w.U32(c.version)
	if fill != nil {
		fill(w)
	}
	_, err := c.conn.Write(realm.Frame(w.Body()))
	require.NoError(c.t, err)
	return c.track
}

// next reads one frame.
func (c *Client) next(timeout time.Duration) (*Message, error) {
	if len(c.backlog) > 0 {
		m := c.backlog[0]
		c.backlog = c.backlog[1:]
		return m, nil
	}
	c.conn.SetReadDeadline(time.Now().Add(timeout))
	var prefix [4]byte
	if _, err := io.ReadFull(c.conn, prefix[:]); err != nil {
		return nil, err
	}
	size := int(binary.BigEndian.Uint32(prefix[:]))
	if size < 6 || size > 1<<16 {
		return nil, fmt.Errorf("frame size %d", size)
	}
	body := make([]byte, size-4)
	if _, err := io.ReadFull(c.conn, body); err != nil {
		return nil, err
	}
	r := realm.NewReader(body)
	return &Message{ID: r.U16(), Body: r}, nil
}

// Expect returns the next frame with id, keeping others for later reads.
func (c *Client) Expect(id uint16) *Message {
	c.t.Helper()
	var skipped []*Message
	defer func() { c.backlog = append(skipped, c.backlog...) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m, err := c.next(time.Until(deadline))
		require.NoError(c.t, err, "waiting for 0x%02x", id)
		if m.ID == id {
			return m
		}
		skipped = append(skipped, m)
	}
	require.FailNow(c.t, fmt.Sprintf("no 0x%02x", id))
	return nil
}

// Call sends a request and returns its result, checking the track.
func (c *Client) Call(id uint16, fill func(*realm.Writer)) (reply uint32, body *realm.Reader) {
	c.t.Helper()
	track := c.Send(id, fill)
	m := c.Expect(id)
	got, reply := m.Reply()
	require.Equal(c.t, track, got)
	return reply, m.Body
}

// Quiet asserts that no frame arrives within d.
func (c *Client) Quiet(d time.Duration) {
	c.t.Helper()
	require.Empty(c.t, c.backlog)
	m, err := c.next(d)
	if err == nil {
		require.FailNow(c.t, fmt.Sprintf("unexpected 0x%02x", m.ID))
	}
}

// Closed asserts that the server closes the connection within 5 seconds.
func (c *Client) Closed() {
	c.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := c.next(time.Until(deadline)); err != nil {
			var ne net.Error
			require.False(c.t, errors.As(err, &ne) && ne.Timeout(), "connection still open")
			return
		}
	}
	require.FailNow(c.t, "connection still open")
}

// Session writes the client's encrypted session ID.
func (c *Client) Session(w *realm.Writer) { w.EncryptedUTF16(c.SessionID) }

// Login signs in and returns the reply code.
func (c *Client) Login(name, password string) uint32 {
	c.t.Helper()
	reply, body := c.Call(0x16, func(w *realm.Writer) {
		w.EncryptedUTF16(name)
		w.EncryptedUTF16(password)
	})
	c.SessionID = body.EncryptedUTF16()
	require.NoError(c.t, body.Err())
	return reply
}

// CreateAccount creates an account and returns the reply code.
func (c *Client) CreateAccount(name, password, handle string) uint32 {
	c.t.Helper()
	reply, body := c.Call(0x06, func(w *realm.Writer) {
		w.EncryptedUTF16(name)
		w.EncryptedUTF16(password)
		w.EncryptedUTF16("player" + "@" + "example.invalid")
		w.EncryptedUTF16("01/01/1990")
		w.EncryptedUTF16(handle)
	})
	c.SessionID = body.EncryptedUTF16()
	require.NoError(c.t, body.Err())
	return reply
}

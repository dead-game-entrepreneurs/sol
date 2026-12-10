package realm_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
)

func TestFrameRoundTrip(t *testing.T) {
	w := &realm.Writer{}
	w.U16(0x16)
	w.U32(7)
	w.U32(6)
	w.EncryptedUTF16("Valeria")
	w.EncryptedUTF16("")
	framed := realm.Frame(w.Body())
	require.EqualValues(t, len(framed), binary.BigEndian.Uint32(framed), "the length counts itself")

	body, err := realm.ReadFrame(bytes.NewReader(framed), realm.MaxFrame)
	require.NoError(t, err)
	req, err := realm.ParseRequest(body)
	require.NoError(t, err)
	require.EqualValues(t, 0x16, req.ID)
	require.EqualValues(t, 7, req.Track)
	require.EqualValues(t, 6, req.Version)
	require.Equal(t, "Valeria", req.Body.EncryptedUTF16())
	require.Equal(t, "", req.Body.EncryptedUTF16())
	require.NoError(t, req.Body.Err())
}

func TestFrameBounds(t *testing.T) {
	for _, size := range []uint32{0, 3, 5, 13, realm.MaxFrame + 1} {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], size)
		_, err := realm.ReadFrame(bytes.NewReader(append(b[:], make([]byte, 64)...)), realm.MaxFrame)
		require.ErrorIs(t, err, realm.ErrFrameSize, "size %d", size)
	}
}

func TestEmptyKeepAliveFrame(t *testing.T) {
	body, err := realm.ReadFrame(bytes.NewReader(realm.Frame(nil)), realm.MaxFrame)
	require.NoError(t, err)
	require.Empty(t, body)
}

func TestEncryptedStringLayout(t *testing.T) {
	w := &realm.Writer{}
	w.EncryptedUTF16("abcdefghi") // 18 bytes of UTF-16, two blocks
	b := w.Body()
	require.EqualValues(t, (32+4)/2, binary.LittleEndian.Uint32(b), "block length in 2-byte words")
	require.EqualValues(t, 18, binary.LittleEndian.Uint32(b[4:]))
	require.Len(t, b, 8+32)
	plain := realm.Decrypt(b[8:])
	require.Equal(t, byte('a'), plain[0])
	require.Equal(t, make([]byte, 14), plain[18:], "zero padding")
}

func TestReaderRejectsShortFields(t *testing.T) {
	for _, body := range [][]byte{
		{5, 0, 0, 0, 'a'},                 // UTF-8 longer than the body
		{9, 0, 0, 0, 'a', 0},              // UTF-16 longer than the body
		{0xff, 0xff, 0xff, 0x7f, 0, 0, 0}, // huge encrypted block
	} {
		r := realm.NewReader(body)
		r.UTF8()
		r.UTF16()
		require.Error(t, r.Err())
	}
	r := realm.NewReader([]byte("no terminator"))
	r.SZUTF8()
	require.ErrorIs(t, r.Err(), realm.ErrShort)
}

func TestStringForms(t *testing.T) {
	w := &realm.Writer{}
	w.String(realm.Terminated, "192.0.2.1")
	w.String(realm.Counted, "192.0.2.1")
	r := realm.NewReader(w.Body())
	require.Equal(t, "192.0.2.1", r.SZUTF8())
	require.Equal(t, "192.0.2.1", r.UTF8())
	require.Zero(t, r.Remaining())
}

func TestRLEZ(t *testing.T) {
	plain := append(append([]byte{1, 0, 0, 0, 2}, make([]byte, 600)...), 3)
	packed := realm.Compress(plain)
	require.Equal(t, plain, realm.Decompress(packed))
	require.Less(t, len(packed), 20)
	n, ok := realm.CompressedPrefix(append([]byte{9, 9, 9, 9}, packed...), 4, len(plain))
	require.True(t, ok)
	require.Equal(t, 4+len(packed), n)
	_, ok = realm.CompressedPrefix(packed, 0, len(plain)+1)
	require.False(t, ok)
}

func TestDiscoveryDatagram(t *testing.T) {
	d := realm.DiscoveryDatagram("0123456789ABCDEF")
	require.Len(t, d, realm.DiscoverySize)
	id, ok := realm.ParseDiscovery(d)
	require.True(t, ok)
	require.Equal(t, "0123456789ABCDEF", id)
	_, ok = realm.ParseDiscovery(d[:20])
	require.False(t, ok)
	zero := append([]byte{0x20, 0, 0, 0}, realm.Encrypt(make([]byte, 32))...)
	_, ok = realm.ParseDiscovery(zero)
	require.False(t, ok, "an all-zero session ID is refused")
}

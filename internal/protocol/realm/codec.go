package realm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"
)

// ErrShort reports a field that runs past the end of the body.
var ErrShort = errors.New("realm: field past end of message")

// Reader decodes little-endian fields. The first error sticks: later reads
// return zero values and Err reports it.
type Reader struct {
	b   []byte
	off int
	err error
}

func NewReader(b []byte) *Reader { return &Reader{b: b} }

// Err reports the first decoding error.
func (r *Reader) Err() error { return r.err }

// Remaining is the number of unread bytes.
func (r *Reader) Remaining() int { return len(r.b) - r.off }

func (r *Reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.b)-r.off {
		r.err = fmt.Errorf("%w: need %d bytes at offset %d of %d", ErrShort, n, r.off, len(r.b))
		return nil
	}
	v := r.b[r.off : r.off+n]
	r.off += n
	return v
}

func (r *Reader) U8() uint8 {
	if v := r.take(1); v != nil {
		return v[0]
	}
	return 0
}

func (r *Reader) U16() uint16 {
	if v := r.take(2); v != nil {
		return binary.LittleEndian.Uint16(v)
	}
	return 0
}

func (r *Reader) U32() uint32 {
	if v := r.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (r *Reader) I32() int32 { return int32(r.U32()) }

// Bytes returns a copy of the next n bytes.
func (r *Reader) Bytes(n int) []byte {
	v := r.take(n)
	if v == nil {
		return nil
	}
	return append([]byte(nil), v...)
}

func (r *Reader) length() int {
	n := r.U32()
	if r.err == nil && int64(n) > int64(r.Remaining()) {
		r.err = fmt.Errorf("%w: length %d with %d bytes left", ErrShort, n, r.Remaining())
	}
	return int(n)
}

// UTF8 reads a u32 byte count and that many bytes.
func (r *Reader) UTF8() string { return string(r.take(r.length())) }

// SZUTF8 reads bytes up to and including a NUL.
func (r *Reader) SZUTF8() string {
	if r.err != nil {
		return ""
	}
	for i := r.off; i < len(r.b); i++ {
		if r.b[i] == 0 {
			s := string(r.b[r.off:i])
			r.off = i + 1
			return s
		}
	}
	r.err = fmt.Errorf("%w: unterminated string", ErrShort)
	return ""
}

// UTF16 reads a u32 character count and that many UTF-16LE units.
func (r *Reader) UTF16() string {
	n := r.length()
	if r.err != nil || n > r.Remaining()/2 {
		if r.err == nil {
			r.err = fmt.Errorf("%w: %d UTF-16 units", ErrShort, n)
		}
		return ""
	}
	return decodeUTF16(r.take(2 * n))
}

// EncryptedUTF16 reads a block length in 2-byte words (counting the next
// field), the plaintext byte length and the AES-ECB ciphertext.
func (r *Reader) EncryptedUTF16() string {
	words := r.U32()
	plain := int(r.U32())
	if r.err != nil {
		return ""
	}
	cipherLen := int(words)*2 - 4
	if words < 2 || cipherLen%BlockSize != 0 || plain > cipherLen || plain%2 != 0 {
		r.err = fmt.Errorf("realm: encrypted string of %d words and %d bytes", words, plain)
		return ""
	}
	cipher := r.take(cipherLen)
	if r.err != nil || plain == 0 {
		return ""
	}
	return decodeUTF16(Decrypt(cipher)[:plain])
}

func decodeUTF16(b []byte) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

func encodeUTF16(s string) []byte {
	units := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2*i:], u)
	}
	return b
}

// Writer encodes little-endian fields.
type Writer struct{ b []byte }

// Body returns the encoded bytes.
func (w *Writer) Body() []byte { return w.b }

func (w *Writer) U8(v uint8)   { w.b = append(w.b, v) }
func (w *Writer) U16(v uint16) { w.b = binary.LittleEndian.AppendUint16(w.b, v) }
func (w *Writer) U32(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }
func (w *Writer) I32(v int32)  { w.U32(uint32(v)) }

func (w *Writer) Bytes(v []byte) { w.b = append(w.b, v...) }

// UTF8 writes a u32 byte count and the bytes.
func (w *Writer) UTF8(s string) {
	w.U32(uint32(len(s)))
	w.b = append(w.b, s...)
}

// SZUTF8 writes the bytes and a NUL.
func (w *Writer) SZUTF8(s string) {
	w.b = append(w.b, s...)
	w.b = append(w.b, 0)
}

// UTF16 writes a u32 character count and UTF-16LE units.
func (w *Writer) UTF16(s string) {
	b := encodeUTF16(s)
	w.U32(uint32(len(b) / 2))
	w.b = append(w.b, b...)
}

// EncryptedUTF16 writes the form EncryptedUTF16 reads.
func (w *Writer) EncryptedUTF16(s string) {
	plain := encodeUTF16(s)
	cipher := Encrypt(plain)
	w.U32(uint32(len(cipher)+4) / 2)
	w.U32(uint32(len(plain)))
	w.b = append(w.b, cipher...)
}

// EncryptedBytes writes a block length in bytes (counting the next field),
// the plaintext length and the ciphertext.
func (w *Writer) EncryptedBytes(plain []byte) {
	cipher := Encrypt(plain)
	w.U32(uint32(len(cipher) + 4))
	w.U32(uint32(len(plain)))
	w.b = append(w.b, cipher...)
}

// StringForm is how a title encodes an 8-bit string field that both titles
// share: Champions of Norrath NUL-terminates it, Return to Arms counts it.
type StringForm uint8

const (
	Terminated StringForm = iota
	Counted
)

// String writes s in form.
func (w *Writer) String(form StringForm, s string) {
	if form == Counted {
		w.UTF8(s)
	} else {
		w.SZUTF8(s)
	}
}

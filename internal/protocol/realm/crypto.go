package realm

import (
	"crypto/aes"
	"crypto/cipher"
)

// BlockSize is the AES block size; ciphertext is zero-padded to it.
const BlockSize = aes.BlockSize

// DefaultKey is the client's built-in symmetric key (the ASCII text in
// upstream RealmCrypt). Every client knows it, so it hides nothing.
var DefaultKey = [32]byte{
	0x64, 0x6c, 0x66, 0x6b, 0x20, 0x71, 0x73, 0x27,
	0x3b, 0x72, 0x2b, 0x74, 0x20, 0x69, 0x71, 0x65,
	0x34, 0x74, 0x39, 0x75, 0x65, 0x65, 0x72, 0x6a,
	0x4b, 0x44, 0x4a, 0x20, 0x77, 0x64, 0x61, 0x6a,
}

var block cipher.Block

func init() {
	var err error
	if block, err = aes.NewCipher(DefaultKey[:]); err != nil {
		panic(err)
	}
}

// Encrypt zero-pads plain to whole blocks and encrypts it in ECB mode.
func Encrypt(plain []byte) []byte {
	out := make([]byte, (len(plain)+BlockSize-1)/BlockSize*BlockSize)
	copy(out, plain)
	for i := 0; i < len(out); i += BlockSize {
		block.Encrypt(out[i:i+BlockSize], out[i:i+BlockSize])
	}
	return out
}

// Decrypt decrypts whole ECB blocks; a trailing partial block is dropped.
func Decrypt(data []byte) []byte {
	out := make([]byte, len(data)/BlockSize*BlockSize)
	for i := 0; i < len(out); i += BlockSize {
		block.Decrypt(out[i:i+BlockSize], data[i:i+BlockSize])
	}
	return out
}

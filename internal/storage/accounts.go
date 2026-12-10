package storage

import (
	"crypto/rand"
	"crypto/subtle"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/scrypt"
)

// Limits shared by every implementation. Name and password lengths are the
// ones upstream RequestCreateAccount::VerifyUserData enforces.
const (
	MinName       = 3
	MaxName       = 20
	MinPassword   = 6
	MaxPassword   = 32
	MaxHandle     = 20
	MaxFriends    = 100
	MaxIgnores    = 100
	MaxCharacters = 12
	// MaxCharacterBytes bounds a stored character blob.
	MaxCharacterBytes = 64 << 10
	// MaxMetaBytes bounds stored slot metadata.
	MaxMetaBytes = 4 << 10
	saltSize     = 16
	hashSize     = 32
)

// CreationProblem names the field CreateAccount would refuse ("name",
// "password" or "handle"), or returns "" when all are acceptable.
func CreationProblem(name, password, handle string) string {
	switch {
	case !validText(name, MinName, MaxName):
		return "name"
	case !validText(password, MinPassword, MaxPassword):
		return "password"
	case !validText(handle, 1, MaxHandle):
		return "handle"
	}
	return ""
}

// Key is the case-insensitive lookup key of a name or handle.
func Key(s string) string { return strings.ToLower(s) }

func validText(s string, min, max int) bool {
	n := utf8.RuneCountInString(s)
	if n < min || n > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func validLogin(name, password string) bool {
	return validText(name, 1, MaxName) && validText(password, 1, MaxPassword)
}

// newCredentials returns a fresh salt and the password's scrypt hash.
func newCredentials(password string) (salt, hash []byte) {
	salt = make([]byte, saltSize)
	rand.Read(salt)
	return salt, derive(password, salt)
}

func derive(password string, salt []byte) []byte {
	key, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, hashSize)
	if err != nil {
		panic(err) // fixed, valid parameters
	}
	return key
}

// checkPassword hashes even for a missing account, so timing does not tell
// whether a name exists.
func checkPassword(password string, salt, hash []byte, found bool) bool {
	if !found {
		salt, hash = make([]byte, saltSize), make([]byte, hashSize)
	}
	ok := subtle.ConstantTimeCompare(derive(password, salt), hash) == 1
	return ok && found
}

func validCharacter(meta, data []byte) bool {
	return len(meta) > 0 && len(meta) <= MaxMetaBytes && len(data) > 0 && len(data) <= MaxCharacterBytes
}

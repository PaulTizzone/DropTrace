// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

const (
	HashScheme     = "pbkdf2-sha256"
	hashIterations = 600000 // OWASP's figure for PBKDF2-SHA256 (2023)
	hashMinIter    = 10000
	hashMaxIter    = 10000000
)

// Pbkdf2SHA256 is RFC 8018's PBKDF2 with HMAC-SHA256.
func Pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	out := make([]byte, 0, keyLen)
	buf := make([]byte, 4)
	for block := uint32(1); len(out) < keyLen; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(buf, block)
		prf.Write(buf)
		u := prf.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

// HashPassword makes a WEB_PASSWORD_HASH value for a password.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := Pbkdf2SHA256([]byte(password), salt, hashIterations, 32)
	enc := base64.RawStdEncoding
	return HashScheme + "$" + strconv.Itoa(hashIterations) + "$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(key), nil
}

// PasswordHash is a parsed WEB_PASSWORD_HASH.
type PasswordHash struct {
	iter      int
	salt, key []byte
}

// ParsePasswordHash reads a WEB_PASSWORD_HASH value.
func ParsePasswordHash(s string) (*PasswordHash, error) {
	f := strings.Split(strings.TrimSpace(s), "$")
	if len(f) != 4 || f[0] != HashScheme {
		return nil, fmt.Errorf("isn't a password hash (%s$iterations$salt$key): set the password with `droptrace web-password`", HashScheme)
	}
	iter, err := strconv.Atoi(f[1])
	if err != nil || iter < hashMinIter || iter > hashMaxIter {
		return nil, fmt.Errorf("the hash's iterations must be %d to %d", hashMinIter, hashMaxIter)
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(f[2])
	key, err2 := enc.DecodeString(f[3])
	if err1 != nil || err2 != nil || len(salt) < 8 || len(key) < 16 {
		return nil, fmt.Errorf("the hash's salt or key isn't valid base64 of the right length")
	}
	return &PasswordHash{iter: iter, salt: salt, key: key}, nil
}

func (h *PasswordHash) Matches(password string) bool {
	got := Pbkdf2SHA256([]byte(password), h.salt, h.iter, len(h.key))
	return subtle.ConstantTimeCompare(got, h.key) == 1
}

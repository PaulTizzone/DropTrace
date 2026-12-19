// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- RFC 6238's HMAC-SHA1, what every authenticator app uses; not a hash of a secret
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Two-step sign-in for the web page (#109): a code from an authenticator app
// (TOTP, RFC 6238) after the password, or one of the one-time recovery codes.
// The secret is kept in secrets.conf as WEB_TOTP_SECRET (base32, as the apps
// take it); the recovery codes only as hashes, in WEB_RECOVERY_CODES.

const (
	totpPeriod     = 30 // seconds a code lasts
	totpDigits     = 6
	totpSecretSize = 20 // bytes: 160 bits, RFC 4226's recommendation

	// RecoveryCodeCount is how many recovery codes a setup makes.
	RecoveryCodeCount = 10
	recoveryLen       = 10 // characters, without the dash
	recoveryIter      = 20000
	recoveryKeyLen    = 16
)

// recoveryAlphabet leaves out letters easily mistaken for others (i, l, o,
// 0, 1): 31 characters, so a code is about 49 bits.
const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

var totpEnc = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret makes a WEB_TOTP_SECRET value: 20 random bytes in base32.
func NewTOTPSecret() (string, error) {
	b := make([]byte, totpSecretSize)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return totpEnc.EncodeToString(b), nil
}

// ParseTOTPSecret reads a WEB_TOTP_SECRET value. Spaces are allowed (the
// secret is shown in groups of four) and the case doesn't matter.
func ParseTOTPSecret(s string) ([]byte, error) {
	s = strings.ToUpper(strings.Join(strings.Fields(s), ""))
	s = strings.TrimRight(s, "=")
	b, err := totpEnc.DecodeString(s)
	if err != nil || len(b) < 16 || len(b) > 64 {
		return nil, errors.New("isn't an authenticator secret (base32, 16 to 64 bytes): set it up with `droptrace web-mfa setup` or from the web page's Settings")
	}
	return b, nil
}

// GroupTOTPSecret shows a secret in groups of four, for typing in by hand.
func GroupTOTPSecret(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// TOTPStep is the 30-second step a moment falls in.
func TOTPStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// TOTPCode is the six-digit code for a step.
func TOTPCode(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) // #nosec G115 -- steps since 1970 are positive
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, n%1000000)
}

// TOTPMatch says which step a typed code belongs to: the current one, or one
// either side of it (for a clock that's a little out, or a code typed just
// as it changed). ok is false when it matches none of them.
func TOTPMatch(secret []byte, code string, now time.Time) (step int64, ok bool) {
	code = strings.Join(strings.Fields(code), "")
	if len(code) != totpDigits {
		return 0, false
	}
	at := TOTPStep(now)
	for _, s := range []int64{at, at - 1, at + 1} {
		if subtle.ConstantTimeCompare([]byte(TOTPCode(secret, s)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

// LooksLikeTOTP says a typed code is six digits (spaces aside): a code from
// the app, not a recovery code.
func LooksLikeTOTP(code string) bool {
	code = strings.Join(strings.Fields(code), "")
	if len(code) != totpDigits {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// TOTPURI is the otpauth:// link an authenticator app reads from the QR
// code: DropTrace, and the account as "user@host".
func TOTPURI(secret, account string) string {
	label := url.PathEscape("DropTrace:" + account)
	q := url.Values{}
	q.Set("secret", strings.ReplaceAll(secret, " ", ""))
	q.Set("issuer", "DropTrace")
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// RecoveryCodes are the parsed hashes of WEB_RECOVERY_CODES:
// pbkdf2-sha256$<iterations>$<salt>$<key>,<key>,... (one salt for all, so
// checking a typed code takes one slow hash).
type RecoveryCodes struct {
	iter int
	salt []byte
	keys [][]byte
}

// NewRecoveryCodes makes RecoveryCodeCount codes, shown once (as
// "abcde-fghjk"), and the WEB_RECOVERY_CODES value that keeps their hashes.
func NewRecoveryCodes() (codes []string, stored string, err error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, "", err
	}
	enc := base64.RawStdEncoding
	var keys []string
	for i := 0; i < RecoveryCodeCount; i++ {
		c, err := randomCode()
		if err != nil {
			return nil, "", err
		}
		codes = append(codes, c[:recoveryLen/2]+"-"+c[recoveryLen/2:])
		keys = append(keys, enc.EncodeToString(Pbkdf2SHA256([]byte(c), salt, recoveryIter, recoveryKeyLen)))
	}
	return codes, HashScheme + "$" + strconv.Itoa(recoveryIter) + "$" + enc.EncodeToString(salt) + "$" + strings.Join(keys, ","), nil
}

func randomCode() (string, error) {
	out := make([]byte, 0, recoveryLen)
	var b [1]byte
	for len(out) < recoveryLen {
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		if int(b[0]) >= 256/len(recoveryAlphabet)*len(recoveryAlphabet) {
			continue // so every character is as likely
		}
		out = append(out, recoveryAlphabet[int(b[0])%len(recoveryAlphabet)])
	}
	return string(out), nil
}

// ParseRecoveryCodes reads a WEB_RECOVERY_CODES value.
func ParseRecoveryCodes(s string) (*RecoveryCodes, error) {
	bad := errors.New("isn't a list of recovery code hashes: make new codes with `droptrace web-mfa recovery-codes` or from the web page's Settings")
	f := strings.Split(strings.TrimSpace(s), "$")
	if len(f) != 4 || f[0] != HashScheme {
		return nil, bad
	}
	iter, err := strconv.Atoi(f[1])
	if err != nil || iter < hashMinIter || iter > hashMaxIter {
		return nil, fmt.Errorf("the recovery codes' iterations must be %d to %d", hashMinIter, hashMaxIter)
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(f[2])
	if err != nil || len(salt) < 8 {
		return nil, bad
	}
	rc := &RecoveryCodes{iter: iter, salt: salt}
	for _, k := range strings.Split(f[3], ",") {
		key, err := enc.DecodeString(k)
		if err != nil || len(key) < 16 {
			return nil, bad
		}
		rc.keys = append(rc.keys, key)
	}
	if len(rc.keys) > 50 {
		return nil, bad
	}
	return rc, nil
}

// Len is how many codes there are, used or not.
func (rc *RecoveryCodes) Len() int {
	if rc == nil {
		return 0
	}
	return len(rc.keys)
}

// Match finds a typed recovery code (any case, spaces and dashes ignored)
// and gives its fingerprint, which names it without saying it, for marking
// it used. ok is false when it's none of them.
func (rc *RecoveryCodes) Match(code string) (fingerprint string, ok bool) {
	if rc == nil {
		return "", false
	}
	code = strings.Map(func(r rune) rune {
		switch {
		case r == '-' || r == ' ':
			return -1
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return r
	}, code)
	if len(code) != recoveryLen {
		return "", false
	}
	got := Pbkdf2SHA256([]byte(code), rc.salt, rc.iter, recoveryKeyLen)
	found := -1
	for i, k := range rc.keys {
		if len(k) == len(got) && subtle.ConstantTimeCompare(got, k) == 1 {
			found = i
		}
	}
	if found < 0 {
		return "", false
	}
	return rc.Fingerprint(found), true
}

// Fingerprint names code i for the record of used codes.
func (rc *RecoveryCodes) Fingerprint(i int) string {
	sum := sha256.Sum256(rc.keys[i])
	return hex.EncodeToString(sum[:8])
}

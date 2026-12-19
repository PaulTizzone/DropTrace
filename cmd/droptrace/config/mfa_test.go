// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238's test vectors (SHA-1), cut to six digits.
func TestTOTPCodeRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, c := range []struct {
		at   int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1111111111, "050471"}, {1234567890, "005924"}, {2000000000, "279037"}, {20000000000, "353130"}} {
		if got := TOTPCode(secret, TOTPStep(time.Unix(c.at, 0))); got != c.want {
			t.Errorf("at %d: got %s, want %s", c.at, got, c.want)
		}
	}
}

func TestTOTPMatchWindow(t *testing.T) {
	s, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := ParseTOTPSecret(GroupTOTPSecret(strings.ToLower(s)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_015, 0)
	at := TOTPStep(now)
	for _, d := range []int64{-1, 0, 1} {
		step, ok := TOTPMatch(secret, TOTPCode(secret, at+d), now)
		if !ok || step != at+d {
			t.Errorf("step %+d: got %d %v", d, step, ok)
		}
	}
	for _, d := range []int64{-2, 2} {
		if _, ok := TOTPMatch(secret, TOTPCode(secret, at+d), now); ok {
			t.Errorf("step %+d matched", d)
		}
	}
	code := TOTPCode(secret, at)
	if _, ok := TOTPMatch(secret, code[:3]+" "+code[3:], now); !ok {
		t.Error("a code with a space in it didn't match")
	}
	for _, c := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := TOTPMatch(secret, c, now); ok {
			t.Errorf("%q matched", c)
		}
	}
}

func TestParseTOTPSecret(t *testing.T) {
	for _, bad := range []string{"", "short", "!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!", "ABCDEFGH"} {
		if _, err := ParseTOTPSecret(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	s, _ := NewTOTPSecret()
	if len(s) != 32 {
		t.Errorf("a new secret is %d characters, want 32", len(s))
	}
	if g := GroupTOTPSecret("ABCDEFGHIJ"); g != "ABCD EFGH IJ" {
		t.Errorf("grouped: %q", g)
	}
	if !LooksLikeTOTP("123 456") || LooksLikeTOTP("abcde-fghjk") || LooksLikeTOTP("12345") {
		t.Error("LooksLikeTOTP")
	}
}

func TestTOTPURI(t *testing.T) {
	got := TOTPURI("ABCD EFGH", "paul@nas")
	want := "otpauth://totp/DropTrace:paul@nas?issuer=DropTrace&secret=ABCDEFGH"
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if u := TOTPURI("AB", "a b/c"); !strings.HasPrefix(u, "otpauth://totp/DropTrace:a%20b%2Fc?") {
		t.Errorf("not escaped: %s", u)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, stored, err := NewRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != RecoveryCodeCount {
		t.Fatalf("%d codes", len(codes))
	}
	rc, err := ParseRecoveryCodes(stored)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Len() != RecoveryCodeCount {
		t.Errorf("Len %d", rc.Len())
	}
	seen := map[string]bool{}
	for i, c := range codes {
		if len(c) != 11 || c[5] != '-' || strings.ContainsAny(c, "ilo01") {
			t.Errorf("code %q", c)
		}
		if strings.Contains(stored, strings.ReplaceAll(c, "-", "")) {
			t.Error("a code is stored as it is")
		}
		fp, ok := rc.Match(c)
		if !ok || fp != rc.Fingerprint(i) {
			t.Errorf("code %d didn't match itself", i)
		}
		if seen[fp] {
			t.Error("two codes share a fingerprint")
		}
		seen[fp] = true
		if _, ok := rc.Match(" " + strings.ToUpper(strings.ReplaceAll(c, "-", " ")) + " "); !ok {
			t.Errorf("code %d didn't match typed in capitals with spaces", i)
		}
	}
	for _, bad := range []string{"", "aaaaa-aaaaa", codes[0] + "x", "123456"} {
		if _, ok := rc.Match(bad); ok {
			t.Errorf("%q matched", bad)
		}
	}
	for _, bad := range []string{"", "x", "pbkdf2-sha256$5$AAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAA", "pbkdf2-sha256$20000$AAAAAAAAAAA$!!", "md5$1$2$3"} {
		if _, err := ParseRecoveryCodes(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	var none *RecoveryCodes
	if _, ok := none.Match(codes[0]); ok || none.Len() != 0 {
		t.Error("no codes matched")
	}
}

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testdata/release-sig holds SHA256SUMS signed by openssl, as release.yml
// signs it, with a throwaway test key (test-key.pem; the private key wasn't
// kept), and another key that didn't sign it (other-key.pem). CI checks
// install.ps1 with the same files (packaging/windows/test-install-ps1.ps1).
func readSigTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "release-sig", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReleaseKeyParses(t *testing.T) {
	if _, err := parseReleaseKeys(releaseKeyPEM); err != nil {
		t.Fatal(err)
	}
}

func TestVerifySumsOpenSSLSignature(t *testing.T) {
	sums, sig := readSigTestdata(t, "SHA256SUMS"), readSigTestdata(t, "SHA256SUMS.sig")
	test, err := parseReleaseKeys(readSigTestdata(t, "test-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := parseReleaseKeys(readSigTestdata(t, "other-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifySums(test, sums, sig); err != nil {
		t.Errorf("good signature: %v", err)
	}
	// Either key of a pair being trusted is enough (a key change).
	if err := verifySums(append(other, test...), sums, sig); err != nil {
		t.Errorf("good signature, second key: %v", err)
	}
	if verifySums(other, sums, sig) == nil {
		t.Error("a signature by another key was accepted")
	}
	changed := []byte(strings.Replace(string(sums), "a1621be9", "a1621be8", 1))
	if verifySums(test, changed, sig) == nil {
		t.Error("changed checksums were accepted")
	}
	for _, bad := range [][]byte{nil, {}, sig[:len(sig)-1], append(append([]byte{}, sig...), 0)} {
		if verifySums(test, sums, bad) == nil {
			t.Errorf("a broken signature (%d bytes) was accepted", len(bad))
		}
	}
	// The real release key didn't sign the test data.
	if _, err := checkSignedSHA256("unused", "unused", sums, sig); err == nil {
		t.Error("test data was accepted with the release key")
	}
}

func TestCheckSignedSHA256File(t *testing.T) {
	sums := readSigTestdata(t, "SHA256SUMS")
	test, _ := parseReleaseKeys(readSigTestdata(t, "test-key.pem"))
	if err := verifySums(test, sums, readSigTestdata(t, "SHA256SUMS.sig")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "droptrace-v0.0.0-x64.msi")
	os.WriteFile(f, []byte("DropTrace test file\n"), 0o600)
	if _, err := checkSHA256(f, "droptrace-v0.0.0-x64.msi", string(sums)); err != nil {
		t.Error(err)
	}
	os.WriteFile(f, []byte("DropTrace test file, changed\n"), 0o600)
	if _, err := checkSHA256(f, "droptrace-v0.0.0-x64.msi", string(sums)); err == nil {
		t.Error("a changed file was accepted")
	}
}

func TestParseReleaseKeysRejects(t *testing.T) {
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&p384.PublicKey)
	for name, in := range map[string][]byte{
		"empty":   nil,
		"P-384":   pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}),
		"private": []byte("-----BEGIN EC PRIVATE KEY-----\nAAAA\n-----END EC PRIVATE KEY-----\n"),
		"garbage": pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("nope")}),
	} {
		if _, err := parseReleaseKeys(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The installers carry the key that signs releases now: the first in
// release-key.pem (a second is the next key during a change, docs/SIGNING.md).
func TestInstallersHoldReleaseKey(t *testing.T) {
	blk, _ := pem.Decode(releaseKeyPEM)
	if blk == nil {
		t.Fatal("release-key.pem holds no key")
	}
	want := strings.TrimSpace(string(pem.EncodeToMemory(blk)))
	for _, f := range []string{"../../install.sh", "../../packaging/windows/install.ps1"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.ReplaceAll(string(b), "\r\n", "\n"), want) {
			t.Errorf("%s doesn't hold cmd/droptrace/release-key.pem's key", f)
		}
	}
}

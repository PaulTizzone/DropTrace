// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"archive/zip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRelease serves a release's files over HTTPS, with SHA256SUMS signed by
// a key made for the test, which ReleaseKeyPEM trusts while it runs. files
// are what's served; listed are the checksums written into SHA256SUMS.
func fakeRelease(t *testing.T, files, listed map[string][]byte) *ReleaseInfo {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	oldKey := ReleaseKeyPEM
	ReleaseKeyPEM = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	t.Cleanup(func() { ReleaseKeyPEM = oldKey })

	var sums strings.Builder
	for name, b := range listed {
		h := sha256.Sum256(b)
		sums.WriteString(hex.EncodeToString(h[:]) + " *" + name + "\n")
	}
	h := sha256.Sum256([]byte(sums.String()))
	sig, err := ecdsa.SignASN1(rand.Reader, key, h[:])
	if err != nil {
		t.Fatal(err)
	}
	all := map[string][]byte{"SHA256SUMS": []byte(sums.String()), "SHA256SUMS.sig": sig}
	for n, b := range files {
		all[n] = b
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := all[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	oldClient := httpClient
	httpClient = srv.Client()
	t.Cleanup(func() { httpClient = oldClient })

	info := &ReleaseInfo{Version: "v9.9.9", Assets: map[string]string{}}
	for n := range all {
		info.Assets[n] = srv.URL + "/" + n
	}
	info.Sums, info.SumsSig = info.Assets["SHA256SUMS"], info.Assets["SHA256SUMS.sig"]
	return info
}

func TestDownloadVerified(t *testing.T) {
	prog := []byte("the new program\n")
	good := map[string][]byte{"droptrace-linux-amd64": prog}

	dir := t.TempDir()
	if err := DownloadVerified(fakeRelease(t, good, good), dir, "droptrace-linux-amd64"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "droptrace-linux-amd64")); string(b) != string(prog) {
		t.Errorf("downloaded %q", b)
	}

	// A file that doesn't match SHA256SUMS is refused and removed.
	dir = t.TempDir()
	changed := map[string][]byte{"droptrace-linux-amd64": []byte("something else\n")}
	if DownloadVerified(fakeRelease(t, changed, good), dir, "droptrace-linux-amd64") == nil {
		t.Error("a file that doesn't match SHA256SUMS was accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "droptrace-linux-amd64")); err == nil {
		t.Error("the mismatched file was left behind")
	}

	// SHA256SUMS signed by a key the program doesn't trust.
	info := fakeRelease(t, good, good)
	ReleaseKeyPEM = readSigTestdata(t, "other-key.pem")
	if DownloadVerified(info, t.TempDir(), "droptrace-linux-amd64") == nil {
		t.Error("checksums signed by another key were accepted")
	}

	// A file the release doesn't have, or one SHA256SUMS doesn't list.
	if DownloadVerified(fakeRelease(t, good, good), t.TempDir(), "droptrace-gui-linux-amd64") == nil {
		t.Error("a missing file was accepted")
	}
	if DownloadVerified(fakeRelease(t, good, map[string][]byte{}), t.TempDir(), "droptrace-linux-amd64") == nil {
		t.Error("a file SHA256SUMS doesn't list was accepted")
	}

	// No signature at all.
	info = fakeRelease(t, good, good)
	info.SumsSig = ""
	if DownloadVerified(info, t.TempDir(), "droptrace-linux-amd64") == nil {
		t.Error("a release without SHA256SUMS.sig was accepted")
	}
}

// Each way the download fails is named for the system log's UPDATE FAILED.
func TestFailReason(t *testing.T) {
	prog := []byte("the new program\n")
	good := map[string][]byte{"droptrace-linux-amd64": prog}
	reason := func(info *ReleaseInfo, name string) string {
		err := DownloadVerified(info, t.TempDir(), name)
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		return FailReason(err)
	}
	if r := reason(fakeRelease(t, map[string][]byte{"droptrace-linux-amd64": []byte("changed\n")}, good), "droptrace-linux-amd64"); r != "check" {
		t.Errorf("a mismatched file: %q", r)
	}
	if r := reason(fakeRelease(t, good, good), "droptrace-gui-linux-amd64"); r != "missing" {
		t.Errorf("a file the release lacks: %q", r)
	}
	info := fakeRelease(t, good, good)
	info.SumsSig = ""
	if r := reason(info, "droptrace-linux-amd64"); r != "check" {
		t.Errorf("no signature: %q", r)
	}
	info = fakeRelease(t, good, good)
	info.Assets["droptrace-linux-amd64"] += "-gone" // the server answers 404
	if r := reason(info, "droptrace-linux-amd64"); r != "download" {
		t.Errorf("a failed download: %q", r)
	}
}

func TestExtractFiles(t *testing.T) {
	src := filepath.Join(t.TempDir(), "DropTrace-v9.9.9-x64.zip")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range map[string]string{"droptrace.exe": "cli", "droptrace-gui.exe": "gui", "LICENSE.txt": "mit", "sub/droptrace.exe": "no"} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()

	dir := t.TempDir()
	if err := ExtractFiles(src, dir, "droptrace.exe", "droptrace-gui.exe"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "droptrace.exe")); string(b) != "cli" {
		t.Errorf("droptrace.exe is %q, not the top-level one", b)
	}
	if left, _ := os.ReadDir(dir); len(left) != 2 {
		t.Errorf("extracted %d files, want only the 2 asked for", len(left))
	}
	if ExtractFiles(src, t.TempDir(), "WebView2Loader.dll") == nil {
		t.Error("a file missing from the ZIP was accepted")
	}
}

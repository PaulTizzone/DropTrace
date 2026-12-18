// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// In Docker /config is read-only, so the certificate is in /data, as it was
// before Docker had profiles: one for every profile, and an update keeps it.
func TestDockerCertificateInData(t *testing.T) {
	old, oldLogs := platform.Packaging, config.DockerLogRoot
	defer func() { platform.Packaging, config.DockerLogRoot = old, oldLogs }()
	platform.Packaging, config.DockerLogRoot = "docker", "/data"
	cert, key := SelfSignedPaths(&config.Config{LogDir: "/data/work"})
	if cert != filepath.Join("/data", config.CertFileName) || key != filepath.Join("/data", config.KeyFileName) {
		t.Errorf("certificate %s, key %s", cert, key)
	}
}

func TestSelfSignedCertificate(t *testing.T) {
	c, k, err := makeSelfSigned(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(c, k)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(c)
	cert, _ := x509.ParseCertificate(blk.Bytes)
	if cert.NotAfter.Before(time.Now().AddDate(config.CertYears, 0, -1)) {
		t.Errorf("valid only until %v", cert.NotAfter)
	}
	if err := cert.VerifyHostname("localhost"); err != nil {
		t.Error(err)
	}
	if err := cert.VerifyHostname("127.0.0.1"); err != nil {
		t.Error(err)
	}
	_ = pair
}

func TestEnsureSelfSignedWritesOnceWithAPrivateKey(t *testing.T) {
	config.CfgExplicit = true
	defer func() { config.CfgExplicit = false }()
	dir := t.TempDir()
	cfg, _ := config.BuildConfig(map[string]string{"LOG_DIR": dir, "WEB_PORT": "443"}, false)
	if made, err := EnsureSelfSigned(cfg); err != nil || !made {
		t.Fatalf("made %v err %v", made, err)
	}
	fi, err := os.Stat(filepath.Join(dir, config.KeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 { // Windows: an ACL, not mode bits
		t.Errorf("key mode %v", fi.Mode().Perm())
	}
	before, _ := os.ReadFile(filepath.Join(dir, config.CertFileName))
	if made, _ := EnsureSelfSigned(cfg); made {
		t.Error("made a second certificate")
	}
	after, _ := os.ReadFile(filepath.Join(dir, config.CertFileName))
	if string(before) != string(after) {
		t.Error("the certificate changed")
	}
	if s, err := CertSummary(cfg); err != nil || !strings.Contains(s, "self-signed") {
		t.Errorf("summary %q err %v", s, err)
	}
	off, _ := config.BuildConfig(map[string]string{"LOG_DIR": t.TempDir(), "WEB_TLS": "off"}, false)
	if made, _ := EnsureSelfSigned(off); made {
		t.Error("made a certificate with WEB_TLS off")
	}
}

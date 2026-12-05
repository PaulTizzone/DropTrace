package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// HTTPS for the web page. With WEB_TLS on and no WEB_CERT / WEB_KEY, the page
// uses a self-signed certificate made for this machine: its hostname and the
// addresses it has when the certificate is made, valid for 10 years. It's made
// once, by install (or `droptrace cert renew`, or the first start that can
// write it), and never replaced by itself, since every new one brings the
// browser's warning back. One per machine, not per profile.

const (
	certFileName = "web-cert.pem"
	keyFileName  = "web-key.pem"
	certYears    = 10
)

// certDir is where the self-signed certificate lives: the config root, or
// beside the logs when a config is given directly (Docker, whose /config may
// be read-only).
func certDir(cfg *Config) string {
	if cfgExplicit || userMode() {
		return cfg.LogDir
	}
	return configRoot()
}

func selfSignedPaths(cfg *Config) (cert, key string) {
	d := certDir(cfg)
	return filepath.Join(d, certFileName), filepath.Join(d, keyFileName)
}

// webCertPaths are the certificate and key the page uses: the person's own,
// or the self-signed pair.
func webCertPaths(cfg *Config) (cert, key string, own bool) {
	if cfg.WebCert != "" {
		return cfg.WebCert, cfg.WebKey, true
	}
	c, k := selfSignedPaths(cfg)
	return c, k, false
}

// ensureSelfSigned makes the self-signed certificate if it isn't there yet
// (install and the first start). It does nothing with WEB_TLS off or the
// person's own certificate.
func ensureSelfSigned(cfg *Config) (made bool, err error) {
	if !cfg.WebTLS || cfg.WebCert != "" {
		return false, nil
	}
	certPath, keyPath := selfSignedPaths(cfg)
	if fileExists(certPath) && fileExists(keyPath) {
		return false, nil
	}
	return true, writeSelfSigned(certPath, keyPath)
}

// writeSelfSigned makes a new key and certificate and saves them. The key
// gets secrets.conf's permissions: administrators and the service only.
func writeSelfSigned(certPath, keyPath string) error {
	certPEM, keyPEM, err := makeSelfSigned(time.Now())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(certPath), 0o755); err != nil {
		return err
	}
	tmp := keyPath + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, keyPEM, 0o600); err != nil {
		return err
	}
	if err := protectSecretFile(tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("protecting %s: %v", keyPath, err)
	}
	if err := replaceFile(tmp, keyPath); err != nil {
		return err
	}
	if err := os.WriteFile(certPath+".new", certPEM, 0o644); err != nil {
		return err
	}
	return replaceFile(certPath+".new", certPath)
}

// makeSelfSigned is an ECDSA P-256 key and a certificate for this machine's
// names and addresses.
func makeSelfSigned(now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, err
	}
	host, _ := os.Hostname()
	names := []string{"localhost"}
	if host != "" {
		names = append(names, host)
		if !strings.Contains(host, ".") {
			names = append(names, host+".local", host+".lan")
		}
	}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
				ips = append(ips, n.IP)
			}
		}
	}
	cn := host
	if cn == "" {
		cn = "DropTrace"
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"DropTrace (self-signed)"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(certYears, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              names,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), nil
}

// webTLSConfig loads the page's certificate. When the self-signed pair is
// missing and can't be written (the service can't write the config folder),
// it makes one in memory for this run and says so: install or
// `droptrace cert renew` saves one that lasts.
func webTLSConfig(cfg *Config) (*tls.Config, string, error) {
	certPath, keyPath, own := webCertPaths(cfg)
	note := ""
	if !own {
		if _, err := ensureSelfSigned(cfg); err != nil && !(fileExists(certPath) && fileExists(keyPath)) {
			c, k, e := makeSelfSigned(time.Now())
			if e != nil {
				return nil, "", e
			}
			pair, e := tls.X509KeyPair(c, k)
			if e != nil {
				return nil, "", e
			}
			note = fmt.Sprintf("couldn't save a self-signed certificate (%v), so this run uses a temporary one: run \"%s cert renew\" as root/administrator", err, progName)
			return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, note, nil
		}
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, "", fmt.Errorf("can't load the web page's certificate (%s, %s): %v", certPath, keyPath, err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, note, nil
}

// certSummary describes the certificate the page uses, for `check` and
// `cert show`: whose, until when, its SHA-256 fingerprint and its names.
func certSummary(cfg *Config) (string, error) {
	certPath, _, own := webCertPaths(cfg)
	b, err := os.ReadFile(certPath)
	if err != nil {
		return "", err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return "", errors.New("not a PEM certificate")
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return "", err
	}
	kind := "self-signed"
	if own {
		kind = "your own (WEB_CERT)"
	}
	sum := sha256.Sum256(c.Raw)
	var fp []string
	for _, x := range sum {
		fp = append(fp, fmt.Sprintf("%02X", x))
	}
	var names []string
	names = append(names, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		names = append(names, ip.String())
	}
	left := time.Until(c.NotAfter)
	warn := ""
	if left < 30*24*time.Hour {
		warn = " (renew it soon)"
	}
	if left < 0 {
		warn = " (EXPIRED)"
	}
	return fmt.Sprintf("%s certificate %s, valid until %s%s\n  for: %s\n  SHA-256 fingerprint: %s",
		kind, certPath, c.NotAfter.Local().Format(dayFormat), warn, strings.Join(names, ", "), strings.Join(fp, ":")), nil
}

// cmdCert is `droptrace cert [show | renew]`.
func cmdCert(cfgPath string, opts []string) int {
	cfg := mustConfig(cfgPath)
	what := "show"
	if len(opts) > 0 {
		what = opts[0]
	}
	switch what {
	case "show":
		if !cfg.WebTLS {
			fmt.Println("WEB_TLS is off: the web page is plain HTTP, with no certificate.")
			return 0
		}
		s, err := certSummary(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: no certificate yet (%v). Run \"%s cert renew\" as root/administrator, or start the service.\n", progName, err, progName)
			return 1
		}
		fmt.Println("The web page uses the " + s)
		return 0
	case "renew":
		if cfg.WebCert != "" {
			fmt.Fprintf(os.Stderr, "%s: WEB_CERT names your own certificate; renew that with whoever issued it.\n", progName)
			return 1
		}
		certPath, keyPath := selfSignedPaths(cfg)
		if err := writeSelfSigned(certPath, keyPath); err != nil {
			fmt.Fprintf(os.Stderr, "%s: making the certificate failed: %v (run this as root/administrator)\n", progName, err)
			return 1
		}
		s, _ := certSummary(cfg)
		fmt.Println("Made a new " + s)
		fmt.Printf("Restart the service to use it (%s restart). Browsers will warn about it once, as a new certificate.\n", progName)
		return 0
	}
	fmt.Fprintf(os.Stderr, "%s: usage: %s cert [show | renew]\n", progName, progName)
	return 2
}

// SPDX-License-Identifier: GPL-3.0-or-later

//go:build testrelease

package update

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// UseTestSource points the update checks and updates at a stand-in for
// GitHub's releases, with its own release key and certificate authority, so a
// whole update can be tested without publishing one. Only a build with the
// testrelease tag has it (packaging/testrelease); no release does.
func UseTestSource(api string, key, ca []byte) {
	releasesAPI, ReleaseKeyPEM = api, key
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	httpClient = &http.Client{Timeout: httpClient.Timeout, CheckRedirect: netprobe.NoDowngrade,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
}

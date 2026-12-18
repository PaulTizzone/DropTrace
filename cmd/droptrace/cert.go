// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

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
		s, err := system.CertSummary(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: no certificate yet (%v). Run \"%s cert renew\" as root/administrator, or start the service.\n", about.Name, err, about.Name)
			return 1
		}
		fmt.Println("The web page uses the " + s)
		return 0
	case "renew":
		if cfg.WebCert != "" {
			fmt.Fprintf(os.Stderr, "%s: WEB_CERT names your own certificate; renew that with whoever issued it.\n", about.Name)
			return 1
		}
		certPath, keyPath := system.SelfSignedPaths(cfg)
		if err := system.WriteSelfSigned(certPath, keyPath); err != nil {
			fmt.Fprintf(os.Stderr, "%s: making the certificate failed: %v (run this as root/administrator)\n", about.Name, err)
			return 1
		}
		s, _ := system.CertSummary(cfg)
		fmt.Println("Made a new " + s)
		fmt.Printf("Restart the service to use it (%s restart). Browsers will warn about it once, as a new certificate.\n", about.Name)
		return 0
	}
	fmt.Fprintf(os.Stderr, "%s: usage: %s cert [show | renew]\n", about.Name, about.Name)
	return 2
}

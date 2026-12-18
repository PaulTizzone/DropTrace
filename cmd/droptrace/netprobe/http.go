// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"errors"
	"net/http"
)

// NoDowngrade follows a webhook's redirects only while they stay on HTTPS
// (or on plain HTTP if that's what the URL was), at most 5 of them.
func NoDowngrade(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return errors.New("redirected from HTTPS to plain HTTP, so it wasn't followed")
	}
	return nil
}

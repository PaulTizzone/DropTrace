// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"strings"
	"sync"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// webCredentials checks the web page's login. The hash is slow on purpose,
// and a browser sends the login with every request (the dashboard refreshes
// each second), so a login that matched is remembered, as a SHA-256 of the
// user and password, while this process runs. Wrong logins always take the
// slow path, and count towards the lockout.
type webCredentials struct {
	user  [32]byte
	hash  *config.PasswordHash
	plain [32]byte // a password given in the clear (DT_WEB_PASSWORD, or an old config)
	mu    sync.Mutex
	good  map[[32]byte]bool
}

func NewWebCredentials(user, hash, plain string) *webCredentials {
	w := &webCredentials{user: sha256.Sum256([]byte(user)), good: map[[32]byte]bool{}}
	if h, err := config.ParsePasswordHash(hash); err == nil && hash != "" {
		w.hash = h
	} else {
		w.plain = sha256.Sum256([]byte(plain))
	}
	return w
}

func (w *webCredentials) Check(user, password string) bool {
	u := sha256.Sum256([]byte(user))
	uOK := subtle.ConstantTimeCompare(u[:], w.user[:]) == 1
	if w.hash == nil {
		p := sha256.Sum256([]byte(password))
		return uOK && subtle.ConstantTimeCompare(p[:], w.plain[:]) == 1
	}
	key := sha256.Sum256([]byte(user + "\x00" + password))
	w.mu.Lock()
	known := w.good[key]
	w.mu.Unlock()
	if known {
		return true
	}
	if !uOK || !w.hash.Matches(password) {
		return false
	}
	w.mu.Lock()
	if len(w.good) < 16 { // one or two people's browsers
		w.good[key] = true
	}
	w.mu.Unlock()
	return true
}

// WebUserProblem says what's wrong with a user name for the web page's login,
// or "". HTTP basic auth can't carry a colon, and a line break would end the
// setting's line.
func WebUserProblem(u string) string {
	switch {
	case u == "":
		return "the user name can't be empty"
	case strings.ContainsAny(u, ":\r\n"):
		return "the user name can't contain a colon or a line break"
	}
	return ""
}

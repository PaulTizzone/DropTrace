// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Two-step sign-in (#109): after the password, a code from an authenticator
// app (WEB_TOTP_SECRET) or one of the one-time recovery codes
// (WEB_RECOVERY_CODES). Only the web page's sign-in asks for it: /metrics
// stays password-only (Prometheus can't type a code), and the desktop app
// and the command line have no login of their own.
//
// A code works once: the step of the last one used, and which recovery
// codes have been used, are kept in mfaStateFile in the logs folder (the
// service's own), so a restart doesn't make them usable again.

// mfaStateFile is the record of used codes, in config.LogRoot().
const mfaStateFile = ".web-mfa.json"

// mfaStateFormat is that file's format.
const mfaStateFormat = 1

type mfaState struct {
	Format int      `json:"format"`
	Step   int64    `json:"step"`           // the last authenticator code's step
	Used   []string `json:"used,omitempty"` // used recovery codes' fingerprints
}

// mfa checks the second step's codes, for the service's sign-in.
type mfa struct {
	secret []byte
	codes  *config.RecoveryCodes
	path   string // the state file
	now    func() time.Time
	mu     sync.Mutex
	last   int64
	used   map[string]bool
	stale  string // why the state file couldn't be read: recovery codes are refused
}

// newMFA is the configured two-step sign-in, or nil when it's off. A bad
// secret is refused before this (config's checks).
func newMFA(cfg *config.Config, dir string) *mfa {
	if cfg.WebTOTP == "" {
		return nil
	}
	secret, err := config.ParseTOTPSecret(cfg.WebTOTP)
	if err != nil {
		return nil
	}
	m := &mfa{secret: secret, path: filepath.Join(dir, mfaStateFile), now: time.Now, used: map[string]bool{}}
	if cfg.WebRecovery != "" {
		m.codes, _ = config.ParseRecoveryCodes(cfg.WebRecovery)
	}
	m.load()
	return m
}

func (m *mfa) load() {
	f, err := platform.OpenNoFollow(m.path, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		m.stale = err.Error()
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	var st mfaState
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	switch {
	case err != nil:
		m.stale = "it's damaged"
	case st.Format != mfaStateFormat:
		m.stale = fmt.Sprintf("it's in format %d, and this version reads format %d", st.Format, mfaStateFormat)
	default:
		m.last = st.Step
		for _, u := range st.Used {
			m.used[u] = true
		}
	}
}

// save writes the state; the caller holds m.mu. Only the current codes'
// fingerprints are kept.
func (m *mfa) save() error {
	st := mfaState{Format: mfaStateFormat, Step: m.last}
	for i := 0; i < m.codes.Len(); i++ {
		if fp := m.codes.Fingerprint(i); m.used[fp] {
			st.Used = append(st.Used, fp)
		}
	}
	b, _ := json.Marshal(st)
	tmp := m.path + ".new"
	os.Remove(tmp)
	f, err := platform.OpenNoFollow(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, m.path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// MFALeft is how many of two-step sign-in's recovery codes are left, and
// how many were made, for `droptrace web-mfa`.
func MFALeft(cfg *config.Config) (left, total int) {
	m := newMFA(cfg, config.LogRoot())
	if m == nil {
		return 0, 0
	}
	return m.left(), m.codes.Len()
}

// left is how many recovery codes haven't been used.
func (m *mfa) left() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for i := 0; i < m.codes.Len(); i++ {
		if !m.used[m.codes.Fingerprint(i)] {
			n++
		}
	}
	return n
}

// check takes a code typed at the second step: six digits from the app, or
// a recovery code. ok says it was right; then how says which it was, for
// the sign-in log, and otherwise why says what was wrong (never the code).
// Each code works once.
func (m *mfa) check(code string) (how, why string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if config.LooksLikeTOTP(code) {
		step, match := config.TOTPMatch(m.secret, code, m.now())
		switch {
		case !match:
			return "", "wrong code", false
		case step <= m.last:
			return "", "a code that was already used", false
		}
		m.last = step
		m.save() // a code is still refused twice while the service runs
		return "with the authenticator app", "", true
	}
	fp, match := m.codes.Match(code)
	switch {
	case !match:
		return "", "wrong recovery code", false
	case m.used[fp]:
		return "", "a recovery code that was already used", false
	case m.stale != "":
		return "", "a recovery code, refused: the record of used codes (" + m.path + ") can't be read: " + m.stale, false
	}
	m.used[fp] = true
	if err := m.save(); err != nil {
		delete(m.used, fp)
		return "", "a recovery code, refused: it couldn't be marked used (" + err.Error() + ")", false
	}
	n := 0
	for i := 0; i < m.codes.Len(); i++ {
		if !m.used[m.codes.Fingerprint(i)] {
			n++
		}
	}
	return fmt.Sprintf("with a recovery code (%d left)", n), "", true
}

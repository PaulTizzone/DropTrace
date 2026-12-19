// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/qr"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// Setting up two-step sign-in from the web page's Settings (#109). Each step
// needs a signed-in session over HTTPS and the page's own POST checks
// (webGuard), and is tied to the session that started it:
//
//	mfa-start  {password}        while it's off: a new secret, as a QR code and as text
//	mfa-verify {code}            a code from the app for that secret: then the recovery codes
//	mfa-codes  {password, code}  while it's on: new recovery codes
//	mfa-save   {}                saves what mfa-verify or mfa-codes made (the helper, then a restart)
//	mfa-off    {password, code}  turns it off
//
// Nothing is saved until mfa-save, after the person has seen the recovery
// codes. Wrong passwords and codes count towards the lockout. On the
// computer itself, `droptrace web-mfa` does the same without the web page.

// mfaSetupTime is how long a setup waits between its steps.
const mfaSetupTime = 10 * time.Minute

// mfaSetup is one session's setup in progress.
type mfaSetup struct {
	at       time.Time
	secret   string // set up: the new secret; new codes: ""
	verified bool   // a code for it was typed (or, for new codes, the code)
	stored   string // the recovery codes' hashes, once made
}

type mfaSetups struct {
	mu sync.Mutex
	m  map[[32]byte]*mfaSetup
}

func (s *mfaSetups) get(key [32]byte) *mfaSetup {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.m[key]
	if v != nil && time.Since(v.at) > mfaSetupTime {
		delete(s.m, key)
		v = nil
	}
	return v
}

func (s *mfaSetups) put(key [32]byte, v *mfaSetup) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[[32]byte]*mfaSetup{}
	}
	for k, o := range s.m {
		if time.Since(o.at) > mfaSetupTime {
			delete(s.m, k)
		}
	}
	s.m[key] = v
}

func (s *mfaSetups) drop(key [32]byte) {
	s.mu.Lock()
	delete(s.m, key)
	s.mu.Unlock()
}

// MFAState is two-step sign-in's state, for the Settings page.
type MFAState struct {
	On    bool `json:"on"`
	Left  int  `json:"left"`  // recovery codes not used yet
	Total int  `json:"total"` // recovery codes made
}

func (a *App) mfaState() *MFAState {
	if a.mfa == nil {
		return &MFAState{}
	}
	return &MFAState{On: true, Left: a.mfa.left(), Total: a.mfa.codes.Len()}
}

// mfaAccount is the account's name in the authenticator app: user@host.
func (s *webSaver) mfaAccount() string {
	host, _ := os.Hostname()
	if host == "" {
		return s.user
	}
	return s.user + "@" + host
}

// mfaStep answers one of the steps above.
func (s *webSaver) mfaStep(r *http.Request, what string, in map[string]any) map[string]any {
	str := func(k string) string { v, _ := in[k].(string); return v }
	out := map[string]any{}
	fail := func(msg string) map[string]any { out["error"] = msg; return out }
	if r.TLS == nil {
		return fail("two-step sign-in can be set up from the web page only over HTTPS: use `droptrace web-mfa` on the computer itself")
	}
	key, ok := s.sess.key(r)
	if !ok {
		return fail("signed out: sign in again")
	}
	ip := s.lock.client(r)
	if left := s.lock.locked(ip, time.Now()); left > 0 {
		return fail(lockedText(left))
	}
	// password checks the password typed again, as the sign-in does.
	password := func() bool {
		if s.creds.Check(s.user, str("password")) {
			return true
		}
		s.lock.signIns().wrong(ip, "wrong password (two-step sign-in's settings)")
		s.lock.failed(ip, time.Now())
		return false
	}
	// code checks a code from the app, or a recovery code, for the secret
	// in use.
	code := func() bool {
		if s.mfa == nil {
			return false
		}
		_, why, ok := s.mfa.check(str("code"))
		if !ok {
			s.lock.signIns().wrong(ip, why+" (two-step sign-in's settings)")
			s.lock.failed(ip, time.Now())
		}
		return ok
	}
	switch what {
	case "mfa-start":
		if s.mfa != nil {
			return fail("two-step sign-in is already on")
		}
		if !password() {
			return fail("wrong password")
		}
		secret, err := config.NewTOTPSecret()
		if err != nil {
			return fail(err.Error())
		}
		s.setups.put(key, &mfaSetup{at: time.Now(), secret: secret})
		uri := config.TOTPURI(secret, s.mfaAccount())
		out["ok"], out["secret"], out["uri"], out["account"] = true, config.GroupTOTPSecret(secret), uri, s.mfaAccount()
		if c, err := qr.Encode([]byte(uri)); err == nil {
			out["qr"] = c.Rows()
		}
	case "mfa-verify":
		st := s.setups.get(key)
		if st == nil || st.secret == "" {
			return fail("the setup took too long: start again")
		}
		b, _ := config.ParseTOTPSecret(st.secret)
		if _, ok := config.TOTPMatch(b, str("code"), time.Now()); !ok {
			s.lock.signIns().wrong(ip, "wrong code (setting up two-step sign-in)")
			s.lock.failed(ip, time.Now())
			return fail("that isn't the code the app shows now: check the time on this computer and your phone")
		}
		codes, stored, err := config.NewRecoveryCodes()
		if err != nil {
			return fail(err.Error())
		}
		st.verified, st.stored = true, stored
		out["ok"], out["codes"] = true, codes
	case "mfa-codes":
		if s.mfa == nil {
			return fail("two-step sign-in is off")
		}
		if !password() {
			return fail("wrong password")
		}
		if !code() {
			return fail("wrong code")
		}
		codes, stored, err := config.NewRecoveryCodes()
		if err != nil {
			return fail(err.Error())
		}
		s.setups.put(key, &mfaSetup{at: time.Now(), verified: true, stored: stored})
		out["ok"], out["codes"] = true, codes
	case "mfa-save":
		st := s.setups.get(key)
		if st == nil || !st.verified {
			return fail("the setup took too long: start again")
		}
		changes := map[string]string{"WEB_RECOVERY_CODES": st.stored}
		if st.secret != "" {
			changes["WEB_TOTP_SECRET"] = st.secret
		}
		res := s.mfaSave(r, changes, out)
		if res["ok"] == true {
			s.setups.drop(key)
		}
		return res
	case "mfa-off":
		if s.mfa == nil {
			return fail("two-step sign-in is already off")
		}
		if !password() {
			return fail("wrong password")
		}
		if !code() {
			return fail("wrong code")
		}
		return s.mfaSave(r, map[string]string{"WEB_TOTP_SECRET": "", "WEB_RECOVERY_CODES": ""}, out)
	default:
		return fail("the web page can't do that")
	}
	return out
}

// mfaSave has the helper save two-step sign-in's settings; the service then
// restarts, which signs everyone out.
func (s *webSaver) mfaSave(r *http.Request, changes map[string]string, out map[string]any) map[string]any {
	by := s.user + " from " + s.lock.client(r)
	res, err := s.submit(r.Context(), system.WebSaveRequest{Kind: system.WebSaveMFA, Profile: config.ProfileOf(s.a.Path()), Changes: changes, By: by})
	switch {
	case err != nil:
		out["error"] = err.Error()
	case len(res.Errors) > 0:
		for _, v := range res.Errors {
			out["error"] = v
		}
	case !res.OK:
		out["error"] = res.Error
	default:
		out["ok"], out["restarting"] = true, res.Restart
	}
	return out
}

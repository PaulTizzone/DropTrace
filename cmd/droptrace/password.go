package main

// The web page's password is stored as a salted PBKDF2-SHA256 hash
// (WEB_PASSWORD_HASH in secrets.conf), so someone who gets hold of the file
// doesn't learn the password. PBKDF2 is written out here on crypto/hmac:
// Go's own crypto/pbkdf2 needs Go 1.24, and DropTrace builds with 1.22.
//
// A hash is pbkdf2-sha256$<iterations>$<salt>$<key>, the salt and key in
// unpadded standard base64. `droptrace web-password` (or `set WEB_PASSWORD=`)
// writes it; a person can also paste one in by hand.

import (
	"bufio"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

const (
	hashScheme     = "pbkdf2-sha256"
	hashIterations = 600000 // OWASP's figure for PBKDF2-SHA256 (2023)
	hashMinIter    = 10000
	hashMaxIter    = 10000000
)

// pbkdf2SHA256 is RFC 8018's PBKDF2 with HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	out := make([]byte, 0, keyLen)
	buf := make([]byte, 4)
	for block := uint32(1); len(out) < keyLen; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(buf, block)
		prf.Write(buf)
		u := prf.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

// hashPassword makes a WEB_PASSWORD_HASH value for a password.
func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := pbkdf2SHA256([]byte(password), salt, hashIterations, 32)
	enc := base64.RawStdEncoding
	return hashScheme + "$" + strconv.Itoa(hashIterations) + "$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(key), nil
}

// passwordHash is a parsed WEB_PASSWORD_HASH.
type passwordHash struct {
	iter      int
	salt, key []byte
}

// parsePasswordHash reads a WEB_PASSWORD_HASH value.
func parsePasswordHash(s string) (*passwordHash, error) {
	f := strings.Split(strings.TrimSpace(s), "$")
	if len(f) != 4 || f[0] != hashScheme {
		return nil, fmt.Errorf("isn't a password hash (%s$iterations$salt$key): set the password with `droptrace web-password`", hashScheme)
	}
	iter, err := strconv.Atoi(f[1])
	if err != nil || iter < hashMinIter || iter > hashMaxIter {
		return nil, fmt.Errorf("the hash's iterations must be %d to %d", hashMinIter, hashMaxIter)
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(f[2])
	key, err2 := enc.DecodeString(f[3])
	if err1 != nil || err2 != nil || len(salt) < 8 || len(key) < 16 {
		return nil, fmt.Errorf("the hash's salt or key isn't valid base64 of the right length")
	}
	return &passwordHash{iter: iter, salt: salt, key: key}, nil
}

func (h *passwordHash) matches(password string) bool {
	got := pbkdf2SHA256([]byte(password), h.salt, h.iter, len(h.key))
	return subtle.ConstantTimeCompare(got, h.key) == 1
}

// webCredentials checks the web page's login. The hash is slow on purpose,
// and a browser sends the login with every request (the dashboard refreshes
// each second), so a login that matched is remembered, as a SHA-256 of the
// user and password, while this process runs. Wrong logins always take the
// slow path, and count towards the lockout.
type webCredentials struct {
	user  [32]byte
	hash  *passwordHash
	plain [32]byte // a password given in the clear (DT_WEB_PASSWORD, or an old config)
	mu    sync.Mutex
	good  map[[32]byte]bool
}

func newWebCredentials(user, hash, plain string) *webCredentials {
	w := &webCredentials{user: sha256.Sum256([]byte(user)), good: map[[32]byte]bool{}}
	if h, err := parsePasswordHash(hash); err == nil && hash != "" {
		w.hash = h
	} else {
		w.plain = sha256.Sum256([]byte(plain))
	}
	return w
}

func (w *webCredentials) check(user, password string) bool {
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
	if !uOK || !w.hash.matches(password) {
		return false
	}
	w.mu.Lock()
	if len(w.good) < 16 { // one or two people's browsers
		w.good[key] = true
	}
	w.mu.Unlock()
	return true
}

// cmdWebPassword is `droptrace web-password [--user NAME] [--stdin] [--print]`:
// it asks for the web page's password twice without showing it (or reads one
// line from standard input, for scripts) and saves its hash, as `set` does,
// with WEB_USER in the same save. The user name is --user's, else WEB_USER's;
// with neither it asks for one (#9). With --print it only prints the hash, to
// paste into secrets.conf or DT_WEB_PASSWORD_HASH yourself.
func cmdWebPassword(cfgPath string, opts []string) int {
	const usage = "usage: web-password [--user NAME] [--stdin] [--print]"
	fromStdin, printOnly := false, false
	user, userGiven := "", false
	for i := 0; i < len(opts); i++ {
		switch o := opts[i]; {
		case o == "--stdin" || o == "-":
			fromStdin = true
		case o == "--print":
			printOnly = true
		case o == "--user" && i+1 < len(opts):
			i++
			user, userGiven = opts[i], true
		case strings.HasPrefix(o, "--user="):
			user, userGiven = strings.TrimPrefix(o, "--user="), true
		default:
			fmt.Fprintf(os.Stderr, "%s: %s\n", progName, usage)
			return 2
		}
	}
	if userGiven && printOnly {
		fmt.Fprintf(os.Stderr, "%s: --print only prints the password's hash: leave out --user\n", progName)
		return 2
	}
	in := bufio.NewReader(os.Stdin)
	line := func() (string, error) {
		s, err := in.ReadString('\n')
		if err != nil && (err != io.EOF || s == "") {
			return "", err
		}
		return strings.TrimRight(s, "\r\n"), nil
	}
	if !printOnly && !userGiven {
		cur, _, _ := fileValues(cfgPath)
		user = cur["WEB_USER"]
		if strings.TrimSpace(user) == "" {
			if fromStdin {
				fmt.Fprintf(os.Stderr, "%s: WEB_USER isn't set: add --user NAME\n", progName)
				return 2
			}
			fmt.Print("User name for the web page: ")
			s, err := line()
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
				return 2
			}
			user = s
		}
	}
	user = strings.TrimSpace(user)
	if !printOnly {
		if msg := webUserProblem(user); msg != "" {
			fmt.Fprintf(os.Stderr, "%s: %s\n", progName, msg)
			return 2
		}
	}
	var pw string
	if fromStdin {
		s, err := line()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: reading the password: %v\n", progName, err)
			return 2
		}
		pw = s
	} else {
		a, err := typeNewPassword(os.Stdin, os.Stdout, line)
		if err == errPasswordsDiffer {
			fmt.Fprintln(os.Stderr, "The two passwords don't match; nothing was changed.")
			return 2
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 2
		}
		pw = a
	}
	if strings.TrimSpace(pw) == "" {
		fmt.Fprintln(os.Stderr, "The password can't be empty. To turn the login off, set WEB_USER= (empty) and WEB_PASSWORD_HASH= (empty).")
		return 2
	}
	if printOnly {
		h, err := hashPassword(pw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 1
		}
		fmt.Println(h)
		return 0
	}
	// Hand it to `set` on its standard input, never a command line.
	r, w, err := os.Pipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
		return 1
	}
	go func() {
		fmt.Fprintf(w, "WEB_USER=%s\n%s=%s\n", user, plainPasswordKey, pw)
		w.Close()
	}()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old; r.Close() }()
	return platformCommands["set"](cfgPath, []string{"--stdin"})
}

var errPasswordsDiffer = errors.New("the two passwords don't match")

// typeNewPassword asks for a new password twice on the terminal in, without
// showing it.
func typeNewPassword(in *os.File, out io.Writer, line func() (string, error)) (string, error) {
	fmt.Fprint(out, "New password for the web page: ")
	a, err := withoutEchoOn(in, out, line)
	if err != nil {
		return "", err
	}
	fmt.Fprint(out, "Type it again: ")
	b, err := withoutEchoOn(in, out, line)
	if err != nil {
		return "", err
	}
	if a != b {
		return "", errPasswordsDiffer
	}
	return a, nil
}

// askWebLoginAtInstall (#28): when the install leaves the web page on with no
// login (and WEB_NO_LOGIN isn't yes) and someone's at a terminal, it asks for
// one and adds WEB_USER and the password to the install's settings, which
// save the password only as its hash in secrets.conf. With no terminal, or a
// login already set, it asks nothing and the install's last lines say how to
// set it. An empty user name skips it.
func askWebLoginAtInstall(cfgPath string, overrides map[string]string) {
	cur, _, _ := fileValues(cfgPath)
	cfg, err := buildConfig(mergeValues(cur, overrides), false)
	if err != nil || !webNeedsLogin(cfg) {
		return
	}
	in, out, closeIt, ok := installTerminal()
	if !ok {
		return
	}
	defer closeIt()
	user, pw, ok := askWebLogin(in, out, cfg.WebUser)
	if ok {
		overrides["WEB_USER"] = user
		overrides[plainPasswordKey] = pw
	}
}

// installTerminal is openTerminal; tests swap it so they never wait on a
// real one.
var installTerminal = openTerminal

// askWebLogin asks on a terminal for the web page's user name (suggesting
// the current one) and a password, up to three tries. ok is false when the
// person skips it or doesn't manage it.
func askWebLogin(in *os.File, out io.Writer, current string) (user, pw string, ok bool) {
	r := bufio.NewReader(in)
	line := func() (string, error) {
		s, err := r.ReadString('\n')
		if err != nil && (err != io.EOF || s == "") {
			return "", err
		}
		return strings.TrimRight(s, "\r\n"), nil
	}
	skip := func() (string, string, bool) {
		fmt.Fprintf(out, "Skipped: the web page stays off until it has a login.\n\n")
		return "", "", false
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "The web page needs a login (the user name and password your browser asks for).")
	for try := 0; user == ""; try++ {
		if try == 3 {
			return skip()
		}
		if current != "" {
			fmt.Fprintf(out, "User name [%s] (type - to skip): ", current)
		} else {
			fmt.Fprint(out, "User name (Enter to skip and set it later): ")
		}
		u, err := line()
		if err != nil {
			return skip()
		}
		u = strings.TrimSpace(u)
		if u == "-" || (u == "" && current == "") {
			return skip()
		}
		if u == "" {
			u = current
		}
		if msg := webUserProblem(u); msg != "" {
			fmt.Fprintf(out, "That user name won't do: %s.\n", msg)
			continue
		}
		user = u
	}
	for try := 0; try < 3; try++ {
		p, err := typeNewPassword(in, out, line)
		switch {
		case err == errPasswordsDiffer:
			fmt.Fprintln(out, "The two passwords don't match. Try again.")
			continue
		case err != nil:
			return skip()
		case strings.TrimSpace(p) == "":
			fmt.Fprintln(out, "The password can't be empty. Try again.")
			continue
		}
		fmt.Fprintf(out, "The web page's login is set (user %s).\n\n", user)
		return user, p, true
	}
	return skip()
}

// webUserProblem says what's wrong with a user name for the web page's login,
// or "". HTTP basic auth can't carry a colon, and a line break would end the
// setting's line.
func webUserProblem(u string) string {
	switch {
	case u == "":
		return "the user name can't be empty"
	case strings.ContainsAny(u, ":\r\n"):
		return "the user name can't contain a colon or a line break"
	}
	return ""
}

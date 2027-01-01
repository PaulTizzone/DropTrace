// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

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
			fmt.Fprintf(os.Stderr, "%s: %s\n", about.Name, usage)
			return 2
		}
	}
	if userGiven && printOnly {
		fmt.Fprintf(os.Stderr, "%s: --print only prints the password's hash: leave out --user\n", about.Name)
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
		cur, _, _ := config.FileValues(cfgPath)
		user = cur["WEB_USER"]
		if strings.TrimSpace(user) == "" {
			if fromStdin {
				fmt.Fprintf(os.Stderr, "%s: WEB_USER isn't set: add --user NAME\n", about.Name)
				return 2
			}
			fmt.Print("User name for the web page: ")
			s, err := line()
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
				return 2
			}
			user = s
		}
	}
	user = strings.TrimSpace(user)
	if !printOnly {
		if msg := web.WebUserProblem(user); msg != "" {
			fmt.Fprintf(os.Stderr, "%s: %s\n", about.Name, msg)
			return 2
		}
	}
	var pw string
	if fromStdin {
		s, err := line()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: reading the password: %v\n", about.Name, err)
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
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 2
		}
		pw = a
	}
	if strings.TrimSpace(pw) == "" {
		fmt.Fprintln(os.Stderr, "The password can't be empty. To turn the login off, set WEB_USER= (empty) and WEB_PASSWORD_HASH= (empty).")
		return 2
	}
	if printOnly {
		h, err := config.HashPassword(pw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		fmt.Println(h)
		return 0
	}
	// Hand it to `set` on its standard input, never a command line.
	r, w, err := os.Pipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	go func() {
		fmt.Fprintf(w, "WEB_USER=%s\n%s=%s\n", user, config.PlainPasswordKey, pw)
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
	a, err := platform.WithoutEchoOn(in, out, line)
	if err != nil {
		return "", err
	}
	fmt.Fprint(out, "Type it again: ")
	b, err := platform.WithoutEchoOn(in, out, line)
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
	cur, _, _ := config.FileValues(cfgPath)
	cfg, err := config.BuildConfig(config.MergeValues(cur, overrides), false)
	if err != nil || !web.WebNeedsLogin(cfg) {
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
		overrides[config.PlainPasswordKey] = pw
	}
}

// askUpdateCheckAtInstall (#147): a new install with someone at a terminal
// asks whether to check for updates. An install that already has settings,
// one given UPDATE_CHECK, and one with no terminal (a script, an RMM) aren't
// asked, and it stays as it is: off, unless set.
func askUpdateCheckAtInstall(cfgPath string, overrides map[string]string) {
	if _, given := overrides["UPDATE_CHECK"]; given || human.FileExists(cfgPath) {
		return
	}
	in, out, closeIt, ok := installTerminal()
	if !ok {
		return
	}
	defer closeIt()
	if askUpdateCheck(in, out) {
		overrides["UPDATE_CHECK"] = "on"
	}
}

// askUpdateCheck asks on a terminal. Enter is yes; input that ends is no.
func askUpdateCheck(in io.Reader, out io.Writer) bool {
	fmt.Fprintln(out, "\nIt asks GitHub for the latest release every six hours. Nothing is installed without you.")
	r := bufio.NewReader(in)
	for try := 0; try < 3; try++ {
		fmt.Fprint(out, "Check for updates and warn about security fixes? [Y/n] ")
		line, err := r.ReadString('\n')
		if err != nil {
			break
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "", "y", "yes":
			return true
		case "n", "no":
			return false
		}
	}
	return false
}

// installTerminal is openTerminal; tests swap it so they never wait on a
// real one.
var installTerminal = platform.OpenTerminal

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
		if msg := web.WebUserProblem(u); msg != "" {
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

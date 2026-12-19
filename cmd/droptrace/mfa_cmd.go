// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// cmdWebMFA is `droptrace web-mfa [setup | recovery-codes | off]`: the web
// page's two-step sign-in (#109) on the computer itself. With nothing, it
// says whether it's on. setup shows the secret as text (the web page's
// Settings shows a QR code too), asks for a code from the app, then saves it
// and shows the recovery codes. off is the reset for a lost phone: it needs
// no code, since whoever can run it could turn the login off anyway. Each
// saves through `set`, as root/administrator.
func cmdWebMFA(cfgPath string, opts []string) int {
	const usage = "usage: web-mfa [setup [--print] | recovery-codes [--print] | off]"
	what, printOnly := "", false
	for _, o := range opts {
		switch {
		case o == "--print":
			printOnly = true
		case what == "" && !strings.HasPrefix(o, "-"):
			what = o
		default:
			fmt.Fprintf(os.Stderr, "%s: %s\n", about.Name, usage)
			return 2
		}
	}
	if printOnly && what != "setup" && what != "recovery-codes" && what != "codes" {
		fmt.Fprintf(os.Stderr, "%s: %s\n", about.Name, usage)
		return 2
	}
	if printOnly {
		return webMFAPrint(what, bufio.NewReader(os.Stdin))
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if cfg == nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	if cfg.SecretsHidden {
		fmt.Fprintf(os.Stderr, "%s: only root or an administrator can read secrets.conf, where two-step sign-in is kept\n", about.Name)
		return 1
	}
	in := bufio.NewReader(os.Stdin)
	switch what {
	case "":
		if cfg.WebTOTP == "" {
			fmt.Println("Two-step sign-in for the web page is off. Set it up with `" + about.Name + " web-mfa setup`, or from the web page's Settings.")
			return 0
		}
		left, total := web.MFALeft(cfg)
		fmt.Printf("Two-step sign-in for the web page is on: %d of %d recovery codes left.\n", left, total)
		return 0
	case "setup":
		if !cfg.WebHasLogin() {
			fmt.Fprintf(os.Stderr, "%s: the web page has no login yet: set it first with `%s web-password --user NAME`\n", about.Name, about.Name)
			return 1
		}
		if cfg.WebTOTP != "" {
			fmt.Fprintf(os.Stderr, "%s: two-step sign-in is already on: turn it off first with `%s web-mfa off` to set it up with another phone\n", about.Name, about.Name)
			return 1
		}
		secret, err := config.NewTOTPSecret()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		host, _ := os.Hostname()
		fmt.Println("In your authenticator app, add an account by typing in this secret key")
		fmt.Println("(time-based; the app may call it a setup key):")
		fmt.Println()
		fmt.Println("    " + config.GroupTOTPSecret(secret))
		fmt.Println()
		fmt.Printf("Name it as you like, for example DropTrace (%s@%s).\n", cfg.WebUser, host)
		fmt.Println("The web page's Settings (Web page, Two-step sign-in) shows a QR code instead.")
		b, _ := config.ParseTOTPSecret(secret)
		if !askTOTP(in, os.Stdout, b) {
			return 2
		}
		codes, stored, err := config.NewRecoveryCodes()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		if rc := saveMFA(cfgPath, map[string]string{"WEB_TOTP_SECRET": secret, "WEB_RECOVERY_CODES": stored}); rc != 0 {
			return rc
		}
		printRecoveryCodes(os.Stdout, codes)
		return 0
	case "recovery-codes", "codes":
		if cfg.WebTOTP == "" {
			fmt.Fprintf(os.Stderr, "%s: two-step sign-in is off: set it up with `%s web-mfa setup`\n", about.Name, about.Name)
			return 1
		}
		codes, stored, err := config.NewRecoveryCodes()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		if rc := saveMFA(cfgPath, map[string]string{"WEB_RECOVERY_CODES": stored}); rc != 0 {
			return rc
		}
		fmt.Println("The old recovery codes no longer work.")
		printRecoveryCodes(os.Stdout, codes)
		return 0
	case "off":
		if cfg.WebTOTP == "" && cfg.WebRecovery == "" {
			fmt.Println("Two-step sign-in is already off.")
			return 0
		}
		if rc := saveMFA(cfgPath, map[string]string{"WEB_TOTP_SECRET": "", "WEB_RECOVERY_CODES": ""}); rc != 0 {
			return rc
		}
		fmt.Println("Two-step sign-in is off: the web page asks only for the password. Set it up again with `" + about.Name + " web-mfa setup`.")
		return 0
	}
	fmt.Fprintf(os.Stderr, "%s: %s\n", about.Name, usage)
	return 2
}

// webMFAPrint is `web-mfa setup --print` and `recovery-codes --print`: as
// setup and recovery-codes, but it saves nothing and prints the values for
// Docker's .env file (DT_WEB_TOTP_SECRET, DT_WEB_RECOVERY_CODES), where the
// settings come from the environment. Run it in a container, or anywhere.
func webMFAPrint(what string, in *bufio.Reader) int {
	secret := ""
	if what == "setup" {
		var err error
		if secret, err = config.NewTOTPSecret(); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		fmt.Println("In your authenticator app, add an account by typing in this secret key")
		fmt.Println("(time-based; the app may call it a setup key):")
		fmt.Println()
		fmt.Println("    " + config.GroupTOTPSecret(secret))
		b, _ := config.ParseTOTPSecret(secret)
		if !askTOTP(in, os.Stdout, b) {
			return 2
		}
	}
	codes, stored, err := config.NewRecoveryCodes()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	printRecoveryCodes(os.Stdout, codes)
	fmt.Println("Nothing was saved. In Docker, put these lines in the .env file beside")
	fmt.Println("docker-compose.yml, turn on its DT_WEB_TOTP_SECRET and DT_WEB_RECOVERY_CODES")
	fmt.Println("lines, and run docker compose up -d:")
	fmt.Println()
	if secret != "" {
		fmt.Printf("DROPTRACE_TOTP_SECRET='%s'\n", secret)
	}
	fmt.Printf("DROPTRACE_RECOVERY_CODES='%s'\n", stored)
	fmt.Println()
	fmt.Println("(Elsewhere they're WEB_TOTP_SECRET and WEB_RECOVERY_CODES in secrets.conf.)")
	return 0
}

// askTOTP asks for a code from the app, up to three times, to be sure the
// secret went in right before it's saved.
func askTOTP(in *bufio.Reader, out io.Writer, secret []byte) bool {
	for try := 0; try < 3; try++ {
		fmt.Fprint(out, "\nType the 6-digit code the app shows now: ")
		s, err := in.ReadString('\n')
		if err != nil && (err != io.EOF || s == "") {
			fmt.Fprintln(out)
			fmt.Fprintln(os.Stderr, "Nothing was saved.")
			return false
		}
		if _, ok := config.TOTPMatch(secret, strings.TrimSpace(s), time.Now()); ok {
			return true
		}
		fmt.Fprintln(out, "That isn't the code for this secret right now. Check the secret, and that the time on this computer and the phone is right.")
	}
	fmt.Fprintln(os.Stderr, "Nothing was saved.")
	return false
}

// saveMFA saves through `set`, handing it the values on its standard input,
// never a command line.
func saveMFA(cfgPath string, changes map[string]string) int {
	r, w, err := os.Pipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	go func() {
		for k, v := range changes {
			fmt.Fprintf(w, "%s=%s\n", k, v)
		}
		w.Close()
	}()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old; r.Close() }()
	return platformCommands["set"](cfgPath, []string{"--stdin"})
}

func printRecoveryCodes(out io.Writer, codes []string) {
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Recovery codes: each signs in once instead of a code from the app, if you lose")
	fmt.Fprintln(out, "your phone. Keep them somewhere safe (a password manager, or printed): they're")
	fmt.Fprintln(out, "shown only now.")
	fmt.Fprintln(out)
	for i := 0; i < len(codes); i += 2 {
		line := "    " + codes[i]
		if i+1 < len(codes) {
			line += "    " + codes[i+1]
		}
		fmt.Fprintln(out, line)
	}
	fmt.Fprintln(out)
}

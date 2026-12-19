// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// #109: web-mfa setup checks a code from the app before saving anything.
func TestAskTOTP(t *testing.T) {
	s, _ := config.NewTOTPSecret()
	secret, _ := config.ParseTOTPSecret(s)
	right := config.TOTPCode(secret, config.TOTPStep(time.Now()))
	var out bytes.Buffer
	if !askTOTP(bufio.NewReader(strings.NewReader("000000\n"+right+"\n")), &out, secret) {
		t.Errorf("a wrong code, then the right one:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "isn't the code") {
		t.Error("the wrong code wasn't said to be wrong")
	}
	if askTOTP(bufio.NewReader(strings.NewReader("1\n2\n3\n"+right+"\n")), &out, secret) {
		t.Error("a fourth try was taken")
	}
	if askTOTP(bufio.NewReader(strings.NewReader("")), &out, secret) {
		t.Error("no input passed")
	}
}

func TestWebMFAUsage(t *testing.T) {
	for _, opts := range [][]string{{"setup", "off"}, {"off", "--print"}, {"--print"}, {"--nope"}, {"maybe"}} {
		if rc := cmdWebMFA("/nonexistent/droptrace.conf", opts); rc != 2 {
			t.Errorf("%v: exit %d, want 2", opts, rc)
		}
	}
	var out bytes.Buffer
	printRecoveryCodes(&out, []string{"aaaaa-aaaaa", "bbbbb-bbbbb", "ccccc-ccccc"})
	if !strings.Contains(out.String(), "    aaaaa-aaaaa    bbbbb-bbbbb\n    ccccc-ccccc\n") {
		t.Errorf("the codes:\n%s", out.String())
	}
}

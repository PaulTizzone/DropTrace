// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os/user"
	"strings"
	"syscall"
	"unsafe"
)

// SystemAccount says whether this runs as an account that isn't a person:
// SYSTEM, LocalService, NetworkService or a service's own (NT SERVICE\...).
// When it can't tell, it says yes.
func SystemAccount() bool {
	u, err := user.Current()
	if err != nil {
		return true
	}
	switch u.Uid {
	case "S-1-5-18", "S-1-5-19", "S-1-5-20":
		return true
	}
	return strings.HasPrefix(u.Uid, "S-1-5-80-")
}

// AdminAccount says whether this account is in the Administrators group,
// elevated or not: with UAC on, an administrator's programs run with the
// group marked deny-only, and it's still listed. When it can't tell, it says
// yes.
func AdminAccount() bool {
	proc, err := syscall.GetCurrentProcess()
	if err != nil {
		return true
	}
	var t syscall.Token
	if err := syscall.OpenProcessToken(proc, syscall.TOKEN_QUERY, &t); err != nil {
		return true
	}
	defer t.Close()
	var n uint32
	syscall.GetTokenInformation(t, syscall.TokenGroups, nil, 0, &n)
	if n == 0 {
		return true
	}
	b := make([]byte, n)
	if err := syscall.GetTokenInformation(t, syscall.TokenGroups, &b[0], n, &n); err != nil {
		return true
	}
	type sidAndAttributes struct {
		Sid        *syscall.SID
		Attributes uint32
	}
	type tokenGroups struct {
		GroupCount uint32
		Groups     [1]sidAndAttributes
	}
	tg := (*tokenGroups)(unsafe.Pointer(&b[0]))
	for _, g := range unsafe.Slice(&tg.Groups[0], tg.GroupCount) {
		if s, err := g.Sid.String(); err == nil && s == "S-1-5-32-544" {
			return true
		}
	}
	return false
}

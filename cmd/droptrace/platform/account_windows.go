package platform

import (
	"os/user"
	"strings"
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

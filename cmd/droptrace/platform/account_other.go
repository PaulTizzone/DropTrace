//go:build !windows

package platform

import "os"

// SystemAccount says whether this runs as an account that isn't a person:
// root.
func SystemAccount() bool { return os.Geteuid() == 0 }

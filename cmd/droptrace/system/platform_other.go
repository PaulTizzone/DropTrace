//go:build !windows && !linux

package system

import (
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// ---- profiles (config/profile.go): files only, there's no service here ----

func ProfileAdmin() bool                      { return platform.UserMode() || os.Geteuid() == 0 }
func AdminHint() string                       { return "Run it with sudo." }
func prepareProfile(cfg *config.Config) error { return os.MkdirAll(cfg.LogDir, 0o750) }

func FixServiceOwnership()                {}
func RestrictLogUmask(*config.Config)     {}
func LogDirProblem(*config.Config) string { return "" }
func profileServiceRunning() bool         { return false }
func profileServiceStop() error           { return nil }
func profileServiceStart() error          { return nil }

func TrayAutostarts() bool { return false }

// layoutStep upgrades the install's layout from n to n+1 (layout.go):
// nothing to do here, where only the scripts and user mode run.
func layoutStep(n int) []string { return nil }

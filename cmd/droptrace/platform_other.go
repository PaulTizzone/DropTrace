//go:build !windows && !linux

package main

import (
	"context"
	"fmt"
	"os"
)

// macOS and anything else. The program builds and its shared code runs (so
// `run` and the tests work), but installing it as a service isn't done yet:
// on macOS, use the scripts (scripts/macos), which install a launchd service.

var platformCommands = map[string]func(cfgPath string, opts []string) int{}

const platformUsage = `  (On this system the program runs in the foreground only. To run DropTrace
   as a service on macOS, use the scripts: see docs/scripts.md.)
`

func init() {
	for _, c := range []string{"install", "uninstall", "start", "stop", "restart", "service-control", "apply-config", "set"} {
		name := c
		platformCommands[c] = func(string, []string) int {
			fmt.Fprintf(os.Stderr, "%s: %q isn't available on this system yet; use the scripts (see docs/scripts.md)\n", progName, name)
			return 1
		}
	}
}

func serviceStateText() string { return "not installed" }

func logError(text string) { fmt.Fprintln(os.Stderr, progName+": error: "+text) }
func logInfo(text string)  { fmt.Fprintln(os.Stderr, progName+": "+text) }
func logWarn(text string)  { fmt.Fprintln(os.Stderr, progName+": warning: "+text) }

func startPlatformWatchers(ctx context.Context, m *Monitor, cfg *Config) {}

func clockStatus() (int, string) { return -1, "" }

func platformAdapters() []adapterInfo { return listAdapters() }

func runWarning() string { return "" }

func wiredOrWifi(string) string { return "" }

// ---- profiles (profile.go): files only, there's no service here ----

func profileAdmin() bool               { return userMode() || os.Geteuid() == 0 }
func adminHint() string                { return "Run it with sudo." }
func prepareProfile(cfg *Config) error { return os.MkdirAll(cfg.LogDir, 0o750) }

// protectSecretFile: secrets.conf is written mode 0600, so only its owner
// (root, for the service's files) can read it.
func protectSecretFile(path string) error { return os.Chmod(path, 0o600) }

func fixServiceOwnership()         {}
func restrictLogUmask(*Config)     {}
func logDirProblem(*Config) string { return "" }
func profileServiceRunning() bool  { return false }
func profileServiceStop() error    { return nil }
func profileServiceStart() error   { return nil }

func trayAutostarts() bool { return false }

func shortcutProblem() string { return "" }

// layoutStep upgrades the install's layout from n to n+1 (migrate.go):
// nothing to do here, where only the scripts and user mode run.
func layoutStep(n int) []string { return nil }

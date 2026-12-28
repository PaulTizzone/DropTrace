// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// `droptrace update` (#50): updates an installed DropTrace to the latest
// release, keeping its edition (the CLI and server stay so; the desktop app
// is updated with them), its settings and its logs. It goes online only when
// run. The download is checked as install.sh and the desktop apps check it:
// SHA256SUMS must carry the release key's signature, and each file must
// match it. Each platform's half (update_linux.go, update_windows.go) says
// where this install's files are and how they're replaced.

type updateOpts struct {
	check     bool // say whether a newer release exists; change nothing
	yes       bool // don't ask first (scripts, and the desktop app, which asked)
	reinstall bool // install the latest release even when it's this version
}

const updateUsage = `  update [--check] [--yes] [--reinstall]
                      Update to the latest release (as root or administrator),
                      keeping the edition, settings and logs. The download is
                      checked against the release's signed SHA256SUMS first.
                      --check only says whether there's a newer version;
                      --yes doesn't ask first (for scripts); --reinstall installs
                      the latest release even when it's this version (a repair).
                      Docker and Flatpak say how to update them instead.
`

func cmdUpdate(cfgPath string, opts []string) int {
	var o updateOpts
	for _, a := range opts {
		switch a {
		case "--check":
			o.check = true
		case "--yes", "-y":
			o.yes = true
		case "--reinstall":
			o.reinstall = true
		default:
			fmt.Fprintf(os.Stderr, "%s: update takes --check, --yes and --reinstall (got %q)\n", about.Name, a)
			return 2
		}
	}
	if o.check && (o.yes || o.reinstall) {
		fmt.Fprintf(os.Stderr, "%s: --check changes nothing, so it doesn't go with --yes or --reinstall\n", about.Name)
		return 2
	}
	if about.Version == "dev" || about.Version == "" {
		fmt.Println("This is a development build: it doesn't update itself. Build the new version from source, or install a release.")
		return 1
	}
	info, err := update.FetchLatestRelease()
	noteUpdateCheck(info, err, o.yes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: the check for updates didn't work: %v\n", about.Name, err)
		return 1
	}
	newer := update.NewerVersion(info.Version, about.Version)
	same := !newer && !update.NewerVersion(about.Version, info.Version)
	switch {
	case newer:
		fmt.Printf("DropTrace %s is available (you have %s).\n", info.Version, about.Version)
	case same:
		fmt.Printf("You have the newest version (%s).\n", about.Version)
	default:
		fmt.Printf("You have %s, newer than the latest release (%s).\n", about.Version, info.Version)
	}
	if o.check {
		return 0
	}
	elsewhere := updateElsewhere(info)
	if !newer && !(o.reinstall && same) {
		if same && elsewhere == "" {
			fmt.Printf("To install it again (a repair): %s update --reinstall\n", about.Name)
		}
		return 0
	}
	if text := elsewhere; text != "" {
		fmt.Print("\n" + text)
		return 1
	}
	if !updateAsAdmin() {
		return 1
	}
	verb := "Install"
	if !newer {
		verb = "Reinstall"
	}
	if !o.yes && !askYes(fmt.Sprintf("%s DropTrace %s? The monitor pauses for a few seconds while it's replaced. [y/N] ", verb, info.Version), "update") {
		fmt.Println("Nothing was changed.")
		return 1
	}
	// The desktop app logged UPDATE STARTED itself before asking for the
	// administrator (pkexec), so it isn't logged twice.
	if updateFrom() == engine.UpdateFromCommand {
		noteUpdateStep(engine.UpdateStarted, info.Version, "")
	}
	return installRelease(cfgPath, info, o)
}

// askYes asks at the terminal; with none (a script, a service), the answer
// is no and it says to add --yes.
func askYes(question, todo string) bool {
	in, out, closeIt, ok := platform.OpenTerminal()
	if !ok {
		fmt.Println("There's no terminal to ask on: add --yes to " + todo + " without asking.")
		return false
	}
	defer closeIt()
	fmt.Fprint(out, question)
	line, _ := bufio.NewReader(in).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

// noteUpdateCheck asks the service to put the check in the system log
// (UPDATE CHECK, #48), as the desktop apps' checks do. It's best-effort: a
// check that can't be logged (no service, no right to its requests folder)
// still answers. The desktop app's update (--yes through pkexec) checked
// already, and logged it.
func noteUpdateCheck(info *update.ReleaseInfo, err error, yes bool) {
	if yes && updateFrom() == engine.UpdateFromApp {
		return
	}
	u := engine.UpdateCheck{Asked: true, Result: "current", From: updateFrom()}
	switch {
	case err != nil:
		u.Result = "failed"
	case update.NewerVersion(info.Version, about.Version):
		u.Result, u.Latest = "available", info.Version
	default:
		u.Latest = info.Version
	}
	if dir := requestsDir(); dir != "" {
		engine.ReportUpdateCheck(dir, u)
	}
}

// updateFrom says where this update runs: the Linux desktop app's Install
// update runs it through pkexec, anything else is the command line.
func updateFrom() string {
	if os.Getenv("PKEXEC_UID") != "" {
		return engine.UpdateFromApp
	}
	return engine.UpdateFromCommand
}

// noteUpdateStep asks the service to put a step of this update in the
// system log (UPDATE STARTED, UPDATE FAILED). Best-effort, like
// noteUpdateCheck. What the update ended in is told when the service next
// starts, from the note updateNote leaves.
func noteUpdateStep(step, to, reason string) {
	noteUpdateStepFrom(updateFrom(), step, to, reason)
}

func noteUpdateStepFrom(from, step, to, reason string) {
	if dir := requestsDir(); dir != "" {
		engine.ReportUpdateStep(dir, engine.UpdateStep{Step: step, From: from, To: to, Reason: reason})
	}
}

// requestsDir is the service's requests folder, when there is one.
func requestsDir() string {
	dir := config.RequestsDir()
	if dir == "" {
		return ""
	}
	if _, err := os.Stat(dir); err != nil {
		return ""
	}
	return dir
}

// updateFailed logs why the update failed and says so, then exits.
func updateFailed(to, reason, format string, a ...any) {
	noteUpdateStep(engine.UpdateFailed, to, reason)
	platform.Die(format, a...)
}

// updateNote leaves the note the service reads at its next start, to say
// whether the update installed (UPDATED, REINSTALLED, UPDATE FAILED), just
// before the installer runs. It returns the note's time for
// installerFailed.
func updateNote(cfgPath, to string) int64 {
	return config.NoteUpdate(cfgPath, updateFrom(), to, platform.ChangedBy())
}

// installerFailed logs that the installer stopped: straight away when the
// service is running to hear it (and the note says so, so the next start
// doesn't say it again), or else at the next start, from the note.
func installerFailed(cfgPath string, at int64, to, reason string) {
	if platform.ServiceStateText() != "running" {
		return
	}
	noteUpdateStep(engine.UpdateFailed, to, reason)
	config.MarkUpdateReported(cfgPath, at)
}

// updatedText is the closing line of an update, or of a reinstall of the
// same version (#76).
func updatedText(version string) string {
	if version == about.Version {
		return "Reinstalled DropTrace " + version + "."
	}
	return "Updated to DropTrace " + version + "."
}

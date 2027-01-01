// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The updater's scheduled task (#148): every hour it runs
// `droptrace update --auto` as SYSTEM. It's there only while UPDATE_AUTO is
// on. schtasks.exe makes it, from a file in a folder only administrators can
// change.

const updateTask = "DropTrace automatic updates"

// updateTaskXML is the task: hourly at the given minute, and soon after the
// computer starts when it was off at the time.
func updateTaskXML(exe string, minute uint32) string {
	var path strings.Builder
	xml.EscapeText(&path, []byte(exe))
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Author>DropTrace</Author>
    <Description>Installs DropTrace updates (UPDATE_AUTO). Turn it off in DropTrace's settings, not here: DropTrace makes this task and removes it.</Description>
  </RegistrationInfo>
  <Triggers>
    <CalendarTrigger>
      <Repetition>
        <Interval>PT1H</Interval>
        <Duration>P1D</Duration>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
      <StartBoundary>2026-01-01T00:%02d:00</StartBoundary>
      <Enabled>true</Enabled>
      <ScheduleByDay>
        <DaysInterval>1</DaysInterval>
      </ScheduleByDay>
    </CalendarTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-18</UserId>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <ExecutionTimeLimit>PT2H</ExecutionTimeLimit>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>
      <Arguments>update --auto</Arguments>
    </Exec>
  </Actions>
</Task>
`, minute, path.String())
}

func schtasks(args ...string) error {
	out, err := exec.Command(platform.SysTool("schtasks.exe"), args...).CombinedOutput() // #nosec G204 G702 -- schtasks by full path, fixed arguments and a file in an admin-only folder
	if err != nil {
		return fmt.Errorf("schtasks %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

func haveUpdateTask() bool { return schtasks("/Query", "/TN", updateTask) == nil }

// SyncAutoUpdate makes the updater's task while automatic updates are on, and
// takes it away when they aren't. It says whether anything changed.
func SyncAutoUpdate(on bool, _ string) (bool, error) {
	if !on {
		if !haveUpdateTask() {
			return false, nil
		}
		return true, schtasks("/Delete", "/TN", updateTask, "/F")
	}
	had := haveUpdateTask()
	// A minute of this computer's own, so installs everywhere don't all ask
	// GitHub at once.
	host, _ := os.Hostname()
	text := updateTaskXML(filepath.Join(platform.ProgramDir(), "droptrace.exe"), crc32.ChecksumIEEE([]byte(host))%30)
	b := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(strings.ReplaceAll(text, "\n", "\r\n"))) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	// The updates folder, not the data folder: the web page's settings helper
	// can write there, and what this file says runs as SYSTEM.
	dir := filepath.Join(config.DataDir(), "updates")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	if err := platform.SetFolderSDDL(dir, SDDLAdminOnly); err != nil {
		return false, fmt.Errorf("setting permissions on %s: %w", dir, err)
	}
	p := filepath.Join(dir, "task.xml")
	defer os.Remove(p)
	if err := platform.WriteNewThenReplace(p, b, 0o600); err != nil {
		return false, err
	}
	return !had, schtasks("/Create", "/TN", updateTask, "/XML", p, "/F")
}

// RunUpdateTask starts the updater now: an update it's installing is checked
// as soon as the new version is in place.
func RunUpdateTask() {
	if haveUpdateTask() {
		schtasks("/Run", "/TN", updateTask)
	}
}

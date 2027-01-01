// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"encoding/xml"
	"strings"
	"testing"
)

// The updater's task (#148) is well-formed, whatever the program's folder is
// called, and runs as SYSTEM.
func TestUpdateTaskXML(t *testing.T) {
	text := updateTaskXML(`C:\Tools & more\droptrace.exe`, 7)
	var task struct {
		Start   string `xml:"Triggers>CalendarTrigger>StartBoundary"`
		User    string `xml:"Principals>Principal>UserId"`
		Command string `xml:"Actions>Exec>Command"`
		Args    string `xml:"Actions>Exec>Arguments"`
	}
	// The declaration says UTF-16, which the file is and this string isn't.
	if err := xml.Unmarshal([]byte(strings.Replace(text, "UTF-16", "UTF-8", 1)), &task); err != nil {
		t.Fatal(err)
	}
	if task.Command != `C:\Tools & more\droptrace.exe` || task.Args != "update --auto" || task.User != "S-1-5-18" || !strings.HasSuffix(task.Start, "T00:07:00") {
		t.Errorf("got %+v", task)
	}
}

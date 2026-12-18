// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
)

// The desktop apps show new notes at NOTIFY_SEVERITY, not ones from before
// they started, and summarise bursts.
func TestTrayNotes(t *testing.T) {
	var w trayWatch
	s := &engine.StatusSnapshot{Notes: []analyser.Note{{Seq: 1, Sev: "critical", Title: "Old"}}}
	if _, _, ok := w.toNotify(s, config.SevMedium); ok {
		t.Error("notes from before the app started shouldn't show")
	}
	s.Notes = append(s.Notes, analyser.Note{Seq: 2, Sev: "low", Title: "Packet lost"}, analyser.Note{Seq: 3, Sev: "high", Title: "Dropout", T: 0})
	title, _, ok := w.toNotify(s, config.SevMedium)
	if !ok || title != "🟠 Dropout" {
		t.Errorf("got %q %v", title, ok)
	}
	if _, _, ok := w.toNotify(s, config.SevMedium); ok {
		t.Error("a note shouldn't show twice")
	}
	for i := int64(4); i < 9; i++ {
		s.Notes = append(s.Notes, analyser.Note{Seq: i, Sev: "medium", Title: "Consecutive loss"})
	}
	if title, _, _ := w.toNotify(s, config.SevMedium); title != "DropTrace: 5 new events" {
		t.Errorf("burst title %q", title)
	}
}

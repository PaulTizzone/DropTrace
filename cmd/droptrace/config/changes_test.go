// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChangeNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileCore)
	for i := 0; i < maxChangeNotes+5; i++ {
		if err := NoteChange(path, ChangeNote{At: int64(i), How: ChangeCommand, Keys: []string{"B", "A"}}); err != nil {
			t.Fatal(err)
		}
	}
	notes, err := ReadChangeNotes(path)
	if err != nil || len(notes) != maxChangeNotes || notes[0].At != 5 || notes[0].Keys[0] != "A" {
		t.Fatalf("notes %+v, %v", notes, err)
	}
	// Another format is refused, and the next note starts again.
	os.WriteFile(filepath.Join(filepath.Dir(path), ChangesFile), []byte(`{"format":99,"notes":[{"at":1}]}`), 0o644)
	if _, err := ReadChangeNotes(path); err == nil {
		t.Fatal("format 99 was read")
	}
	NoteChange(path, ChangeNote{At: 7, How: ChangeInstall})
	if notes, err := ReadChangeNotes(path); err != nil || len(notes) != 1 || notes[0].At != 7 {
		t.Fatalf("after another format: %+v, %v", notes, err)
	}
}

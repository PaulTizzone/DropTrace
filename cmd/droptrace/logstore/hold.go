// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import "time"

// Holding results apart (#118): when the network may have changed, what's
// written from then on goes in a folder of its own until it's known whose it
// is. The store only sends the lines there and brings them back; when to, and
// whose they are, is engine/autoswitch.go's.

// StartHold sends every line dated from on to dir. A line from before it
// that's written late (a round of pings still out, a traceroute) still goes
// where it belongs.
func (s *Store) StartHold(dir string, from time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold.close()
	s.hold.dir, s.holdFrom = dir, from
}

// Holding says whether lines are being held.
func (s *Store) Holding() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hold.dir != ""
}

// WriteDir is where what's recorded now goes: the hold's folder during one.
func (s *Store) WriteDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hold.dir != "" {
		return s.hold.dir
	}
	return s.Dir
}

// EndHold brings the held lines back: they go on the end of this store's own
// files, and everything after them is written there again. Nothing can be
// written while it does. If it fails, the lines not brought back yet stay in
// the hold's folder, and the store carries on in its own.
func (s *Store) EndHold(text MergeText) (map[string]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hold.dir == "" {
		return nil, nil
	}
	dir := s.hold.dir
	s.closeFiles()
	s.hold = dayFiles{}
	return MergeLogs(dir, s.Dir, text)
}

// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"fmt"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// remeasure is the monitor's once-a-day look at whether measuring the
// baseline again is worth suggesting (#152). The analyser works it out from
// the logs: nothing extra is measured.
type remeasure struct {
	day  string                // the day it was last started for
	last *analyser.LatencyWeek // what it found
}

const (
	weekAfterStart    = 5 * time.Minute  // leave the start to the measuring
	weekAfterMidnight = 10 * time.Minute // yesterday's log is finished and compressed
)

// weekDue says whether to look now, and marks it done for the day.
func (m *Monitor) weekDue(t time.Time) bool {
	day := t.Format(human.DayFormat)
	if !m.Cfg.DynamicSetup || m.Base == nil || m.week.day == day ||
		t.Sub(m.Started) < weekAfterStart || t.Sub(human.StartOfDay(t)) < weekAfterMidnight {
		return false
	}
	m.week.day = day
	return true
}

// checkWeek reads the last week's latency, and raises
// EVENT_REMEASURE_SUGGESTED when there's something new to suggest. It can take
// a while on a slow computer, so it runs beside the monitor.
func (m *Monitor) checkWeek(t time.Time) {
	defer func() {
		if r := recover(); r != nil {
			platform.LogWarn(fmt.Sprintf("couldn't compare the last week's latency with the baseline: %v", r))
		}
	}()
	w := analyser.ReadLatencyWeek(m.Cfg, t)
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.loadBaselineFile(t) // one measured or kept meanwhile
	m.week.last = w
	s, settled := m.suggestion(), w.Settled(m.Base)
	fresh := m.Base.Fresh(s)
	if fresh {
		m.Systemf(t, "BASELINE %s", s.Text)
		m.signal(t, config.WatchSystem, config.CondRemeasure, false, true, s.Text)
	}
	if !fresh && len(settled) == 0 {
		return
	}
	var said map[string]float64
	if fresh {
		said = s.Now
	}
	if err := analyser.NoteRemeasure(m.Cfg.LogDir, m.Base.Measured, said, settled); err != nil {
		m.Systemf(t, "WARNING couldn't note in the baseline what was suggested: %v", err)
		return
	}
	m.loadBaselineFile(t)
}

// suggestion is whether measuring again looks worthwhile now, or nil.
func (m *Monitor) suggestion() *analyser.Remeasure {
	return m.week.last.Suggest(m.Cfg, m.Base)
}

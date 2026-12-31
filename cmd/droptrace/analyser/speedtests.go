// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// SpeedFileData is speedtests.json.
type SpeedFileData struct {
	Format int                     `json:"format"` // config.StateFormat
	Tests  []*logstore.SpeedResult `json:"tests"`
}

// readSpeedFile reads speedtests.json. One in another format is refused; a
// damaged one counts as empty, so the next result replaces it.
func readSpeedFile(logDir string) ([]*logstore.SpeedResult, error) {
	p := filepath.Join(logDir, config.SpeedFile)
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var d SpeedFileData
	if json.Unmarshal(b, &d) != nil {
		return nil, nil
	}
	if err := config.StateFormatError(p, d.Format); err != nil {
		return nil, err
	}
	return d.Tests, nil
}

// LoadSpeedTests reads the saved results (the latest 200), oldest first.
func LoadSpeedTests(logDir string) []*logstore.SpeedResult {
	list, _ := readSpeedFile(logDir)
	return list
}

// SpeedTests lists the speed tests in the file the Viewer opened. An
// evidence ZIP or a ZIP of logs has no speedtests.json: the newest day in its
// raw logs with a result is read instead, for the Speed test card.
func (v *ViewerSource) SpeedTests() []*logstore.SpeedResult {
	list := LoadSpeedTests(v.LogDir)
	if len(list) > 0 || v.Info.Kind == "Viewer export" {
		return list
	}
	days := logstore.ListDays(v.LogDir)
	for i := len(days) - 1; i >= 0 && len(list) == 0; i-- {
		eachLine(v.LogDir, days[i].Day, logstore.RawExt, func(l string) bool {
			if !strings.Contains(l, "] SPEEDTEST ") {
				return true
			}
			if e, ok := logstore.ParseRawLine(l); ok {
				if r, err := logstore.ParseSpeedTest(e.Text); err == nil {
					r.At = e.T.Unix()
					list = append(list, r)
				}
			}
			return true
		})
	}
	return list
}

// AppendSpeedTest adds a result to speedtests.json. A file in another format
// is never written over.
func AppendSpeedTest(logDir string, r *logstore.SpeedResult) error {
	p := filepath.Join(logDir, config.SpeedFile)
	old, err := readSpeedFile(logDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	list := append(old, r)
	if len(list) > 200 {
		list = list[len(list)-200:]
	}
	b, _ := json.MarshalIndent(SpeedFileData{Format: config.StateFormat, Tests: list}, "", " ")
	return platform.WriteNewThenReplace(p, b, 0o640)
}

// ---- in the reports (#162) ----

// SpeedRange is the speed tests in one part of the day: the slowest, middle
// and fastest each way, in Mbps.
type SpeedRange struct {
	Name   string     `json:"name"`
	Tests  int        `json:"tests"`
	Capped int        `json:"capped,omitempty"` // how many stopped before the speed settled, either way
	Down   [3]float64 `json:"down"`
	Up     [3]float64 `json:"up"`
}

// speedRangesMin is how many tests there must be before they're summed up.
const speedRangesMin = 3

// SpeedRangesNote goes with the ranges in every front end.
const SpeedRangesNote = "Every speed test in the period, by when it started. Busy hours are 7–11 pm, the evening hours the ACCC measures broadband speeds in. Middle is the middle figure with them in order (the lower of the two, for an even number). A capped test stopped before the speed settled, so the real speed may be higher."

// speedRanges sums up the period's tests in the busy hours and at other
// times. Nothing with fewer than speedRangesMin.
func speedRanges(tests []*logstore.SpeedResult) []SpeedRange {
	if len(tests) < speedRangesMin {
		return nil
	}
	parts := []SpeedRange{{Name: "Busy hours (7–11 pm)"}, {Name: "Other times"}}
	var down, up [2][]float64
	for _, t := range tests {
		i := 1
		if busyHour(time.Unix(t.At, 0).Hour()) {
			i = 0
		}
		parts[i].Tests++
		if t.DownCapped || t.UpCapped {
			parts[i].Capped++
		}
		down[i], up[i] = append(down[i], t.DownMbps), append(up[i], t.UpMbps)
	}
	var out []SpeedRange
	for i, p := range parts {
		if p.Tests > 0 {
			p.Down, p.Up = low3(down[i]), low3(up[i])
			out = append(out, p)
		}
	}
	return out
}

// low3 is the lowest, middle and highest of some figures.
func low3(v []float64) [3]float64 {
	return [3]float64{human.Round1(slices.Min(v)), human.Round1(human.Median(v)), human.Round1(slices.Max(v))}
}

// Text is a range each way as "12.1 / 45.0 / 93.2 Mbps".
func (r SpeedRange) Text() (down, up string) {
	f := func(v [3]float64) string {
		var s []string
		for _, x := range v {
			s = append(s, strings.TrimSuffix(human.Mbps(x, false), " Mbps"))
		}
		return strings.Join(s, " / ") + " Mbps"
	}
	return f(r.Down), f(r.Up)
}

// Count is how many tests it covers: "8 (2 capped)".
func (r SpeedRange) Count() string {
	if r.Capped > 0 {
		return fmt.Sprintf("%d (%d capped)", r.Tests, r.Capped)
	}
	return fmt.Sprint(r.Tests)
}

// SpeedMissedText says how many scheduled tests gave no result, or "".
func SpeedMissedText(missed []logstore.SpeedMissed) string {
	if len(missed) == 0 {
		return ""
	}
	n := 0
	for _, m := range missed {
		if m.Started {
			n++
		}
	}
	var parts []string
	if k := len(missed) - n; k > 0 {
		parts = append(parts, human.Plural("scheduled test", k)+" didn't run")
	}
	if n > 0 {
		parts = append(parts, human.Plural("scheduled test", n)+" didn't finish")
	}
	return human.CapFirst(strings.Join(parts, " and ")) + " in this period while the monitor was running."
}

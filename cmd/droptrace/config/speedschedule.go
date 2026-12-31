// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Scheduled speed tests (#162): the times of day they run.

const (
	maxSpeedTimes = 8
	speedTimesGap = 30 // minutes: a test can wait this long for the connection
)

// ParseSpeedTimes reads SPEEDTEST_TIMES: times of day (07:30, 19:30), as
// minutes after midnight, in order.
func ParseSpeedTimes(s string) ([]int, error) {
	var out []int
	for _, f := range splitList(s) {
		t, err := time.Parse("15:04", f)
		if err != nil {
			return nil, fmt.Errorf("%q isn't a time like 07:30 (24-hour)", f)
		}
		out = append(out, t.Hour()*60+t.Minute())
	}
	if len(out) > maxSpeedTimes {
		return nil, fmt.Errorf("at most %d times a day", maxSpeedTimes)
	}
	slices.Sort(out)
	for i := range out {
		// The last and the first are neighbours too, over midnight.
		next := out[(i+1)%len(out)]
		if i == len(out)-1 {
			next += 24 * 60
		}
		if next-out[i] < speedTimesGap {
			return nil, fmt.Errorf("must be at least %d minutes apart", speedTimesGap)
		}
	}
	return out, nil
}

// SpeedTimeText is a time of day from SPEEDTEST_TIMES: "07:30".
func SpeedTimeText(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// ParsePlanSpeed reads PLAN_DOWN or PLAN_UP: Mbps, or 0 when it's empty.
func ParsePlanSpeed(s string) (float64, error) {
	if s = strings.TrimSpace(s); s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || v <= 0 || v > 100000 {
		return 0, errors.New("must be a speed in Mbps, like 100, or empty")
	}
	return v, nil
}

// SPDX-License-Identifier: GPL-3.0-or-later

package human

import (
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

func Quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func Bytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func Indent(s string) string {
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}

func Secs(d time.Duration) string { return Num(d.Seconds()) + "s" }

func StartOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

// LowerFirst puts a title mid-sentence: its first letter in lower case,
// unless its first word is an acronym (DNS, TCP). The rest keeps its case
// ("Inside the ISP or beyond" → "inside the ISP or beyond").
func LowerFirst(s string) string {
	w, _, _ := strings.Cut(s, " ")
	if s == "" || (len(w) > 1 && strings.ToUpper(w) == w) {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func CapFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func Mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func Round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }

func Round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }
func Round3(f float64) float64 { return float64(int64(f*1000+0.5)) / 1000 }

func Itoa64(v int64) string { return strconv.FormatInt(v, 10) }

func Num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func Mbps(v float64, capped bool) string {
	s := fmt.Sprintf("%.1f Mbps", v)
	if v >= 100 {
		s = fmt.Sprintf("%.0f Mbps", v)
	}
	if capped {
		s += "+"
	}
	return s
}

// MsShort is a speed test's latency: whole milliseconds, with one decimal
// under 1 ms (a server on the LAN), and "?" when it wasn't measured.
func MsShort(v float64) string {
	switch {
	case v <= 0:
		return "?"
	case v < 1:
		return fmt.Sprintf("%.1f ms", v)
	}
	return fmt.Sprintf("%.0f ms", v)
}

func Median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return Quantile(s, 0.5)
}

func SplitLines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }
func FieldsOf(s string) []string   { return strings.Fields(s) }

// TsFormat matches the original droptrace log timestamps.
const TsFormat = "2006-01-02 15:04:05 -0700"
const DayFormat = "2006-01-02"

// ClockNow is "now" for the dashboard's periods (Today, 24h, 7 days...).
// The Viewer sets it to the end of the logs it shows.
var ClockNow = time.Now

func Dur(d time.Duration) string {
	s := int64(math.Round(d.Seconds()))
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	if s < 3600 {
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	if s < 86400 {
		return fmt.Sprintf("%dh %dm", s/3600, (s%3600)/60)
	}
	return fmt.Sprintf("%dd %dh", s/86400, (s%86400)/3600)
}

func Ms(v float64) string {
	if v >= 100 {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

func Pct(lost, sent int) float64 {
	if sent == 0 {
		return 0
	}
	return float64(lost) * 100 / float64(sent)
}

func MinInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Plural("dropout", 2) -> "2 dropouts"
func Plural(word string, n int) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func FileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// ParseIPOrNil reads an IP address, or gives nil (for "auto", "off" or junk).
func ParseIPOrNil(s string) net.IP { return net.ParseIP(strings.Trim(strings.TrimSpace(s), "[]")) }

// WriteOutput writes a file the person asked for (an export, a ZIP) through a
// temporary file, so a failure never leaves a broken one behind.
func WriteOutput(path string, write func(io.Writer) error) error {
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := write(f); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

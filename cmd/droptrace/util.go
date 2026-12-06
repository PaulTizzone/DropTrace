package main

import (
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"time"
)

func splitLines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }
func fieldsOf(s string) []string   { return strings.Fields(s) }

// tsFormat matches the original droptrace log timestamps.
const tsFormat = "2006-01-02 15:04:05 -0700"
const dayFormat = "2006-01-02"

// clockNow is "now" for the dashboard's periods (Today, 24h, 7 days...).
// The Viewer sets it to the end of the logs it shows.
var clockNow = time.Now

func fmtDur(d time.Duration) string {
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

func fmtMs(v float64) string {
	if v >= 100 {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

func pct(lost, sent int) float64 {
	if sent == 0 {
		return 0
	}
	return float64(lost) * 100 / float64(sent)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// plural("dropout", 2) -> "2 dropouts"
func plural(word string, n int) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// parseIPOrNil reads an IP address, or gives nil (for "auto", "off" or junk).
func parseIPOrNil(s string) net.IP { return net.ParseIP(strings.Trim(strings.TrimSpace(s), "[]")) }

// writeOutput writes a file the person asked for (an export, a ZIP) through a
// temporary file, so a failure never leaves a broken one behind.
func writeOutput(path string, write func(io.Writer) error) error {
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

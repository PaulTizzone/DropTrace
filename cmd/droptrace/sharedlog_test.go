package main

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// The scripts' config is written from the programs' settings: same keys,
// defaults and syntax (TARGETS ships with one target; TRACE_PROTOCOL is the
// scripts' own; PING_TIMEOUT stays within PING_EVERY).
func TestScriptsConfigMatchesPrograms(t *testing.T) {
	b, err := os.ReadFile("../../scripts/droptrace-scripts.conf")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(b), "\r\n", "\n") != strings.ReplaceAll(config.DefaultConfigText(config.FileScripts, nil), "\r\n", "\n") {
		t.Error("scripts/droptrace-scripts.conf is out of date: run  go run ./cmd/droptrace default-config scripts --out scripts/droptrace-scripts.conf  then scripts/tools/build-scripts.sh")
	}
	for _, d := range config.ScriptsSettingDefs() {
		if d.Key == "TRACE_PROTOCOL" {
			continue
		}
		if !config.HasDefault(d.Key) {
			t.Errorf("%s isn't a setting of the programs", d.Key)
			continue
		}
		for _, main := range config.SettingDefs {
			if main.Key == d.Key && main.Default != d.Default && d.Key != "TARGETS" && d.Key != "PING_TIMEOUT" {
				t.Errorf("%s: the scripts' default %q differs from the programs' %q", d.Key, d.Default, main.Default)
			}
		}
		if d.Key == "TARGETS" {
			if _, err := config.ParseTargets(d.Default, false); err != nil {
				t.Errorf("the scripts' TARGETS default isn't valid in droptrace.conf: %v", err)
			}
		}
	}
}

// bashFuncs pulls named functions out of the bash engine.
func bashFuncs(t *testing.T, names ...string) string {
	t.Helper()
	src, err := os.ReadFile("../../scripts/engine/droptrace.sh")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range names {
		m := regexp.MustCompile(`(?ms)^` + n + `\(\) \{.*?^\}`).Find(src)
		if m == nil {
			t.Fatalf("droptrace.sh has no function %s", n)
		}
		out = append(out, string(m))
	}
	return strings.Join(out, "\n")
}

func runBash(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("bash: %v\n%s", err, out)
	}
	return string(out)
}

// The bash scripts write the shared log's lines exactly as the programs do
// (docs/log-format.md): durations, sizes, minute summaries and traceroutes.
func TestScriptsWriteTheSameLines(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash here")
	}
	funcs := bashFuncs(t, "fmt_dur", "human_bytes", "hop_table", "summary_line")

	// Durations and sizes
	secs := []int{0, 5, 59, 60, 61, 192, 3599, 3600, 7500, 86399, 86400, 100000}
	sizes := []int64{0, 512, 1023, 1024, 1536, 1048576, 1300000, 5000000000}
	var script strings.Builder
	script.WriteString(funcs + "\n")
	for _, s := range secs {
		fmt.Fprintf(&script, "fmt_dur %d\n", s)
	}
	for _, s := range sizes {
		fmt.Fprintf(&script, "human_bytes %d; echo\n", s)
	}
	got := strings.Split(strings.TrimSpace(runBash(t, script.String())), "\n")
	var want []string
	for _, s := range secs {
		want = append(want, human.Dur(secDur(s)))
	}
	for _, s := range sizes {
		want = append(want, human.Bytes(s))
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("durations and sizes differ:\n bash %q\n   go %q", got, want)
	}

	// Minute summaries: replies in ms, -1 for a lost ping
	minutes := [][]float64{
		{12.3, 12.9, 11.04, 15.55, 12, 13.25},
		{12.3, -1, 14.1, 13.9, -1, -1, 12.0, 250.4, 99.96},
		{-1, -1, -1},
		{8.05},
		{140.2, 151.7, -1, 99.94, 100.1},
	}
	for _, mins := range minutes {
		var a engine.Acc
		var in []string
		for _, v := range mins {
			a.Add(v >= 0, v)
			if v < 0 {
				in = append(in, "x")
			} else {
				in = append(in, fmtG(v))
			}
		}
		want := engine.SummaryLine("10:15", "8.8.8.8 (Google)", a.Stat(""))
		got := strings.TrimSpace(runBash(t, funcs+"\nTARGET_NAME='8.8.8.8 (Google)'\nprintf '%s\\n' "+strings.Join(in, " ")+" | summary_line 10:15\n"))
		if got != want {
			t.Errorf("summary for %v:\n bash %s\n   go %s", mins, got, want)
		}
	}

	// Traceroutes, from traceroute -n -q 1 output
	traces := [][]netprobe.Hop{
		{{TTL: 1, IP: "192.168.1.1", RTTms: 0.412}, {TTL: 2}, {TTL: 3, IP: "100.64.0.1", RTTms: 8.153}, {TTL: 4, IP: "8.8.8.8", RTTms: 11.873, Reached: true}},
		{{TTL: 1, IP: "192.168.1.1", RTTms: 0.5}, {TTL: 2, IP: "10.0.0.1", RTTms: 105.55, Unreach: true}},
		{{TTL: 1}, {TTL: 2}},
		nil,
	}
	for _, hops := range traces {
		var in strings.Builder
		in.WriteString("traceroute to 8.8.8.8 (8.8.8.8), 20 hops max, 60 byte packets\n")
		for _, h := range hops {
			switch {
			case h.IP == "":
				fmt.Fprintf(&in, "%2d  *\n", h.TTL)
			case h.Unreach:
				fmt.Fprintf(&in, "%2d  %s  %.3f ms !H\n", h.TTL, h.IP, h.RTTms)
			default:
				fmt.Fprintf(&in, "%2d  %s  %.3f ms\n", h.TTL, h.IP, h.RTTms)
			}
		}
		want, _ := engine.TraceEntry("dropout", "8.8.8.8", 20, hops)
		got := runBash(t, funcs+"\nTARGET=8.8.8.8 TRACE_MAX_HOPS=20\nprintf '%s' '"+in.String()+"' | hop_table dropout\n")
		if got != want {
			t.Errorf("traceroute differs:\n--- bash\n%s\n--- go\n%s", got, want)
		}
	}
}

func fmtG(v float64) string { return fmt.Sprintf("%g", v) }

func secDur(s int) time.Duration { return time.Duration(s) * time.Second }

// The programs' .log and .hits.log hold only the lines in docs/log-format.md;
// everything else goes to .details.log.
func TestSharedLogHoldsOnlySharedLines(t *testing.T) {
	m, _, _, tgts := engine.FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Notify = &analyser.Notifier{}
	m.Pinger = nil
	now := time.Date(2026, 12, 4, 10, 14, 50, 0, time.Local)
	m.Mu.Lock()
	m.Shared(now, "%s", logstore.StartedLine(m.Cfg, "app"))
	m.Minute = now.Unix() / 60 * 60
	m.Mu.Unlock()
	for i := 0; i < 40; i++ {
		a, b := engine.PingResult{P: tgts[0], OK: true, RTT: 10 + float64(i%3)}, engine.PingResult{P: tgts[1], OK: true, RTT: 20}
		if i == 3 {
			a.OK = false
		}
		if i >= 10 && i < 14 {
			a.OK, b.OK = false, false
		}
		m.Mu.Lock()
		m.ProcessRound(now.Add(time.Duration(i*2)*time.Second), []engine.PingResult{a, b})
		m.Mu.Unlock()
	}
	text, _ := engine.TraceEntry("dropout", "8.8.8.8", 20, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2}})
	m.Store.Log(now, text)
	m.Store.Hit(now, text)
	// The dropout's traceroute runs in its own goroutine and writes the
	// dropout when it finishes: wait for it, or it reopens the store after
	// Close and Windows can't delete the temp folder.
	for i := 0; i < 200; i++ {
		m.Mu.RLock()
		pd := m.Inet.Pending
		done := pd == nil || pd.Written
		m.Mu.RUnlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.Mu.Lock()
	m.Store.Close()
	m.Mu.Unlock()

	ts := `\[\d{4}-\d\d-\d\d \d\d:\d\d:\d\d [+-]\d{4}\] `
	name := `[0-9a-fA-F.:]+( \([^)]*\))?`
	ms := `\d+(\.\d)?`
	shared := regexp.MustCompile(`^` + ts + `(` + strings.Join([]string{
		`MONITOR STARTED \(DropTrace \S+, (app|scripts), log format 2; targets ` + name + `(, ` + name + `)*; ping every [\d.]+s, timeout [\d.]+s; traceroute every \d+s, \d+ hops max; dropout after \d+ missed in a row\)`,
		`MONITOR STOPPED \(ran for [\dsmhd ]+\)`,
		`MISSED ` + name + `: .+`,
		`SUMMARY \d\d:\d\d ` + name + ` - sent \d+, replies \d+, lost \d+ \(\d+\.\d%\)(, rtt min/avg/max ` + ms + `/` + ms + `/` + ms + ` ms, jitter ` + ms + ` ms)?`,
		`\*\*\* DROPOUT DETECTED \*\*\* \(first missed ping at \d\d:\d\d:\d\d\)`,
		`\*\*\* CONNECTION RESTORED \*\*\* \(down for [\dsmhd ]+\)( \(the monitor stopped while it was down\))?`,
		`TRACEROUTE \((startup|scheduled|dropout|restored)\) to \S+, \d+ hops max: (reached the target|stopped after hop \d+ \(\S+\)|no hop answered)`,
		`CLEANUP deleted \d{4}-\d\d-\d\d \(.+\): .+`,
	}, "|") + `)$`)
	hop := regexp.MustCompile(`^    [ \d]\d  (\*|\S+ +` + ms + ` ms(  !unreachable)?)$`)
	counts := map[string]int{}
	for _, ext := range []string{".log", ".hits.log"} {
		b, err := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04" + ext)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			if !shared.MatchString(l) && !hop.MatchString(l) {
				t.Errorf("%s has a line that isn't in docs/log-format.md:\n%s", ext, l)
			}
			counts[ext+" "+strings.Fields(l + " x x x x")[3]]++
		}
	}
	// 1 + 4x2 misses, a dropout and a recovery, two minutes of summaries for two targets
	if counts[".log MISSED"] != 9 || counts[".hits.log MISSED"] != 9 || counts[".log SUMMARY"] != 4 ||
		counts[".log ***"] != 2 || counts[".hits.log TRACEROUTE"] != 1 {
		t.Errorf("unexpected line counts: %v", counts)
	}
	if b, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.details.log"); !strings.Contains(string(b), "VERDICT") || !strings.Contains(string(b), "SUMMARY 10:14 internet") {
		t.Errorf("the details log should have the verdict and the internet summaries:\n%s", b)
	}
}

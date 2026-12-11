package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// cmdSpeedtest is `droptrace speedtest [--quick] [--provider NAME] [--json]
// [--no-save]`.
func cmdSpeedtest(cfgPath string, opts []string) int {
	quick, asJSON, save, provider := false, false, true, ""
	for i := 0; i < len(opts); i++ {
		switch o := opts[i]; {
		case o == "--provider" && i+1 < len(opts):
			provider = opts[i+1]
			i++
		case strings.HasPrefix(o, "--provider="):
			provider = strings.TrimPrefix(o, "--provider=")
		case o == "--quick" || o == "-q":
			quick = true
		case o == "--full":
			quick = false
		case o == "--json":
			asJSON = true
		case o == "--no-save":
			save = false
		default:
			fmt.Fprintf(os.Stderr, "%s: speedtest takes --quick, --provider cloudflare|librespeed|ookla, --json and --no-save (got %q)\n", about.Name, o)
			return 1
		}
	}
	cfg := mustConfig(cfgPath)
	so := engine.SpeedOptionsFor(cfg, quick, strings.ToLower(provider))
	name := engine.SpeedProviderName(so.Provider)
	switch {
	case name == "":
		fmt.Fprintf(os.Stderr, "%s: there's no speed test provider called %q (cloudflare, librespeed or ookla)\n", about.Name, provider)
		return 1
	case so.Provider == "ookla" && quick:
		fmt.Fprintf(os.Stderr, "%s: Ookla's test has no --quick: it uses as much data as it needs. Leave out --quick, or use cloudflare or librespeed for a test with a data limit\n", about.Name)
		return 1
	case so.Provider == "librespeed" && so.Server == "":
		fmt.Fprintf(os.Stderr, "%s: LibreSpeed needs a server: set SPEEDTEST_SERVER to its address (docs/dashboard.md#speed-test)\n", about.Name)
		return 1
	case so.Provider == "librespeed":
		name += " (" + so.Server + ")"
	}
	capMB := engine.SpeedFullCapMB
	if quick {
		capMB = engine.SpeedQuickCapMB
	}
	if !asJSON {
		if so.Provider == "ookla" {
			fmt.Printf("Speed test with Ookla's Speedtest CLI (Ookla's own test: no data limit, a gigabyte or more on a fast line; the result goes to Ookla)...\n")
		} else {
			fmt.Printf("Speed test with %s (uses up to %d MB)...\n", name, capMB)
		}
	}
	names := map[string]string{"latency": "Latency", "download": "Download", "upload": "Upload"}
	progress := func(p engine.SpeedProgress) {
		if asJSON || p.Phase == "done" {
			return
		}
		if p.Phase == "latency" {
			fmt.Print("\r  Measuring latency...                ")
			return
		}
		fmt.Printf("\r  %-9s %8.1f Mbps  %3.0f%%   ", names[p.Phase], p.Mbps, p.Frac*100)
	}
	r, err := engine.RunSpeedTest(context.Background(), so, progress)
	if !asJSON {
		fmt.Print("\r                                        \r")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	var saveErr error
	if save {
		saveErr = engine.SaveSpeedTest(cfg.LogDir, r)
	}
	if asJSON {
		json.NewEncoder(os.Stdout).Encode(r)
	} else {
		fmt.Printf("  Download  %s   (%.0f MB used)\n", human.Mbps(r.DownMbps, r.DownCapped), r.DownMB)
		fmt.Printf("  Upload    %s   (%.0f MB used)\n", human.Mbps(r.UpMbps, r.UpCapped), r.UpMB)
		fmt.Printf("  Latency   %s idle, %s while downloading, %s while uploading\n", human.MsShort(r.IdleMs), human.MsShort(r.DownLoadMs), human.MsShort(r.UpLoadMs))
		if r.JitterMs > 0 {
			fmt.Printf("  Jitter    %s\n", human.MsShort(r.JitterMs))
		}
		if r.LossPct != nil {
			fmt.Printf("  Loss      %.1f%%\n", *r.LossPct)
		} else if r.Provider == "Ookla" {
			fmt.Println("  Loss      not available on this network")
		}
		if v := strings.Trim(r.Connection+", "+r.Via(), ", "); v != "" {
			fmt.Printf("  Via       %s\n", v)
		}
		if r.ResultURL != "" {
			fmt.Printf("  Result    %s\n", r.ResultURL)
		}
		if r.DownCapped || r.UpCapped {
			fmt.Println("  Capped: it stopped before the speed settled (at the data limit, or the server refused more), so the real speed may be higher.")
			if r.Mode == "quick" {
				fmt.Println("  Try a full test.")
			}
		}
	}
	if saveErr != nil {
		if errors.Is(saveErr, os.ErrPermission) {
			fmt.Fprintln(os.Stderr, "Not saved to the logs: run it as root or an administrator to keep it in the report.")
		} else {
			fmt.Fprintln(os.Stderr, "Not saved to the logs:", saveErr)
		}
	}
	return 0
}

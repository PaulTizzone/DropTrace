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

// cmdSpeedtest is `droptrace speedtest [--quick] [--json] [--no-save]`.
func cmdSpeedtest(cfgPath string, opts []string) int {
	quick, asJSON, save := false, false, true
	for _, o := range opts {
		switch o {
		case "--quick", "-q":
			quick = true
		case "--full":
			quick = false
		case "--json":
			asJSON = true
		case "--no-save":
			save = false
		default:
			fmt.Fprintf(os.Stderr, "%s: speedtest takes --quick, --json and --no-save (got %q)\n", about.Name, o)
			return 1
		}
	}
	cfg := mustConfig(cfgPath)
	capMB := engine.SpeedFullCapMB
	if quick {
		capMB = engine.SpeedQuickCapMB
	}
	if !asJSON {
		fmt.Printf("Speed test with Cloudflare (uses up to %d MB)...\n", capMB)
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
	r, err := engine.RunSpeedTest(context.Background(), quick, cfg.Interface, progress)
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
		if r.Connection != "" || r.Server != "" {
			fmt.Printf("  Via       %s\n", strings.Trim(r.Connection+", Cloudflare "+r.Server, ", "))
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

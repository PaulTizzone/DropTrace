// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/window"
)

// cmdIcon writes the icon files (used by the build).
func cmdIcon(_ string, opts []string) int {
	if len(opts) == 2 && opts[0] == "--out" {
		if err := os.WriteFile(opts[1], window.IconICO(window.IconApp, window.IcoSizes), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(opts) >= 1 && opts[0] == "--svg" {
		st := map[string]window.IconState{"app": window.IconApp, "up": window.IconUp, "degraded": window.IconDegraded, "down": window.IconDown, "stopped": window.IconStopped}
		name := "app"
		if len(opts) > 1 {
			name = opts[1]
		}
		fmt.Print(window.IconSVG(st[name]))
		return 0
	}
	if len(opts) == 2 && opts[0] == "--png-dir" {
		for name, s := range map[string]window.IconState{"app": window.IconApp, "up": window.IconUp, "degraded": window.IconDegraded, "down": window.IconDown, "stopped": window.IconStopped} {
			for _, sz := range []int{16, 32, 64, 128} {
				os.WriteFile(fmt.Sprintf("%s/%s-%d.png", opts[1], name, sz), window.IconPNG(s, sz), 0o644)
			}
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "usage: icon --out FILE.ico | --svg [app|up|degraded|down|stopped] | --png-dir DIR")
	return 1
}

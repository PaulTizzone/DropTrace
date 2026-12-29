// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !js

package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// confIdle is how long the page may go quiet before the Configurator quits.
// Longer than the Viewer's: a page whose program has gone can't make the
// files, and browsers pause the timers of a tab left in the background.
const confIdle = 30 * time.Minute

func configuratorUsage() {
	fmt.Fprintf(os.Stderr, `DropTrace Configurator %s: makes config files, and a Docker Compose file, in your
browser with this version's Settings page. It changes nothing on this computer.

Usage: %s [--profile NAME] configurator [--no-open]
       %s configurator --out FOLDER

  --profile NAME  start with this computer's profile NAME open (never its secrets)
  --no-open       don't open a browser; just print the address
  --out FOLDER    save the page as files, to put on a web server of your own

More: https://github.com/PaulTizzone/droptrace/blob/main/docs/configurator.md
`, about.Version, about.Name, about.Name)
}

// cmdConfigurator is `droptrace configurator` (#155). profile is --profile's
// name, or "".
func cmdConfigurator(profile string, opts []string) int {
	open, out := true, ""
	for i := 0; i < len(opts); i++ {
		switch o := opts[i]; {
		case o == "--no-open":
			open = false
		case o == "--out" && i+1 < len(opts):
			out = opts[i+1]
			i++
		case strings.HasPrefix(o, "--out="):
			out = strings.TrimPrefix(o, "--out=")
		case o == "-h" || o == "--help" || o == "help":
			configuratorUsage()
			return 0
		default:
			configuratorUsage()
			return 1
		}
	}
	if out != "" {
		if err := web.SaveConfigurator(out); err != nil {
			fmt.Fprintln(os.Stderr, about.Name+":", err)
			return 1
		}
		fmt.Printf("Saved the Configurator for DropTrace %s in %s. Put the folder on any web server: browsers won't run it straight from the disk.\n", about.Version, out)
		return 0
	}
	if platform.Docker() {
		fmt.Fprintln(os.Stderr, about.Name+": a browser can't reach the Configurator inside a container. Use the website's (https://paultizzone.github.io/DropTrace/configurator/), or run droptrace configurator on another computer.")
		return 1
	}
	if profile != "" {
		profile = config.FindProfile(config.ConfigRoot(), profile)
	}
	return serveLocal(localServe{name: "Configurator", open: open, idle: confIdle, after: "half an hour",
		about: "DropTrace Configurator " + about.Version,
		guard: func(addr, key string, last *atomic.Int64) http.Handler {
			return web.ConfiguratorGuard(web.ConfiguratorRoutes(profile), addr, key, last)
		}})
}

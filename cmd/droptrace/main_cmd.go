// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !js

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

func main() {
	platform.LimitMemory()
	args := os.Args[1:]
	cfgPath := config.DefaultConfigPath()
	profile := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--config" && i+1 < len(args):
			cfgPath = args[i+1]
			i++
		case strings.HasPrefix(a, "--config="):
			cfgPath = strings.TrimPrefix(a, "--config=")
		case a == "--profile" && i+1 < len(args):
			profile = args[i+1]
			i++
		case strings.HasPrefix(a, "--profile="):
			profile = strings.TrimPrefix(a, "--profile=")
		default:
			rest = append(rest, a)
		}
	}
	if profile != "" {
		p := config.FindProfile(config.ConfigRoot(), profile)
		if p == "" {
			platform.Die("there's no profile called %s (see: %s profile list)", profile, about.Name)
		}
		cfgPath = config.ProfileConfigPath(p)
	}
	if os.Getenv("PKEXEC_UID") != "" {
		if err := pkexecAllowed(cfgPath, rest); err != nil {
			platform.Die("%v", err)
		}
	}
	if err := config.CheckDockerProfile(); err != nil {
		platform.Die("%v", err)
	}
	// A config outside the profiles folder (--config) means no profiles.
	config.CfgExplicit = config.ProfileOf(cfgPath) == ""
	if about.DefaultCommand == "viewer" {
		// droptrace-viewer is the Viewer and nothing else: no service,
		// settings or admin commands, whatever it's given.
		if len(rest) > 0 && (rest[0] == "version" || rest[0] == "--version") {
			fmt.Printf("DropTrace Viewer %s (%s/%s)\n", about.Version, runtime.GOOS, runtime.GOARCH)
			os.Exit(0)
		}
		if len(rest) == 0 || rest[0] != "viewer" {
			rest = append([]string{"viewer"}, rest...)
		}
		useAnalysisCache("viewer")
		exitAfter(cmdViewer(rest[1:]))
	}
	rest = withDefaultCommand(rest)
	if len(rest) == 0 {
		usage()
		os.Exit(0)
	}
	cmd, opts := rest[0], rest[1:]
	about.Service = cmd == "service"
	useAnalysisCache(cmd)
	if cmd == "preview" && previewCommand != nil {
		exitAfter(previewCommand(cfgPath, opts))
	}
	if fn, ok := platformCommands[cmd]; ok {
		exitAfter(fn(cfgPath, opts))
	}
	switch cmd {
	case "run", "service": // service: the installed monitor (Windows has its own)
		cmdRun(cfgPath)
	case "status":
		exitAfter(cmdStatus(cfgPath))
	case "check":
		exitAfter(cmdCheck(cfgPath))
	case "setup", "calibrate":
		exitAfter(cmdSetup(cfgPath, opts))
	case "save-baseline", "keep-baseline": // the desktop app's admin prompt
		exitAfter(web.CmdSaveRecord(cfgPath, cmd, opts))
	case "save-diagnostics": // the desktop app's admin prompt, with LOGS_READABLE_BY=admins (#100)
		exitAfter(web.CmdSaveDiagnostics(cfgPath, opts))
	case "diagnostics", "diagnostic":
		exitAfter(cmdDiagnostics(cfgPath, opts))
	case "speedtest", "speed-test":
		exitAfter(cmdSpeedtest(cfgPath, opts))
	case "profile", "profiles":
		exitAfter(cmdProfile(cfgPath, opts))
	case "export":
		exitAfter(cmdExport(cfgPath, opts))
	case "viewer":
		exitAfter(cmdViewer(opts))
	case "configurator":
		exitAfter(cmdConfigurator(profile, opts))
	case "import":
		exitAfter(cmdImport(opts))
	case "cert":
		exitAfter(cmdCert(cfgPath, opts))
	case "web-password":
		exitAfter(cmdWebPassword(cfgPath, opts))
	case "web-mfa":
		exitAfter(cmdWebMFA(cfgPath, opts))
	case "collect":
		cmdCollect(cfgPath, opts)
	case "cleanup":
		cmdCleanup(cfgPath)
	case "test-alert":
		cmdTestAlert(cfgPath, opts)
	case "healthcheck":
		exitAfter(cmdHealthcheck(cfgPath))
	case "icon":
		exitAfter(cmdIcon(cfgPath, opts))
	case "default-config":
		exitAfter(cmdDefaultConfig(opts))
	case "version", "--version", "-v":
		fmt.Println(about.Name, about.Version, about.Edition(), runtime.GOOS+"/"+runtime.GOARCH)
	case "help", "--help", "-h", "/?":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "%s: unknown command %q\n\n", about.Name, cmd)
		usage()
		os.Exit(1)
	}
	system.FixServiceOwnership()
}

// useAnalysisCache keeps the analyser's results for finished days in the
// person's own cache folder, so reports and the Viewer don't work them out
// again each time. The running monitor (run, service, preview) keeps them in
// memory only, and so does anything run as root, SYSTEM or a service's
// account: a folder in a person's home isn't one root should read results
// from, and a system account's profile isn't where anyone looks for them.
func useAnalysisCache(cmd string) {
	if cmd == "run" || cmd == "service" || cmd == "preview" || platform.SystemAccount() {
		return
	}
	if d, err := os.UserCacheDir(); err == nil {
		analyser.CacheDir = filepath.Join(d, "droptrace", "analysis")
	}
}

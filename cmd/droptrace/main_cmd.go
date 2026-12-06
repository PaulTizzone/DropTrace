//go:build !js

package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

func main() {
	args := os.Args[1:]
	cfgPath := defaultConfigPath()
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
		p := findProfile(configRoot(), profile)
		if p == "" {
			die("there's no profile called %s (see: %s profile list)", profile, progName)
		}
		cfgPath = profileConfigPath(p)
	}
	if os.Getenv("PKEXEC_UID") != "" {
		if err := pkexecAllowed(cfgPath, rest); err != nil {
			die("%v", err)
		}
	}
	// A config outside the profiles folder (--config, DT_CONFIG) means no profiles.
	cfgExplicit = profileOf(cfgPath) == ""
	if defaultCommand == "viewer" {
		// droptrace-viewer is the Viewer and nothing else: no service,
		// settings or admin commands, whatever it's given.
		if len(rest) > 0 && (rest[0] == "version" || rest[0] == "--version") {
			fmt.Printf("DropTrace Viewer %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
			os.Exit(0)
		}
		if len(rest) == 0 || rest[0] != "viewer" {
			rest = append([]string{"viewer"}, rest...)
		}
		exitAfter(cmdViewer(rest[1:]))
	}
	if len(rest) == 0 {
		if defaultCommand != "" {
			rest = []string{defaultCommand} // the tray build opens the tray app
		} else {
			usage()
			os.Exit(0)
		}
	}
	cmd, opts := rest[0], rest[1:]
	if cmd == "preview" && previewCommand != nil {
		exitAfter(previewCommand(cfgPath, opts))
	}
	if fn, ok := platformCommands[cmd]; ok {
		exitAfter(fn(cfgPath, opts))
	}
	switch cmd {
	case "run":
		cmdRun(cfgPath)
	case "status":
		exitAfter(cmdStatus(cfgPath))
	case "check":
		exitAfter(cmdCheck(cfgPath))
	case "setup", "calibrate":
		exitAfter(cmdSetup(cfgPath, opts))
	case "save-baseline", "save-speedtest": // the desktop app's admin prompt
		exitAfter(cmdSaveRecord(cfgPath, cmd, opts))
	case "speedtest", "speed-test":
		exitAfter(cmdSpeedtest(cfgPath, opts))
	case "profile", "profiles":
		exitAfter(cmdProfile(cfgPath, opts))
	case "export":
		exitAfter(cmdExport(cfgPath, opts))
	case "viewer":
		exitAfter(cmdViewer(opts))
	case "cert":
		exitAfter(cmdCert(cfgPath, opts))
	case "web-password":
		exitAfter(cmdWebPassword(cfgPath, opts))
	case "collect":
		cmdCollect(cfgPath, opts)
	case "cleanup":
		cmdCleanup(cfgPath)
	case "test-webhook":
		cmdTestWebhook(cfgPath)
	case "healthcheck":
		exitAfter(cmdHealthcheck(cfgPath))
	case "icon":
		exitAfter(cmdIcon(cfgPath, opts))
	case "default-config":
		exitAfter(cmdDefaultConfig(opts))
	case "version", "--version", "-v":
		fmt.Println(progName, version, edition(), runtime.GOOS+"/"+runtime.GOARCH)
	case "help", "--help", "-h", "/?":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "%s: unknown command %q\n\n", progName, cmd)
		usage()
		os.Exit(1)
	}
	fixServiceOwnership()
}
